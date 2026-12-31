package app

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/tires"
)

// Tires: every tire is its own row, grouped in sets, with where it has been
// (tire_fits) and its tread (tire_readings). Distance, age, wear and cost are
// worked out here and never stored. Money stays in service records: a tire
// only points at the one it was bought with.
//
// Access works as for service records: "log" can add sets, readings,
// rotations and swaps and change what they added; the owner can change all.
//
// This file reads; tires_write.go changes; tires_schedule.go holds the entry
// in the schedule and its alerts.

type tireDTO struct {
	ID              int64   `json:"id"`
	SetID           int64   `json:"set_id"`
	Brand           string  `json:"brand"`
	Model           *string `json:"model"`
	Size            string  `json:"size"`
	DateCode        *string `json:"date_code"`
	Directional     bool    `json:"directional"`
	NewDepthUm      *int64  `json:"new_depth_um"`
	ReplaceAtUm     int64   `json:"replace_at_um"`
	AgeCheckYears   int64   `json:"age_check_years"`
	WheelID         *int64  `json:"wheel_id"`
	BoughtServiceID *int64  `json:"bought_service_id"`
	PriceCents      *int64  `json:"price_cents"`
	CostCents       *int64  `json:"cost_cents"` // its price, or its share of the record
	RetiredOn       *string `json:"retired_on"`
	Position        *string `json:"position"`      // null when it is not on the vehicle
	LastPosition    *string `json:"last_position"` // where it was last, spare left out
	Distance        int64   `json:"distance"`
	FirstOn         *string `json:"first_on"`
	FirstOdometer   *int64  `json:"first_odometer"`
	OffOn           *string `json:"off_on"` // when it was last taken off
	Readings        int     `json:"readings"`
	// Latest reading.
	Tread *treadDTO `json:"tread"`
}

type treadDTO struct {
	Date     string `json:"date"`
	Odometer int64  `json:"odometer"`
	DepthUm  int64  `json:"depth_um"`
	InnerUm  *int64 `json:"inner_um"`
	CenterUm *int64 `json:"center_um"`
	OuterUm  *int64 `json:"outer_um"`
}

type tireSetDTO struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	Kind     *string   `json:"kind"`
	StoredAt *string   `json:"stored_at"`
	Notes    *string   `json:"notes"`
	State    string    `json:"state"` // on | stored | retired
	Tires    []tireDTO `json:"tires"`
	loggedBy
}

type wheelDTO struct {
	ID                 int64   `json:"id"`
	Brand              *string `json:"brand"`
	Model              *string `json:"model"`
	DiameterHundredths *int64  `json:"diameter_hundredths"`
	WidthHundredths    *int64  `json:"width_hundredths"`
	OffsetMm           *int64  `json:"offset_mm"`
	BoltPattern        *string `json:"bolt_pattern"`
	Finish             *string `json:"finish"`
	UpgradeID          *int64  `json:"upgrade_id"`
	UpgradeName        *string `json:"upgrade_name"`
	PhotoID            *int64  `json:"photo_id"` // first photo on the upgrade
	loggedBy
}

// tireEventDTO is one line of the tire history, worked out from the rows.
type tireEventDTO struct {
	Kind      string `json:"kind"` // fitted | rotated | swapped | replaced | removed | measured | rotation_open
	Date      string `json:"date"`
	Odometer  *int64 `json:"odometer"`
	Detail    string `json:"detail"`
	ServiceID *int64 `json:"service_id"`
	CostCents *int64 `json:"cost_cents"`
	LowestUm  *int64 `json:"lowest_um"`
	CanUndo   bool   `json:"can_undo"`   // the latest change
	CanDelete bool   `json:"can_delete"` // a tread reading
	CanFill   bool   `json:"can_fill"`   // a logged rotation without positions
}

type tiresDTO struct {
	Odometer     int64          `json:"odometer"`
	OdometerUnit string         `json:"odometer_unit"`
	PerDay       *float64       `json:"per_day"` // recent driving, null without an estimate
	Sets         []tireSetDTO   `json:"sets"`
	Wheels       []wheelDTO     `json:"wheels"`
	Groups       []tireGroupDTO `json:"groups"`
	Events       []tireEventDTO `json:"events"`
	// The newest change: nothing can be fitted before it.
	LastChangeDate     *string `json:"last_change_date"`
	LastChangeOdometer *int64  `json:"last_change_odometer"`
}

