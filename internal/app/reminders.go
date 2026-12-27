package app

import (
	"context"
	"net/http"
	"sort"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/odometer"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/units"
)

type reminderDTO struct {
	ID                int64   `json:"id"`
	VehicleID         int64   `json:"vehicle_id"`
	VehicleName       string  `json:"vehicle_name"`
	Title             string  `json:"title"`
	ServiceTypeID     *int64  `json:"service_type_id"`
	DueMode           string  `json:"due_mode"`
	DueOdometer       *int64  `json:"due_odometer"`
	DueDate           *string `json:"due_date"`
	IntervalDistance  *int64  `json:"interval_distance"`
	IntervalMonths    *int64  `json:"interval_months"`
	Completed         bool    `json:"completed"`
	CompletedAt       *int64  `json:"completed_at"`
	Notes             *string `json:"notes"`
	Status            string  `json:"status"`
	DistanceRemaining *int64  `json:"distance_remaining"` // vehicle odometer unit
	DaysRemaining     *int    `json:"days_remaining"`
	OdometerUnit      string  `json:"odometer_unit"`
	// StatusEstimated is true when Status comes from the mileage projection
	// rather than a recorded reading or the calendar.
	StatusEstimated bool         `json:"status_estimated"`
	Estimate        *estimateDTO `json:"estimate"`
	// EstimateUnavailable gives the reason code when an open distance-based
	// reminder has no projection (too few readings, archived, stale, ...).
	EstimateUnavailable string `json:"estimate_unavailable,omitempty"`
	// LastReadingDate says since when, if the reason is stale. An estimate
	// carries its own.
	LastReadingDate string `json:"last_reading_date,omitempty"`
	// Access is the caller's level on the vehicle: owner can edit/delete,
	// log can mark done, view is read-only. Empty for internal use.
	Access string `json:"access,omitempty"`
}

func vehicleName(v store.Vehicle) string {
	n := v.Make + " " + v.Model
	if v.Year != nil {
		n = itoa(*v.Year) + " " + n
	}
	return n
}

func itoa(n int64) string { return fmtInt(n) }

// thresholdsFor converts the user's thresholds (in their distance unit) to
// the vehicle's odometer unit.
func thresholdsFor(u store.User, odoUnit string) reminders.Thresholds {
	conv := func(d int64) int64 {
		return int64(units.ConvertDistance(float64(d), u.DistanceUnit, odoUnit) + 0.5)
	}
	return reminders.Thresholds{
		LeadDistance: conv(u.ReminderLeadDistance), LeadDays: int(u.ReminderLeadDays),
		OverdueDistance: conv(u.ReminderOverdueDistance), OverdueDays: int(u.ReminderOverdueDays),
	}
}

