package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/brand"
	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/importer"
)

// Importing from other apps (Fuelly, LubeLogger).
//
// POST /api/import/preview and /api/import/commit both take the same
// multipart upload ("file" plus an "options" JSON part). Preview parses and
// dedupes without writing anything. Commit repeats the same work inside one
// write transaction and inserts the new rows. The file is never stored: the
// browser sends it again on commit, so there is no temp file to clean up.

type importRequest struct {
	importer.Options
	VehicleID   int64            `json:"vehicle_id"`
	VehicleMap  map[string]int64 `json:"vehicle_map"`  // vehicle name in the file -> vehicle id; 0 skips it
	MarkGap     *bool            `json:"mark_gap"`     // default true
	PerformedBy string           `json:"performed_by"` // service records: diy | shop (default shop)
}

type importRow struct {
	File      string  `json:"file"`
	Line      int     `json:"line"`
	Kind      string  `json:"kind"`
	VehicleID int64   `json:"vehicle_id"`
	Date      string  `json:"date"`
	Odometer  *int64  `json:"odometer"`
	Summary   string  `json:"summary"`
	Amount    float64 `json:"amount"` // currency units
	Status    string  `json:"status"` // new | duplicate | error | skipped
	Message   string  `json:"message,omitempty"`
}

type importCounts struct {
	Fuel       int `json:"fuel"`
	Service    int `json:"service"`
	Upgrades   int `json:"upgrades"`
	Vehicles   int `json:"vehicles"`
	Expenses   int `json:"expenses"`
	Reminders  int `json:"reminders"`
	Warranties int `json:"warranties"`
	Duplicates int `json:"duplicates"`
	Skipped    int `json:"skipped"`
	Errors     int `json:"errors"`
}

// preparedImport is everything needed to show a preview or to commit.
type preparedImport struct {
	parsed  *importer.Parsed
	rows    []importRow
	counts  importCounts
	fuel    map[int64][]importer.PlannedFuel // new rows only, by vehicle
	records map[int64][]importer.PlannedRecord
	sheets  *sheetImport // the Drivestead CSV layout; see imports_sheets.go
}

// adds counts the rows a commit would write.
func (c importCounts) adds() int {
	return c.Fuel + c.Service + c.Upgrades + c.Vehicles + c.Expenses + c.Reminders + c.Warranties
}

const (
	maxPreviewRows     = 300
	maxNewServiceTypes = 250
)

func (s *Server) readImportUpload(w http.ResponseWriter, r *http.Request) (name string, data []byte, req importRequest, ok bool) {
	r.Body = http.MaxBytesReader(w, r.Body, importer.MaxUploadBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		badRequest(w, "expected multipart/form-data")
		return
	}
	var gotOptions bool
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				httpx.Error(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("file too large (max %d MB)", importer.MaxUploadBytes>>20))
				return
			}
			badRequest(w, "malformed upload")
			return
		}
		switch part.FormName() {
		case "file":
			name = part.FileName()
			data, err = io.ReadAll(io.LimitReader(part, importer.MaxUploadBytes+1))
			if err != nil || len(data) > importer.MaxUploadBytes {
				httpx.Error(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("file too large (max %d MB)", importer.MaxUploadBytes>>20))
				return
			}
		case "options":
			b, err := io.ReadAll(io.LimitReader(part, 64<<10))
			if err != nil {
				badRequest(w, "malformed options")
				return
			}
			dec := json.NewDecoder(strings.NewReader(string(b)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				badRequest(w, "invalid options: "+err.Error())
				return
			}
			gotOptions = true
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 1<<20))
		}
		part.Close()
	}
	if len(data) == 0 {
		httpx.FieldErrors(w, map[string]string{"file": "no file received"})
		return
	}
	if !gotOptions {
		httpx.FieldErrors(w, map[string]string{"options": "missing"})
		return
	}
	if len(req.FileKinds) > importer.MaxZipCSVFiles {
		httpx.FieldErrors(w, map[string]string{"file_kinds": "too many files"})
		return
	}
	if len(req.ColumnMap) > importer.MaxZipCSVFiles {
		httpx.FieldErrors(w, map[string]string{"column_map": "too many files"})
		return
	}
	if len(req.VehicleMap) > 50 {
		httpx.FieldErrors(w, map[string]string{"vehicle_map": "too many vehicles"})
		return
	}
	switch req.PerformedBy {
	case "":
		req.PerformedBy = "shop"
	case "diy", "shop":
	default:
		httpx.FieldErrors(w, map[string]string{"performed_by": "must be diy or shop"})
		return
	}
	return name, data, req, true
}

