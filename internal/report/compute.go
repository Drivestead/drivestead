package report

import (
	"errors"
	"math"
	"time"

	"github.com/Drivestead/drivestead/internal/economy"
	"github.com/Drivestead/drivestead/internal/units"
)

// Units are the owner's display preferences.
type Units struct {
	Distance string `json:"distance"`
	Volume   string `json:"volume"`
	Economy  string `json:"economy"`
	Currency string `json:"currency"`
}

// Vehicle is one vehicle in the report's scope.
type Vehicle struct {
	ID           int64
	Name         string
	OdometerUnit string
	Archived     bool
	Shared       bool // someone else's vehicle, shared with the report's owner
}

// Fill is a fill-up. Odometer and TripDistance are in the vehicle's unit.
type Fill struct {
	ID             int64
	VehicleID      int64
	At             time.Time
	Odometer       *int64
	TripDistance   *float64
	Liters         float64
	CostCents      int64
	IsFull         bool
	MissedPrevious bool
}

// Service is a service record. Date is YYYY-MM-DD.
type Service struct {
	VehicleID int64
	Date      string
	Odometer  *int64
	CostCents int64
	Repair    bool
}

// Upgrade is an installed (or since removed) upgrade with a cost.
type Upgrade struct {
	VehicleID int64
	Date      string
	CostCents int64
}

// Expense is an "other expense" (insurance, registration, tolls...).
type Expense struct {
	VehicleID   int64
	Date        string
	CategoryID  int64
	AmountCents int64
	Odometer    *int64 // vehicle's unit
}

// Attention is a scheduled service that is approaching, due or overdue.
type Attention struct {
	VehicleID int64
	Line      string
}

// Input is everything the computation reads. Fills must hold every fill-up
// of the vehicles in scope (not only the period's), sorted by time within
// each vehicle, because fuel economy needs the fill before the period.
type Input struct {
	Units     Units
	Vehicles  []Vehicle
	Fills     []Fill
	Services  []Service
	Upgrades  []Upgrade
	Expenses  []Expense
	Attention []Attention
	Catalogue []Metric
}

// Definition is the part of a saved report that shapes its content.
type Definition struct {
	Name            string
	Metrics         []string
	PeriodKind      string
	PeriodDays      int
	ComparePrevious bool
	PerVehicle      bool
}

// Section is one block of figures: the total, or one vehicle.
type Section struct {
	VehicleID *int64              `json:"vehicle_id"`
	Name      string              `json:"name"`
	Values    map[string]*float64 `json:"values"`
	Previous  map[string]*float64 `json:"previous,omitempty"`
	// Estimated and PreviousEstimated name the values that rest on a split of
	// the distance between two readings; NoFuel says why fuel-based cost per
	// distance is missing.
	Estimated         []string `json:"estimated,omitempty"`
	PreviousEstimated []string `json:"previous_estimated,omitempty"`
	NoFuel            bool     `json:"no_fuel,omitempty"`
}

// Result is a generated report. It is stored as JSON in report history.
type Result struct {
	Name           string    `json:"name"`
	PeriodLabel    string    `json:"period_label"`
	PeriodStart    string    `json:"period_start"` // inclusive
	PeriodEnd      string    `json:"period_end"`   // inclusive
	PreviousLabel  string    `json:"previous_label,omitempty"`
	GeneratedAt    int64     `json:"generated_at"`
	Units          Units     `json:"units"`
	Metrics        []Metric  `json:"metrics"`
	Total          Section   `json:"total"`
	Vehicles       []Section `json:"vehicles"`
	Attention      []string  `json:"attention"`
	VehicleCount   int       `json:"vehicle_count"`
	MissingMetrics []string  `json:"missing_metrics,omitempty"` // keys no longer offered (e.g. deleted category)
	// SharedVehicleIDs are the vehicles in this report that belong to someone
	// else. A stored report is shown only while all of them are still shared.
	SharedVehicleIDs []int64 `json:"shared_vehicle_ids,omitempty"`
	// Breakdown and Trend are drawn as charts in the email.
	Breakdown []Part  `json:"breakdown,omitempty"`
	Trend     []Point `json:"trend,omitempty"`
}

// ErrNoMetrics is returned for a report with nothing to show.
var ErrNoMetrics = errors.New("pick at least one metric")