// evaluateReminders computes status for reminders as seen by user u (u's
// time zone and thresholds). Vehicle data is read with each reminder's own
// owner scope. levels, when set, fills in the caller's access per vehicle.
func (s *Server) evaluateReminders(ctx context.Context, u store.User, rows []store.Reminder, levels map[int64]accessLevel) ([]reminderDTO, error) {
	vehicles := map[int64]store.Vehicle{}
	odos := map[int64]int64{}
	projections := map[int64]odometer.Projection{}
	today := reminders.Today(s.now(), u.Timezone)
	out := make([]reminderDTO, 0, len(rows))
	for _, rem := range rows {
		veh, ok := vehicles[rem.VehicleID]
		if !ok {
			var err error
			veh, err = s.db.R.GetVehicle(ctx, store.GetVehicleParams{ID: rem.VehicleID, UserID: rem.UserID})
			if err != nil {
				return nil, err
			}
			vehicles[rem.VehicleID] = veh
			odo, err := s.db.R.VehicleMaxOdometer(ctx, store.VehicleMaxOdometerParams{VehicleID: rem.VehicleID, UserID: rem.UserID})
			if err != nil {
				return nil, err
			}
			odos[rem.VehicleID] = odo
		}
		needsProjection := rem.CompletedAt == nil && rem.DueOdometer != nil &&
			(rem.DueMode == reminders.ModeDistance || rem.DueMode == reminders.ModeEither)
		if _, done := projections[rem.VehicleID]; needsProjection && !done {
			// Readings belong to the vehicle owner (shared vehicles included).
			p, err := s.projectVehicle(ctx, rem.UserID, veh, odos[rem.VehicleID], u.Timezone, today)
			if err != nil {
				return nil, err
			}
			projections[rem.VehicleID] = p
		}
		d := reminderDTO{ID: rem.ID, VehicleID: rem.VehicleID, VehicleName: vehicleName(veh), Title: rem.Title,
			ServiceTypeID: rem.ServiceTypeID, DueMode: rem.DueMode, DueOdometer: rem.DueOdometer, DueDate: rem.DueDate,
			IntervalDistance: rem.IntervalDistance, IntervalMonths: rem.IntervalMonths, Completed: rem.CompletedAt != nil,
			CompletedAt: rem.CompletedAt, Notes: rem.Notes, Status: reminders.StatusOK, OdometerUnit: veh.OdometerUnit}
		if levels != nil {
			d.Access = levels[rem.VehicleID].String()
		}
		if rem.CompletedAt == nil {
			in := reminders.Input{Mode: rem.DueMode, DueOdometer: rem.DueOdometer, Odometer: odos[rem.VehicleID],
				OdoKnown: odos[rem.VehicleID] > 0, Today: today}
			if rem.DueDate != nil {
				if t, err := reminders.ParseDate(*rem.DueDate); err == nil {
					in.DueDate = &t
				}
			}
			var proj odometer.Projection
			if needsProjection {
				proj = projections[rem.VehicleID]
				in.Projection = &proj
			}
			res := reminders.Evaluate(in, thresholdsFor(u, veh.OdometerUnit))
			d.Status, d.DistanceRemaining, d.DaysRemaining = res.Status, res.DistanceRemaining, res.DaysRemaining
			d.StatusEstimated = res.Estimated
			if needsProjection {
				d.Estimate = estimateFor(proj, res, today)
				reached := in.OdoKnown && in.Odometer >= *rem.DueOdometer
				if !proj.Usable() && !reached {
					d.EstimateUnavailable = proj.Reason
					if proj.Reason == odometer.ReasonStale {
						d.LastReadingDate = proj.LastDay.Format(time.DateOnly)
					}
				}
			}
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *Server) handleListReminders(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var rows []store.Reminder
	var err error
	levels := map[int64]accessLevel{}
	if r.PathValue("id") != "" {
		id, ok := pathID(r, "id")
		if !ok {
			notFound(w)
			return
		}
		acc, ok := s.requireVehicle(w, r, id, levelView)
		if !ok {
			return
		}
		levels[id] = acc.Level
		rows, err = s.db.R.ListVehicleReminders(r.Context(), store.ListVehicleRemindersParams{VehicleID: id, UserID: acc.OwnerID()})
	} else {
		if levels, err = s.vehicleLevels(r.Context(), p.User.ID); err != nil {
			s.dbErr(w, r, err)
			return
		}
		rows, err = s.db.R.ListAccessibleReminders(r.Context(), p.User.ID)
	}
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out, err := s.evaluateReminders(r.Context(), p.User, rows, levels)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	sortReminders(out)
	httpx.JSON(w, http.StatusOK, out)
}

// vehicleLevels maps every vehicle the user can reach to their level.
func (s *Server) vehicleLevels(ctx context.Context, userID int64) (map[int64]accessLevel, error) {
	avs, err := s.accessibleVehicles(ctx, userID)
	if err != nil {
		return nil, err
	}
	m := make(map[int64]accessLevel, len(avs))
	for _, av := range avs {
		m[av.Vehicle.ID] = av.Level
	}
	return m, nil
}

// sortReminders puts open, worst-status reminders first.
func sortReminders(out []reminderDTO) {
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Completed != out[j].Completed {
			return !out[i].Completed
		}
		return reminders.Worse(out[i].Status, out[j].Status)
	})
}

type reminderIn struct {
	Title            string  `json:"title"`
	ServiceTypeID    *int64  `json:"service_type_id"`
	DueMode          string  `json:"due_mode"`
	DueOdometer      *int64  `json:"due_odometer"`
	DueDate          *string `json:"due_date"`
	IntervalDistance *int64  `json:"interval_distance"`
	IntervalMonths   *int64  `json:"interval_months"`
	Notes            *string `json:"notes"`
	Completed        bool    `json:"completed"`
}