// prepareImport parses an upload and works out, against the user's current
// data (read through q), which rows are new.
func (s *Server) prepareImport(ctx context.Context, q *store.Queries, u store.User, name string, data []byte, req importRequest) (*preparedImport, error) {
	files, err := importer.Open(name, data)
	if err != nil {
		return nil, userError{err}
	}
	if req.Source == importer.SourceDrivestead || req.Source == importer.SourceCSV {
		return s.prepareSheets(ctx, q, u, files, req)
	}
	parsed, err := importer.Parse(files, req.Options, importer.Defaults{VolumeUnit: u.VolumeUnit})
	if err != nil {
		return nil, userError{err}
	}
	loc, err := time.LoadLocation(u.Timezone)
	if err != nil {
		loc = time.UTC
	}
	pi := &preparedImport{parsed: parsed, fuel: map[int64][]importer.PlannedFuel{}, records: map[int64][]importer.PlannedRecord{}}

	// Resolve every vehicle the rows point at, and check ownership once.
	vehicles := map[int64]store.Vehicle{}
	resolve := func(fileVehicle string) (int64, string) {
		id := req.VehicleID
		if fileVehicle != "" {
			if mapped, ok := req.VehicleMap[fileVehicle]; ok {
				if mapped == 0 {
					return 0, "skipped"
				}
				id = mapped
			}
		}
		if id <= 0 {
			return 0, "choose a vehicle to import into"
		}
		if _, ok := vehicles[id]; !ok {
			v, err := q.GetVehicle(ctx, store.GetVehicleParams{ID: id, UserID: u.ID})
			if err != nil {
				return 0, "vehicle not found"
			}
			vehicles[id] = v
		}
		return id, ""
	}

	addErr := func(file string, line int, kind, msg string) {
		pi.counts.Errors++
		pi.rows = append(pi.rows, importRow{File: file, Line: line, Kind: kind, Status: "error", Message: msg})
	}
	for _, e := range parsed.Errors {
		addErr(e.File, e.Line, "", e.Msg)
	}

	fuelBy := map[int64][]importer.FuelRow{}
	for _, f := range parsed.Fuel {
		id, msg := resolve(f.Vehicle)
		switch {
		case msg == "skipped":
			pi.counts.Skipped++
		case msg != "":
			addErr(f.File, f.Line, "fuel", msg)
		default:
			fuelBy[id] = append(fuelBy[id], f)
		}
	}
	recBy := map[int64][]importer.RecordRow{}
	for _, rr := range parsed.Records {
		id, msg := resolve(rr.Vehicle)
		switch {
		case msg == "skipped":
			pi.counts.Skipped++
		case msg != "":
			addErr(rr.File, rr.Line, string(rr.Kind), msg)
		default:
			recBy[id] = append(recBy[id], rr)
		}
	}

	markGap := req.MarkGap == nil || *req.MarkGap
	prices := importer.NewPriceCheck(u.Currency)
	for vid, rows := range fuelBy {
		veh := vehicles[vid]
		planned, errs := importer.PlanFuel(rows, importer.Target{OdometerUnit: veh.OdometerUnit, Loc: loc, Now: s.now()})
		for _, e := range errs {
			addErr(e.File, e.Line, "fuel", e.Msg)
		}
		existing, err := q.ListFuelLogs(ctx, store.ListFuelLogsParams{VehicleID: vid, UserID: u.ID})
		if err != nil {
			return nil, err
		}
		keys := map[string]bool{}
		odos := map[int64]bool{}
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
			switch {
			case keys[p.Key()]:
				row.Status, row.Message = "duplicate", "already in "+brand.Name
				pi.counts.Duplicates++
			case p.Odometer != nil && odos[*p.Odometer]:
				row.Status, row.Message = "duplicate", "a fill-up with this odometer reading already exists"
				pi.counts.Duplicates++
			default:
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
		parsed.Warnings = append(parsed.Warnings, w)
	}

	for vid, rows := range recBy {
		veh := vehicles[vid]
		planned, errs := importer.PlanRecords(rows, importer.Target{OdometerUnit: veh.OdometerUnit, Loc: loc, Now: s.now()})
		for _, e := range errs {
			addErr(e.File, e.Line, "", e.Msg)
		}
		keys := map[string]bool{}
		svc, err := q.ListServiceRecords(ctx, store.ListServiceRecordsParams{VehicleID: vid, UserID: u.ID})
		if err != nil {
			return nil, err
		}
		onDay := map[string][]loggedRecord{}
		for _, r := range svc {
			keys[importer.RecordKey(importer.KindService, r.ServiceDate, r.Odometer, r.TypeName, r.CostCents)] = true
			onDay[r.ServiceDate] = append(onDay[r.ServiceDate], loggedRecord{name: r.TypeName, odo: r.Odometer, cents: r.CostCents})
		}
		ups, err := q.ListUpgrades(ctx, store.ListUpgradesParams{VehicleID: vid, UserID: u.ID})
		if err != nil {
			return nil, err
		}
		for _, up := range ups {
			if up.InstallDate != nil {
				var c int64
				if up.CostCents != nil {
					c = *up.CostCents
				}
				keys[importer.RecordKey(importer.KindUpgrade, *up.InstallDate, up.InstallOdometer, up.Name, c)] = true
				onDay[*up.InstallDate] = append(onDay[*up.InstallDate], loggedRecord{name: up.Name, odo: up.InstallOdometer, cents: c})
			}
		}
		var fresh []importer.PlannedRecord
		possible := 0
		for _, p := range planned {
			row := importRow{File: p.File, Line: p.Line, Kind: string(p.Kind), VehicleID: vid, Date: p.Date,
				Odometer: p.Odometer, Summary: p.Name, Amount: float64(p.CostCents) / 100, Status: "new"}
			// Another app names the same visit differently, so also look at
			// what is already logged on that day.
			same, sameVisit := matchLogged(onDay[p.Date], p)
			switch {
			case keys[p.Key()]:
				row.Status, row.Message = "duplicate", "already in "+brand.Name
				pi.counts.Duplicates++
			case sameVisit && parsed.Detected.Source == importer.SourceFuelly:
				row.Status = "duplicate"
				row.Message = fmt.Sprintf("already in %s as %q (same date, odometer and cost)", brand.Name, same.name)
				same.matched = true
				pi.counts.Duplicates++
			default:
				if same != nil {
					row.Message = fmt.Sprintf("possible duplicate: %q is already logged on this date", same.name)
					possible++
				}
				keys[p.Key()] = true
				fresh = append(fresh, p)
				if p.Kind == importer.KindUpgrade {
					pi.counts.Upgrades++
				} else {
					pi.counts.Service++
				}
			}
			pi.rows = append(pi.rows, row)
		}
		if possible > 0 {
			parsed.Warnings = append(parsed.Warnings, fmt.Sprintf("%d new rows fall on a date that already has a record in %s. "+
				"They are marked \"possible duplicate\" below and will be imported; check them first.", possible, brand.Name))
		}
		if len(fresh) > 0 {
			pi.records[vid] = fresh
		}
	}

	// Each new service or repair description becomes a service type. Refuse
	// a file that would flood the user's type list.
	types, err := q.ListServiceTypes(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, t := range types {
		known[strings.ToLower(t.Name)] = true
	}
	newTypes := 0
	for _, recs := range pi.records {
		for _, rec := range recs {
			if k := strings.ToLower(rec.Name); rec.Kind != importer.KindUpgrade && !known[k] {
				known[k] = true
				newTypes++
			}
		}
	}
	if newTypes > maxNewServiceTypes {
		return nil, userError{fmt.Errorf("this file would add %d new service types (the limit is %d per import); "+
			"tidy the descriptions in the source app, or import fewer files at once", newTypes, maxNewServiceTypes)}
	}

	sort.SliceStable(pi.rows, func(i, j int) bool {
		if pi.rows[i].File != pi.rows[j].File {
			return pi.rows[i].File < pi.rows[j].File
		}
		return pi.rows[i].Line < pi.rows[j].Line
	})
	return pi, nil
}

// loggedRecord is a service record or upgrade already on the vehicle.
type loggedRecord struct {
	name    string
	odo     *int64
	cents   int64
	matched bool // already claimed by one imported row
}

// matchLogged finds what an imported record may repeat among those logged on
// its date. sameVisit means the odometer and a non-zero cost agree too, and
// each logged record answers for only one row that way.
func matchLogged(day []loggedRecord, p importer.PlannedRecord) (match *loggedRecord, sameVisit bool) {
	for i := range day {
		l := &day[i]
		if !l.matched && p.Odometer != nil && l.odo != nil && *l.odo == *p.Odometer && p.CostCents > 0 && l.cents == p.CostCents {
			return l, true
		}
		if match == nil {
			match = l
		}
	}
	return match, false
}

// markGaps flags an imported fill as "missed previous" when the fill just
// before it in time is one that was already in Drivestead. The two data sets
// usually don't join up exactly, and without the flag the economy code would
// compute one bogus segment across the seam.
func markGaps(fresh []importer.PlannedFuel, existing []store.FuelLog, rows []importRow) []importer.PlannedFuel {
	if len(existing) == 0 || len(fresh) == 0 {
		return fresh
	}
	type ev struct {
		at, odo int64
		idx     int // index into fresh, or -1 for an existing fill
	}
	evs := make([]ev, 0, len(existing)+len(fresh))
	for _, l := range existing {
		o := int64(-1)
		if l.Odometer != nil {
			o = *l.Odometer
		}
		evs = append(evs, ev{l.FilledAt, o, -1})
	}
	for i, f := range fresh {
		o := int64(-1)
		if f.Odometer != nil {
			o = *f.Odometer
		}
		evs = append(evs, ev{f.FilledAt, o, i})
	}
	sort.SliceStable(evs, func(i, j int) bool {
		if evs[i].at != evs[j].at {
			return evs[i].at < evs[j].at
		}
		return evs[i].odo < evs[j].odo
	})
	for k := 1; k < len(evs); k++ {
		if i := evs[k].idx; i >= 0 && evs[k-1].idx < 0 && !fresh[i].Missed {
			fresh[i].Missed = true
			for r := range rows {
				if rows[r].File == fresh[i].File && rows[r].Line == fresh[i].Line && rows[r].Kind == "fuel" {
					rows[r].Message = "marked \"missed previous\": follows a fill-up already in " + brand.Name
				}
			}
		}
	}
	return fresh
}

func fuelSummary(p importer.PlannedFuel) string {
	unit := "gal"
	if p.VolumeUnit == "l" {
		unit = "L"
	}
	s := fmt.Sprintf("%.3f %s", float64(p.VolumeMilli)/1000, unit)
	if !p.IsFull {
		s += ", partial"
	}
	if p.Missed {
		s += ", missed previous"
	}
	if p.Station != nil {
		s += " · " + *p.Station
	}
	return s
}

// userError marks an error whose message is safe and useful to show.
type userError struct{ error }

func (s *Server) importErr(w http.ResponseWriter, r *http.Request, err error) {
	var ue userError
	if errors.As(err, &ue) {
		httpx.Error(w, http.StatusUnprocessableEntity, ue.Error())
		return
	}
	s.dbErr(w, r, err)
}

// beginImport allows one import at a time across the whole server. Parsing
// holds the upload and its rows in memory (worst case around 150 MB), and the
// container runs with a 400 MiB memory limit, so parallel imports from
// several users could exhaust it. Imports are rare; a busy answer is cheap.
func (s *Server) beginImport(w http.ResponseWriter) (func(), bool) {
	if !s.importMu.TryLock() {
		w.Header().Set("Retry-After", "5")
		httpx.Error(w, http.StatusTooManyRequests, "another import is running; try again in a few seconds")
		return nil, false
	}
	return s.importMu.Unlock, true
}

func (pi *preparedImport) response() map[string]any {
	rows := pi.rows
	truncated := false
	if len(rows) > maxPreviewRows {
		// Show errors first so none are hidden behind good rows.
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Status == "error" && rows[j].Status != "error" })
		rows, truncated = rows[:maxPreviewRows], true
	}
	if rows == nil {
		rows = []importRow{} // the client expects a list, also when no file has a type yet
	}
	out := map[string]any{
		"detected":       pi.parsed.Detected,
		"files":          pi.parsed.Files,
		"vehicles":       pi.parsed.Vehicles,
		"warnings":       pi.parsed.Warnings,
		"counts":         pi.counts,
		"rows":           rows,
		"rows_truncated": truncated,
	}
	if pi.sheets != nil {
		out["files"], out["vehicles"], out["needs"] = pi.sheets.files, pi.sheets.unmatched, pi.sheets.needs
	}
	return out
}

