package app

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/tires"
	"github.com/Drivestead/drivestead/internal/units"
)

const (
	maxVehicleTireSets = 60
	maxTiresPerSet     = 40 // replaced ones stay in their set
	maxVehicleWheels   = 60
	maxTireReadings    = 5000
	maxTreadUm         = 40_000
	defaultReplaceAt   = 3175 // 4/32 inch
	defaultAgeCheck    = 6
)

// fieldErr is a problem with one field, found while saving.
type fieldErr struct{ field, msg string }

func (e fieldErr) Error() string { return e.field + ": " + e.msg }

// tireErr answers a failed save.
func (s *Server) tireErr(w http.ResponseWriter, r *http.Request, err error) {
	if f, ok := err.(fieldErr); ok {
		httpx.FieldErrors(w, map[string]string{f.field: f.msg})
		return
	}
	s.dbErr(w, r, err)
}

type wheelIn struct {
	Brand              *string `json:"brand"`
	Model              *string `json:"model"`
	DiameterHundredths *int64  `json:"diameter_hundredths"`
	WidthHundredths    *int64  `json:"width_hundredths"`
	OffsetMm           *int64  `json:"offset_mm"`
	BoltPattern        *string `json:"bolt_pattern"`
	Finish             *string `json:"finish"`
	UpgradeID          *int64  `json:"upgrade_id"`
}

func (in *wheelIn) validate(v validator) {
	in.Brand = v.text("wheel_brand", in.Brand, 80, false)
	in.Model = v.text("wheel_model", in.Model, 80, false)
	in.BoltPattern = v.text("wheel_bolt_pattern", in.BoltPattern, 40, false)
	in.Finish = v.text("wheel_finish", in.Finish, 60, false)
	v.intRange("wheel_size", in.DiameterHundredths, 800, 3000)
	v.intRange("wheel_size", in.WidthHundredths, 200, 2000)
	v.intRange("wheel_offset", in.OffsetMm, -200, 200)
	if in.Brand == nil && in.Model == nil && v["wheel_brand"] == "" {
		v["wheel_brand"] = "enter a brand or a model"
	}
}

type tireIn struct {
	ID            int64   `json:"id"` // when changing one
	Brand         string  `json:"brand"`
	Model         *string `json:"model"`
	Size          string  `json:"size"`
	DateCode      *string `json:"date_code"`
	Directional   bool    `json:"directional"`
	NewDepthUm    *int64  `json:"new_depth_um"`
	ReplaceAtUm   *int64  `json:"replace_at_um"`
	AgeCheckYears *int64  `json:"age_check_years"`
	WheelID       *int64  `json:"wheel_id"`
	NewWheel      *int    `json:"new_wheel"` // index into new_wheels, instead of wheel_id
	PriceCents    *int64  `json:"price_cents"`
	// Where a new tire goes; empty = not on the vehicle.
	Position string `json:"position"`
	// The record it was bought with, when changing one. New tires take it
	// from "service".
	BoughtServiceID *int64 `json:"bought_service_id"`
}

func (in *tireIn) validate(v validator, wheels int) {
	in.Brand = v.reqText("brand", in.Brand, 80)
	in.Model = v.text("model", in.Model, 80, false)
	in.Size = v.reqText("size", in.Size, 40)
	in.DateCode = v.text("date_code", in.DateCode, 4, false)
	if in.DateCode != nil {
		if _, ok := tires.Made(*in.DateCode); !ok || strings.ContainsAny(*in.DateCode, "+- ") {
			v["date_code"] = "use the four digits on the sidewall: week and year"
		}
	}
	v.intRange("new_depth", in.NewDepthUm, 1, maxTreadUm)
	if in.ReplaceAtUm == nil {
		in.ReplaceAtUm = ptrI(defaultReplaceAt)
	}
	v.intRange("replace_at", in.ReplaceAtUm, 0, maxTreadUm)
	if in.AgeCheckYears == nil {
		in.AgeCheckYears = ptrI(defaultAgeCheck)
	}
	v.intRange("age_check_years", in.AgeCheckYears, 1, 20)
	v.intRange("price_cents", in.PriceCents, 0, units.MaxCostCents)
	if in.Position != "" {
		v.oneOf("position", in.Position, tires.Positions...)
	}
	if in.NewWheel != nil && (in.WheelID != nil || *in.NewWheel < 0 || *in.NewWheel >= wheels) {
		v["wheel_id"] = "unknown wheels"
	}
}

// tireServiceIn says what to do about the money: nothing, point at a record
// that is already there, or log one.
type tireServiceIn struct {
	Mode              string  `json:"mode"` // none (or empty) | existing | new
	ID                int64   `json:"id"`
	CostCents         int64   `json:"cost_cents"`
	PerformedBy       string  `json:"performed_by"`
	ShopName          *string `json:"shop_name"`
	CompleteReminders bool    `json:"complete_reminders"`
}

