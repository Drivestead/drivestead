package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/importer"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/units"
)

// Importing Drivestead's own CSV layout: the template, the CSV exports and any
// other CSV with columns matched by hand (internal/importer/template.go).
// Rows go through the same checks as the API. Only the caller's own vehicles
// can be written to; vehicles.csv can add new ones.

const (
	maxImportVehicles       = 50
	maxNewExpenseCategories = 50
)

func (s *Server) handleImportSchema(w http.ResponseWriter, _ *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"sheets": importer.Sheets})
}

func (s *Server) handleImportTemplate(w http.ResponseWriter, r *http.Request) {
	data, err := importer.TemplateZip()
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="drivestead-import-template.zip"`)
	_, _ = w.Write(data)
}

// Vehicles that the import itself adds are numbered -1, -2, ... until they
// are saved.
type newVehicle struct {
	id       int64
	in       vehicleIn
	archived bool
}

type newService struct {
	vehicle int64
	in      serviceIn
	date    string
	kind    string // service type name
}

type newUpgrade struct {
	vehicle int64
	in      upgradeIn
}

type newExpense struct {
	vehicle  int64
	in       expenseIn
	date     string
	category string
}

type newReminder struct {
	vehicle int64
	in      reminderIn
}

type newWarranty struct {
	vehicle int64
	in      warrantyIn
}

type sheetImport struct {
	files      []importer.SheetFile
	needs      []string // choices still to make; nothing is read until there are none
	unmatched  []string // vehicle names in the files that match no vehicle
	vehicles   []newVehicle
	services   []newService
	upgrades   []newUpgrade
	added      []int64 // warranty ids written by the commit
	expenses   []newExpense
	reminders  []newReminder
	warranties []newWarranty
}

var dateFields = []string{"date", "purchase_date", "due_date", "end_date", "install_date", "removed_date"}
var numberFields = []string{"odometer", "trip_distance", "volume", "price_per_unit", "total_cost", "cost", "amount",
	"purchase_price", "purchase_odometer", "install_odometer", "removed_odometer", "due_odometer", "interval_distance", "end_odometer"}
var distanceFields = []string{"odometer", "trip_distance", "purchase_odometer", "install_odometer", "removed_odometer",
	"due_odometer", "interval_distance", "end_odometer"}

// sheetRow reads the values of one row, collecting what is wrong with them.
type sheetRow struct {
	v       map[string]string
	order   string
	decimal string
	loc     *time.Location
	errs    []string
}

func (r *sheetRow) fail(field, msg string) { r.errs = append(r.errs, field+": "+msg) }

func (r *sheetRow) text(field string) *string {
	if t := importer.Text(r.v[field], 4000+1); t != nil {
		return t
	}
	return nil
}

func (r *sheetRow) str(field string) string {
	if t := r.text(field); t != nil {
		return *t
	}
	return ""
}

func (r *sheetRow) num(field string) *float64 {
	f, ok, err := importer.ParseNumber(r.v[field], r.decimal)
	switch {
	case err != nil:
		r.fail(field, err.Error())
	case ok && (f < 0 || f > 1e12):
		r.fail(field, "out of range")
	case ok:
		return &f
	}
	return nil
}

func (r *sheetRow) whole(field string) *int64 {
	if f := r.num(field); f != nil {
		n := int64(math.Round(*f))
		return &n
	}
	return nil
}

func (r *sheetRow) cents(field string) *int64 {
	if f := r.num(field); f != nil {
		n := int64(math.Round(*f * 100))
		return &n
	}
	return nil
}

func (r *sheetRow) flag(field string, blank bool) bool {
	if strings.TrimSpace(r.v[field]) == "" {
		return blank
	}
	b, err := importer.ParseBool(r.v[field])
	if err != nil {
		r.fail(field, err.Error())
	}
	return b
}

// when reads a date, with its time if there is one. A time stamp with a zone,
// as the fill-up export writes, is moved to the user's time zone.
func (r *sheetRow) when(field string) (importer.Date, bool) {
	s := strings.TrimSpace(r.v[field])
	if s == "" {
		return importer.Date{}, false
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		t = t.In(r.loc)
		return importer.Date{Y: t.Year(), M: int(t.Month()), D: t.Day(), HasTime: true, Hour: t.Hour(), Min: t.Minute(), S: t.Second()}, true
	}
	d, err := importer.ParseDate(s, r.order)
	if err != nil {
		r.fail(field, err.Error())
		return d, false
	}
	return d, true
}

func (r *sheetRow) date(field string) *string {
	if d, ok := r.when(field); ok {
		s := d.String()
		return &s
	}
	return nil
}

func (r *sheetRow) check(v validator) {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		// Report a field once, under the file's column name: a date that
		// could not be read is not also "required".
		name := k
		if k == "service_date" || k == "expense_date" {
			name = "date"
		}
		if !slices.ContainsFunc(r.errs, func(e string) bool { return strings.HasPrefix(e, name+": ") }) {
			r.fail(name, v[k])
		}
	}
}

// vehicleIndex finds a vehicle by the names a file may use for it.
type vehicleIndex map[string][]int64

func vehicleKey(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

func (x vehicleIndex) add(id int64, year *int64, mk, model string, plate, vin *string) {
	v := store.Vehicle{Year: year, Make: mk, Model: model}
	for _, k := range []string{vehicleName(v), mk + " " + model, sp(plate), sp(vin)} {
		if k = vehicleKey(k); k != "" && !slices.Contains(x[k], id) {
			x[k] = append(x[k], id)
		}
	}
}

// sheetNeeds lists what the user still has to say before the rows can be
// read without guessing.
func sheetNeeds(up *importer.SheetUpload, req importRequest, det *importer.Detected) []string {
	needs := []string{}
	for _, f := range up.Files {
		switch {
		case f.Kind == importer.KindUnknown:
			needs = append(needs, "kind:"+f.Name)
		case len(f.Missing) > 0:
			needs = append(needs, "columns:"+f.Name)
		}
	}
	var dates, nums []string
	var needVolume, needDistance bool
	csvSource := req.Source == importer.SourceCSV
	for _, r := range up.Rows {
		for _, f := range dateFields {
			dates = append(dates, r.Values[f])
		}
		for _, f := range numberFields {
			if r.Values[f] != "" {
				nums = append(nums, r.Values[f])
			}
		}
		if !csvSource {
			continue
		}
		if r.Kind == importer.KindFuel && r.Values["volume_unit"] == "" {
			needVolume = true
		}
		if slices.ContainsFunc(distanceFields, func(f string) bool { return r.Values[f] != "" }) {
			needDistance = true
		}
	}

	det.DateOrder = req.DateOrder
	if det.DateOrder != importer.OrderMDY && det.DateOrder != importer.OrderDMY {
		det.DateOrder, det.DateAmbiguous = importer.DetectDateOrder(dates)
		if det.DateAmbiguous {
			needs = append(needs, "date_order")
		}
	}
	det.Decimal = req.Decimal
	if det.Decimal != importer.DecimalDot && det.Decimal != importer.DecimalComma {
		det.Decimal = importer.DetectDecimal(nums)
		if importer.DecimalAmbiguous(nums) {
			needs = append(needs, "decimal")
		}
	}
	if needVolume && !slices.Contains([]string{importer.VolUSGal, importer.VolUKGal, importer.VolL}, req.VolumeUnit) {
		needs = append(needs, "volume_unit")
	}
	if needDistance && req.DistanceUnit != units.Miles && req.DistanceUnit != units.Kilometers {
		needs = append(needs, "distance_unit")
	}
	return needs
}

// volumeUnit reads a unit cell; blank is the fallback.
func volumeUnit(s, fallback string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "":
		return fallback, true
	case "gal_us", "gal", "gallons", "us gallons":
		return importer.VolUSGal, true
	case "gal_uk", "uk gallons", "imperial gallons":
		return importer.VolUKGal, true
	case "l", "liters", "litres", "liter", "litre":
		return importer.VolL, true
	}
	return "", false
}

func (s *Server) prepareSheets(ctx context.Context, q *store.Queries, u store.User, files []importer.File, req importRequest) (*preparedImport, error) {
	up, err := importer.ParseSheets(files, req.Source, req.FileKinds, req.ColumnMap)
	if err != nil {
		return nil, userError{err}
	}
	loc, err := time.LoadLocation(u.Timezone)
	if err != nil {
		loc = time.UTC
	}
	sh := &sheetImport{files: up.Files, unmatched: []string{}}
	det := importer.Detected{Source: req.Source, VolumeUnit: req.VolumeUnit, DistanceUnit: req.DistanceUnit}
	if det.VolumeUnit == "" || det.VolumeUnit == importer.VolAuto {
		det.VolumeUnit = u.VolumeUnit
	}
	pi := &preparedImport{
		parsed: &importer.Parsed{Files: []importer.FileReport{}, Vehicles: []string{}, Warnings: []string{}},
		fuel:   map[int64][]importer.PlannedFuel{}, records: map[int64][]importer.PlannedRecord{}, sheets: sh,
	}
	sh.needs = sheetNeeds(up, req, &det)
	pi.parsed.Detected = det
	if len(sh.needs) > 0 {
		return pi, nil
	}
	// The unit the file's distances are in; empty means the vehicle's own.
	fileDist := ""
	if det.DistanceUnit == units.Miles || det.DistanceUnit == units.Kilometers {
		fileDist = det.DistanceUnit
	}
	now := s.now()
	today := reminders.Today(now, u.Timezone).AddDate(0, 0, 1).Format(time.DateOnly)

	own, err := q.ListVehicles(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	vehicles := map[int64]store.Vehicle{}
	index := vehicleIndex{}
	for _, v := range own {
		vehicles[v.ID] = v
		index.add(v.ID, v.Year, v.Make, v.Model, v.Plate, v.Vin)
	}

	addRow := func(r importer.SheetRow, vid int64, date, summary string, odo *int64, cents int64, status, msg string) {
		pi.rows = append(pi.rows, importRow{File: r.File, Line: r.Line, Kind: string(r.Kind), VehicleID: vid, Date: date,
			Odometer: odo, Summary: summary, Amount: float64(cents) / 100, Status: status, Message: msg})
		switch status {
		case "error":
			pi.counts.Errors++
		case "duplicate":
			pi.counts.Duplicates++
		case "skipped":
			pi.counts.Skipped++
		}
	}
	read := func(r importer.SheetRow) *sheetRow {
		return &sheetRow{v: r.Values, order: det.DateOrder, decimal: det.Decimal, loc: loc}
	}
	bad := func(r importer.SheetRow, row *sheetRow) bool {
		if len(row.errs) == 0 {
			return false
		}
		addRow(r, 0, "", "", nil, 0, "error", strings.Join(row.errs, "; "))
		return true
	}

	// Vehicles first, so that the other files can name them.
	for _, r := range up.Rows {
		if r.Kind != importer.KindVehicle {
			continue
		}
		if a := r.Values["access"]; a != "" && a != "owner" {
			addRow(r, 0, "", r.Values["make"]+" "+r.Values["model"], nil, 0, "skipped", "shared with you; it belongs to its owner")
			continue
		}
		row := read(r)
		in := vehicleIn{Year: row.whole("year"), Make: row.str("make"), Model: row.str("model"), Trim: row.text("trim"),
			VIN: row.text("vin"), Plate: row.text("plate"), OdometerUnit: strings.ToLower(row.str("odometer_unit")),
			PurchaseDate: row.date("purchase_date"), PurchasePriceCents: row.cents("purchase_price"),
			PurchaseOdometer: row.whole("purchase_odometer"), Notes: row.text("notes")}
		if in.OdometerUnit == "" {
			in.OdometerUnit = u.DistanceUnit
		}
		archived := row.flag("archived", false)
		row.check(in.validate())
		if bad(r, row) {
			continue
		}
		name := vehicleName(store.Vehicle{Year: in.Year, Make: in.Make, Model: in.Model})
		same := int64(0)
		for id, v := range vehicles {
			if in.VIN != nil && v.Vin != nil && strings.EqualFold(*in.VIN, *v.Vin) ||
				strings.EqualFold(vehicleName(v), name) && (in.Plate == nil || v.Plate == nil || strings.EqualFold(*in.Plate, *v.Plate)) {
				same = id
				break
			}
		}
		if same != 0 {
			addRow(r, same, "", name, nil, 0, "duplicate", "already in "+brand.Name)
			// The file may call it by a plate or VIN the stored one lacks.
			index.add(same, in.Year, in.Make, in.Model, in.Plate, in.VIN)
			continue
		}
		if len(sh.vehicles) >= maxImportVehicles {
			addRow(r, 0, "", name, nil, 0, "error", fmt.Sprintf("at most %d new vehicles per import", maxImportVehicles))
			continue
		}
		id := int64(-len(sh.vehicles) - 1)
		sh.vehicles = append(sh.vehicles, newVehicle{id: id, in: in, archived: archived})
		vehicles[id] = store.Vehicle{ID: id, UserID: u.ID, Year: in.Year, Make: in.Make, Model: in.Model, Plate: in.Plate, Vin: in.VIN, OdometerUnit: in.OdometerUnit}
		index.add(id, in.Year, in.Make, in.Model, in.Plate, in.VIN)
		pi.counts.Vehicles++
		addRow(r, id, "", name, nil, 0, "new", "new vehicle")
	}

	unmatched := map[string]bool{}
	// resolve returns the vehicle a row belongs to, or why there is none.
	resolve := func(name string) (int64, string) {
		name = strings.TrimSpace(name)
		if name == "" {
			if _, ok := vehicles[req.VehicleID]; ok {
				return req.VehicleID, ""
			}
			return 0, "choose a vehicle to import into"
		}
		if id, ok := req.VehicleMap[name]; ok {
			if id == 0 {
				return 0, "skipped"
			}
			if _, ok := vehicles[id]; ok {
				unmatched[name] = true // keeps it on screen, to be changed
				return id, ""
			}
			return 0, "vehicle not found"
		}
		if ids := index[vehicleKey(name)]; len(ids) == 1 {
			return ids[0], ""
		}
		unmatched[name] = true
		return 0, fmt.Sprintf("choose which vehicle %q is", name)
	}

	// Distances, converted to the vehicle's unit.
	dist := func(p *int64, vid int64) *int64 {
		if p == nil || fileDist == "" || fileDist == vehicles[vid].OdometerUnit {
			return p
		}
		n := int64(math.Round(units.ConvertDistance(float64(*p), fileDist, vehicles[vid].OdometerUnit)))
		return &n
	}

	// What each vehicle already holds, loaded once.
	seen := map[string]bool{}
	loaded := map[string]bool{}
	load := func(kind importer.Kind, vid int64) error {
		k := fmt.Sprint(kind, vid)
		if loaded[k] || vid < 0 {
			return nil
		}
		loaded[k] = true
		switch kind {
		case importer.KindService:
			l, err := q.ListServiceRecords(ctx, store.ListServiceRecordsParams{VehicleID: vid, UserID: u.ID})
			for _, x := range l {
				seen[fmt.Sprint(vid, importer.RecordKey(importer.KindService, x.ServiceDate, x.Odometer, x.TypeName, x.CostCents))] = true
			}
			return err
		case importer.KindUpgrade:
			l, err := q.ListUpgrades(ctx, store.ListUpgradesParams{VehicleID: vid, UserID: u.ID})
			for _, x := range l {
				seen[fmt.Sprint(vid, upgradeKey(x.Name, x.Status, x.InstallDate, x.CostCents))] = true
			}
			return err
		case importer.KindExpense:
			l, err := q.ListVehicleExpenses(ctx, store.ListVehicleExpensesParams{VehicleID: vid, UserID: u.ID})
			for _, x := range l {
				seen[fmt.Sprint(vid, expenseKey(x.ExpenseDate, x.CategoryName, x.AmountCents, x.Vendor))] = true
			}
			return err
		case importer.KindReminder:
			l, err := q.ListVehicleReminders(ctx, store.ListVehicleRemindersParams{VehicleID: vid, UserID: u.ID})
			for _, x := range l {
				seen[fmt.Sprint(vid, reminderKey(x.Title, x.DueOdometer, x.DueDate))] = true
			}
			return err
		case importer.KindWarranty:
			l, err := q.ListAccessibleWarranties(ctx, u.ID)
			for _, x := range l {
				if x.Warranty.VehicleID == vid {
					seen[fmt.Sprint(vid, warrantyKey(x.Warranty.Name, x.Warranty.EndDate, x.Warranty.EndOdometer))] = true
				}
			}
			return err
		}
		return nil
	}

	fuelRows := map[int64][]importer.FuelRow{}
	for _, r := range up.Rows {
		if r.Kind == importer.KindVehicle {
			continue
		}
		vid, why := resolve(r.Values["vehicle"])
		if why == "skipped" {
			addRow(r, 0, "", "", nil, 0, "skipped", "vehicle not imported")
			continue
		}
		if why != "" {
			addRow(r, 0, "", "", nil, 0, "error", why)
			continue
		}
		if err := load(r.Kind, vid); err != nil {
			return nil, err
		}
		row := read(r)
		// add keeps a row that is good and not already there.
		add := func(key, date, summary string, odo *int64, cents int64, keep func(), count *int) {
			if bad(r, row) {
				return
			}
			key = fmt.Sprint(vid, key)
			if seen[key] {
				addRow(r, vid, date, summary, odo, cents, "duplicate", "already in "+brand.Name)
				return
			}
			seen[key] = true
			keep()
			*count++
			addRow(r, vid, date, summary, odo, cents, "new", "")
		}
		switch r.Kind {
		case importer.KindFuel:
			fr := importer.FuelRow{File: r.File, Line: r.Line, DistUnit: fileDist, Station: row.str("station"),
				Grade: row.str("fuel_grade"), Notes: row.str("notes"), Odometer: row.num("odometer"), Trip: row.num("trip_distance"),
				PricePerUnit: row.num("price_per_unit"), TotalCost: row.num("total_cost"), Partial: !row.flag("full", true),
				Missed: row.flag("missed_previous", false), Unusual: row.flag("unusual_tank", false)}
			var ok bool
			if fr.Date, ok = row.when("date"); !ok && strings.TrimSpace(r.Values["date"]) == "" {
				row.fail("date", "required")
			}
			if fr.VolumeUnit, ok = volumeUnit(r.Values["volume_unit"], det.VolumeUnit); !ok {
				row.fail("volume_unit", "must be gal_us, gal_uk or l")
			}
			if vol := row.num("volume"); vol != nil {
				fr.Volume = *vol
			}
			// The same "any two of three" rule as the fill-up form.
			given := 0
			for _, p := range []*float64{fr.PricePerUnit, fr.TotalCost} {
				if p != nil && *p > 0 {
					given++
				}
			}
			if given == 0 {
				row.fail("total_cost", "give a total cost or a price per unit")
			}
			if fr.Volume <= 0 {
				row.fail("volume", "required")
			}
			if !bad(r, row) {
				fuelRows[vid] = append(fuelRows[vid], fr)
			}
		case importer.KindService:
			name := row.str("type")
			repair := row.flag("repair", false)
			in := serviceIn{ServiceDate: row.date("date"), Odometer: dist(row.whole("odometer"), vid),
				PerformedBy: strings.ToLower(row.str("performed_by")), ShopName: row.text("shop"),
				Notes: row.text("notes"), Parts: parseParts(row.str("parts")), Repair: &repair}
			if in.PerformedBy == "" {
				in.PerformedBy = req.PerformedBy
			}
			if c := row.cents("cost"); c != nil {
				in.CostCents = *c
			}
			date, v := in.validate()
			name = v.reqText("type", name, 80)
			if date > today {
				v["date"] = "is in the future"
			}
			row.check(v)
			add(importer.RecordKey(importer.KindService, date, in.Odometer, name, in.CostCents), date, name, in.Odometer, in.CostCents,
				func() { sh.services = append(sh.services, newService{vid, in, date, name}) }, &pi.counts.Service)
		case importer.KindUpgrade:
			in := upgradeIn{Category: row.str("category"), Name: row.str("name"), Brand: row.text("brand"),
				PartNumber: row.text("part_number"), CostCents: row.cents("cost"), Status: strings.ToLower(row.str("status")),
				InstallDate: row.date("install_date"), InstallOdometer: dist(row.whole("install_odometer"), vid),
				RemovedDate: row.date("removed_date"), RemovedOdometer: dist(row.whole("removed_odometer"), vid), Notes: row.text("notes")}
			if in.Category == "" {
				in.Category = "Imported"
			}
			if in.Status == "" {
				in.Status = "installed"
			}
			row.check(in.validate())
			cents := int64(0)
			if in.CostCents != nil {
				cents = *in.CostCents
			}
			add(upgradeKey(in.Name, in.Status, in.InstallDate, in.CostCents), sp(in.InstallDate), in.Name, in.InstallOdometer, cents,
				func() { sh.upgrades = append(sh.upgrades, newUpgrade{vid, in}) }, &pi.counts.Upgrades)
		case importer.KindExpense:
			in := expenseIn{ExpenseDate: row.date("date"), Odometer: dist(row.whole("odometer"), vid),
				Vendor: row.text("vendor"), Notes: row.text("notes")}
			amount := row.cents("amount")
			if amount != nil {
				in.AmountCents = *amount
			}
			date, v := in.validate()
			category := v.reqText("category", row.str("category"), 80)
			if amount == nil {
				v["amount"] = "required"
			}
			if date > today {
				v["date"] = "is in the future"
			}
			row.check(v)
			add(expenseKey(date, category, in.AmountCents, in.Vendor), date, category, in.Odometer, in.AmountCents,
				func() { sh.expenses = append(sh.expenses, newExpense{vid, in, date, category}) }, &pi.counts.Expenses)
		case importer.KindReminder:
			in := reminderIn{Title: row.str("title"), DueMode: strings.ToLower(row.str("due_mode")),
				DueOdometer: dist(row.whole("due_odometer"), vid), DueDate: row.date("due_date"),
				IntervalDistance: dist(row.whole("interval_distance"), vid), IntervalMonths: row.whole("interval_months"),
				Notes: row.text("notes"), Completed: row.flag("completed", false)}
			if in.DueMode == "" {
				switch {
				case in.DueOdometer != nil && in.DueDate != nil:
					in.DueMode = reminders.ModeEither
				case in.DueOdometer != nil:
					in.DueMode = reminders.ModeDistance
				default:
					in.DueMode = reminders.ModeDate
				}
			}
			row.check(s.validateReminder(ctx, u.ID, &in))
			add(reminderKey(in.Title, in.DueOdometer, in.DueDate), sp(in.DueDate), in.Title, in.DueOdometer, 0,
				func() { sh.reminders = append(sh.reminders, newReminder{vid, in}) }, &pi.counts.Reminders)
		case importer.KindWarranty:
			if c := row.str("covers"); c != "" && !strings.EqualFold(c, "Whole vehicle") {
				addRow(r, vid, "", row.str("name"), nil, 0, "skipped", "covers a single record; add it from that service or upgrade")
				continue
			}
			in := warrantyIn{Name: row.str("name"), EndDate: row.date("end_date"),
				EndOdometer: dist(row.whole("end_odometer"), vid), Notes: row.text("notes")}
			row.check(in.validate())
			add(warrantyKey(in.Name, in.EndDate, in.EndOdometer), sp(in.EndDate), in.Name, in.EndOdometer, 0,
				func() { sh.warranties = append(sh.warranties, newWarranty{vid, in}) }, &pi.counts.Warranties)
		}
	}

	if err := s.planSheetFuel(ctx, q, u, pi, req, vehicles, fuelRows, loc); err != nil {
		return nil, err
	}

	for name := range unmatched {
		sh.unmatched = append(sh.unmatched, name)
	}
	sort.Strings(sh.unmatched)
	sort.SliceStable(pi.rows, func(i, j int) bool {
		if pi.rows[i].File != pi.rows[j].File {
			return pi.rows[i].File < pi.rows[j].File
		}
		return pi.rows[i].Line < pi.rows[j].Line
	})

	// Refuse a file that would flood the type or category lists.
	types, err := q.ListServiceTypes(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	categories, err := q.ListExpenseCategories(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	newTypes, newCats := map[string]bool{}, map[string]bool{}
	for _, x := range sh.services {
		newTypes[strings.ToLower(x.kind)] = true
	}
	for _, x := range sh.expenses {
		newCats[strings.ToLower(x.category)] = true
	}
	for _, t := range types {
		delete(newTypes, strings.ToLower(t.Name))
	}
	for _, c := range categories {
		delete(newCats, strings.ToLower(c.Name))
	}
	if len(newTypes) > maxNewServiceTypes || len(newCats) > maxNewExpenseCategories {
		return nil, userError{errors.New("this file would add too many new service types or expense categories; " +
			"tidy them up in the file, or import fewer rows at once")}
	}
	return pi, nil
}

// planSheetFuel converts, dedupes and joins up the fill-ups, the same way as
// for other apps' files.
func (s *Server) planSheetFuel(ctx context.Context, q *store.Queries, u store.User, pi *preparedImport, req importRequest,
	vehicles map[int64]store.Vehicle, rows map[int64][]importer.FuelRow, loc *time.Location) error {
	markGap := req.MarkGap == nil || *req.MarkGap
	prices := importer.NewPriceCheck(u.Currency)
	ids := make([]int64, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, vid := range ids {
		planned, errs := importer.PlanFuel(rows[vid], importer.Target{OdometerUnit: vehicles[vid].OdometerUnit, Loc: loc, Now: s.now()})
		for _, e := range errs {
			pi.counts.Errors++
			pi.rows = append(pi.rows, importRow{File: e.File, Line: e.Line, Kind: "fuel", VehicleID: vid, Status: "error", Message: e.Msg})
		}
		var existing []store.FuelLog
		if vid > 0 {
			var err error
			if existing, err = q.ListFuelLogs(ctx, store.ListFuelLogsParams{VehicleID: vid, UserID: u.ID}); err != nil {
				return err
			}
		}
		keys, odos := map[string]bool{}, map[int64]bool{}
		var paid []float64
		for _, l := range existing {
			paid = append(paid, importer.PricePerLiter(l.PricePerUnitMills, l.VolumeUnit))
			keys[importer.FuelKey(time.Unix(l.FilledAt, 0).In(loc).Format(time.DateOnly), l.Odometer, l.TripDistanceTenths, l.TotalCostCents)] = true
			if l.Odometer != nil {
				odos[*l.Odometer] = true
			}
		}
		var fresh []importer.PlannedFuel
		for _, p := range planned {
			row := importRow{File: p.File, Line: p.Line, Kind: "fuel", VehicleID: vid, Date: p.Day, Odometer: p.Odometer,
				Summary: fuelSummary(p), Amount: float64(p.Cents) / 100, Status: "new"}
			if keys[p.Key()] || p.Odometer != nil && odos[*p.Odometer] {
				row.Status, row.Message = "duplicate", "already there (same date and cost, or same odometer reading)"
				pi.counts.Duplicates++
			} else {
				keys[p.Key()] = true
				if p.Odometer != nil {
					odos[*p.Odometer] = true
				}
				fresh = append(fresh, p)
				pi.counts.Fuel++
			}
			pi.rows = append(pi.rows, row)
		}
		prices.Add(fresh, paid)
		if markGap {
			fresh = markGaps(fresh, existing, pi.rows)
		}
		if len(fresh) > 0 {
			pi.fuel[vid] = fresh
		}
	}
	if w := prices.Warning(); w != "" {
		pi.parsed.Warnings = append(pi.parsed.Warnings, w)
	}
	return nil
}

func upgradeKey(name, status string, date *string, cents *int64) string {
	c := int64(0)
	if cents != nil {
		c = *cents
	}
	return fmt.Sprintf("u|%s|%s|%s|%d", strings.ToLower(name), status, sp(date), c)
}

func expenseKey(date, category string, cents int64, vendor *string) string {
	return fmt.Sprintf("e|%s|%s|%d|%s", date, strings.ToLower(category), cents, strings.ToLower(sp(vendor)))
}

func reminderKey(title string, odo *int64, date *string) string {
	return fmt.Sprintf("r|%s|%s|%s", strings.ToLower(title), ip(odo), sp(date))
}

func warrantyKey(name string, date *string, odo *int64) string {
	return fmt.Sprintf("w|%s|%s|%s", strings.ToLower(name), sp(date), ip(odo))
}

// parseParts reads the parts column as the service export writes it:
// "2x Name (Brand) #PartNumber; ...".
func parseParts(s string) []partDTO {
	var out []partDTO
	for _, item := range strings.Split(s, ";") {
		p := partDTO{Quantity: 1}
		item = strings.TrimSpace(item)
		if n, rest, ok := strings.Cut(item, "x "); ok {
			if q, err := strconv.ParseInt(n, 10, 64); err == nil && q > 0 {
				p.Quantity, item = q, rest
			}
		}
		if i := strings.LastIndex(item, " #"); i >= 0 {
			num := item[i+2:]
			p.PartNumber, item = &num, item[:i]
		}
		if i := strings.LastIndex(item, " ("); i >= 0 && strings.HasSuffix(item, ")") {
			b := item[i+2 : len(item)-1]
			p.Brand, item = &b, item[:i]
		}
		if p.Name = strings.TrimSpace(item); p.Name != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) insertSheetVehicles(ctx context.Context, q *store.Queries, userID, batchID int64, pi *preparedImport) error {
	ids := map[int64]int64{}
	now := s.unix()
	for _, n := range pi.sheets.vehicles {
		in := n.in
		v, err := q.CreateVehicle(ctx, store.CreateVehicleParams{
			UserID: userID, Year: in.Year, Make: in.Make, Model: in.Model, Trim: in.Trim, Vin: in.VIN, Plate: in.Plate,
			OdometerUnit: in.OdometerUnit, PurchaseDate: in.PurchaseDate, PurchasePriceCents: in.PurchasePriceCents,
			PurchaseOdometer: in.PurchaseOdometer, Notes: in.Notes, Now: now,
		})
		if err != nil {
			return err
		}
		if n.archived {
			if err := q.ArchiveImportedVehicle(ctx, store.ArchiveImportedVehicleParams{Now: &now, ID: v.ID, UserID: userID}); err != nil {
				return err
			}
		}
		ids[n.id] = v.ID
		if err := q.AddImportExtraRecord(ctx, store.AddImportExtraRecordParams{BatchID: batchID, UserID: userID, Entity: "vehicle", EntityID: v.ID}); err != nil {
			return err
		}
	}
	real := func(id int64) int64 {
		if id < 0 {
			return ids[id]
		}
		return id
	}
	fuel := map[int64][]importer.PlannedFuel{}
	for id, f := range pi.fuel {
		fuel[real(id)] = f
	}
	pi.fuel = fuel
	sh := pi.sheets
	for i := range sh.services {
		sh.services[i].vehicle = real(sh.services[i].vehicle)
	}
	for i := range sh.upgrades {
		sh.upgrades[i].vehicle = real(sh.upgrades[i].vehicle)
	}
	for i := range sh.expenses {
		sh.expenses[i].vehicle = real(sh.expenses[i].vehicle)
	}
	for i := range sh.reminders {
		sh.reminders[i].vehicle = real(sh.reminders[i].vehicle)
	}
	for i := range sh.warranties {
		sh.warranties[i].vehicle = real(sh.warranties[i].vehicle)
	}
	return nil
}

func (s *Server) insertSheetRows(ctx context.Context, q *store.Queries, userID, batchID int64, req importRequest, pi *preparedImport) error {
	sh := pi.sheets
	now := s.unix()
	track := func(entity string, id int64) error {
		return q.AddImportRecord(ctx, store.AddImportRecordParams{BatchID: batchID, UserID: userID, Entity: entity, EntityID: id})
	}
	extra := func(entity string, id int64) error {
		return q.AddImportExtraRecord(ctx, store.AddImportExtraRecordParams{BatchID: batchID, UserID: userID, Entity: entity, EntityID: id})
	}

	types, err := q.ListServiceTypes(ctx, userID)
	if err != nil {
		return err
	}
	typeID := map[string]int64{}
	for _, t := range types {
		typeID[strings.ToLower(t.Name)] = t.ID
	}
	for _, x := range sh.services {
		tid, ok := typeID[strings.ToLower(x.kind)]
		if !ok {
			t, err := q.CreateServiceType(ctx, store.CreateServiceTypeParams{UserID: userID, Name: x.kind})
			if err != nil {
				return err
			}
			tid, typeID[strings.ToLower(x.kind)] = t.ID, t.ID
		}
		rec, err := q.CreateServiceRecord(ctx, store.CreateServiceRecordParams{
			UserID: userID, VehicleID: x.vehicle, ServiceTypeID: tid, ServiceDate: x.date, Odometer: x.in.Odometer,
			PerformedBy: x.in.PerformedBy, ShopName: x.in.ShopName, CostCents: x.in.CostCents, Notes: x.in.Notes, IsRepair: b2i(*x.in.Repair), CreatedBy: &userID, Now: now,
		})
		if err != nil {
			return err
		}
		for _, p := range x.in.Parts {
			if err := q.CreateServicePart(ctx, store.CreateServicePartParams{UserID: userID, ServiceRecordID: rec.ID,
				Name: p.Name, Brand: p.Brand, PartNumber: p.PartNumber, Quantity: p.Quantity, UnitCostCents: p.UnitCostCents}); err != nil {
				return err
			}
		}
		if err := track("service", rec.ID); err != nil {
			return err
		}
	}
	for _, x := range sh.upgrades {
		up, err := q.CreateUpgrade(ctx, store.CreateUpgradeParams{
			UserID: userID, VehicleID: x.vehicle, Category: x.in.Category, Name: x.in.Name, Brand: x.in.Brand,
			PartNumber: x.in.PartNumber, CostCents: x.in.CostCents, Status: x.in.Status, InstallDate: x.in.InstallDate,
			InstallOdometer: x.in.InstallOdometer, RemovedDate: x.in.RemovedDate, RemovedOdometer: x.in.RemovedOdometer,
			Notes: x.in.Notes, CreatedBy: &userID, Now: now,
		})
		if err != nil {
			return err
		}
		if err := track("upgrade", up.ID); err != nil {
			return err
		}
	}
	categories, err := q.ListExpenseCategories(ctx, userID)
	if err != nil {
		return err
	}
	catID := map[string]int64{}
	for _, c := range categories {
		catID[strings.ToLower(c.Name)] = c.ID
	}
	for _, x := range sh.expenses {
		cid, ok := catID[strings.ToLower(x.category)]
		if !ok {
			c, err := q.CreateExpenseCategory(ctx, store.CreateExpenseCategoryParams{UserID: userID, Name: x.category})
			if err != nil {
				return err
			}
			cid, catID[strings.ToLower(x.category)] = c.ID, c.ID
			if err := extra("category", c.ID); err != nil {
				return err
			}
		}
		id, err := q.CreateExpense(ctx, store.CreateExpenseParams{UserID: userID, VehicleID: x.vehicle, CategoryID: cid,
			ExpenseDate: x.date, AmountCents: x.in.AmountCents, Odometer: x.in.Odometer, Vendor: x.in.Vendor, Notes: x.in.Notes,
			CreatedBy: &userID, Now: now})
		if err != nil {
			return err
		}
		if err := extra("expense", id); err != nil {
			return err
		}
	}
	for _, x := range sh.reminders {
		rem, err := q.CreateReminder(ctx, store.CreateReminderParams{UserID: userID, VehicleID: x.vehicle, Title: x.in.Title,
			DueMode: x.in.DueMode, DueOdometer: x.in.DueOdometer, DueDate: x.in.DueDate, IntervalDistance: x.in.IntervalDistance,
			IntervalMonths: x.in.IntervalMonths, Notes: x.in.Notes, CreatedBy: &userID, Now: now})
		if err != nil {
			return err
		}
		if x.in.Completed {
			if err := q.CompleteImportedReminder(ctx, store.CompleteImportedReminderParams{Now: &now, ID: rem.ID, UserID: userID}); err != nil {
				return err
			}
		}
		if err := extra("reminder", rem.ID); err != nil {
			return err
		}
	}
	today := s.now().UTC().Format(time.DateOnly)
	perVehicle := map[int64]int64{}
	for _, x := range sh.warranties {
		if _, ok := perVehicle[x.vehicle]; !ok {
			all, err := q.ListAccessibleWarranties(ctx, userID)
			if err != nil {
				return err
			}
			for _, w := range all {
				if w.Warranty.VehicleID == x.vehicle {
					perVehicle[x.vehicle]++
				}
			}
		}
		if perVehicle[x.vehicle]++; perVehicle[x.vehicle] > maxVehicleWarranties {
			return userError{fmt.Errorf("at most %d warranties per vehicle", maxVehicleWarranties)}
		}
		// One that had already ended isn't news.
		var state *string
		if x.in.EndDate != nil && *x.in.EndDate < today {
			over := reminders.StatusOverdue
			state = &over
		}
		row, err := q.CreateWarranty(ctx, store.CreateWarrantyParams{UserID: userID, VehicleID: x.vehicle, Name: x.in.Name,
			EndDate: x.in.EndDate, EndOdometer: x.in.EndOdometer, Notes: x.in.Notes,
			PushNotifiedState: state, EmailNotifiedState: state, Now: now})
		if err != nil {
			return err
		}
		sh.added = append(sh.added, row.ID)
		if err := extra("warranty", row.ID); err != nil {
			return err
		}
	}
	return nil
}

// quietExpired marks imported warranties that are already over, by date or by
// mileage, as announced. It runs after the commit: the mileage only counts
// once the imported readings are saved.
func (s *Server) quietExpired(ctx context.Context, ownerID int64, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	list, err := s.db.R.ListAccessibleWarranties(ctx, ownerID)
	if err != nil {
		return err
	}
	for _, x := range list {
		if !slices.Contains(ids, x.Warranty.ID) {
			continue
		}
		state, err := s.expiredState(ctx, ownerID, x.Warranty)
		if err != nil || state == nil {
			if err != nil {
				return err
			}
			continue
		}
		err = s.db.Tx(ctx, func(q *store.Queries) error {
			if err := q.SetWarrantyPushNotified(ctx, store.SetWarrantyPushNotifiedParams{PushNotifiedState: state, ID: x.Warranty.ID}); err != nil {
				return err
			}
			return q.SetWarrantyEmailNotified(ctx, store.SetWarrantyEmailNotifiedParams{EmailNotifiedState: state, ID: x.Warranty.ID})
		})
		if err != nil {
			return err
		}
	}
	return nil
}
