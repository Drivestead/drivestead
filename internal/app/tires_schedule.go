package app

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/odometer"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/tires"
)

// The tire entry in the schedule: "Replace tires" when the tread is running
// out, or "Check tire age". One per vehicle, for the tires that need it
// first. It is worked out from the tires on every read and is never a row in
// reminders, so it can't be edited or marked done; replacing the tires or
// changing their limits is what moves it.
//
// It is left out, alerts included, while an admin hides Tires.

const featureTires = "tires"

// tireNeed is what a group of tires needs, as seen by one user.
type tireNeed struct {
	group tires.Group
	look  tires.Outlook
	wear  *tireDue // nil without a wear estimate
	age   *tireDue // nil without a date code
}

type tireDue struct {
	reminderDTO
	when time.Time // for choosing the first
}

func newTireNeed(d tireData, g tires.Group, u store.User, proj odometer.Projection, today time.Time) tireNeed {
	n := tireNeed{group: g, look: g.Look(d.odo)}
	th := thresholdsFor(u, d.veh.OdometerUnit)
	base := reminderDTO{ID: -d.veh.ID, VehicleID: d.veh.ID, VehicleName: vehicleName(d.veh), OdometerUnit: d.veh.OdometerUnit}
	if odo := n.look.DueOdo; odo != nil {
		x := base
		x.Title, x.DueMode, x.DueOdometer = replaceTitle(g.Key), reminders.ModeDistance, odo
		res := reminders.Evaluate(reminders.Input{Mode: x.DueMode, DueOdometer: odo, Odometer: d.odo, OdoKnown: d.odo > 0,
			Today: today, Projection: &proj}, th)
		x.Status, x.DistanceRemaining, x.Estimate = res.Status, res.DistanceRemaining, estimateFor(proj, res, today)
		x.StatusEstimated = true // the tread itself is projected
		if x.Estimate == nil && !proj.Usable() && d.odo < *odo {
			x.EstimateUnavailable = proj.Reason
			if proj.Reason == odometer.ReasonStale {
				x.LastReadingDate = proj.LastDay.Format(time.DateOnly)
			}
		}
		n.wear = &tireDue{x, today.AddDate(2, 0, 0)}
		switch {
		case d.odo >= *odo || (x.Estimate == nil && x.Status != reminders.StatusOK):
			n.wear.when = today
		case x.Estimate != nil:
			n.wear.when = today.AddDate(0, 0, x.Estimate.DaysRemaining)
		}
	}
	if on := n.look.CheckOn; on != nil {
		x := base
		day := on.Format(time.DateOnly)
		x.Title, x.DueMode, x.DueDate = "Check tire age", reminders.ModeDate, &day
		if g.Key == tires.Spare {
			x.Title = "Check spare tire age"
		}
		res := reminders.Evaluate(reminders.Input{Mode: x.DueMode, DueDate: on, Today: today}, th)
		x.Status, x.DaysRemaining = res.Status, res.DaysRemaining
		n.age = &tireDue{x, *on}
	}
	return n
}

func replaceTitle(key string) string {
	switch key {
	case "all":
		return "Replace tires"
	case "front", "rear":
		return "Replace " + key + " tires"
	}
	return "Replace " + strings.ReplaceAll(key, "_", " ") + " tire"
}

// worn reports that the tread is at its limit, by estimate.
func (n tireNeed) worn() bool {
	return n.wear != nil && (n.wear.Status == reminders.StatusDue || n.wear.Status == reminders.StatusOverdue)
}

// first is what the group needs first. Worn tires come before old ones, since
// replacing them settles both.
func (n tireNeed) first() *tireDue {
	if n.age == nil || (n.wear != nil && (n.worn() || !n.age.when.Before(n.wear.when))) {
		return n.wear
	}
	return n.age
}

// tireGroupDTO is the "When to replace" of one group.
type tireGroupDTO struct {
	Key     string  `json:"key"` // all, front, rear, or a position
	TireIDs []int64 `json:"tire_ids"`
	LeadID  int64   `json:"lead_id"` // the tire the estimate follows
	// Tread by distance on the lead tire, and where the estimate ends.
	Points          []tires.Point `json:"points"`
	ReplaceDistance *int64        `json:"replace_distance"`
	DistanceLeft    *int64        `json:"distance_left"`
	DueOdometer     *int64        `json:"due_odometer"`
	DueDate         *string       `json:"due_date"` // by recent driving; null without an estimate
	CheckOn         *string       `json:"check_on"` // age
	First           string        `json:"first"`    // wear | age | ""
}

func (n tireNeed) dto(d tireData) tireGroupDTO {
	x := tireGroupDTO{Key: n.group.Key, TireIDs: []int64{}, LeadID: n.look.Lead.ID, Points: n.look.Points,
		ReplaceDistance: n.look.ReplaceAt, DueOdometer: n.look.DueOdo}
	for _, t := range n.group.Tires {
		x.TireIDs = append(x.TireIDs, t.ID)
	}
	if n.wear != nil {
		left := *n.look.DueOdo - d.odo
		x.DistanceLeft = &left
		if n.wear.Estimate != nil {
			x.DueDate = &n.wear.Estimate.DueDate
		}
	}
	if n.age != nil {
		x.CheckOn = n.age.DueDate
	}
	switch first := n.first(); {
	case first == nil:
	case first == n.wear:
		x.First = "wear"
	default:
		x.First = "age"
	}
	return x
}

// tireEntry is a vehicle's line in the schedule.
type tireEntry struct {
	reminderDTO
	Kind string `json:"kind"` // always "tires": what tells it from a scheduled service

	worn    bool
	tireIDs []int64
}