// tireData is everything about the tires of one vehicle.
type tireData struct {
	veh      store.Vehicle
	sets     []store.TireSet
	rows     []store.Tire
	fits     []store.TireFit
	readings []store.TireReading
	wheels   []store.ListWheelsRow
	services map[int64]store.ListTireServicesRow
	odo      int64 // highest reading, those taken with the tires included
	vehOdo   int64 // highest reading in the other records
}

// loadTires reads a vehicle's tires. The caller must have checked access.
func loadTires(ctx context.Context, q *store.Queries, veh store.Vehicle) (tireData, error) {
	d := tireData{veh: veh, services: map[int64]store.ListTireServicesRow{}}
	var err error
	if d.sets, err = q.ListTireSets(ctx, store.ListTireSetsParams{VehicleID: veh.ID, UserID: veh.UserID}); err != nil {
		return d, err
	}
	if d.rows, err = q.ListTires(ctx, store.ListTiresParams{VehicleID: veh.ID, UserID: veh.UserID}); err != nil {
		return d, err
	}
	if d.fits, err = q.ListTireFits(ctx, veh.ID); err != nil {
		return d, err
	}
	if d.readings, err = q.ListTireReadings(ctx, veh.ID); err != nil {
		return d, err
	}
	if d.wheels, err = q.ListWheels(ctx, store.ListWheelsParams{VehicleID: veh.ID, UserID: veh.UserID}); err != nil {
		return d, err
	}
	svcs, err := q.ListTireServices(ctx, store.ListTireServicesParams{VehicleID: veh.ID, UserID: veh.UserID})
	if err != nil {
		return d, err
	}
	for _, x := range svcs {
		d.services[x.ID] = x
	}
	if d.vehOdo, err = q.VehicleMaxOdometer(ctx, store.VehicleMaxOdometerParams{VehicleID: veh.ID, UserID: veh.UserID}); err != nil {
		return d, err
	}
	d.odo = d.vehOdo
	for _, f := range d.fits {
		d.odo = max(d.odo, f.OnOdometer)
		if f.OffOdometer != nil {
			d.odo = max(d.odo, *f.OffOdometer)
		}
	}
	for _, r := range d.readings {
		d.odo = max(d.odo, r.Odometer)
	}
	return d, nil
}

// model is a tire as the estimates see it.
func (d tireData) model(t store.Tire) tires.Tire {
	m := tires.Tire{ID: t.ID, Brand: t.Brand, Model: sp(t.Model), Size: t.Size, DateCode: sp(t.DateCode),
		ReplaceAt: t.ReplaceAtUm, CheckAt: int(t.AgeCheckYears)}
	if t.NewDepthUm != nil {
		m.New = *t.NewDepthUm
	}
	for _, f := range d.fits {
		if f.TireID == t.ID {
			m.Fits = append(m.Fits, tires.Fit{Position: f.Position, OnDate: f.OnDate, OnOdometer: f.OnOdometer, OffOdometer: f.OffOdometer})
		}
	}
	for _, r := range d.readings {
		if r.TireID == t.ID {
			m.Readings = append(m.Readings, tires.Reading{Date: r.MeasuredOn, Odometer: r.Odometer, Depth: r.DepthUm})
		}
	}
	return m
}

func (d tireData) tire(id int64) (store.Tire, bool) {
	for _, t := range d.rows {
		if t.ID == id {
			return t, true
		}
	}
	return store.Tire{}, false
}

func (d tireData) set(id int64) (store.TireSet, bool) {
	for _, x := range d.sets {
		if x.ID == id {
			return x, true
		}
	}
	return store.TireSet{}, false
}

// mounted maps the positions in use to the open fit there.
func (d tireData) mounted() map[string]store.TireFit {
	out := map[string]store.TireFit{}
	for _, f := range d.fits {
		if f.OffDate == nil {
			out[f.Position] = f
		}
	}
	return out
}

// groups are the tires on the vehicle, by what wears together.
func (d tireData) groups() []tires.Group {
	var on []tires.Tire
	for _, f := range d.mounted() {
		if t, ok := d.tire(f.TireID); ok {
			on = append(on, d.model(t))
		}
	}
	return tires.Groups(on)
}