func (s *Server) handleImportPreview(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
	done, ok := s.beginImport(w)
	if !ok {
		return
	}
	defer done()
	name, data, req, ok := s.readImportUpload(w, r)
	if !ok {
		return
	}
	pi, err := s.prepareImport(r.Context(), s.db.R, u, name, data, req)
	if err != nil {
		s.importErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, pi.response())
}

func (s *Server) handleImportCommit(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
	done, ok := s.beginImport(w)
	if !ok {
		return
	}
	defer done()
	name, data, req, ok := s.readImportUpload(w, r)
	if !ok {
		return
	}
	sum := sha256.Sum256(data)
	var (
		pi    *preparedImport
		batch store.ImportBatch
	)
	err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		var err error
		// Re-check against the data as it is now, inside the write transaction.
		pi, err = s.prepareImport(r.Context(), q, u, name, data, req)
		if err != nil {
			return err
		}
		if files := pi.parsed.NeedsKind(); len(files) > 0 {
			return userError{fmt.Errorf("choose what %s holds (service, repair or upgrade) before importing", strings.Join(files, ", "))}
		}
		if pi.sheets != nil && len(pi.sheets.needs) > 0 {
			return userError{errors.New("some choices are still missing; preview again")}
		}
		if pi.counts.adds() == 0 {
			return userError{errors.New("nothing new to import")}
		}
		label := string(pi.parsed.Detected.Source)
		fileName := importer.DisplayName(name)
		batch, err = q.CreateImportBatch(r.Context(), store.CreateImportBatchParams{
			UserID: u.ID, Source: label, FileName: fileName, FileSha256: hex.EncodeToString(sum[:]),
			FuelCount: int64(pi.counts.Fuel), ServiceCount: int64(pi.counts.Service), UpgradeCount: int64(pi.counts.Upgrades),
			SkippedCount: int64(pi.counts.Duplicates + pi.counts.Skipped), ErrorCount: int64(pi.counts.Errors), Now: s.unix(),
			VehicleCount: int64(pi.counts.Vehicles), ExpenseCount: int64(pi.counts.Expenses),
			ReminderCount: int64(pi.counts.Reminders), WarrantyCount: int64(pi.counts.Warranties),
		})
		if err != nil {
			return err
		}
		if pi.sheets != nil {
			// First the new vehicles: the other rows need their ids.
			if err := s.insertSheetVehicles(r.Context(), q, u.ID, batch.ID, pi); err != nil {
				return err
			}
		}
		if err := s.insertImport(r.Context(), q, u.ID, batch.ID, req, pi); err != nil {
			return err
		}
		if pi.sheets != nil {
			return s.insertSheetRows(r.Context(), q, u.ID, batch.ID, req, pi)
		}
		return nil
	})
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.Error(w, http.StatusConflict, "your data changed while importing; preview again")
			return
		}
		s.importErr(w, r, err)
		return
	}
	s.auditVehicle(r, &u.ID, u.Username, "import_committed",
		fmt.Sprintf("batch %d from %s: %d fuel, %d service, %d upgrades, %d vehicles, %d expenses, %d scheduled, %d warranties",
			batch.ID, batch.Source, batch.FuelCount, batch.ServiceCount, batch.UpgradeCount,
			batch.VehicleCount, batch.ExpenseCount, batch.ReminderCount, batch.WarrantyCount),
		s.importVehicle(r, u.ID, batch.ID))
	if pi.sheets != nil {
		if err := s.quietExpired(r.Context(), u.ID, pi.sheets.added); err != nil {
			s.log.Warn("import: marking expired warranties", "err", err)
		}
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"batch": batch, "counts": pi.counts})
}

