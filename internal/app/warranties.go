package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/odometer"
	"github.com/Drivestead/drivestead/internal/reminders"
)

// Warranties cover a whole vehicle, a service record (or a part on it) or an
// upgrade, and end on a date, at an odometer reading, or whichever comes
// first. They reuse the reminder rules for status and the mileage projection.
//
// Access follows what is covered (see access.go): a warranty on a record can
// be changed by whoever can change that record; a whole-vehicle warranty only
// by the owner. Notices go to the owner.

const maxVehicleWarranties = 200

// Warranty statuses. The last date and the last mile are still covered.
const (
	warrantyCovered = "covered"
	warrantyEnding  = "ending"
	warrantyExpired = "expired"
)

type warrantyDTO struct {
	ID              int64   `json:"id"`
	VehicleID       int64   `json:"vehicle_id"`
	VehicleName     string  `json:"vehicle_name"`
	Name            string  `json:"name"`
	ServiceRecordID *int64  `json:"service_record_id"`
	UpgradeID       *int64  `json:"upgrade_id"`
	RecordName      string  `json:"record_name"` // empty for a whole-vehicle warranty
	RecordDate      string  `json:"record_date"`
	EndDate         *string `json:"end_date"`
	EndOdometer     *int64  `json:"end_odometer"`
	Notes           *string `json:"notes"`
	OdometerUnit    string  `json:"odometer_unit"`
	Status          string  `json:"status"` // covered | ending | expired
	// Removed: the covered upgrade has been taken off the vehicle.
	Removed           bool         `json:"removed"`
	DistanceRemaining *int64       `json:"distance_remaining"`
	DaysRemaining     *int         `json:"days_remaining"`
	StatusEstimated   bool         `json:"status_estimated"`
	Estimate          *estimateDTO `json:"estimate"`
	CanEdit           bool         `json:"can_edit"`
}

// warrantyContext caches the vehicle data needed to evaluate warranties.
type warrantyContext struct {
	s           *Server
	u           store.User
	today       time.Time
	vehicles    map[int64]store.Vehicle
	odos        map[int64]int64
	projections map[int64]odometer.Projection
}

func (s *Server) newWarrantyContext(u store.User) *warrantyContext {
	return &warrantyContext{s: s, u: u, today: reminders.Today(s.now(), u.Timezone),
		vehicles: map[int64]store.Vehicle{}, odos: map[int64]int64{}, projections: map[int64]odometer.Projection{}}
}

// evaluate fills in the state of a warranty as seen by the context's user.
func (c *warrantyContext) evaluate(ctx context.Context, w store.Warranty) (warrantyDTO, store.Vehicle, error) {
	veh, ok := c.vehicles[w.VehicleID]
	if !ok {
		var err error
		if veh, err = c.s.db.R.GetVehicle(ctx, store.GetVehicleParams{ID: w.VehicleID, UserID: w.UserID}); err != nil {
			return warrantyDTO{}, veh, err
		}
		c.vehicles[w.VehicleID] = veh
		if c.odos[w.VehicleID], err = c.s.db.R.VehicleMaxOdometer(ctx, store.VehicleMaxOdometerParams{VehicleID: w.VehicleID, UserID: w.UserID}); err != nil {
			return warrantyDTO{}, veh, err
		}
	}
	d := warrantyDTO{ID: w.ID, VehicleID: w.VehicleID, VehicleName: vehicleName(veh), Name: w.Name,
		ServiceRecordID: w.ServiceRecordID, UpgradeID: w.UpgradeID, EndDate: w.EndDate, EndOdometer: w.EndOdometer,
		Notes: w.Notes, OdometerUnit: veh.OdometerUnit, Status: warrantyCovered}
	in := reminders.Input{Mode: reminders.ModeEither, DueOdometer: w.EndOdometer, Odometer: c.odos[w.VehicleID],
		OdoKnown: c.odos[w.VehicleID] > 0, Today: c.today}
	if w.EndDate != nil {
		if t, err := reminders.ParseDate(*w.EndDate); err == nil {
			in.DueDate = &t
		}
	}
	var proj odometer.Projection
	if w.EndOdometer != nil {
		if proj, ok = c.projections[w.VehicleID]; !ok {
			var err error
			if proj, err = c.s.projectVehicle(ctx, w.UserID, veh, c.odos[w.VehicleID], c.u.Timezone, c.today); err != nil {
				return warrantyDTO{}, veh, err
			}
			c.projections[w.VehicleID] = proj
		}
		in.Projection = &proj
	}
	th := thresholdsFor(c.u, veh.OdometerUnit)
	th.OverdueDistance, th.OverdueDays = 0, 0 // a warranty has no grace period
	res := reminders.Evaluate(in, th)
	switch res.Status {
	case reminders.StatusUpcoming, reminders.StatusDue:
		d.Status = warrantyEnding
	case reminders.StatusOverdue:
		d.Status = warrantyExpired
	}
	d.DistanceRemaining, d.DaysRemaining, d.StatusEstimated = res.DistanceRemaining, res.DaysRemaining, res.Estimated
	if w.EndOdometer != nil && d.Status != warrantyExpired {
		d.Estimate = estimateFor(proj, res, c.today)
	}
	return d, veh, nil
}