// costs is each tire's share of the record it was bought with. Tires without
// a record cost nothing that is known.
func (d tireData) costs() map[int64]int64 {
	byService := map[int64][]store.Tire{}
	for _, t := range d.rows {
		if t.BoughtServiceID != nil {
			byService[*t.BoughtServiceID] = append(byService[*t.BoughtServiceID], t)
		}
	}
	out := map[int64]int64{}
	for id, list := range byService {
		prices := make([]*int64, len(list))
		for i, t := range list {
			prices[i] = t.PriceCents
		}
		for i, c := range tires.SplitCents(d.services[id].CostCents, prices) {
			out[list[i].ID] = c
		}
	}
	return out
}

// changeAt is a moment tires were moved. Changes on one day at one odometer
// reading are one visit.
type changeAt struct {
	date string
	odo  int64
}

func (a changeAt) after(b changeAt) bool {
	return a.date > b.date || (a.date == b.date && a.odo > b.odo)
}

// lastChange is the newest one.
func (d tireData) lastChange() (last changeAt, ok bool) {
	see := func(c changeAt) {
		if !ok || c.after(last) {
			last, ok = c, true
		}
	}
	for _, f := range d.fits {
		see(changeAt{f.OnDate, f.OnOdometer})
		if f.OffDate != nil {
			see(changeAt{*f.OffDate, *f.OffOdometer})
		}
	}
	return last, ok
}

func (d tireData) tireDTOs(setID int64, costs map[int64]int64) []tireDTO {
	out := []tireDTO{}
	for _, t := range d.rows {
		if t.SetID != setID {
			continue
		}
		m := d.model(t)
		x := tireDTO{ID: t.ID, SetID: t.SetID, Brand: t.Brand, Model: t.Model, Size: t.Size, DateCode: t.DateCode,
			Directional: t.Directional == 1, NewDepthUm: t.NewDepthUm, ReplaceAtUm: t.ReplaceAtUm, AgeCheckYears: t.AgeCheckYears,
			WheelID: t.WheelID, BoughtServiceID: t.BoughtServiceID, PriceCents: t.PriceCents, RetiredOn: t.RetiredOn,
			Distance: m.Distance(d.odo), Readings: len(m.Readings)}
		if c, ok := costs[t.ID]; ok {
			x.CostCents = &c
		}
		for _, f := range d.fits { // oldest first
			if f.TireID != t.ID {
				continue
			}
			if x.FirstOn == nil {
				x.FirstOn, x.FirstOdometer = &f.OnDate, &f.OnOdometer
			}
			if f.Position != tires.Spare {
				x.LastPosition = &f.Position
			}
			x.Position, x.OffOn = nil, f.OffDate
			if f.OffDate == nil {
				x.Position = &f.Position
			}
		}
		for _, r := range d.readings {
			if r.TireID == t.ID {
				x.Tread = &treadDTO{r.MeasuredOn, r.Odometer, r.DepthUm, r.InnerUm, r.CenterUm, r.OuterUm}
			}
		}
		out = append(out, x)
	}
	return out
}

func (d tireData) wheelDTOs(acc vehicleAccess, names *nameCache) []wheelDTO {
	out := make([]wheelDTO, len(d.wheels))
	for i, row := range d.wheels {
		w := row.Wheel
		out[i] = wheelDTO{ID: w.ID, Brand: w.Brand, Model: w.Model, DiameterHundredths: w.DiameterHundredths,
			WidthHundredths: w.WidthHundredths, OffsetMm: w.OffsetMm, BoltPattern: w.BoltPattern, Finish: w.Finish,
			UpgradeID: w.UpgradeID, UpgradeName: row.UpgradeName, loggedBy: names.loggedBy(acc, w.CreatedBy)}
		if row.PhotoID != 0 {
			out[i].PhotoID = &row.PhotoID
		}
	}
	return out
}

// isRotation tells a logged tire rotation by its name; users can rename
// their service types.
func isRotation(typeName string) bool { return strings.Contains(strings.ToLower(typeName), "rotat") }

