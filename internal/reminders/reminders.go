// Package reminders computes the status of scheduled services.
package reminders

import (
	"errors"
	"time"

	"github.com/Drivestead/drivestead/internal/odometer"
)

// Status values, from best to worst.
const (
	StatusOK       = "ok"
	StatusUpcoming = "upcoming" // approaching: inside the lead window
	StatusDue      = "due"      // due point reached
	StatusOverdue  = "overdue"  // past the due point by more than the overdue threshold
)

// Due modes.
const (
	ModeDistance = "distance"
	ModeDate     = "date"
	ModeEither   = "either" // whichever comes first
)

var rank = map[string]int{StatusOK: 0, StatusUpcoming: 1, StatusDue: 2, StatusOverdue: 3}

// Worse reports whether status a is worse than b.
func Worse(a, b string) bool { return rank[a] > rank[b] }

// Thresholds are the user's notification windows. Distances are in the
// vehicle's odometer unit.
type Thresholds struct {
	LeadDistance    int64
	LeadDays        int
	OverdueDistance int64
	OverdueDays     int
}

// Input describes one reminder at evaluation time.
type Input struct {
	Mode        string
	DueOdometer *int64
	DueDate     *time.Time // civil date at 00:00 UTC
	Odometer    int64      // vehicle's current odometer; 0 if unknown
	OdoKnown    bool
	Today       time.Time // civil date at 00:00 UTC, in the user's time zone
	// Projection, when set, estimates today's odometer from the recent
	// driving rate. It gives distance-based schedules a predicted due date
	// and, at medium or high confidence, can raise the status ahead of the
	// next recorded reading.
	Projection *odometer.Projection
}

// Result is the computed state.
type Result struct {
	Status            string
	DistanceRemaining *int64 // from the last recorded reading; negative when past due
	DaysRemaining     *int   // negative when past due
	// Estimated is true when Status comes from the projection rather than a
	// recorded reading or the calendar. The UI and emails must say so.
	Estimated bool
	// ProjectedDistanceRemaining and ProjectedDays are set when a projection
	// applies: distance left from today's estimated odometer, and days until
	// the estimate reaches the due odometer (negative: it probably passed
	// that many days ago).
	ProjectedDistanceRemaining *int64
	ProjectedDays              *int
}

// Evaluate computes the reminder status.
func Evaluate(in Input, th Thresholds) Result {
	res := Result{Status: StatusOK}
	if (in.Mode == ModeDistance || in.Mode == ModeEither) && in.DueOdometer != nil && in.OdoKnown {
		rem := *in.DueOdometer - in.Odometer
		res.DistanceRemaining = &rem
		res.Status = worst(res.Status, classify(rem, th.LeadDistance, th.OverdueDistance))
	}
	if (in.Mode == ModeDate || in.Mode == ModeEither) && in.DueDate != nil {
		days := DaysBetween(in.Today, *in.DueDate)
		res.DaysRemaining = &days
		res.Status = worst(res.Status, classify(int64(days), int64(th.LeadDays), int64(th.OverdueDays)))
	}
	applyProjection(in, th, &res)
	return res
}

// applyProjection adds the predicted due date for a distance-based schedule
// and, when the projection is confident enough, lets it raise the status.
//
// It never applies when the due odometer has already been reached on record
// (the real reading says it all), nor in "either" mode when the predicted
// date falls on or after the due date (the calendar comes first).
func applyProjection(in Input, th Thresholds, res *Result) {
	p := in.Projection
	if p == nil || !p.Usable() || in.DueOdometer == nil || (in.Mode != ModeDistance && in.Mode != ModeEither) {
		return
	}
	if in.OdoKnown && in.Odometer >= *in.DueOdometer {
		return
	}
	days, ok := p.DaysUntil(*in.DueOdometer)
	if !ok {
		return
	}
	if in.Mode == ModeEither && in.DueDate != nil && !in.Today.AddDate(0, 0, days).Before(*in.DueDate) {
		return
	}
	rem := *in.DueOdometer - p.Odometer
	res.ProjectedDistanceRemaining, res.ProjectedDays = &rem, &days
	if !p.Alerting() {
		return
	}
	ps := worst(classify(rem, th.LeadDistance, th.OverdueDistance),
		classify(int64(days), int64(th.LeadDays), int64(th.OverdueDays)))
	if Worse(ps, res.Status) {
		res.Status, res.Estimated = ps, true
	}
}