func (s *Server) insertImport(ctx context.Context, q *store.Queries, userID, batchID int64, req importRequest, pi *preparedImport) error {
	now := s.unix()
	track := func(entity string, id int64) error {
		return q.AddImportRecord(ctx, store.AddImportRecordParams{BatchID: batchID, UserID: userID, Entity: entity, EntityID: id})
	}
	for vid, fills := range pi.fuel {
		for _, f := range fills {
			created, err := q.CreateFuelLog(ctx, store.CreateFuelLogParams{
				UserID: userID, VehicleID: vid, FilledAt: f.FilledAt, Odometer: f.Odometer, TripDistanceTenths: f.TripTenths,
				VolumeMilli: f.VolumeMilli, VolumeUnit: f.VolumeUnit, PricePerUnitMills: f.PriceMills, TotalCostCents: f.Cents,
				IsFull: b2i(f.IsFull), MissedPrevious: b2i(f.Missed), Unusual: b2i(f.Unusual), Station: f.Station, FuelGrade: f.Grade, Notes: f.Notes, CreatedBy: &userID, Now: now,
			})
			if err != nil {
				return err
			}
			if err := track("fuel", created.ID); err != nil {
				return err
			}
			if err := s.rememberStationGrade(ctx, q, userID, f.Station, f.Grade); err != nil {
				return err
			}
		}
	}

	types, err := q.ListServiceTypes(ctx, userID)
	if err != nil {
		return err
	}
	typeID := map[string]int64{}
	for _, t := range types {
		typeID[strings.ToLower(t.Name)] = t.ID
	}
	for vid, recs := range pi.records {
		for _, rec := range recs {
			if rec.Kind == importer.KindUpgrade {
				var cost *int64
				if rec.HasCost {
					c := rec.CostCents
					cost = &c
				}
				date := rec.Date
				up, err := q.CreateUpgrade(ctx, store.CreateUpgradeParams{
					UserID: userID, VehicleID: vid, Category: "Imported", Name: rec.Name, CostCents: cost,
					Status: "installed", InstallDate: &date, InstallOdometer: rec.Odometer, Notes: rec.Notes, CreatedBy: &userID, Now: now,
				})
				if err != nil {
					return err
				}
				if err := track("upgrade", up.ID); err != nil {
					return err
				}
				continue
			}
			tid, ok := typeID[strings.ToLower(rec.Name)]
			if !ok {
				t, err := q.CreateServiceType(ctx, store.CreateServiceTypeParams{UserID: userID, Name: rec.Name})
				if err != nil {
					return err
				}
				tid = t.ID
				typeID[strings.ToLower(rec.Name)] = tid
			}
			sr, err := q.CreateServiceRecord(ctx, store.CreateServiceRecordParams{
				UserID: userID, VehicleID: vid, ServiceTypeID: tid, ServiceDate: rec.Date, Odometer: rec.Odometer,
				PerformedBy: req.PerformedBy, CostCents: rec.CostCents, Notes: rec.Notes, IsRepair: b2i(rec.Kind == importer.KindRepair), CreatedBy: &userID, Now: now,
			})
			if err != nil {
				return err
			}
			if err := track("service", sr.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

type importBatchDTO struct {
	ID       int64  `json:"id"`
	Source   string `json:"source"`
	FileName string `json:"file_name"`
	Fuel     int64  `json:"fuel"`
	Service  int64  `json:"service"`
	Upgrades int64  `json:"upgrades"`
	// The types only the CSV template has.
	Vehicles   int64  `json:"vehicles"`
	Expenses   int64  `json:"expenses"`
	Reminders  int64  `json:"reminders"`
	Warranties int64  `json:"warranties"`
	Skipped    int64  `json:"skipped"`
	Errors     int64  `json:"errors"`
	Remaining  int64  `json:"remaining"` // imported rows that still exist
	CreatedAt  int64  `json:"created_at"`
	UndoneAt   *int64 `json:"undone_at"`
}

func (s *Server) handleListImports(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.R.ListImportBatches(r.Context(), uid(r))
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out := make([]importBatchDTO, len(rows))
	for i, b := range rows {
		out[i] = importBatchDTO{ID: b.ID, Source: b.Source, FileName: b.FileName, Fuel: b.FuelCount, Service: b.ServiceCount,
			Upgrades: b.UpgradeCount, Vehicles: b.VehicleCount, Expenses: b.ExpenseCount, Reminders: b.ReminderCount,
			Warranties: b.WarrantyCount, Skipped: b.SkippedCount, Errors: b.ErrorCount, Remaining: b.Remaining,
			CreatedAt: b.CreatedAt, UndoneAt: b.UndoneAt}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"imports": out})
}

// handleUndoImport deletes the rows an import created that still exist,
// including any edits made to them since, and files attached to them.
func (s *Server) handleUndoImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	u := principal(r).User
	var (
		keys             []string
		nFuel, nSvc, nUp int64
		extra            = map[string]int64{}
	)
	// Looked up before the undo removes the rows.
	vehicle := s.importVehicle(r, u.ID, id)
	err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		b, err := q.GetImportBatch(r.Context(), store.GetImportBatchParams{ID: id, UserID: u.ID})
		if err != nil {
			return err
		}
		if b.UndoneAt != nil {
			return userError{errors.New("this import was already undone")}
		}
		if keys, err = q.ImportedAttachmentKeys(r.Context(), store.ImportedAttachmentKeysParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		types, err := q.ImportedServiceTypes(r.Context(), store.ImportedServiceTypesParams{UserID: u.ID, BatchID: id})
		if err != nil {
			return err
		}
		if nFuel, err = q.UndoImportFuel(r.Context(), store.UndoImportFuelParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		if nSvc, err = q.UndoImportService(r.Context(), store.UndoImportServiceParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		if nUp, err = q.UndoImportUpgrades(r.Context(), store.UndoImportUpgradesParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		if extra["expenses"], err = q.UndoImportExpenses(r.Context(), store.UndoImportExpensesParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		if extra["reminders"], err = q.UndoImportReminders(r.Context(), store.UndoImportRemindersParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		if extra["warranties"], err = q.UndoImportWarranties(r.Context(), store.UndoImportWarrantiesParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		if _, err = q.UndoImportCategories(r.Context(), store.UndoImportCategoriesParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		// Last: a vehicle goes only once nothing is left on it.
		if extra["vehicles"], err = q.UndoImportVehicles(r.Context(), store.UndoImportVehiclesParams{UserID: u.ID, BatchID: id}); err != nil {
			return err
		}
		// Drop the service types the import leaves behind, so a wrong import
		// doesn't stay in the type list. The starter types are kept.
		for _, t := range types {
			if slices.ContainsFunc(defaultServiceTypes, func(n string) bool { return strings.EqualFold(n, t.Name) }) {
				continue
			}
			if _, err := q.DeleteUnusedServiceType(r.Context(), store.DeleteUnusedServiceTypeParams{ID: t.ID, UserID: u.ID}); err != nil {
				return err
			}
		}
		return q.MarkImportUndone(r.Context(), store.MarkImportUndoneParams{ID: id, UserID: u.ID, Now: ptrI64(s.unix())})
	})
	if err != nil {
		s.importErr(w, r, err)
		return
	}
	for _, k := range keys {
		s.removeFiles(k)
	}
	// The undo may have removed the vehicle: the entry then keeps only its name.
	if vehicle != nil && s.nameOf(r, "SELECT model FROM vehicles WHERE id = ?", vehicle.ID) == "" {
		vehicle.ID = 0
	}
	s.auditVehicle(r, &u.ID, u.Username, "import_undone", fmt.Sprintf(
		"batch %d: removed %d fuel, %d service, %d upgrades, %d vehicles, %d expenses, %d scheduled, %d warranties",
		id, nFuel, nSvc, nUp, extra["vehicles"], extra["expenses"], extra["reminders"], extra["warranties"]), vehicle)
	extra["fuel"], extra["service"], extra["upgrades"] = nFuel, nSvc, nUp
	httpx.JSON(w, http.StatusOK, map[string]any{"removed": extra})
}

func ptrI64(n int64) *int64 { return &n }