func (s *Server) validateReminder(ctx context.Context, userID int64, in *reminderIn) validator {
	v := validator{}
	in.Title = v.reqText("title", in.Title, 120)
	in.Notes = v.text("notes", in.Notes, 2000, false)
	v.oneOf("due_mode", in.DueMode, reminders.ModeDistance, reminders.ModeDate, reminders.ModeEither)
	in.DueDate = v.date("due_date", in.DueDate, false)
	v.intRange("due_odometer", in.DueOdometer, 0, 10_000_000)
	v.intRange("interval_distance", in.IntervalDistance, 1, 1_000_000)
	v.intRange("interval_months", in.IntervalMonths, 1, 240)
	needOdo := in.DueMode == reminders.ModeDistance || in.DueMode == reminders.ModeEither
	needDate := in.DueMode == reminders.ModeDate || in.DueMode == reminders.ModeEither
	if needOdo && in.DueOdometer == nil {
		v["due_odometer"] = "required for this schedule"
	}
	if needDate && in.DueDate == nil {
		v["due_date"] = "required for this schedule"
	}
	if !needOdo {
		in.DueOdometer, in.IntervalDistance = nil, nil
	}
	if !needDate {
		in.DueDate, in.IntervalMonths = nil, nil
	}
	if in.ServiceTypeID != nil {
		if _, err := s.db.R.GetServiceType(ctx, store.GetServiceTypeParams{ID: *in.ServiceTypeID, UserID: userID}); err != nil {
			v["service_type_id"] = "unknown service type"
		}
	}
	return v
}

func (s *Server) handleCreateReminder(w http.ResponseWriter, r *http.Request) {
	vehicleID, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	// Scheduling services is the owner's call; shared users see them and
	// (with log access) mark them done.
	acc, ok := s.requireVehicle(w, r, vehicleID, levelOwner)
	if !ok {
		return
	}
	userID := acc.OwnerID()
	var in reminderIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if v := s.validateReminder(r.Context(), userID, &in); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	rem, err := s.db.W.CreateReminder(r.Context(), store.CreateReminderParams{
		UserID: userID, VehicleID: vehicleID, Title: in.Title, ServiceTypeID: in.ServiceTypeID, DueMode: in.DueMode,
		DueOdometer: in.DueOdometer, DueDate: in.DueDate, IntervalDistance: in.IntervalDistance,
		IntervalMonths: in.IntervalMonths, Notes: in.Notes, CreatedBy: &userID, Now: s.unix(),
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "reminder.create", "reminder %d (%s) on %s", rem.ID, rem.Title, onVehicle(acc.Vehicle))
	s.respondReminder(w, r, http.StatusCreated, rem, acc.Level)
}

func (s *Server) respondReminder(w http.ResponseWriter, r *http.Request, status int, rem store.Reminder, lvl accessLevel) {
	out, err := s.evaluateReminders(r.Context(), principal(r).User, []store.Reminder{rem}, map[int64]accessLevel{rem.VehicleID: lvl})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, status, out[0])
}

func (s *Server) handleUpdateReminder(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.reminderRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needOwner)
	if !ok {
		return
	}
	userID := acc.OwnerID()
	cur, err := s.db.R.GetReminder(r.Context(), store.GetReminderParams{ID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	var in reminderIn
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	if v := s.validateReminder(r.Context(), userID, &in); !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	completed := cur.CompletedAt
	if in.Completed && completed == nil {
		completed = ptrI(s.unix())
	} else if !in.Completed {
		completed = nil
	}
	rem, err := s.db.W.UpdateReminder(r.Context(), store.UpdateReminderParams{
		Title: in.Title, ServiceTypeID: in.ServiceTypeID, DueMode: in.DueMode, DueOdometer: in.DueOdometer,
		DueDate: in.DueDate, IntervalDistance: in.IntervalDistance, IntervalMonths: in.IntervalMonths,
		Notes: in.Notes, CompletedAt: completed, LastNotifiedState: nil, Now: s.unix(), ID: id, UserID: userID,
	})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "reminder.update", "reminder %d (%s) on %s", rem.ID, rem.Title, onVehicle(acc.Vehicle))
	// An edit starts a fresh notice cycle for email as well as push.
	if err := s.db.W.SetReminderEmailNotified(r.Context(), store.SetReminderEmailNotifiedParams{ID: rem.ID}); err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.respondReminder(w, r, http.StatusOK, rem, acc.Level)
}