// Compute generates the report as of "at", which must be in the owner's
// time zone.
func Compute(def Definition, in Input, at time.Time) (Result, error) {
	p, err := Resolve(def.PeriodKind, def.PeriodDays, at)
	if err != nil {
		return Result{}, err
	}
	idx := Index(in.Catalogue)
	res := Result{
		Name: def.Name, PeriodLabel: Label(def.PeriodKind, p),
		PeriodStart: p.Start.Format(time.DateOnly), PeriodEnd: p.Last().Format(time.DateOnly),
		GeneratedAt: at.Unix(), Units: in.Units, Vehicles: []Section{}, Attention: []string{},
		VehicleCount: len(in.Vehicles),
	}
	for _, k := range def.Metrics {
		if m, ok := idx[k]; ok {
			res.Metrics = append(res.Metrics, m)
		} else {
			res.MissingMetrics = append(res.MissingMetrics, k)
		}
	}
	if len(res.Metrics) == 0 {
		return Result{}, ErrNoMetrics
	}
	var prev *Period
	if def.ComparePrevious {
		pp := Previous(def.PeriodKind, p)
		prev = &pp
		res.PreviousLabel = Label(def.PeriodKind, pp)
		if def.PeriodKind == PeriodMTD || def.PeriodKind == PeriodYTD || def.PeriodKind == PeriodLastNDays || def.PeriodKind == PeriodPrevWeek {
			res.PreviousLabel = RangeLabel(pp.Start, pp.Last())
		}
	}

	c := newComputer(in)
	all := make([]int64, 0, len(in.Vehicles))
	for _, v := range in.Vehicles {
		all = append(all, v.ID)
		if v.Shared {
			res.SharedVehicleIDs = append(res.SharedVehicleIDs, v.ID)
		}
	}
	res.Total = c.section(res.Metrics, all, p, prev)
	res.Total.Name = "All vehicles"
	res.Breakdown = c.breakdown(def.Metrics, c.sums(all, p))
	if contains(def.Metrics, MTotalSpend) || contains(def.Metrics, MEconomy) {
		trend := c.trend(def.PeriodKind, p, all)
		for i := range trend {
			if !contains(def.Metrics, MTotalSpend) {
				trend[i].Spend = nil
			}
			if !contains(def.Metrics, MEconomy) {
				trend[i].Economy = nil
			}
		}
		res.Trend = trend
	}
	if len(in.Vehicles) == 1 {
		res.Total.Name = in.Vehicles[0].Name
	}
	if def.PerVehicle && len(in.Vehicles) > 1 {
		for _, v := range in.Vehicles {
			if v.Archived && !c.active(v.ID, p) && (prev == nil || !c.active(v.ID, *prev)) {
				continue
			}
			s := c.section(res.Metrics, []int64{v.ID}, p, prev)
			id := v.ID
			s.VehicleID, s.Name = &id, v.Name
			res.Vehicles = append(res.Vehicles, s)
		}
	}
	if _, ok := idx[MRemindersDue]; ok && contains(def.Metrics, MRemindersDue) {
		for _, a := range in.Attention {
			res.Attention = append(res.Attention, a.Line)
		}
	}
	return res, nil
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

type computer struct {
	in       Input
	vehicles map[int64]Vehicle
	fills    map[int64][]Fill
	segs     map[int64][]economy.Segment
	fillAt   map[int64]time.Time
	services map[int64][]Service
	upgrades map[int64][]Upgrade
	expenses map[int64][]Expense
	attn     map[int64]int
}

func newComputer(in Input) *computer {
	c := &computer{in: in, vehicles: map[int64]Vehicle{}, fills: map[int64][]Fill{}, segs: map[int64][]economy.Segment{},
		fillAt: map[int64]time.Time{}, services: map[int64][]Service{}, upgrades: map[int64][]Upgrade{},
		expenses: map[int64][]Expense{}, attn: map[int64]int{}}
	for _, v := range in.Vehicles {
		c.vehicles[v.ID] = v
	}
	for _, f := range in.Fills {
		if _, ok := c.vehicles[f.VehicleID]; ok {
			c.fills[f.VehicleID] = append(c.fills[f.VehicleID], f)
			c.fillAt[f.ID] = f.At
		}
	}
	for id, fs := range c.fills {
		ef := make([]economy.Fill, len(fs))
		for i, f := range fs {
			ef[i] = economy.Fill{ID: f.ID, Odometer: f.Odometer, TripDistance: f.TripDistance, Liters: f.Liters,
				IsFull: f.IsFull, MissedPrevious: f.MissedPrevious, CostCents: f.CostCents}
		}
		c.segs[id] = economy.Segments(ef)
	}
	for _, s := range in.Services {
		c.services[s.VehicleID] = append(c.services[s.VehicleID], s)
	}
	for _, u := range in.Upgrades {
		c.upgrades[u.VehicleID] = append(c.upgrades[u.VehicleID], u)
	}
	for _, e := range in.Expenses {
		c.expenses[e.VehicleID] = append(c.expenses[e.VehicleID], e)
	}
	for _, a := range in.Attention {
		c.attn[a.VehicleID]++
	}
	return c
}

// active reports whether a vehicle has any record in the period.
func (c *computer) active(id int64, p Period) bool {
	for _, f := range c.fills[id] {
		if p.Contains(f.At) {
			return true
		}
	}
	for _, s := range c.services[id] {
		if p.ContainsDate(s.Date) {
			return true
		}
	}
	for _, u := range c.upgrades[id] {
		if p.ContainsDate(u.Date) {
			return true
		}
	}
	for _, e := range c.expenses[id] {
		if p.ContainsDate(e.Date) {
			return true
		}
	}
	return false
}

// totals are raw sums over a set of vehicles for one period.
type totals struct {
	km, liters, segKm, segLiters float64
	distKnown, estimated         bool
	// Cost per distance counts only vehicles with fuel and distance in the
	// period, so that one without fill-ups does not distort it.
	costKm, costFuel, costOther   float64 // km and cents
	costEstimated                 bool
	fills, services               int
	days                          map[string]bool
	fuel, service, upgrade, other int64 // service includes repairs
	repairs                       int64
	category                      map[int64]int64
	best, worst                   *float64
	attention                     int
}

func (c *computer) sums(ids []int64, p Period) totals {
	t := totals{days: map[string]bool{}, category: map[int64]int64{}}
	econUnit := c.in.Units.Economy
	for _, id := range ids {
		v := c.vehicles[id]
		// Distance: odometer readings, else trip-meter sum.
		var readings []Reading
		see := func(odo *int64, at time.Time) {
			if odo != nil {
				readings = append(readings, Reading{At: at, Odo: *odo})
			}
		}
		var trip float64
		var fuel, other int64
		filled := false
		for _, f := range c.fills[id] {
			in := p.Contains(f.At)
			see(f.Odometer, f.At)
			if !in {
				continue
			}
			t.fills++
			t.days[f.At.Format(time.DateOnly)] = true
			t.fuel += f.CostCents
			fuel += f.CostCents
			filled = true
			t.liters += f.Liters
			if f.TripDistance != nil {
				trip += *f.TripDistance
			}
		}
		for _, s := range c.services[id] {
			d, err := time.ParseInLocation(time.DateOnly, s.Date, p.Start.Location())
			if err != nil {
				continue
			}
			in := p.Contains(d)
			see(s.Odometer, d)
			if in {
				t.services++
				t.service += s.CostCents
				if s.Repair {
					t.repairs += s.CostCents
				}
				other += s.CostCents
			}
		}
		for _, e := range c.expenses[id] {
			d, err := time.ParseInLocation(time.DateOnly, e.Date, p.Start.Location())
			if err != nil {
				continue
			}
			see(e.Odometer, d)
		}
		var km float64
		delta, estimated, ok := Driven(readings, p.Start, p.Contains)
		if ok {
			km = units.ToKm(delta, v.OdometerUnit)
		} else if trip > 0 {
			km, ok = units.ToKm(trip, v.OdometerUnit), true
		}
		if ok {
			t.distKnown = true
			t.km += km
			t.estimated = t.estimated || estimated
		}
		for _, u := range c.upgrades[id] {
			if p.ContainsDate(u.Date) {
				t.upgrade += u.CostCents
			}
		}
		for _, e := range c.expenses[id] {
			if p.ContainsDate(e.Date) {
				t.other += e.AmountCents
				other += e.AmountCents
				t.category[e.CategoryID] += e.AmountCents
			}
		}
		if filled && km > 0 {
			t.costKm += km
			t.costFuel += float64(fuel)
			t.costOther += float64(other)
			t.costEstimated = t.costEstimated || estimated
		}
		for _, sg := range c.segs[id] {
			if !p.Contains(c.fillAt[sg.EndFillID]) {
				continue
			}
			km := units.ToKm(sg.Distance, v.OdometerUnit)
			t.segKm += km
			t.segLiters += sg.Liters
			if e, ok := units.Economy(km, sg.Liters, econUnit); ok {
				if t.best == nil || better(e, *t.best, econUnit) {
					t.best = &e
				}
				if t.worst == nil || better(*t.worst, e, econUnit) {
					w := e
					t.worst = &w
				}
			}
		}
		t.attention += c.attn[id]
	}
	return t
}

func better(a, b float64, unit string) bool {
	if unit == units.LPer100Km {
		return a < b
	}
	return a > b
}

func f(v float64) *float64 { return &v }

func money(cents int64) *float64 { return f(float64(cents) / 100) }

func round(v *float64, digits int) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
		return nil
	}
	p := math.Pow(10, float64(digits))
	r := math.Round(*v*p) / p
	return &r
}