// events works the history out of the rows, newest first.
func (d tireData) events(acc vehicleAccess, services []store.ListServiceRecordsRow) []tireEventDTO {
	out := []tireEventDTO{}
	last, _ := d.lastChange()

	moves := map[changeAt]*struct{ on, off []store.TireFit }{}
	at := func(c changeAt) *struct{ on, off []store.TireFit } {
		if moves[c] == nil {
			moves[c] = &struct{ on, off []store.TireFit }{}
		}
		return moves[c]
	}
	for _, f := range d.fits {
		x := at(changeAt{f.OnDate, f.OnOdometer})
		x.on = append(x.on, f)
		if f.OffDate != nil {
			y := at(changeAt{*f.OffDate, *f.OffOdometer})
			y.off = append(y.off, f)
		}
	}
	for c, m := range moves {
		has := func(list []store.TireFit, tireID int64) (store.TireFit, bool) {
			i := slices.IndexFunc(list, func(f store.TireFit) bool { return f.TireID == tireID })
			if i < 0 {
				return store.TireFit{}, false
			}
			return list[i], true
		}
		e := tireEventDTO{Date: c.date, Odometer: &c.odo}
		var in, gone, moved []store.TireFit
		from := map[string]string{}
		mine := acc.IsOwner()
		if !mine && len(m.on) > 0 {
			mine = !slices.ContainsFunc(m.on, func(f store.TireFit) bool { return !acc.canChange(f.CreatedBy) })
		}
		for _, f := range m.on {
			if was, ok := has(m.off, f.TireID); ok {
				moved = append(moved, f)
				from[was.Position] = f.Position
			} else {
				in = append(in, f)
			}
			if f.ServiceRecordID != nil && e.ServiceID == nil {
				e.ServiceID = f.ServiceRecordID
			}
		}
		for _, f := range m.off {
			if _, ok := has(m.on, f.TireID); !ok {
				gone = append(gone, f)
			}
		}
		if e.ServiceID == nil && len(in) > 0 {
			if t, ok := d.tire(in[0].TireID); ok && t.BoughtServiceID != nil && d.services[*t.BoughtServiceID].ServiceDate == c.date {
				e.ServiceID = t.BoughtServiceID
			}
		}
		if e.ServiceID != nil {
			cents := d.services[*e.ServiceID].CostCents
			e.CostCents = &cents
		}
		inSets, goneSets := d.setNames(in), d.setNames(gone)
		switch {
		case len(in) == 0 && len(gone) == 0:
			e.Kind, e.Detail = "rotated", patternName(from)
		case len(gone) == 0:
			e.Kind, e.Detail = "fitted", inSets
			if len(in) < 4 {
				e.Detail += ", " + positionList(in)
			}
		case len(in) == 0:
			e.Kind, e.Detail = "removed", goneSets
			if len(gone) < 4 {
				e.Detail += ", " + positionList(gone)
			}
		case inSets == goneSets || len(in) < 4:
			e.Kind, e.Detail = "replaced", d.tireNames(in)+", "+positionList(in)
			if len(moved) > 0 {
				e.Detail += ", and the others moved"
			}
		default:
			e.Kind, e.Detail = "swapped", inSets+" on, "+goneSets+" off"
		}
		e.CanUndo = c == last && mine
		out = append(out, e)
	}

	measured := map[changeAt][]store.TireReading{}
	for _, r := range d.readings {
		c := changeAt{r.MeasuredOn, r.Odometer}
		measured[c] = append(measured[c], r)
	}
	for c, list := range measured {
		low := list[0].DepthUm
		var fits []store.TireFit
		mine := true
		for _, r := range list {
			low = min(low, r.DepthUm)
			fits = append(fits, store.TireFit{TireID: r.TireID})
			mine = mine && acc.canChange(r.CreatedBy)
		}
		out = append(out, tireEventDTO{Kind: "measured", Date: c.date, Odometer: &c.odo, Detail: d.setNames(fits), LowestUm: &low, CanDelete: mine})
	}

	// Rotations logged as a service, whose positions nobody entered.
	if len(d.fits) > 0 {
		first := d.fits[0].OnDate
		known := map[int64]bool{}
		for _, f := range d.fits {
			if f.ServiceRecordID != nil {
				known[*f.ServiceRecordID] = true
			}
		}
		for _, r := range services {
			if !isRotation(r.TypeName) || known[r.ID] || r.ServiceDate < first {
				continue
			}
			id, cents := r.ID, r.CostCents
			out = append(out, tireEventDTO{Kind: "rotation_open", Date: r.ServiceDate, Odometer: r.Odometer, ServiceID: &id, CostCents: &cents,
				Detail:  "Positions not recorded",
				CanFill: acc.Level >= levelLog && len(d.mounted()) > 1 && r.ServiceDate >= last.date && (r.Odometer == nil || *r.Odometer >= last.odo)})
		}
	}
	slices.SortStableFunc(out, func(a, b tireEventDTO) int {
		if c := strings.Compare(b.Date, a.Date); c != 0 {
			return c
		}
		odo := func(e tireEventDTO) int64 {
			if e.Odometer == nil {
				return 0
			}
			return *e.Odometer
		}
		if odo(a) != odo(b) {
			return int(odo(b) - odo(a))
		}
		return strings.Compare(b.Kind, a.Kind)
	})
	return out
}