// handleCompleteReminder marks a reminder done now. Recurring reminders roll
// forward to the next due point instead of closing.
func (s *Server) handleCompleteReminder(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.reminderRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needRead)
	if !ok {
		return
	}
	if acc.Level < levelLog {
		forbidLevel(w, acc.Level, levelLog)
		return
	}
	userID := acc.OwnerID()
	var in struct {
		Odometer *int64  `json:"odometer"`
		Date     *string `json:"date"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		badRequest(w, err.Error())
		return
	}
	v := validator{}
	date := v.date("date", in.Date, false)
	v.intRange("odometer", in.Odometer, 0, 10_000_000)
	if !v.ok() {
		httpx.FieldErrors(w, v)
		return
	}
	done := reminders.Today(s.now(), principal(r).User.Timezone)
	if date != nil {
		done, _ = time.Parse(time.DateOnly, *date)
	}
	rem, err := s.db.R.GetReminder(r.Context(), store.GetReminderParams{ID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	odo := in.Odometer
	if odo == nil {
		cur, _ := s.db.R.VehicleMaxOdometer(r.Context(), store.VehicleMaxOdometerParams{VehicleID: rem.VehicleID, UserID: userID})
		if cur > 0 {
			odo = &cur
		}
	}
	err = s.db.Tx(r.Context(), func(q *store.Queries) error { return s.applyCompletion(r.Context(), q, rem, odo, done) })
	if err != nil {
		if _, ok := err.(validationErr); ok {
			httpx.FieldErrors(w, map[string]string{"odometer": err.Error()})
			return
		}
		s.dbErr(w, r, err)
		return
	}
	s.activity(r, &acc.Vehicle, "reminder.complete", "reminder %d (%s) on %s", rem.ID, rem.Title, onVehicle(acc.Vehicle))
	rem, err = s.db.R.GetReminder(r.Context(), store.GetReminderParams{ID: id, UserID: userID})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	s.respondReminder(w, r, http.StatusOK, rem, acc.Level)
}

type validationErr string

func (e validationErr) Error() string { return string(e) }

// repeatOf is a reminder's repeat rule.
func repeatOf(rem store.Reminder) reminders.Schedule {
	var months *int
	if rem.IntervalMonths != nil {
		m := int(*rem.IntervalMonths)
		months = &m
	}
	return reminders.Schedule{Mode: rem.DueMode, IntervalDistance: rem.IntervalDistance, IntervalMonths: months}
}

func (s *Server) applyCompletion(ctx context.Context, q *store.Queries, rem store.Reminder, odo *int64, done time.Time) error {
	sched := repeatOf(rem)
	p := store.UpdateReminderParams{
		Title: rem.Title, ServiceTypeID: rem.ServiceTypeID, DueMode: rem.DueMode, DueOdometer: rem.DueOdometer,
		DueDate: rem.DueDate, IntervalDistance: rem.IntervalDistance, IntervalMonths: rem.IntervalMonths,
		Notes: rem.Notes, Now: s.unix(), ID: rem.ID, UserID: rem.UserID,
	}
	if sched.Recurring() {
		nextOdo, nextDate, err := reminders.Next(sched, odo, done, rem.DueOdometer)
		if err != nil {
			return validationErr(err.Error())
		}
		if nextOdo != nil {
			p.DueOdometer = nextOdo
		}
		if nextDate != nil {
			ds := nextDate.Format(time.DateOnly)
			p.DueDate = &ds
		}
	} else {
		p.CompletedAt = ptrI(s.unix())
	}
	_, err := q.UpdateReminder(ctx, p)
	return err
}

func (s *Server) handleDeleteReminder(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	ref, err := s.reminderRef(r.Context(), id)
	acc, ok := s.requireRecord(w, r, ref, err, needOwner)
	if !ok {
		return
	}
	title := s.nameOf(r, "SELECT title FROM reminders WHERE id = ? AND user_id = ?", id, acc.OwnerID())
	n, err := s.db.W.DeleteReminder(r.Context(), store.DeleteReminderParams{ID: id, UserID: acc.OwnerID()})
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	if n == 0 {
		notFound(w)
		return
	}
	s.activity(r, &acc.Vehicle, "reminder.delete", "reminder %d (%s) on %s", id, title, onVehicle(acc.Vehicle))
	w.WriteHeader(http.StatusNoContent)
}
