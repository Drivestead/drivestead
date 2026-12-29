package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/economy"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/units"
)

type fuelDTO struct {
	ID              int64         `json:"id"`
	VehicleID       int64         `json:"vehicle_id"`
	FilledAt        int64         `json:"filled_at"`
	Odometer        *int64        `json:"odometer"`
	TripDistance    *float64      `json:"trip_distance"`
	Volume          float64       `json:"volume"`
	VolumeUnit      string        `json:"volume_unit"`
	PricePerUnit    float64       `json:"price_per_unit"`
	TotalCost       float64       `json:"total_cost"`
	TotalCostCents  int64         `json:"total_cost_cents"`
	IsFull          bool          `json:"is_full"`
	MissedPrevious  bool          `json:"missed_previous"`
	Station         *string       `json:"station"`
	FuelGrade       *string       `json:"fuel_grade"`
	Notes           *string       `json:"notes"`
	UnusualTank     bool          `json:"unusual_tank"`     // left out of the fuel economy drop alert
	Economy         *float64      `json:"economy"`          // in the user's economy unit, if this fill closes a segment
	SegmentDistance *float64      `json:"segment_distance"` // vehicle odometer unit
	Receipts        []fuelReceipt `json:"receipts"`
	CreatedAt       int64         `json:"created_at"`
	loggedBy
}

// fuelReceipt is an attachment linked to a fill-up (migration 0014).
type fuelReceipt struct {
	ID       int64 `json:"id"`
	HasThumb bool  `json:"has_thumb"`
}

func toFuelDTO(f store.FuelLog) fuelDTO {
	d := fuelDTO{
		ID: f.ID, VehicleID: f.VehicleID, FilledAt: f.FilledAt, Odometer: f.Odometer,
		Volume: float64(f.VolumeMilli) / 1000, VolumeUnit: f.VolumeUnit,
		PricePerUnit: float64(f.PricePerUnitMills) / 1000, TotalCost: float64(f.TotalCostCents) / 100,
		TotalCostCents: f.TotalCostCents, IsFull: f.IsFull == 1, MissedPrevious: f.MissedPrevious == 1,
		Station: f.Station, FuelGrade: f.FuelGrade, Notes: f.Notes, CreatedAt: f.CreatedAt,
		Receipts: []fuelReceipt{}, UnusualTank: f.Unusual == 1,
	}
	if f.TripDistanceTenths != nil {
		t := float64(*f.TripDistanceTenths) / 10
		d.TripDistance = &t
	}
	return d
}

// fills converts stored logs to economy input.
func fills(logs []store.FuelLog) []economy.Fill {
	out := make([]economy.Fill, len(logs))
	for i, l := range logs {
		f := economy.Fill{ID: l.ID, Odometer: l.Odometer, Liters: units.MilliToLiters(l.VolumeMilli, l.VolumeUnit),
			IsFull: l.IsFull == 1, MissedPrevious: l.MissedPrevious == 1, CostCents: l.TotalCostCents,
			At: l.FilledAt, Unusual: l.Unusual == 1}
		if l.TripDistanceTenths != nil {
			t := float64(*l.TripDistanceTenths) / 10
			f.TripDistance = &t
		}
		out[i] = f
	}
	return out
}

type fuelIn struct {
	FilledAt       int64    `json:"filled_at"`
	Odometer       *int64   `json:"odometer"`
	TripDistance   *float64 `json:"trip_distance"`
	Volume         *float64 `json:"volume"`
	VolumeUnit     string   `json:"volume_unit"`
	PricePerUnit   *float64 `json:"price_per_unit"`
	TotalCost      *float64 `json:"total_cost"`
	IsFull         bool     `json:"is_full"`
	MissedPrevious bool     `json:"missed_previous"`
	Station        *string  `json:"station"`
	FuelGrade      *string  `json:"fuel_grade"`
	Notes          *string  `json:"notes"`
	// UnusualTank leaves the tank out of the drop alert. Absent keeps what is
	// stored, so clients that don't know the field can't clear it.
	UnusualTank *bool `json:"unusual_tank"`
	// ConfirmOdometer saves despite odometer sanity warnings (see odocheck.go).
	ConfirmOdometer bool `json:"confirm_odometer"`
	// ConfirmTotal saves a total that doesn't match volume x price.
	ConfirmTotal bool `json:"confirm_total"`
}