func (in *tireServiceIn) validate(v validator) {
	if in.Mode == "" {
		in.Mode = "none"
	}
	v.oneOf("service", in.Mode, "none", "existing", "new")
	if in.Mode != "new" {
		return
	}
	v.oneOf("performed_by", in.PerformedBy, "diy", "shop")
	in.ShopName = v.text("shop_name", in.ShopName, 120, false)
	if in.CostCents < 0 || in.CostCents > units.MaxCostCents {
		v["cost_cents"] = "out of range"
	}
}

// serviceTypeNamed finds the owner's service type for a rotation or a
// replacement: the seeded name, else a renamed one that still says it, else a
// new one.
func serviceTypeNamed(ctx context.Context, q *store.Queries, ownerID int64, name string, like func(string) bool) (int64, error) {
	list, err := q.ListServiceTypes(ctx, ownerID) // hidden ones last
	if err != nil {
		return 0, err
	}
	for _, t := range list {
		if strings.EqualFold(t.Name, name) {
			return t.ID, nil
		}
	}
	for _, t := range list {
		if like(strings.ToLower(t.Name)) {
			return t.ID, nil
		}
	}
	t, err := q.CreateServiceType(ctx, store.CreateServiceTypeParams{UserID: ownerID, Name: name})
	return t.ID, err
}

const (
	typeRotation    = "Tire rotation"
	typeReplacement = "Tire replacement"
)

// saveTireService returns the service record to link, or nil.
func (s *Server) saveTireService(ctx context.Context, q *store.Queries, acc vehicleAccess, in tireServiceIn, typeName, date string, odo int64) (*int64, error) {
	owner := acc.OwnerID()
	switch in.Mode {
	case "existing":
		return ownService(ctx, q, acc, &in.ID)
	case "new":
		like := isRotation
		if typeName == typeReplacement {
			like = func(n string) bool {
				return strings.Contains(n, "tire") && (strings.Contains(n, "replac") || strings.Contains(n, "new"))
			}
		}
		typeID, err := serviceTypeNamed(ctx, q, owner, typeName, like)
		if err != nil {
			return nil, err
		}
		rec, err := q.CreateServiceRecord(ctx, store.CreateServiceRecordParams{UserID: owner, VehicleID: acc.Vehicle.ID,
			ServiceTypeID: typeID, ServiceDate: date, Odometer: &odo, PerformedBy: in.PerformedBy, ShopName: in.ShopName,
			CostCents: in.CostCents, CreatedBy: &acc.Caller, Now: s.unix()})
		if err != nil {
			return nil, err
		}
		if in.CompleteReminders {
			if _, _, err := s.completeRemindersForService(ctx, q, owner, acc.Vehicle.ID, typeID, &odo, date, 0); err != nil {
				return nil, err
			}
		}
		return &rec.ID, nil
	}
	return nil, nil
}

// ownService checks that a record is on this vehicle.
func ownService(ctx context.Context, q *store.Queries, acc vehicleAccess, id *int64) (*int64, error) {
	if id == nil {
		return nil, nil
	}
	ref, err := q.ServiceRecordRef(ctx, *id)
	if err != nil || ref.VehicleID != acc.Vehicle.ID {
		return nil, fieldErr{"service", "not found on this vehicle"}
	}
	return id, nil
}

func (s *Server) saveWheel(ctx context.Context, q *store.Queries, acc vehicleAccess, id int64, in wheelIn) (int64, error) {
	if in.UpgradeID != nil {
		ref, err := q.UpgradeRef(ctx, *in.UpgradeID)
		if err != nil || ref.VehicleID != acc.Vehicle.ID {
			return 0, fieldErr{"upgrade_id", "not found on this vehicle"}
		}
	}
	if id != 0 {
		return id, q.UpdateWheel(ctx, store.UpdateWheelParams{Brand: in.Brand, Model: in.Model, DiameterHundredths: in.DiameterHundredths,
			WidthHundredths: in.WidthHundredths, OffsetMm: in.OffsetMm, BoltPattern: in.BoltPattern, Finish: in.Finish,
			UpgradeID: in.UpgradeID, Now: s.unix(), ID: id, VehicleID: acc.Vehicle.ID})
	}
	w, err := q.CreateWheel(ctx, store.CreateWheelParams{UserID: acc.OwnerID(), VehicleID: acc.Vehicle.ID, Brand: in.Brand, Model: in.Model,
		DiameterHundredths: in.DiameterHundredths, WidthHundredths: in.WidthHundredths, OffsetMm: in.OffsetMm, BoltPattern: in.BoltPattern,
		Finish: in.Finish, UpgradeID: in.UpgradeID, CreatedBy: &acc.Caller, Now: s.unix()})
	return w.ID, err
}