// tireEntryFor works out a vehicle's entry, or nil when there is none.
func (s *Server) tireEntryFor(ctx context.Context, u store.User, veh store.Vehicle) (*tireEntry, error) {
	d, err := loadTires(ctx, s.db.R, veh)
	if err != nil {
		return nil, err
	}
	groups := d.groups()
	if len(groups) == 0 {
		return nil, nil
	}
	today := reminders.Today(s.now(), u.Timezone)
	proj, err := s.projectVehicle(ctx, veh.UserID, veh, d.vehOdo, u.Timezone, today)
	if err != nil {
		return nil, err
	}
	var best *tireEntry
	var bestWhen time.Time
	for _, g := range groups {
		n := newTireNeed(d, g, u, proj, today)
		first := n.first()
		if first == nil || (best != nil && (best.worn && !n.worn() || best.worn == n.worn() && !first.when.Before(bestWhen))) {
			continue
		}
		e := tireEntry{reminderDTO: first.reminderDTO, Kind: featureTires, worn: n.worn()}
		for _, t := range g.Tires {
			e.tireIDs = append(e.tireIDs, t.ID)
		}
		best, bestWhen = &e, first.when
	}
	return best, nil
}

func (s *Server) tiresHidden(ctx context.Context) bool {
	hidden, err := hiddenFeatures(ctx, s.db.R)
	if err != nil {
		s.log.Error("load hidden features", "err", err)
	}
	return slices.Contains(hidden, featureTires)
}

// tireSchedule lists the entries on every vehicle in use that the user can
// reach, or on one of them (0 = all).
func (s *Server) tireSchedule(ctx context.Context, u store.User, vehicleID int64) ([]tireEntry, error) {
	out := []tireEntry{}
	if s.tiresHidden(ctx) {
		return out, nil
	}
	on, err := s.db.R.VehiclesWithTiresOn(ctx)
	if err != nil {
		return nil, err
	}
	if len(on) == 0 {
		return out, nil
	}
	avs, err := s.accessibleVehicles(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	for _, av := range avs {
		if (vehicleID != 0 && av.Vehicle.ID != vehicleID) ||
			!slices.ContainsFunc(on, func(x store.VehiclesWithTiresOnRow) bool { return x.ID == av.Vehicle.ID }) {
			continue
		}
		e, err := s.tireEntryFor(ctx, u, av.Vehicle)
		if err != nil {
			return nil, err
		}
		if e != nil {
			e.Access = av.Level.String()
			out = append(out, *e)
		}
	}
	slices.SortStableFunc(out, func(a, b tireEntry) int {
		switch {
		case reminders.Worse(a.Status, b.Status):
			return -1
		case reminders.Worse(b.Status, a.Status):
			return 1
		}
		return 0
	})
	return out, nil
}

// handleTireSchedule is its own list, so that clients of /api/reminders never
// meet an entry they can't edit.
func (s *Server) handleTireSchedule(w http.ResponseWriter, r *http.Request) {
	var vehicleID int64
	raw := r.PathValue("id")
	if raw == "" {
		raw = r.URL.Query().Get("vehicle_id")
	}
	if raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			badRequest(w, "invalid vehicle_id")
			return
		}
		if _, ok := s.requireVehicle(w, r, id, levelView); !ok {
			return
		}
		vehicleID = id
	}
	out, err := s.tireSchedule(r.Context(), principal(r).User, vehicleID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// --- alerts ---

// tireRank orders what has been sent about a tire. Worn tires rank above an
// age check that is due, so that the first is still sent after the second.
var tireRank = map[string]int{reminders.StatusUpcoming: 1, reminders.StatusDue: 2, reminders.StatusOverdue: 3}

// tireNotices picks the owner's tire entries that are newly coming up or due.
// Each is told once per state on each channel.
func (s *Server) tireNotices(ctx context.Context, u store.User, vehicleIDs []int64) ([]serviceNotice, error) {
	var out []serviceNotice
	for _, id := range vehicleIDs {
		veh, err := s.db.R.GetVehicle(ctx, store.GetVehicleParams{ID: id, UserID: u.ID})
		if err != nil {
			return nil, err
		}
		e, err := s.tireEntryFor(ctx, u, veh)
		if err != nil {
			return nil, err
		}
		if e == nil {
			continue
		}
		rows, err := s.db.R.ListTires(ctx, store.ListTiresParams{VehicleID: id, UserID: u.ID})
		if err != nil {
			return nil, err
		}
		var push, email int // the furthest any of these tires has got
		for _, t := range rows {
			if slices.Contains(e.tireIDs, t.ID) {
				push, email = max(push, tireRank[sp(t.PushNotifiedState)]), max(email, tireRank[sp(t.EmailNotifiedState)])
			}
		}
		if e.Status == reminders.StatusOK {
			s.setTiresNotified(ctx, e.tireIDs, nil, push > 0, email > 0)
			continue
		}
		state := reminders.StatusUpcoming
		switch {
		case e.worn:
			state = reminders.StatusOverdue
		case e.Status != reminders.StatusUpcoming:
			state = reminders.StatusDue
		}
		c := channels{push: tireRank[state] > push, email: tireRank[state] > email}
		if c.push || c.email {
			out = append(out, serviceNotice{channels: c, item: e.reminderDTO, line: describeReminder(e.reminderDTO, u), tireIDs: e.tireIDs, tireState: state})
		}
	}
	return out, nil
}

func (s *Server) setTiresNotified(ctx context.Context, ids []int64, state *string, push, email bool) {
	for _, id := range ids {
		if push {
			_ = s.db.W.SetTirePushNotified(ctx, store.SetTirePushNotifiedParams{PushNotifiedState: state, ID: id})
		}
		if email {
			_ = s.db.W.SetTireEmailNotified(ctx, store.SetTireEmailNotifiedParams{EmailNotifiedState: state, ID: id})
		}
	}
}