type fuelValues struct {
	odometer, tripTenths           *int64
	volumeMilli, priceMills, cents int64
	station, grade, notes          *string
	// mismatch is set when the total doesn't match volume x price.
	mismatch bool
}

func scaled(f *float64, factor float64) (int64, bool) {
	if f == nil {
		return 0, true
	}
	if math.IsNaN(*f) || math.IsInf(*f, 0) || *f < 0 || *f > 1e9 {
		return 0, false
	}
	return int64(math.Round(*f * factor)), true
}

func (s *Server) validateFuel(in *fuelIn, defaultUnit string) (fuelValues, validator) {
	v := validator{}
	var out fuelValues
	now := s.unix()
	if in.FilledAt <= 0 {
		in.FilledAt = now
	}
	if in.FilledAt < 0 || in.FilledAt > now+86400 {
		v["filled_at"] = "date can't be in the future"
	}
	if in.VolumeUnit == "" {
		in.VolumeUnit = defaultUnit
	}
	if !units.ValidVolume(in.VolumeUnit) {
		v["volume_unit"] = "must be gal_us or l"
	}
	v.intRange("odometer", in.Odometer, 0, 10_000_000)
	out.odometer = in.Odometer
	if in.TripDistance != nil {
		t, ok := scaled(in.TripDistance, 10)
		if !ok || t <= 0 || t > 100_000 {
			v["trip_distance"] = "must be between 0.1 and 10,000"
		} else {
			out.tripTenths = &t
		}
	}
	if out.odometer == nil && out.tripTenths == nil {
		v["odometer"] = "enter the odometer reading or the trip distance"
	}
	vol, ok1 := scaled(in.Volume, 1000)
	price, ok2 := scaled(in.PricePerUnit, 1000)
	cents, ok3 := scaled(in.TotalCost, 100)
	if !ok1 || !ok2 || !ok3 {
		v["volume"] = "numbers must be positive"
		return out, v
	}
	vol, price, cents, err := units.ResolveFuel(vol, price, cents)
	if errors.Is(err, units.ErrFuelMismatch) {
		out.mismatch = true // a warning, not an error: see confirmGate
	} else if err != nil {
		v["total_cost"] = err.Error()
	}
	out.volumeMilli, out.priceMills, out.cents = vol, price, cents
	out.station = v.text("station", in.Station, 120, false)
	out.grade = v.text("fuel_grade", in.FuelGrade, 60, false)
	out.notes = v.text("notes", in.Notes, 2000, false)
	return out, v
}

// totalWarning describes a total that doesn't match volume x price.
func totalWarning(fv fuelValues, unit string) odoWarning {
	decimal := func(n int64, places int) string {
		return strconv.FormatFloat(float64(n)/math.Pow10(places), 'f', places, 64)
	}
	volume := strconv.FormatFloat(float64(fv.volumeMilli)/1000, 'f', -1, 64)
	name := "gal"
	if unit == units.Liters {
		name = "L"
	}
	return odoWarning{Field: "total_cost", Code: "total_mismatch", Message: fmt.Sprintf(
		"Total %s doesn't match %s %s x %s = %s. For this total the price would be %s.",
		decimal(fv.cents, 2), volume, name, decimal(fv.priceMills, 3),
		decimal(units.FuelTotalCents(fv.volumeMilli, fv.priceMills), 2),
		decimal(units.FuelPriceMills(fv.cents, fv.volumeMilli), 3))}
}