// saveWheels adds new wheels and returns their IDs in order.
func (s *Server) saveWheels(ctx context.Context, q *store.Queries, acc vehicleAccess, d tireData, list []wheelIn) ([]int64, error) {
	if len(d.wheels)+len(list) > maxVehicleWheels {
		return nil, fieldErr{"wheel_brand", fmt.Sprintf("at most %d kinds of wheel per vehicle", maxVehicleWheels)}
	}
	ids := make([]int64, len(list))
	for i, in := range list {
		var err error
		if ids[i], err = s.saveWheel(ctx, q, acc, 0, in); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

// wheelFor resolves the wheels a tire is on.
func (d tireData) wheelFor(in tireIn, created []int64) (*int64, error) {
	if in.NewWheel != nil {
		return &created[*in.NewWheel], nil
	}
	if in.WheelID != nil && !slices.ContainsFunc(d.wheels, func(x store.ListWheelsRow) bool { return x.Wheel.ID == *in.WheelID }) {
		return nil, fieldErr{"wheel_id", "not found on this vehicle"}
	}
	return in.WheelID, nil
}

func createTire(ctx context.Context, q *store.Queries, d tireData, setID int64, in tireIn, created []int64, service *int64) (store.Tire, error) {
	wheel, err := d.wheelFor(in, created)
	if err != nil {
		return store.Tire{}, err
	}
	return q.CreateTire(ctx, store.CreateTireParams{VehicleID: d.veh.ID, SetID: setID, Brand: in.Brand, Model: in.Model, Size: in.Size,
		DateCode: in.DateCode, Directional: b2i(in.Directional), NewDepthUm: in.NewDepthUm, ReplaceAtUm: *in.ReplaceAtUm,
		AgeCheckYears: *in.AgeCheckYears, WheelID: wheel, BoughtServiceID: service, PriceCents: in.PriceCents})
}

// move is one visit: which tire ends up where, and what becomes of those that
// come off.
type move struct {
	at       changeAt
	target   map[string]int64 // position -> tire
	retire   bool
	storedAt *string
	service  *int64
	now      int64
}

// checkMove refuses a change that comes before one already made, since each
// change starts from where the last one left the tires.
func (d tireData) checkMove(at changeAt) error {
	last, ok := d.lastChange()
	switch {
	case !ok:
	case at.date < last.date:
		return fieldErr{"date", "the tires were changed later, on " + prettyDate(last.date) + "; use that date or a later one, or undo that change first"}
	case at.odo < last.odo:
		return fieldErr{"odometer", fmt.Sprintf("the last tire change was at %s; enter that or more", thousands(last.odo))}
	}
	return nil
}

// apply moves the tires. Only tires whose place changes get a new row. A
// second change on the same day at the same reading corrects the first.
func (d tireData) apply(ctx context.Context, q *store.Queries, acc vehicleAccess, m move) error {
	if err := d.checkMove(m.at); err != nil {
		return err
	}
	// The same day and odometer again replaces that change, which takes the
	// right to change it.
	for _, f := range d.fits {
		if (changeAt{f.OnDate, f.OnOdometer}) == m.at && !acc.canChange(f.CreatedBy) {
			return fieldErr{"odometer", "someone else logged a tire change for that day and odometer"}
		}
	}
	goal := map[int64]string{}
	for pos, id := range m.target {
		if goal[id] != "" {
			return fieldErr{"positions", "a tire can only be in one place"}
		}
		goal[id] = pos
	}
	vid := d.veh.ID
	placed := map[int64]bool{}
	touchedSets := map[int64]bool{}
	for _, f := range d.fits {
		if f.OffDate != nil {
			continue
		}
		if goal[f.TireID] == f.Position {
			placed[f.TireID] = true
			continue
		}
		var err error
		if (changeAt{f.OnDate, f.OnOdometer}) == m.at {
			err = q.DeleteTireFit(ctx, store.DeleteTireFitParams{ID: f.ID, VehicleID: vid})
		} else {
			err = q.EndTireFit(ctx, store.EndTireFitParams{OffDate: &m.at.date, OffOdometer: &m.at.odo, ID: f.ID, VehicleID: vid})
		}
		if err != nil {
			return err
		}
		if goal[f.TireID] == "" {
			if m.retire {
				if err := q.RetireTire(ctx, store.RetireTireParams{RetiredOn: &m.at.date, ID: f.TireID, VehicleID: vid}); err != nil {
					return err
				}
			} else if t, ok := d.tire(f.TireID); ok {
				touchedSets[t.SetID] = true
			}
		}
	}
	if m.storedAt != nil {
		for id := range touchedSets {
			if err := q.StoreTireSet(ctx, store.StoreTireSetParams{StoredAt: m.storedAt, Now: m.now, ID: id, VehicleID: vid}); err != nil {
				return err
			}
		}
	}
	for _, pos := range tires.Positions {
		id := m.target[pos]
		if id == 0 || placed[id] {
			continue
		}
		// Back where it was before a change made in the same visit.
		back := slices.IndexFunc(d.fits, func(f store.TireFit) bool {
			return f.TireID == id && f.Position == pos && f.OffDate != nil && changeAt{*f.OffDate, *f.OffOdometer} == m.at
		})
		var err error
		if back >= 0 {
			err = q.ReopenTireFit(ctx, store.ReopenTireFitParams{ID: d.fits[back].ID, VehicleID: vid})
		} else {
			err = q.CreateTireFit(ctx, store.CreateTireFitParams{VehicleID: vid, TireID: id, Position: pos, OnDate: m.at.date,
				OnOdometer: m.at.odo, ServiceRecordID: m.service, CreatedBy: &acc.Caller})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// tireChange runs fn on fresh data in one transaction and answers with the
// vehicle's tires.
func (s *Server) tireChange(w http.ResponseWriter, r *http.Request, status int, acc vehicleAccess, fn func(q *store.Queries, d tireData) error) bool {
	err := s.db.Tx(r.Context(), func(q *store.Queries) error {
		d, err := loadTires(r.Context(), q, acc.Vehicle)
		if err != nil {
			return err
		}
		return fn(q, d)
	})
	if err != nil {
		s.tireErr(w, r, err)
		return false
	}
	s.respondTires(w, r, status, acc)
	return true
}

type tireSetIn struct {
	Name     string  `json:"name"`
	Kind     *string `json:"kind"`
	StoredAt *string `json:"stored_at"`
	Notes    *string `json:"notes"`

	Tires     []tireIn  `json:"tires"`
	NewWheels []wheelIn `json:"new_wheels"`

	// Adding only.
	Date     *string       `json:"date"`
	Odometer *int64        `json:"odometer"`
	Service  tireServiceIn `json:"service"`
	Off      string        `json:"off"` // what becomes of the tires that come off: store | retire
}

func (in *tireSetIn) validate() validator {
	v := validator{}
	in.Kind = v.text("kind", in.Kind, 20, false)
	if in.Kind != nil {
		v.oneOf("kind", *in.Kind, "all_season", "summer", "winter", "all_terrain", "other")
	}
	in.StoredAt = v.text("stored_at", in.StoredAt, 120, false)
	in.Notes = v.text("notes", in.Notes, 2000, false)
	if len(in.NewWheels) > 5 {
		v["wheel_brand"] = "at most 5 new wheels at a time"
		return v
	}
	for i := range in.NewWheels {
		in.NewWheels[i].validate(v)
	}
	for i := range in.Tires {
		in.Tires[i].validate(v, len(in.NewWheels))
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" && len(in.Tires) > 0 {
		in.Name = strings.TrimSpace(in.Tires[0].Brand + " " + sp(in.Tires[0].Model))
		if r := []rune(in.Name); len(r) > 80 {
			in.Name = string(r[:80])
		}
	}
	in.Name = v.reqText("name", in.Name, 80)
	return v
}

func checkOff(v validator, off *string) {
	if *off == "" {
		*off = "store"
	}
	v.oneOf("off", *off, "store", "retire")
}

// when checks the date and odometer of a change.
func (v validator) when(date *string, odo *int64) changeAt {
	d := v.date("date", date, true)
	if odo == nil {
		v["odometer"] = "required"
		odo = new(int64)
	}
	v.intRange("odometer", odo, 0, 10_000_000)
	if d == nil {
		return changeAt{"", *odo}
	}
	return changeAt{*d, *odo}
}

func (s *Server) handleCreateTireSet(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	var in tireSetIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := in.validate()
	in.Service.validate(v)
	checkOff(v, &in.Off)
	if len(in.Tires) < 1 || len(in.Tires) > len(tires.Positions) {
		v["tires"] = "enter one to five tires"
	}
	mounted := 0
	for _, t := range in.Tires {
		if t.Position != "" {
			mounted++
		}
	}
	var at changeAt
	if mounted > 0 || in.Service.Mode == "new" {
		at = v.when(in.Date, in.Odometer)
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	ctx := r.Context()
	if s.tireChange(w, r, http.StatusCreated, acc, func(q *store.Queries, d tireData) error {
		if len(d.sets) >= maxVehicleTireSets {
			return fieldErr{"name", fmt.Sprintf("at most %d tire sets per vehicle", maxVehicleTireSets)}
		}
		svc, err := s.saveTireService(ctx, q, acc, in.Service, typeReplacement, at.date, at.odo)
		if err != nil {
			return err
		}
		wheels, err := s.saveWheels(ctx, q, acc, d, in.NewWheels)
		if err != nil {
			return err
		}
		set, err := q.CreateTireSet(ctx, store.CreateTireSetParams{UserID: acc.OwnerID(), VehicleID: vehicleID, Name: in.Name,
			Kind: in.Kind, StoredAt: in.StoredAt, Notes: in.Notes, CreatedBy: &acc.Caller, Now: s.unix()})
		if err != nil {
			return err
		}
		m := move{at: at, target: map[string]int64{}, retire: in.Off == "retire", service: svc, now: s.unix()}
		// Tires in the places the new ones don't take stay on.
		for pos, f := range d.mounted() {
			m.target[pos] = f.TireID
		}
		taken := map[string]bool{}
		for _, t := range in.Tires {
			row, err := createTire(ctx, q, d, set.ID, t, wheels, svc)
			if err != nil {
				return err
			}
			if t.Position == "" {
				continue
			}
			if taken[t.Position] {
				return fieldErr{"position", "two tires in one place"}
			}
			taken[t.Position], m.target[t.Position] = true, row.ID
		}
		if mounted == 0 {
			return nil
		}
		return d.apply(ctx, q, acc, m)
	}) {
		s.activity(r, &acc.Vehicle, "tires.create", "tires %q on %s", in.Name, onVehicle(acc.Vehicle))
	}
}

func (s *Server) requireTireSet(w http.ResponseWriter, r *http.Request) (int64, vehicleAccess, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return 0, vehicleAccess{}, false
	}
	x, err := s.db.R.TireSetRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err, needChange)
	return id, acc, ok
}

// handleUpdateTireSet changes a set and any of its tires.
func (s *Server) handleUpdateTireSet(w http.ResponseWriter, r *http.Request) {
	id, acc, ok := s.requireTireSet(w, r)
	if !ok {
		return
	}
	var in tireSetIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := in.validate()
	if len(in.Tires) > maxTiresPerSet {
		v["tires"] = "too many tires"
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	ctx := r.Context()
	if s.tireChange(w, r, http.StatusOK, acc, func(q *store.Queries, d tireData) error {
		wheels, err := s.saveWheels(ctx, q, acc, d, in.NewWheels)
		if err != nil {
			return err
		}
		if err := q.UpdateTireSet(ctx, store.UpdateTireSetParams{Name: in.Name, Kind: in.Kind, StoredAt: in.StoredAt, Notes: in.Notes,
			Now: s.unix(), ID: id, VehicleID: acc.Vehicle.ID}); err != nil {
			return err
		}
		for _, t := range in.Tires {
			cur, ok := d.tire(t.ID)
			if !ok || cur.SetID != id {
				return fieldErr{"tires", "not found in this set"}
			}
			wheel, err := d.wheelFor(t, wheels)
			if err != nil {
				return err
			}
			svc, err := ownService(ctx, q, acc, t.BoughtServiceID)
			if err != nil {
				return err
			}
			if err := q.UpdateTire(ctx, store.UpdateTireParams{Brand: t.Brand, Model: t.Model, Size: t.Size, DateCode: t.DateCode,
				Directional: b2i(t.Directional), NewDepthUm: t.NewDepthUm, ReplaceAtUm: *t.ReplaceAtUm, AgeCheckYears: *t.AgeCheckYears,
				WheelID: wheel, BoughtServiceID: svc, PriceCents: t.PriceCents, ID: t.ID, VehicleID: acc.Vehicle.ID}); err != nil {
				return err
			}
			// Other limits are a new question, so its alerts start over.
			if cur.ReplaceAtUm != *t.ReplaceAtUm || cur.AgeCheckYears != *t.AgeCheckYears || sp(cur.DateCode) != sp(t.DateCode) {
				if err := q.SetTirePushNotified(ctx, store.SetTirePushNotifiedParams{ID: t.ID}); err != nil {
					return err
				}
				if err := q.SetTireEmailNotified(ctx, store.SetTireEmailNotifiedParams{ID: t.ID}); err != nil {
					return err
				}
			}
		}
		return nil
	}) {
		s.activity(r, &acc.Vehicle, "tires.update", "tires %q on %s", in.Name, onVehicle(acc.Vehicle))
	}
}

// handleRetireTireSet moves a set to the past ones, taking it off if it is
// on, or brings it back.
func (s *Server) handleRetireTireSet(w http.ResponseWriter, r *http.Request) {
	id, acc, ok := s.requireTireSet(w, r)
	if !ok {
		return
	}
	var in struct {
		Retired  bool    `json:"retired"`
		Date     *string `json:"date"`
		Odometer *int64  `json:"odometer"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	var at changeAt
	if in.Retired {
		at = v.when(in.Date, in.Odometer)
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	ctx, name := r.Context(), ""
	if s.tireChange(w, r, http.StatusOK, acc, func(q *store.Queries, d tireData) error {
		x, _ := d.set(id)
		name = x.Name
		m := move{at: at, target: map[string]int64{}, retire: true}
		on := false
		for pos, f := range d.mounted() {
			if t, ok := d.tire(f.TireID); ok && t.SetID == id {
				on = true
				continue
			}
			m.target[pos] = f.TireID
		}
		if in.Retired && on {
			if err := d.apply(ctx, q, acc, m); err != nil {
				return err
			}
		}
		// Bringing a set back leaves out tires that were replaced before that.
		newest := ""
		for _, t := range d.rows {
			if t.SetID == id {
				newest = max(newest, sp(t.RetiredOn))
			}
		}
		for _, t := range d.rows {
			if t.SetID != id || (in.Retired && t.RetiredOn != nil) || (!in.Retired && sp(t.RetiredOn) != newest) {
				continue
			}
			var day *string
			if in.Retired {
				day = &at.date
			}
			if err := q.RetireTire(ctx, store.RetireTireParams{RetiredOn: day, ID: t.ID, VehicleID: acc.Vehicle.ID}); err != nil {
				return err
			}
		}
		return nil
	}) {
		event := map[bool]string{true: "tires.retire", false: "tires.restore"}[in.Retired]
		s.activity(r, &acc.Vehicle, event, "tires %q on %s", name, onVehicle(acc.Vehicle))
	}
}

func (s *Server) handleDeleteTireSet(w http.ResponseWriter, r *http.Request) {
	id, acc, ok := s.requireTireSet(w, r)
	if !ok {
		return
	}
	name := s.nameOf(r, "SELECT name FROM tire_sets WHERE id = ? AND vehicle_id = ?", id, acc.Vehicle.ID)
	if s.tireChange(w, r, http.StatusOK, acc, func(q *store.Queries, _ tireData) error {
		_, err := q.DeleteTireSet(r.Context(), store.DeleteTireSetParams{ID: id, VehicleID: acc.Vehicle.ID})
		return err
	}) {
		s.activity(r, &acc.Vehicle, "tires.delete", "tires %q on %s", name, onVehicle(acc.Vehicle))
	}
}

// handleDeleteTire removes one tire, for one entered by mistake.
func (s *Server) handleDeleteTire(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	x, err := s.db.R.TireRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err, needChange)
	if !ok {
		return
	}
	name := ""
	if s.tireChange(w, r, http.StatusOK, acc, func(q *store.Queries, d tireData) error {
		t, _ := d.tire(id)
		name = tireName(t)
		others := slices.ContainsFunc(d.rows, func(o store.Tire) bool { return o.SetID == t.SetID && o.ID != id })
		if !others {
			return fieldErr{"tires", "this is the last tire in the set; delete the set instead"}
		}
		_, err := q.DeleteTire(r.Context(), store.DeleteTireParams{ID: id, VehicleID: acc.Vehicle.ID})
		return err
	}) {
		s.activity(r, &acc.Vehicle, "tires.delete", "one %s tire on %s", name, onVehicle(acc.Vehicle))
	}
}

// handleTireChange rotates, swaps or replaces tires. positions says which
// tire is in each place afterwards; new_tires are added to set_id and go
// where their position says.
func (s *Server) handleTireChange(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	var in struct {
		Kind      string           `json:"kind"` // rotate | swap | replace
		Date      *string          `json:"date"`
		Odometer  *int64           `json:"odometer"`
		Positions map[string]int64 `json:"positions"`
		SetID     int64            `json:"set_id"`
		NewTires  []tireIn         `json:"new_tires"`
		NewWheels []wheelIn        `json:"new_wheels"`
		Off       string           `json:"off"`
		StoredAt  *string          `json:"stored_at"`
		Service   tireServiceIn    `json:"service"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	v.oneOf("kind", in.Kind, "rotate", "swap", "replace")
	at := v.when(in.Date, in.Odometer)
	checkOff(v, &in.Off)
	in.StoredAt = v.text("stored_at", in.StoredAt, 120, false)
	in.Service.validate(v)
	for pos := range in.Positions {
		v.oneOf("positions", pos, tires.Positions...)
	}
	if len(in.NewTires) > len(tires.Positions) || len(in.NewWheels) > len(tires.Positions) {
		v["tires"] = "at most five new tires at a time"
	} else {
		for i := range in.NewWheels {
			in.NewWheels[i].validate(v)
		}
		for i := range in.NewTires {
			in.NewTires[i].validate(v, len(in.NewWheels))
			if in.NewTires[i].Position == "" {
				v["position"] = "say where the new tire goes"
			}
		}
	}
	if (in.Kind == "replace") != (len(in.NewTires) > 0) && v["tires"] == "" {
		v["tires"] = "enter the new tires"
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	ctx := r.Context()
	detail := ""
	if s.tireChange(w, r, http.StatusCreated, acc, func(q *store.Queries, d tireData) error {
		m := move{at: at, target: map[string]int64{}, retire: in.Off == "retire", storedAt: in.StoredAt, now: s.unix()}
		before := d.mounted()
		changed := len(in.NewTires) > 0
		for pos, id := range in.Positions {
			if id == 0 {
				continue
			}
			t, ok := d.tire(id)
			if !ok {
				return fieldErr{"positions", "unknown tire"}
			}
			if t.RetiredOn != nil {
				return fieldErr{"positions", "that tire is retired; bring it back first"}
			}
			m.target[pos] = id
			changed = changed || before[pos].TireID != id
		}
		if in.Kind == "rotate" {
			ids := map[int64]bool{}
			for _, id := range m.target {
				ids[id] = true
			}
			for _, f := range before {
				if !ids[f.TireID] || len(ids) != len(before) {
					return fieldErr{"positions", "a rotation keeps the same tires on"}
				}
			}
		} else {
			changed = changed || len(m.target) != len(before)
		}
		if !changed {
			return fieldErr{"positions", "nothing moved"}
		}
		if err := d.checkMove(at); err != nil {
			return err
		}
		typeName := typeRotation
		if in.Kind == "replace" {
			typeName = typeReplacement
			set, ok := d.set(in.SetID)
			if !ok {
				return fieldErr{"set_id", "not found on this vehicle"}
			}
			n := 0
			for _, t := range d.rows {
				if t.SetID == set.ID {
					n++
				}
			}
			if n+len(in.NewTires) > maxTiresPerSet {
				return fieldErr{"tires", fmt.Sprintf("at most %d tires in a set, retired ones included", maxTiresPerSet)}
			}
		}
		var err error
		if m.service, err = s.saveTireService(ctx, q, acc, in.Service, typeName, at.date, at.odo); err != nil {
			return err
		}
		wheels, err := s.saveWheels(ctx, q, acc, d, in.NewWheels)
		if err != nil {
			return err
		}
		for _, t := range in.NewTires {
			if m.target[t.Position] != 0 {
				return fieldErr{"position", "two tires in one place"}
			}
			row, err := createTire(ctx, q, d, in.SetID, t, wheels, m.service)
			if err != nil {
				return err
			}
			m.target[t.Position] = row.ID
			detail = tireName(row) + ", "
		}
		return d.apply(ctx, q, acc, m)
	}) {
		s.activity(r, &acc.Vehicle, "tires."+in.Kind, "%s%s, %s", detail, onVehicle(acc.Vehicle), at.date)
	}
}

// handleUndoTireChange puts the tires back as they were before the latest
// change. Its service record stays, as do tires that were new.
func (s *Server) handleUndoTireChange(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	var in struct {
		Date     *string `json:"date"`
		Odometer *int64  `json:"odometer"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	at := v.when(in.Date, in.Odometer)
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	d, err := loadTires(r.Context(), s.db.R, acc.Vehicle)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if !acc.IsOwner() {
		own := false
		for _, f := range d.fits {
			if (changeAt{f.OnDate, f.OnOdometer}) == at {
				if own = acc.canChange(f.CreatedBy); !own {
					break
				}
			}
		}
		if !own {
			httpx.ErrorCode(w, http.StatusForbidden, "vehicle_access", "you can only undo changes you logged")
			return
		}
	}
	ctx := r.Context()
	if s.tireChange(w, r, http.StatusOK, acc, func(q *store.Queries, d tireData) error {
		if last, ok := d.lastChange(); !ok || last != at {
			return fieldErr{"date", "only the latest change can be undone"}
		}
		for _, f := range d.fits {
			if (changeAt{f.OnDate, f.OnOdometer}) == at {
				if err := q.DeleteTireFit(ctx, store.DeleteTireFitParams{ID: f.ID, VehicleID: vehicleID}); err != nil {
					return err
				}
			}
		}
		for _, f := range d.fits {
			if f.OffDate == nil || (changeAt{*f.OffDate, *f.OffOdometer}) != at || (changeAt{f.OnDate, f.OnOdometer}) == at {
				continue
			}
			if err := q.ReopenTireFit(ctx, store.ReopenTireFitParams{ID: f.ID, VehicleID: vehicleID}); err != nil {
				return err
			}
			if err := q.RetireTire(ctx, store.RetireTireParams{ID: f.TireID, VehicleID: vehicleID}); err != nil {
				return err
			}
		}
		return nil
	}) {
		s.activity(r, &acc.Vehicle, "tires.undo", "%s, %s", onVehicle(acc.Vehicle), at.date)
	}
}

// --- tread ---

func (s *Server) handleSaveTread(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	type depthIn struct {
		TireID   int64  `json:"tire_id"`
		DepthUm  *int64 `json:"depth_um"` // or all three below
		InnerUm  *int64 `json:"inner_um"`
		CenterUm *int64 `json:"center_um"`
		OuterUm  *int64 `json:"outer_um"`
	}
	var in struct {
		Date     *string   `json:"date"`
		Odometer *int64    `json:"odometer"`
		Tires    []depthIn `json:"tires"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	at := v.when(in.Date, in.Odometer)
	if len(in.Tires) < 1 || len(in.Tires) > len(tires.Positions) {
		v["tires"] = "enter the tread of one to five tires"
	}
	for i := range in.Tires {
		t := &in.Tires[i]
		three := t.InnerUm != nil && t.CenterUm != nil && t.OuterUm != nil
		switch {
		case three:
			low := min(*t.InnerUm, *t.CenterUm, *t.OuterUm)
			t.DepthUm = &low
		case t.InnerUm != nil || t.CenterUm != nil || t.OuterUm != nil:
			v["depth"] = "enter inner, center and outer"
		case t.DepthUm == nil:
			v["depth"] = "required"
		}
		for _, x := range []*int64{t.DepthUm, t.InnerUm, t.CenterUm, t.OuterUm} {
			v.intRange("depth", x, 0, maxTreadUm)
		}
	}
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	ctx := r.Context()
	if s.tireChange(w, r, http.StatusCreated, acc, func(q *store.Queries, d tireData) error {
		if len(d.readings)+len(in.Tires) > maxTireReadings {
			return fieldErr{"tires", "too many readings on this vehicle"}
		}
		for _, t := range in.Tires {
			if _, ok := d.tire(t.TireID); !ok {
				return fieldErr{"tires", "not found on this vehicle"}
			}
			// The same day and odometer again corrects the reading.
			for _, x := range d.readings {
				if x.TireID == t.TireID && (changeAt{x.MeasuredOn, x.Odometer}) == at && !acc.canChange(x.CreatedBy) {
					return fieldErr{"date", "someone else logged tread for that day and odometer"}
				}
			}
			if err := q.SaveTireReading(ctx, store.SaveTireReadingParams{VehicleID: vehicleID, TireID: t.TireID, MeasuredOn: at.date,
				Odometer: at.odo, DepthUm: *t.DepthUm, InnerUm: t.InnerUm, CenterUm: t.CenterUm, OuterUm: t.OuterUm, CreatedBy: &acc.Caller}); err != nil {
				return err
			}
		}
		return nil
	}) {
		s.activity(r, &acc.Vehicle, "tread.create", "%s, %s", onVehicle(acc.Vehicle), at.date)
	}
}

// handleDeleteTread removes the readings of one day at one odometer.
func (s *Server) handleDeleteTread(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	var in struct {
		Date     *string `json:"date"`
		Odometer *int64  `json:"odometer"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	at := v.when(in.Date, in.Odometer)
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	d, err := loadTires(r.Context(), s.db.R, acc.Vehicle)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	found := false
	for _, x := range d.readings {
		if (changeAt{x.MeasuredOn, x.Odometer}) == at {
			found = true
			if !acc.canChange(x.CreatedBy) {
				httpx.ErrorCode(w, http.StatusForbidden, "vehicle_access", "you can only change entries you logged")
				return
			}
		}
	}
	if !found {
		notFound(w)
		return
	}
	if s.tireChange(w, r, http.StatusOK, acc, func(q *store.Queries, d tireData) error {
		for _, x := range d.readings {
			if (changeAt{x.MeasuredOn, x.Odometer}) == at && acc.canChange(x.CreatedBy) {
				if err := q.DeleteTireReading(r.Context(), store.DeleteTireReadingParams{ID: x.ID, VehicleID: vehicleID}); err != nil {
					return err
				}
			}
		}
		return nil
	}) {
		s.activity(r, &acc.Vehicle, "tread.delete", "%s, %s", onVehicle(acc.Vehicle), at.date)
	}
}

// --- wheels ---

func (s *Server) requireWheel(w http.ResponseWriter, r *http.Request) (int64, vehicleAccess, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return 0, vehicleAccess{}, false
	}
	x, err := s.db.R.WheelRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err, needChange)
	return id, acc, ok
}

func (s *Server) handleUpdateWheel(w http.ResponseWriter, r *http.Request) {
	id, acc, ok := s.requireWheel(w, r)
	if !ok {
		return
	}
	var in wheelIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	if in.validate(v); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	if s.tireChange(w, r, http.StatusOK, acc, func(q *store.Queries, _ tireData) error {
		_, err := s.saveWheel(r.Context(), q, acc, id, in)
		return err
	}) {
		s.activity(r, &acc.Vehicle, "wheels.update", "wheels %q on %s", strings.TrimSpace(sp(in.Brand)+" "+sp(in.Model)), onVehicle(acc.Vehicle))
	}
}

func (s *Server) handleDeleteWheel(w http.ResponseWriter, r *http.Request) {
	id, acc, ok := s.requireWheel(w, r)
	if !ok {
		return
	}
	name := s.nameOf(r, "SELECT trim(coalesce(brand, '') || ' ' || coalesce(model, '')) FROM wheels WHERE id = ? AND vehicle_id = ?", id, acc.Vehicle.ID)
	if s.tireChange(w, r, http.StatusOK, acc, func(q *store.Queries, _ tireData) error {
		_, err := q.DeleteWheel(r.Context(), store.DeleteWheelParams{ID: id, VehicleID: acc.Vehicle.ID})
		return err
	}) {
		s.activity(r, &acc.Vehicle, "wheels.delete", "wheels %q on %s", name, onVehicle(acc.Vehicle))
	}
}