// classify maps "remaining" (negative = past due) to a status.
//
//	remaining >  lead              -> ok
//	0 < remaining <= lead          -> upcoming
//	-overdue < remaining <= 0      -> due   (the due point has been reached)
//	remaining <= -overdue          -> overdue
//
// With overdue = 0, anything at or past the due point is overdue only once it
// is strictly past (remaining < 0); remaining == 0 is "due".
func classify(remaining, lead, overdue int64) string {
	switch {
	case remaining > lead:
		return StatusOK
	case remaining > 0:
		return StatusUpcoming
	case overdue == 0 && remaining < 0:
		return StatusOverdue
	case overdue > 0 && remaining <= -overdue:
		return StatusOverdue
	default:
		return StatusDue
	}
}

func worst(a, b string) string {
	if Worse(b, a) {
		return b
	}
	return a
}

// DaysBetween returns whole days from a to b (both civil dates).
func DaysBetween(a, b time.Time) int {
	a = time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	b = time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(b.Sub(a).Hours() / 24)
}

// AddMonths adds n months to a civil date, clamping to the last day of the
// target month (Jan 31 + 1 month = Feb 28/29, not Mar 3).
func AddMonths(d time.Time, n int) time.Time {
	y, m, day := d.Date()
	first := time.Date(y, m+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	if day > last {
		day = last
	}
	return time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, time.UTC)
}

// Schedule describes a recurring reminder.
type Schedule struct {
	Mode             string
	IntervalDistance *int64
	IntervalMonths   *int
}

// Recurring reports whether the schedule repeats.
func (s Schedule) Recurring() bool {
	return (s.IntervalDistance != nil && *s.IntervalDistance > 0) || (s.IntervalMonths != nil && *s.IntervalMonths > 0)
}

// ErrNotRecurring is returned by Next for one-off reminders.
var ErrNotRecurring = errors.New("reminder is not recurring")

// Next computes the next due point after the service was done at doneOdo
// (nil if unknown) on doneDate. Values the mode doesn't use are left nil.
func Next(s Schedule, doneOdo *int64, doneDate time.Time, prevDueOdo *int64) (*int64, *time.Time, error) {
	if !s.Recurring() {
		return nil, nil, ErrNotRecurring
	}
	var nextOdo *int64
	var nextDate *time.Time
	if s.Mode == ModeDistance || s.Mode == ModeEither {
		if s.IntervalDistance == nil {
			return nil, nil, errors.New("distance interval required for this mode")
		}
		base := doneOdo
		if base == nil {
			base = prevDueOdo // service odometer unknown: roll forward from the old due point
		}
		if base == nil {
			return nil, nil, errors.New("odometer required to schedule the next service")
		}
		v := *base + *s.IntervalDistance
		nextOdo = &v
	}
	if s.Mode == ModeDate || s.Mode == ModeEither {
		if s.IntervalMonths == nil {
			return nil, nil, errors.New("month interval required for this mode")
		}
		d := AddMonths(doneDate, *s.IntervalMonths)
		nextDate = &d
	}
	return nextOdo, nextDate, nil
}

// ParseDate parses a YYYY-MM-DD civil date.
func ParseDate(s string) (time.Time, error) { return time.Parse(time.DateOnly, s) }

// Today returns the current civil date in the given IANA zone (UTC if invalid).
func Today(now time.Time, tz string) time.Time {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	n := now.In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}