// setNames lists the sets some tires belong to.
func (d tireData) setNames(fits []store.TireFit) string {
	var names []string
	for _, f := range fits {
		if t, ok := d.tire(f.TireID); ok {
			if x, ok := d.set(t.SetID); ok && !slices.Contains(names, x.Name) {
				names = append(names, x.Name)
			}
		}
	}
	return strings.Join(names, " and ")
}

func tireName(t store.Tire) string { return strings.TrimSpace(t.Brand + " " + sp(t.Model)) }

func (d tireData) tireNames(fits []store.TireFit) string {
	var names []string
	for _, f := range fits {
		if t, ok := d.tire(f.TireID); ok && !slices.Contains(names, tireName(t)) {
			names = append(names, tireName(t))
		}
	}
	return strings.Join(names, " and ")
}

// positionList words positions: "front", "rear", or each one.
func positionList(fits []store.TireFit) string {
	at := map[string]bool{}
	for _, f := range fits {
		at[f.Position] = true
	}
	var parts []string
	for _, axle := range []struct{ name, l, r string }{{"front", tires.FrontLeft, tires.FrontRight}, {"rear", tires.RearLeft, tires.RearRight}} {
		switch {
		case at[axle.l] && at[axle.r]:
			parts = append(parts, "both "+axle.name)
		case at[axle.l]:
			parts = append(parts, axle.name+" left")
		case at[axle.r]:
			parts = append(parts, axle.name+" right")
		}
	}
	if at[tires.Spare] {
		parts = append(parts, "spare")
	}
	return strings.Join(parts, " and ")
}

// patternName names a rotation by where each position's tire went.
func patternName(from map[string]string) string {
	const fl, fr, rl, rr = tires.FrontLeft, tires.FrontRight, tires.RearLeft, tires.RearRight
	is := func(a, b, c, d string) bool {
		return len(from) == 4 && from[fl] == a && from[fr] == b && from[rl] == c && from[rr] == d
	}
	switch {
	case is(rl, rr, fl, fr):
		return "Front to back"
	case is(rl, rr, fr, fl):
		return "Forward cross"
	case is(rr, rl, fl, fr):
		return "Rearward cross"
	case is(rr, rl, fr, fl):
		return "X pattern"
	case is(fr, fl, rr, rl):
		return "Side to side"
	}
	if from[tires.Spare] != "" {
		return "With the spare"
	}
	return "Own pattern"
}

func (s *Server) tiresFor(ctx context.Context, u store.User, acc vehicleAccess) (tiresDTO, error) {
	d, err := loadTires(ctx, s.db.R, acc.Vehicle)
	if err != nil {
		return tiresDTO{}, err
	}
	names := s.newNameCache(ctx)
	out := tiresDTO{Odometer: d.odo, OdometerUnit: acc.Vehicle.OdometerUnit, Sets: []tireSetDTO{}, Wheels: d.wheelDTOs(acc, names),
		Groups: []tireGroupDTO{}}
	costs := d.costs()
	for _, x := range d.sets {
		set := tireSetDTO{ID: x.ID, Name: x.Name, Kind: x.Kind, StoredAt: x.StoredAt, Notes: x.Notes, State: "retired",
			Tires: d.tireDTOs(x.ID, costs), loggedBy: names.loggedBy(acc, x.CreatedBy)}
		for _, t := range set.Tires {
			if t.Position != nil {
				set.State = "on"
				break
			}
			if t.RetiredOn == nil {
				set.State = "stored"
			}
		}
		out.Sets = append(out.Sets, set)
	}
	var services []store.ListServiceRecordsRow
	if len(d.fits) > 0 {
		if services, err = s.db.R.ListServiceRecords(ctx, store.ListServiceRecordsParams{VehicleID: acc.Vehicle.ID, UserID: acc.OwnerID()}); err != nil {
			return out, err
		}
	}
	out.Events = d.events(acc, services)
	if last, ok := d.lastChange(); ok {
		out.LastChangeDate, out.LastChangeOdometer = &last.date, &last.odo
	}
	today := reminders.Today(s.now(), u.Timezone)
	proj, err := s.projectVehicle(ctx, acc.OwnerID(), acc.Vehicle, d.vehOdo, u.Timezone, today)
	if err != nil {
		return out, err
	}
	if proj.Usable() {
		out.PerDay = &proj.RatePerDay
	}
	for _, g := range d.groups() {
		out.Groups = append(out.Groups, newTireNeed(d, g, u, proj, today).dto(d))
	}
	return out, nil
}