// values turns raw sums into the selected metrics' values.
func (c *computer) values(metrics []Metric, t totals, snapshot bool) map[string]*float64 {
	u := c.in.Units
	out := make(map[string]*float64, len(metrics))
	var dist *float64
	if t.distKnown {
		dist = f(units.FromKm(t.km, u.Distance))
	}
	vol := units.LitersTo(t.liters, u.Volume)
	costDist := units.FromKm(t.costKm, u.Distance)
	for _, m := range metrics {
		var v *float64
		switch m.Key {
		case MDistance:
			v = round(dist, 1)
		case MFillUps:
			v = f(float64(t.fills))
		case MFillUpDays:
			v = f(float64(len(t.days)))
		case MFuelSpend:
			v = money(t.fuel)
		case MFuelVolume:
			v = round(f(vol), 3)
		case MEconomy:
			if e, ok := units.Economy(t.segKm, t.segLiters, u.Economy); ok {
				v = round(&e, 2)
			}
		case MBestEconomy:
			v = round(t.best, 2)
		case MWorstEconomy:
			v = round(t.worst, 2)
		case MAvgPrice:
			if vol > 0 {
				v = round(f(float64(t.fuel)/100/vol), 3)
			}
		case MServiceSpend:
			v = money(t.service)
		case MMaintenanceSpend:
			v = money(t.service - t.repairs)
		case MRepairSpend:
			v = money(t.repairs)
		case MServiceCount:
			v = f(float64(t.services))
		case MUpgradeSpend:
			v = money(t.upgrade)
		case MRemindersDue:
			if snapshot {
				v = f(float64(t.attention))
			}
		case MTotalSpend:
			v = money(t.fuel + t.service + t.upgrade + t.other)
		case MCostPerDistance:
			if costDist > 0 {
				v = round(f((t.costFuel+t.costOther)/100/costDist), 4)
			}
		case MFuelCostPerDist:
			if costDist > 0 {
				v = round(f(t.costFuel/100/costDist), 4)
			}
		case MOtherSpend:
			v = money(t.other)
		default:
			if id, ok := categoryID(m.Key); ok {
				v = money(t.category[id])
			}
		}
		if m.Snapshot && !snapshot {
			continue // no comparison value for run-time snapshots
		}
		out[m.Key] = v
	}
	return out
}

func (c *computer) section(metrics []Metric, ids []int64, p Period, prev *Period) Section {
	t := c.sums(ids, p)
	s := Section{Values: c.values(metrics, t, true)}
	s.Estimated = estimatedKeys(s.Values, t)
	s.NoFuel = t.fills == 0
	if prev != nil {
		pt := c.sums(ids, *prev)
		s.Previous = c.values(metrics, pt, false)
		s.PreviousEstimated = estimatedKeys(s.Previous, pt)
	}
	return s
}

// estimatedKeys lists the values that depend on an estimated distance.
func estimatedKeys(values map[string]*float64, t totals) []string {
	var out []string
	if values[MDistance] != nil && t.estimated {
		out = append(out, MDistance)
	}
	for _, k := range []string{MCostPerDistance, MFuelCostPerDist} {
		if values[k] != nil && t.costEstimated {
			out = append(out, k)
		}
	}
	return out
}
