package report

import (
	"fmt"
	"slices"
	"strconv"
	"time"
)

// Part is one slice of the period's spending.
type Part struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

// Point is one period of a trend. Spend is nil when nothing was recorded in
// it, so that an empty month isn't drawn as a free one.
type Point struct {
	Label   string   `json:"label"`
	Spend   *float64 `json:"spend"`
	Economy *float64 `json:"economy"`
}

const trendLength = 6

var spendParts = []struct{ key, label string }{
	{MFuelSpend, "Fuel"}, {MMaintenanceSpend, "Maintenance"}, {MRepairSpend, "Repairs"}, {MUpgradeSpend, "Upgrades"}, {MOtherSpend, "Other expenses"},
}

// breakdown splits the spending: all of it when the report shows total spend,
// otherwise the kinds of spend it shows, when there are at least two.
// Service spend counts as its two parts, maintenance and repairs.
func (c *computer) breakdown(metrics []string, t totals) []Part {
	all := contains(metrics, MTotalSpend)
	cents := []int64{t.fuel, t.service - t.repairs, t.repairs, t.upgrade, t.other}
	services := contains(metrics, MServiceSpend)
	var out []Part
	for i, p := range spendParts {
		if (all || contains(metrics, p.key) || services && (p.key == MMaintenanceSpend || p.key == MRepairSpend)) && cents[i] > 0 {
			out = append(out, Part{Label: p.label, Value: *money(cents[i])})
		}
	}
	if !all && len(out) < 2 {
		return nil
	}
	slices.SortStableFunc(out, func(a, b Part) int {
		switch {
		case a.Value > b.Value:
			return -1
		case a.Value < b.Value:
			return 1
		}
		return 0
	})
	return out
}

// trend is the six periods ending with p, oldest first. Only whole calendar
// periods have one: part-months side by side would mislead.
func (c *computer) trend(kind string, p Period, ids []int64) []Point {
	switch kind {
	case PeriodPrevWeek, PeriodPrevMonth, PeriodPrevQuarter, PeriodPrevYear:
	default:
		return nil
	}
	out := make([]Point, trendLength)
	for i := trendLength - 1; i >= 0; i-- {
		out[i] = c.point(ids, p, shortLabel(kind, p.Start))
		p = Previous(kind, p)
	}
	return out
}

func (c *computer) point(ids []int64, p Period, label string) Point {
	t := c.sums(ids, p)
	pt := Point{Label: label}
	if slices.ContainsFunc(ids, func(id int64) bool { return c.active(id, p) }) {
		pt.Spend = money(t.fuel + t.service + t.upgrade + t.other)
	}
	if e := c.values([]Metric{{Key: MEconomy}}, t, false)[MEconomy]; e != nil {
		pt.Economy = e
	}
	return pt
}

func shortLabel(kind string, start time.Time) string {
	switch kind {
	case PeriodPrevWeek:
		return start.Format("Jan 2")
	case PeriodPrevQuarter:
		return fmt.Sprintf("Q%d", (int(start.Month())-1)/3+1)
	case PeriodPrevYear:
		return strconv.Itoa(start.Year())
	}
	return start.Format("Jan")
}

// Months returns the twelve months of a year for every vehicle in the input.
// Months after "until" have no figures.
func Months(in Input, year int, until time.Time) []Point {
	c := newComputer(in)
	ids := make([]int64, 0, len(in.Vehicles))
	for _, v := range in.Vehicles {
		ids = append(ids, v.ID)
	}
	out := make([]Point, 0, 12)
	for m := time.January; m <= time.December; m++ {
		start := time.Date(year, m, 1, 0, 0, 0, 0, until.Location())
		p := Period{Start: start, End: start.AddDate(0, 1, 0)}
		if start.After(until) {
			out = append(out, Point{Label: start.Format("Jan")})
			continue
		}
		if tomorrow := midnight(until).AddDate(0, 0, 1); p.End.After(tomorrow) {
			p.End = tomorrow
		}
		out = append(out, c.point(ids, p, start.Format("Jan")))
	}
	return out
}
