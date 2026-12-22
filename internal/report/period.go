// Package report builds user-defined reports: the period and schedule
// maths, the metric catalogue, the computation over a user's records, and
// rendering to plain text, HTML and CSV. It has no database or HTTP code, so
// all of it is unit-tested directly.
package report

import (
	"fmt"
	"time"
)

// Period kinds.
const (
	PeriodPrevWeek    = "previous_week" // Monday to Sunday
	PeriodPrevMonth   = "previous_month"
	PeriodPrevQuarter = "previous_quarter"
	PeriodPrevYear    = "previous_year"
	PeriodMTD         = "month_to_date"
	PeriodYTD         = "year_to_date"
	PeriodLastNDays   = "last_n_days" // the N full days before today
)

// PeriodKinds lists every valid period kind.
var PeriodKinds = []string{PeriodPrevWeek, PeriodPrevMonth, PeriodPrevQuarter, PeriodPrevYear, PeriodMTD, PeriodYTD, PeriodLastNDays}

// MaxPeriodDays bounds last_n_days.
const MaxPeriodDays = 3660

// Period is a half-open range of civil days [Start, End) in the user's time
// zone. Both are midnight in that zone.
type Period struct {
	Start time.Time
	End   time.Time
}

// Contains reports whether t falls inside the period.
func (p Period) Contains(t time.Time) bool { return !t.Before(p.Start) && t.Before(p.End) }

// ContainsDate reports whether a civil date (YYYY-MM-DD) falls inside the period.
func (p Period) ContainsDate(d string) bool {
	t, err := time.ParseInLocation(time.DateOnly, d, p.Start.Location())
	return err == nil && p.Contains(t)
}

// Last returns the last day inside the period.
func (p Period) Last() time.Time { return p.End.AddDate(0, 0, -1) }

// Days is the number of civil days in the period.
func (p Period) Days() int {
	return daysBetween(p.Start, p.End)
}

func daysBetween(a, b time.Time) int {
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(ub.Sub(ua).Hours() / 24)
}

func midnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func quarterStart(t time.Time) time.Time {
	m := ((int(t.Month())-1)/3)*3 + 1
	return time.Date(t.Year(), time.Month(m), 1, 0, 0, 0, 0, t.Location())
}

// Resolve returns the period a report covers when generated at "at" (already
// in the user's time zone). days is used only by last_n_days.
func Resolve(kind string, days int, at time.Time) (Period, error) {
	today := midnight(at)
	loc := at.Location()
	switch kind {
	case PeriodPrevWeek:
		// Monday of this week, then the week before it.
		offset := (int(today.Weekday()) + 6) % 7 // days since Monday
		thisMon := today.AddDate(0, 0, -offset)
		return Period{thisMon.AddDate(0, 0, -7), thisMon}, nil
	case PeriodPrevMonth:
		first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc)
		return Period{first.AddDate(0, -1, 0), first}, nil
	case PeriodPrevQuarter:
		q := quarterStart(today)
		return Period{q.AddDate(0, -3, 0), q}, nil
	case PeriodPrevYear:
		first := time.Date(today.Year(), 1, 1, 0, 0, 0, 0, loc)
		return Period{first.AddDate(-1, 0, 0), first}, nil
	case PeriodMTD:
		return Period{time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, loc), today.AddDate(0, 0, 1)}, nil
	case PeriodYTD:
		return Period{time.Date(today.Year(), 1, 1, 0, 0, 0, 0, loc), today.AddDate(0, 0, 1)}, nil
	case PeriodLastNDays:
		if days < 1 || days > MaxPeriodDays {
			return Period{}, fmt.Errorf("days must be 1-%d", MaxPeriodDays)
		}
		return Period{today.AddDate(0, 0, -days), today}, nil
	}
	return Period{}, fmt.Errorf("unknown period %q", kind)
}

// Previous returns the comparison period: the one immediately before p, of
// the same kind. Month-to-date compares with the same days of last month
// (clamped at month end); year-to-date with the same days of last year.
func Previous(kind string, p Period) Period {
	switch kind {
	case PeriodPrevMonth:
		return Period{p.Start.AddDate(0, -1, 0), p.Start}
	case PeriodPrevQuarter:
		return Period{p.Start.AddDate(0, -3, 0), p.Start}
	case PeriodPrevYear:
		return Period{p.Start.AddDate(-1, 0, 0), p.Start}
	case PeriodMTD:
		start := p.Start.AddDate(0, -1, 0)
		n := p.Days()
		end := start.AddDate(0, 0, n)
		if end.After(p.Start) {
			end = p.Start
		}
		return Period{start, end}
	case PeriodYTD:
		start := p.Start.AddDate(-1, 0, 0)
		last := p.Last()
		// Same month and day last year; Feb 29 becomes Feb 28.
		d := last.Day()
		if mdays := time.Date(start.Year(), last.Month()+1, 0, 0, 0, 0, 0, last.Location()).Day(); d > mdays {
			d = mdays
		}
		end := time.Date(start.Year(), last.Month(), d, 0, 0, 0, 0, last.Location()).AddDate(0, 0, 1)
		return Period{start, end}
	default: // week and last N days: same length, immediately before
		return Period{p.Start.AddDate(0, 0, -p.Days()), p.Start}
	}
}

// Label is a short human description of the period, e.g. "November 2026".
func Label(kind string, p Period) string {
	last := p.Last()
	switch kind {
	case PeriodPrevMonth:
		return p.Start.Format("January 2006")
	case PeriodPrevQuarter:
		return fmt.Sprintf("Q%d %d", (int(p.Start.Month())-1)/3+1, p.Start.Year())
	case PeriodPrevYear:
		return p.Start.Format("2006")
	}
	return RangeLabel(p.Start, last)
}

// RangeLabel formats an inclusive date range compactly.
func RangeLabel(a, b time.Time) string {
	switch {
	case a.Equal(b):
		return a.Format("Jan 2, 2006")
	case a.Year() == b.Year() && a.Month() == b.Month():
		return fmt.Sprintf("%s %d to %d, %d", a.Format("Jan"), a.Day(), b.Day(), a.Year())
	case a.Year() == b.Year():
		return fmt.Sprintf("%s to %s, %d", a.Format("Jan 2"), b.Format("Jan 2"), a.Year())
	}
	return a.Format("Jan 2, 2006") + " to " + b.Format("Jan 2, 2006")
}