// confirmGate answers 422 with the findings unless the client confirmed them:
// confirm_odometer covers the odometer checks, confirm_total a total that
// doesn't match. The code is "odometer_confirm" when any odometer check fired,
// else "total_confirm". It returns the confirmed warnings (for the success
// response) and whether the handler should continue.
func confirmGate(w http.ResponseWriter, ws []odoWarning, in *fuelIn) ([]string, bool) {
	code, pending := "total_confirm", false
	msgs := make([]string, len(ws))
	for i, x := range ws {
		msgs[i] = x.Message
		if x.Field == "total_cost" {
			pending = pending || !in.ConfirmTotal
		} else {
			code = "odometer_confirm"
			pending = pending || !in.ConfirmOdometer
		}
	}
	if pending {
		message := "check the total, or confirm to save anyway"
		if code == "odometer_confirm" {
			message = "check the odometer reading, or confirm to save anyway"
		}
		httpx.JSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":    message,
			"code":     code,
			"fields":   odoWarningFields(ws),
			"warnings": ws,
		})
		return nil, false
	}
	return msgs, true
}

func (s *Server) rememberStationGrade(ctx context.Context, q *store.Queries, userID int64, station, grade *string) error {
	now := s.unix()
	if station != nil {
		if err := q.UpsertFuelStation(ctx, store.UpsertFuelStationParams{UserID: userID, Name: *station, LastUsedAt: now}); err != nil {
			return err
		}
	}
	if grade != nil {
		if err := q.UpsertFuelGrade(ctx, store.UpsertFuelGradeParams{UserID: userID, Name: *grade, LastUsedAt: now}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleListFuel(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	p := principal(r)
	acc, ok := s.requireVehicle(w, r, vehicleID, levelView)
	if !ok {
		return
	}
	veh := acc.Vehicle
	logs, err := s.db.R.ListFuelLogs(r.Context(), store.ListFuelLogsParams{VehicleID: vehicleID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	receipts, err := s.db.R.ListVehicleFuelReceipts(r.Context(), store.ListVehicleFuelReceiptsParams{VehicleID: vehicleID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	byLog := map[int64][]fuelReceipt{}
	for _, rc := range receipts {
		if rc.FuelLogID != nil {
			byLog[*rc.FuelLogID] = append(byLog[*rc.FuelLogID], fuelReceipt{ID: rc.ID, HasThumb: rc.HasThumb == 1})
		}
	}
	segs := economy.Segments(fills(logs))
	bySeg := map[int64]economy.Segment{}
	for _, sg := range segs {
		bySeg[sg.EndFillID] = sg
	}
	names := s.newNameCache(r.Context())
	out := make([]fuelDTO, len(logs))
	for i, l := range logs {
		out[i] = toFuelDTO(l)
		out[i].loggedBy = names.loggedBy(acc, l.CreatedBy)
		if rs, ok := byLog[l.ID]; ok {
			out[i].Receipts = rs
		}
		if sg, ok := bySeg[l.ID]; ok {
			if e, ok := units.Economy(units.ToKm(sg.Distance, veh.OdometerUnit), sg.Liters, p.User.EconomyUnit); ok {
				out[i].Economy = &e
				d := sg.Distance
				out[i].SegmentDistance = &d
			}
		}
	}
	// newest first for display
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	sum := economy.Summarize(segs, veh.OdometerUnit, p.User.EconomyUnit)
	var drop *dropDTO
	if acc.Level == levelOwner {
		if drop, err = s.economyDrop(r.Context(), p.User, veh, segs); err != nil {
			s.dbErr(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"drop_alert":   drop,
		"logs":         out,
		"summary":      sum,
		"economy_unit": p.User.EconomyUnit,
	})
}

func (s *Server) handleCreateFuel(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	p := principal(r)
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	var in fuelIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	fv, v := s.validateFuel(&in, p.User.VolumeUnit)
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	logs, err := s.db.R.ListFuelLogs(r.Context(), store.ListFuelLogsParams{VehicleID: vehicleID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	found := checkOdometer(acc.Vehicle, logs, odoCandidate{
		FilledAt: in.FilledAt, Odometer: fv.odometer, TripTenths: fv.tripTenths, VolumeMilli: fv.volumeMilli,
		VolumeUnit: in.VolumeUnit, IsFull: in.IsFull, MissedPrevious: in.MissedPrevious,
	})
	if fv.mismatch {
		found = append(found, totalWarning(fv, in.VolumeUnit))
	}
	warnings, proceed := confirmGate(w, found, &in)
	if !proceed {
		return
	}
	var created store.FuelLog
	err = s.db.Tx(r.Context(), func(q *store.Queries) error {
		var err error
		created, err = q.CreateFuelLog(r.Context(), store.CreateFuelLogParams{
			UserID: acc.OwnerID(), VehicleID: vehicleID, FilledAt: in.FilledAt, Odometer: fv.odometer,
			TripDistanceTenths: fv.tripTenths, VolumeMilli: fv.volumeMilli, VolumeUnit: in.VolumeUnit,
			PricePerUnitMills: fv.priceMills, TotalCostCents: fv.cents, IsFull: b2i(in.IsFull),
			MissedPrevious: b2i(in.MissedPrevious), Unusual: b2i(in.UnusualTank != nil && *in.UnusualTank),
			Station: fv.station, FuelGrade: fv.grade, Notes: fv.notes,
			CreatedBy: &p.User.ID, Now: s.unix(),
		})
		if err != nil {
			return err
		}
		return s.rememberStationGrade(r.Context(), q, p.User.ID, fv.station, fv.grade)
	})
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"odometer": "a fill-up with this odometer reading already exists"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.checkEconomyDrop(r.Context(), acc.Vehicle, created.ID)
	s.activity(r, &acc.Vehicle, "fuel.create", "fill-up %d on %s, %s", created.ID, onVehicle(acc.Vehicle), s.day(r, created.FilledAt))
	d := toFuelDTO(created)
	d.loggedBy = s.newNameCache(r.Context()).loggedBy(acc, created.CreatedBy)
	httpx.JSON(w, http.StatusCreated, map[string]any{
		"log":      d,
		"warnings": warnings,
	})
}

func (s *Server) handleUpdateFuel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	p := principal(r)
	ref, err := s.fuelRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needChange)
	if !ok {
		return
	}
	cur, err := s.db.R.GetFuelLog(r.Context(), store.GetFuelLogParams{ID: id, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	var in fuelIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	fv, v := s.validateFuel(&in, cur.VolumeUnit)
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	var found []odoWarning
	// Re-check only when something the checks look at changed, so fixing a
	// note on an old, already-confirmed record doesn't nag again.
	if in.FilledAt != cur.FilledAt || !eqPtr(fv.odometer, cur.Odometer) || !eqPtr(fv.tripTenths, cur.TripDistanceTenths) ||
		fv.volumeMilli != cur.VolumeMilli || in.VolumeUnit != cur.VolumeUnit || b2i(in.IsFull) != cur.IsFull ||
		b2i(in.MissedPrevious) != cur.MissedPrevious {
		logs, err := s.db.R.ListFuelLogs(r.Context(), store.ListFuelLogsParams{VehicleID: cur.VehicleID, UserID: acc.OwnerID()})
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		found = checkOdometer(acc.Vehicle, logs, odoCandidate{
			ID: cur.ID, FilledAt: in.FilledAt, Odometer: fv.odometer, TripTenths: fv.tripTenths, VolumeMilli: fv.volumeMilli,
			VolumeUnit: in.VolumeUnit, IsFull: in.IsFull, MissedPrevious: in.MissedPrevious,
		})
	}
	// Likewise an already-confirmed total only asks again once an amount changes.
	if fv.mismatch && (fv.volumeMilli != cur.VolumeMilli || fv.priceMills != cur.PricePerUnitMills || fv.cents != cur.TotalCostCents) {
		found = append(found, totalWarning(fv, in.VolumeUnit))
	}
	warnings, proceed := confirmGate(w, found, &in)
	if !proceed {
		return
	}
	unusual := cur.Unusual
	if in.UnusualTank != nil {
		unusual = b2i(*in.UnusualTank)
	}
	var updated store.FuelLog
	err = s.db.Tx(r.Context(), func(q *store.Queries) error {
		var err error
		updated, err = q.UpdateFuelLog(r.Context(), store.UpdateFuelLogParams{
			FilledAt: in.FilledAt, Odometer: fv.odometer, TripDistanceTenths: fv.tripTenths,
			VolumeMilli: fv.volumeMilli, VolumeUnit: in.VolumeUnit, PricePerUnitMills: fv.priceMills,
			TotalCostCents: fv.cents, IsFull: b2i(in.IsFull), MissedPrevious: b2i(in.MissedPrevious),
			Unusual: unusual, Station: fv.station, FuelGrade: fv.grade, Notes: fv.notes, Now: s.unix(), ID: id, UserID: acc.OwnerID(),
		})
		if err != nil {
			return err
		}
		return s.rememberStationGrade(r.Context(), q, p.User.ID, fv.station, fv.grade)
	})
	if err != nil {
		if isConstraint(err, "UNIQUE") {
			httpx.FieldErrors(w, map[string]string{"odometer": "a fill-up with this odometer reading already exists"})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.checkEconomyDrop(r.Context(), acc.Vehicle, 0)
	s.activity(r, &acc.Vehicle, "fuel.update", "fill-up %d on %s, %s", updated.ID, onVehicle(acc.Vehicle), s.day(r, updated.FilledAt))
	d := toFuelDTO(updated)
	d.loggedBy = s.newNameCache(r.Context()).loggedBy(acc, updated.CreatedBy)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"log":      d,
		"warnings": warnings,
	})
}

func (s *Server) handleDeleteFuel(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.fuelRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needChange)
	if !ok {
		return
	}
	cur, err := s.db.R.GetFuelLog(r.Context(), store.GetFuelLogParams{ID: id, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	// Receipt rows go with the fill-up (ON DELETE CASCADE); their files are
	// removed here, after the delete commits, as for service records. That
	// includes receipts the owner added to a shared user's fill-up.
	atts, err := s.db.R.ListFuelAttachments(r.Context(), store.ListFuelAttachmentsParams{FuelLogID: &id, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	n, err := s.db.W.DeleteFuelLog(r.Context(), store.DeleteFuelLogParams{ID: id, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	for _, a := range atts {
		s.removeFiles(a.StorageKey)
	}
	s.checkEconomyDrop(r.Context(), acc.Vehicle, 0)
	s.activity(r, &acc.Vehicle, "fuel.delete", "fill-up %d on %s, %s", id, onVehicle(acc.Vehicle), s.day(r, cur.FilledAt))
	w.WriteHeader(http.StatusNoContent)
}

// handleFuelDefaults feeds the fill-up screen: last-used vehicle, the
// previous reading for each vehicle, remembered stations and grades.
func (s *Server) handleFuelDefaults(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	ctx := r.Context()
	var lastVehicle *int64
	if l, err := s.db.R.LastFuelLog(ctx, &p.User.ID); err == nil {
		lastVehicle = &l.VehicleID
	} else if !errors.Is(err, sql.ErrNoRows) {
		s.dbErr(w, r, err)
		return
	}
	// Only vehicles the caller can log fill-ups for.
	avs, err := s.accessibleVehicles(ctx, p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	var vs []store.Vehicle
	lastOK := false
	for _, av := range avs {
		if av.Level >= levelLog {
			vs = append(vs, av.Vehicle)
			lastOK = lastOK || (lastVehicle != nil && *lastVehicle == av.Vehicle.ID)
		}
	}
	if !lastOK {
		lastVehicle = nil
	}
	// The chosen default only counts while the caller can still log on it.
	var defaultVehicle *int64
	for _, v := range vs {
		if p.User.DefaultVehicleID != nil && v.ID == *p.User.DefaultVehicleID && v.ArchivedAt == nil {
			defaultVehicle = &v.ID
		}
	}
	type prev struct {
		VehicleID      int64    `json:"vehicle_id"`
		LastOdometer   *int64   `json:"last_odometer"`
		LastFilledAt   *int64   `json:"last_filled_at"`
		LastVolumeUnit *string  `json:"last_volume_unit"`
		LastPrice      *float64 `json:"last_price_per_unit"`
		LastGrade      *string  `json:"last_fuel_grade"`
		MaxOdometer    int64    `json:"max_odometer"`
	}
	prevs := []prev{}
	for _, v := range vs {
		if v.ArchivedAt != nil {
			continue
		}
		pv := prev{VehicleID: v.ID}
		if l, err := s.db.R.LatestFuelLogForVehicle(ctx, store.LatestFuelLogForVehicleParams{VehicleID: v.ID, UserID: v.UserID}); err == nil {
			pv.LastOdometer, pv.LastFilledAt, pv.LastVolumeUnit = l.Odometer, &l.FilledAt, &l.VolumeUnit
			price := float64(l.PricePerUnitMills) / 1000
			pv.LastPrice, pv.LastGrade = &price, l.FuelGrade
		}
		pv.MaxOdometer, _ = s.db.R.VehicleMaxOdometer(ctx, store.VehicleMaxOdometerParams{VehicleID: v.ID, UserID: v.UserID})
		prevs = append(prevs, pv)
	}
	stations, err := s.db.R.ListFuelStations(ctx, p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	grades, err := s.db.R.ListFuelGrades(ctx, p.User.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	type named struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	st := make([]named, len(stations))
	for i, x := range stations {
		st[i] = named{x.ID, x.Name}
	}
	gr := make([]named, len(grades))
	for i, x := range grades {
		gr[i] = named{x.ID, x.Name}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"last_vehicle_id":    lastVehicle,
		"default_vehicle_id": defaultVehicle,
		"vehicles":           prevs,
		"stations":           st,
		"grades":             gr,
		"fuel_tracking":      p.User.FuelTracking,
		"volume_unit":        p.User.VolumeUnit,
	})
}

// handleSetDefaultVehicle chooses (or, with null, clears) the vehicle that is
// preselected on the caller's fill-up form. It is a personal preference, so a
// shared user with log access can choose a shared vehicle.
func (s *Server) handleSetDefaultVehicle(w http.ResponseWriter, r *http.Request) {
	var in struct {
		VehicleID *int64 `json:"vehicle_id"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if in.VehicleID != nil {
		acc, ok := s.requireVehicle(w, r, *in.VehicleID, levelLog)
		if !ok {
			return
		}
		if acc.Vehicle.ArchivedAt != nil {
			httpx.FieldErrors(w, map[string]string{"vehicle_id": "an archived vehicle can't be the default"})
			return
		}
	}
	err := s.db.W.SetDefaultVehicle(r.Context(), store.SetDefaultVehicleParams{DefaultVehicleID: in.VehicleID, Now: s.unix(), ID: uid(r)})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteStation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	name := s.nameOf(r, "SELECT name FROM fuel_stations WHERE id = ? AND user_id = ?", id, uid(r))
	n, err := s.db.W.DeleteFuelStation(r.Context(), store.DeleteFuelStationParams{ID: id, UserID: uid(r)})
	if err != nil || n == 0 {
		notFound(w)
		return
	}
	s.activity(r, nil, "station.delete", "saved station %q", name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteGrade(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	name := s.nameOf(r, "SELECT name FROM fuel_grades WHERE id = ? AND user_id = ?", id, uid(r))
	n, err := s.db.W.DeleteFuelGrade(r.Context(), store.DeleteFuelGradeParams{ID: id, UserID: uid(r)})
	if err != nil || n == 0 {
		notFound(w)
		return
	}
	s.activity(r, nil, "grade.delete", "saved fuel grade %q", name)
	w.WriteHeader(http.StatusNoContent)
}

func eqPtr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