// warrantiesFor lists the warranties on every vehicle the user can reach, or
// on one of them, soonest to end first and expired ones last.
func (s *Server) warrantiesFor(ctx context.Context, u store.User, vehicleID int64) ([]warrantyDTO, error) {
	levels, err := s.vehicleLevels(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.R.ListAccessibleWarranties(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	wc := s.newWarrantyContext(u)
	out := []warrantyDTO{}
	for _, row := range rows {
		w := row.Warranty
		if vehicleID != 0 && w.VehicleID != vehicleID {
			continue
		}
		d, _, err := wc.evaluate(ctx, w)
		if err != nil {
			return nil, err
		}
		d.RecordName, d.RecordDate, d.Removed = row.RecordName, row.RecordDate, row.UpgradeStatus == "removed"
		acc := vehicleAccess{Level: levels[w.VehicleID], Caller: u.ID}
		ref, err := s.db.R.WarrantyRef(ctx, w.ID)
		if err != nil {
			return nil, err
		}
		d.CanEdit = acc.canChange(ref.CreatedBy)
		out = append(out, d)
	}
	rank := func(d warrantyDTO) int {
		switch {
		case d.Removed || d.Status == warrantyExpired:
			return 2
		case d.Status == warrantyEnding:
			return 0
		}
		return 1
	}
	end := func(d warrantyDTO) string {
		if d.EndDate != nil {
			return *d.EndDate
		}
		return "9999"
	}
	slices.SortStableFunc(out, func(a, b warrantyDTO) int {
		if x := rank(a) - rank(b); x != 0 {
			return x
		}
		return strings.Compare(end(a), end(b))
	})
	return out, nil
}

func (s *Server) handleListWarranties(w http.ResponseWriter, r *http.Request) {
	var vehicleID int64
	if r.PathValue("id") != "" {
		id, ok := pathID(r, "id")
		if !ok {
			notFound(w)
			return
		}
		if _, ok := s.requireVehicle(w, r, id, levelView); !ok {
			return
		}
		vehicleID = id
	}
	out, err := s.warrantiesFor(r.Context(), principal(r).User, vehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

type warrantyIn struct {
	ServiceRecordID *int64  `json:"service_record_id"`
	UpgradeID       *int64  `json:"upgrade_id"`
	Name            string  `json:"name"`
	EndDate         *string `json:"end_date"`
	EndOdometer     *int64  `json:"end_odometer"`
	Notes           *string `json:"notes"`
}

func (in *warrantyIn) validate() validator {
	v := validator{}
	in.Name = v.reqText("name", in.Name, 120)
	in.Notes = v.text("notes", in.Notes, 2000, false)
	in.EndDate = v.date("end_date", in.EndDate, false)
	v.intRange("end_odometer", in.EndOdometer, 0, 10_000_000)
	if in.EndDate == nil && in.EndOdometer == nil && v["end_date"] == "" {
		v["end_date"] = "enter an end date, an end mileage, or both"
	}
	if in.ServiceRecordID != nil && in.UpgradeID != nil {
		v["upgrade_id"] = "choose one record"
	}
	return v
}

// requireWarrantyTarget checks that the caller may put a warranty on what the
// input points at, which must be on this vehicle.
func (s *Server) requireWarrantyTarget(w http.ResponseWriter, r *http.Request, acc vehicleAccess, in warrantyIn) bool {
	var ref recordRef
	var err error
	field := "service_record_id"
	switch {
	case in.ServiceRecordID != nil:
		ref, err = s.serviceRef(r.Context(), *in.ServiceRecordID)
	case in.UpgradeID != nil:
		field = "upgrade_id"
		ref, err = s.upgradeRef(r.Context(), *in.UpgradeID)
	default:
		if !acc.IsOwner() {
			forbidLevel(w, acc.Level, levelOwner)
			return false
		}
		return true
	}
	if errors.Is(err, sql.ErrNoRows) || (err == nil && ref.VehicleID != acc.Vehicle.ID) {
		httpx.FieldErrors(w, map[string]string{field: "not found on this vehicle"})
		return false
	}
	if err != nil {
		s.dbErr(w, r, err)
		return false
	}
	if !acc.canChange(ref.CreatedBy) {
		if acc.Level == levelLog {
			httpx.ErrorCode(w, http.StatusForbidden, "vehicle_access", "you can only change entries you logged")
		} else {
			forbidLevel(w, acc.Level, levelLog)
		}
		return false
	}
	return true
}

// expiredState marks a warranty that is already over, on record or by date,
// as told on both channels: entering an old receipt must not raise a notice.
func (s *Server) expiredState(ctx context.Context, ownerID int64, w store.Warranty) (*string, error) {
	u, err := s.db.R.GetUserByID(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	d, _, err := s.newWarrantyContext(u).evaluate(ctx, w)
	if err != nil || d.Status != warrantyExpired || d.StatusEstimated {
		return nil, err
	}
	st := reminders.StatusOverdue
	return &st, nil
}

func (s *Server) respondWarranty(w http.ResponseWriter, r *http.Request, status int, vehicleID, id int64) {
	list, err := s.warrantiesFor(r.Context(), principal(r).User, vehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	for _, d := range list {
		if d.ID == id {
			httpx.JSON(w, status, d)
			return
		}
	}
	notFound(w)
}

func (s *Server) handleCreateWarranty(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, vehicleID, levelLog)
	if !ok {
		return
	}
	var in warrantyIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if v := in.validate(); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	if !s.requireWarrantyTarget(w, r, acc, in) {
		return
	}
	n, err := s.db.R.CountVehicleWarranties(r.Context(), vehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n >= maxVehicleWarranties {
		badRequest(w, fmt.Sprintf("at most %d warranties per vehicle", maxVehicleWarranties))
		return
	}
	state, err := s.expiredState(r.Context(), acc.OwnerID(), store.Warranty{
		UserID: acc.OwnerID(), VehicleID: vehicleID, EndDate: in.EndDate, EndOdometer: in.EndOdometer})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	row, err := s.db.W.CreateWarranty(r.Context(), store.CreateWarrantyParams{
		UserID: acc.OwnerID(), VehicleID: vehicleID, ServiceRecordID: in.ServiceRecordID, UpgradeID: in.UpgradeID,
		Name: in.Name, EndDate: in.EndDate, EndOdometer: in.EndOdometer, Notes: in.Notes,
		PushNotifiedState: state, EmailNotifiedState: state, Now: s.unix(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "warranty.create", "warranty %d (%s) on %s", row.ID, row.Name, onVehicle(acc.Vehicle))
	s.respondWarranty(w, r, http.StatusCreated, vehicleID, row.ID)
}

func (s *Server) requireWarranty(w http.ResponseWriter, r *http.Request) (store.Warranty, vehicleAccess, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return store.Warranty{}, vehicleAccess{}, false
	}
	x, err := s.db.R.WarrantyRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, recordRef{VehicleID: x.VehicleID, OwnerID: x.UserID, CreatedBy: x.CreatedBy}, err, needChange)
	if !ok {
		return store.Warranty{}, acc, false
	}
	row, err := s.db.R.GetWarranty(r.Context(), store.GetWarrantyParams{ID: id, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return row, acc, false
	}
	return row, acc, true
}

func (s *Server) handleUpdateWarranty(w http.ResponseWriter, r *http.Request) {
	cur, acc, ok := s.requireWarranty(w, r)
	if !ok {
		return
	}
	var in warrantyIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if v := in.validate(); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	if !s.requireWarrantyTarget(w, r, acc, in) {
		return
	}
	// A new end starts a fresh round of notices.
	push, email := cur.PushNotifiedState, cur.EmailNotifiedState
	if sp(cur.EndDate) != sp(in.EndDate) || ip(cur.EndOdometer) != ip(in.EndOdometer) {
		next := cur
		next.EndDate, next.EndOdometer = in.EndDate, in.EndOdometer
		state, err := s.expiredState(r.Context(), acc.OwnerID(), next)
		if err != nil {
			s.dbErr(w, r, err)
			return
		}
		push, email = state, state
	}
	row, err := s.db.W.UpdateWarranty(r.Context(), store.UpdateWarrantyParams{
		ServiceRecordID: in.ServiceRecordID, UpgradeID: in.UpgradeID, Name: in.Name, EndDate: in.EndDate,
		EndOdometer: in.EndOdometer, Notes: in.Notes, PushNotifiedState: push, EmailNotifiedState: email,
		Now: s.unix(), ID: cur.ID, UserID: acc.OwnerID(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "warranty.update", "warranty %d (%s) on %s", row.ID, row.Name, onVehicle(acc.Vehicle))
	s.respondWarranty(w, r, http.StatusOK, row.VehicleID, row.ID)
}

func (s *Server) handleDeleteWarranty(w http.ResponseWriter, r *http.Request) {
	cur, acc, ok := s.requireWarranty(w, r)
	if !ok {
		return
	}
	n, err := s.db.W.DeleteWarranty(r.Context(), store.DeleteWarrantyParams{ID: cur.ID, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	s.activity(r, &acc.Vehicle, "warranty.delete", "warranty %d (%s) on %s", cur.ID, cur.Name, onVehicle(acc.Vehicle))
	w.WriteHeader(http.StatusNoContent)
}

// --- notices ---

type warrantyNotice struct {
	channels
	id    int64
	state string
	line  string
}

// warrantyNotices picks the owner's warranties that are newly ending or
// expired. Each is told once per state on each channel. Sold (archived)
// vehicles and removed upgrades are skipped.
func (s *Server) warrantyNotices(ctx context.Context, u store.User, rows []store.ListAllWarrantiesRow) ([]warrantyNotice, error) {
	wc := s.newWarrantyContext(u)
	var out []warrantyNotice
	for _, row := range rows {
		w := row.Warranty
		d, veh, err := wc.evaluate(ctx, w)
		if err != nil {
			return nil, err
		}
		if veh.ArchivedAt != nil || row.UpgradeStatus == "removed" {
			continue
		}
		var state string
		switch d.Status {
		case warrantyEnding:
			state = reminders.StatusUpcoming
		case warrantyExpired:
			state = reminders.StatusOverdue
		default:
			if w.PushNotifiedState != nil {
				_ = s.db.W.SetWarrantyPushNotified(ctx, store.SetWarrantyPushNotifiedParams{ID: w.ID})
			}
			if w.EmailNotifiedState != nil {
				_ = s.db.W.SetWarrantyEmailNotified(ctx, store.SetWarrantyEmailNotifiedParams{ID: w.ID})
			}
			continue
		}
		owed := func(last *string) bool {
			return last == nil || (state == reminders.StatusOverdue && *last != state)
		}
		c := channels{push: owed(w.PushNotifiedState), email: owed(w.EmailNotifiedState)}
		if c.push || c.email {
			out = append(out, warrantyNotice{channels: c, id: w.ID, state: state, line: describeWarranty(d)})
		}
	}
	return out, nil
}

func (s *Server) markWarrantyNotified(ctx context.Context, id int64, state string, push, email bool) {
	if push {
		_ = s.db.W.SetWarrantyPushNotified(ctx, store.SetWarrantyPushNotifiedParams{PushNotifiedState: &state, ID: id})
	}
	if email {
		_ = s.db.W.SetWarrantyEmailNotified(ctx, store.SetWarrantyEmailNotifiedParams{EmailNotifiedState: &state, ID: id})
	}
}

// warrantyEnd words when a warranty runs out, for email and the PDF.
func warrantyEnd(endDate *string, endOdometer *int64, unit string) string {
	var parts []string
	if endDate != nil {
		parts = append(parts, prettyDate(*endDate))
	}
	if endOdometer != nil {
		parts = append(parts, thousands(*endOdometer)+" "+unit)
	}
	return strings.Join(parts, " or ")
}

func describeWarranty(d warrantyDTO) string {
	label := "ENDING SOON"
	if d.Status == warrantyExpired {
		label = "EXPIRED"
	}
	if d.StatusEstimated {
		label += ", ESTIMATED"
	}
	return fmt.Sprintf("- [%s] %s: %s warranty (ends %s)", label, d.VehicleName, oneLine(d.Name),
		warrantyEnd(d.EndDate, d.EndOdometer, d.OdometerUnit))
}
