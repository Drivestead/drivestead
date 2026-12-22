package report

import (
	"errors"
	"time"
)

// Frequencies.
const (
	FreqNone      = "none" // on demand only
	FreqWeekly    = "weekly"
	FreqMonthly   = "monthly"
	FreqQuarterly = "quarterly" // Jan, Apr, Jul, Oct
	FreqYearly    = "yearly"    // January
)

// Frequencies lists every valid frequency.
var Frequencies = []string{FreqNone, FreqWeekly, FreqMonthly, FreqQuarterly, FreqYearly}

// Schedule says when a report is sent, in the owner's time zone.
type Schedule struct {
	Frequency  string
	DayOfWeek  int // weekly: 0 = Sunday .. 6 = Saturday
	DayOfMonth int // monthly/quarterly/yearly: 1-28, or 0 for the last day
	Hour       int // 0-23
}

// Validate checks the schedule's fields.
func (s Schedule) Validate() error {
	switch s.Frequency {
	case FreqNone:
		return nil
	case FreqWeekly:
		if s.DayOfWeek < 0 || s.DayOfWeek > 6 {
			return errors.New("day of week must be 0-6")
		}
	case FreqMonthly, FreqQuarterly, FreqYearly:
		if s.DayOfMonth < 0 || s.DayOfMonth > 28 {
			return errors.New("day of month must be 1-28, or 0 for the last day")
		}
	default:
		return errors.New("unknown frequency")
	}
	if s.Hour < 0 || s.Hour > 23 {
		return errors.New("hour must be 0-23")
	}
	return nil
}

// at returns the send instant on the given civil day. An hour that does not
// exist because of a DST jump (02:00 on spring-forward day) becomes the first
// hour after the gap.
func (s Schedule) at(y int, m time.Month, d int, loc *time.Location) time.Time {
	t := time.Date(y, m, d, s.Hour, 0, 0, 0, loc)
	for i := 0; i < 3 && t.Hour() < s.Hour && t.Day() == d; i++ {
		t = t.Add(time.Hour)
	}
	return t
}

func (s Schedule) monthMatches(m time.Month) bool {
	switch s.Frequency {
	case FreqQuarterly:
		return (int(m)-1)%3 == 0
	case FreqYearly:
		return m == time.January
	}
	return true
}

// Next returns the first send time strictly after "after", computed in loc.
// ok is false for on-demand reports.
func (s Schedule) Next(after time.Time, loc *time.Location) (next time.Time, ok bool) {
	if s.Frequency == FreqNone || s.Validate() != nil {
		return time.Time{}, false
	}
	a := after.In(loc)
	switch s.Frequency {
	case FreqWeekly:
		for i := 0; i <= 8; i++ {
			d := time.Date(a.Year(), a.Month(), a.Day()+i, 0, 0, 0, 0, loc)
			if int(d.Weekday()) != s.DayOfWeek {
				continue
			}
			if t := s.at(d.Year(), d.Month(), d.Day(), loc); t.After(after) {
				return t, true
			}
		}
	default:
		for i := 0; i <= 13; i++ {
			first := time.Date(a.Year(), a.Month()+time.Month(i), 1, 0, 0, 0, 0, loc)
			if !s.monthMatches(first.Month()) {
				continue
			}
			day := s.DayOfMonth
			if day == 0 {
				day = first.AddDate(0, 1, -1).Day()
			}
			if t := s.at(first.Year(), first.Month(), day, loc); t.After(after) {
				return t, true
			}
		}
	}
	return time.Time{}, false // unreachable for a valid schedule
}

// LatestDue returns the most recent send time that is not after now,
// starting from the stored next run time. A report that was due several
// times while the app was down is sent once, for the latest of those.
func (s Schedule) LatestDue(storedNext, now time.Time, loc *time.Location) time.Time {
	latest := storedNext
	for i := 0; i < 5000; i++ { // bound: ~100 years of weekly runs
		n, ok := s.Next(latest, loc)
		if !ok || n.After(now) {
			break
		}
		latest = n
	}
	return latest
}