func (s *Server) handleGetTires(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, id, levelView)
	if !ok {
		return
	}
	s.respondTires(w, r, http.StatusOK, acc)
}

func (s *Server) respondTires(w http.ResponseWriter, r *http.Request, status int, acc vehicleAccess) {
	out, err := s.tiresFor(r.Context(), principal(r).User, acc)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, status, out)
}

// --- exports ---

const umPer32nd = 793.75

func mm(um *int64) string {
	if um == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", float64(*um)/1000)
}

func inches(hundredths *int64) string {
	if hundredths == nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", float64(*hundredths)/100), "0"), ".")
}

func (s *Server) tireRows(ctx context.Context, avs []accessibleVehicle) ([][]string, error) {
	rows := [][]string{{"id", "vehicle_id", "vehicle", "set", "type", "brand", "model", "size", "date_code", "directional", "position",
		"first_fitted", "distance", "odometer_unit", "bought_on", "cost", "new_tread_mm", "replace_at_mm", "age_check_years", "retired_on",
		"stored_at", "wheel_brand", "wheel_model", "wheel_diameter_in", "wheel_width_in", "wheel_offset_mm", "wheel_bolt_pattern", "wheel_finish", "notes"}}
	for _, av := range avs {
		d, err := loadTires(ctx, s.db.R, av.Vehicle)
		if err != nil {
			return nil, err
		}
		costs := d.costs()
		for _, x := range d.sets {
			for _, t := range d.tireDTOs(x.ID, costs) {
				bought, cost := "", ""
				if t.CostCents != nil {
					bought, cost = d.services[*t.BoughtServiceID].ServiceDate, money(*t.CostCents)
				}
				var wh store.Wheel
				for _, row := range d.wheels {
					if t.WheelID != nil && row.Wheel.ID == *t.WheelID {
						wh = row.Wheel
					}
				}
				rows = append(rows, []string{fmtInt(t.ID), fmtInt(av.Vehicle.ID), vehicleName(av.Vehicle), x.Name, sp(x.Kind), t.Brand,
					sp(t.Model), t.Size, sp(t.DateCode), fmt.Sprint(t.Directional), sp(t.Position), sp(t.FirstOn), fmtInt(t.Distance),
					av.Vehicle.OdometerUnit, bought, cost, mm(t.NewDepthUm), mm(&t.ReplaceAtUm), fmtInt(t.AgeCheckYears), sp(t.RetiredOn),
					sp(x.StoredAt), sp(wh.Brand), sp(wh.Model), inches(wh.DiameterHundredths), inches(wh.WidthHundredths), ip(wh.OffsetMm),
					sp(wh.BoltPattern), sp(wh.Finish), sp(x.Notes)})
			}
		}
	}
	return rows, nil
}

func (s *Server) treadRows(ctx context.Context, avs []accessibleVehicle) ([][]string, error) {
	rows := [][]string{{"id", "vehicle_id", "vehicle", "tire_id", "set", "tire", "date", "odometer", "tire_distance", "tread_mm",
		"tread_32nds", "inner_mm", "center_mm", "outer_mm"}}
	for _, av := range avs {
		d, err := loadTires(ctx, s.db.R, av.Vehicle)
		if err != nil {
			return nil, err
		}
		for _, r := range d.readings {
			t, _ := d.tire(r.TireID)
			x, _ := d.set(t.SetID)
			rows = append(rows, []string{fmtInt(r.ID), fmtInt(av.Vehicle.ID), vehicleName(av.Vehicle), fmtInt(t.ID), x.Name, tireName(t),
				r.MeasuredOn, fmtInt(r.Odometer), fmtInt(d.model(t).Distance(r.Odometer)), mm(&r.DepthUm),
				fmt.Sprintf("%.1f", float64(r.DepthUm)/umPer32nd), mm(r.InnerUm), mm(r.CenterUm), mm(r.OuterUm)})
		}
	}
	return rows, nil
}
