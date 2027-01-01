package app

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/economy"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/report"
	"github.com/Drivestead/drivestead/internal/units"
)

type monthBucket struct {
	Month        string   `json:"month"` // YYYY-MM
	FuelCents    int64    `json:"fuel_cents"`
	ServiceCents int64    `json:"service_cents"`
	UpgradeCents int64    `json:"upgrade_cents"`
	ExpenseCents int64    `json:"expense_cents"` // other expenses (insurance, tolls, ...)
	Volume       float64  `json:"volume"`        // user's volume unit
	Distance     float64  `json:"distance"`      // user's distance unit (measured segments ending this month)
	Economy      *float64 `json:"economy"`       // user's economy unit
	liters, km   float64
}

type vehicleStats struct {
	VehicleID       int64    `json:"vehicle_id"`
	Name            string   `json:"name"`
	CurrentOdometer int64    `json:"current_odometer"`
	OdometerUnit    string   `json:"odometer_unit"`
	LastEconomy     *float64 `json:"last_economy"`
	AvgEconomy      *float64 `json:"avg_economy"`
	// RecentEconomy holds the last measured tanks, oldest first, at most recentTanks.
	RecentEconomy    []float64 `json:"recent_economy"`
	FuelCostPerDist  *float64  `json:"fuel_cost_per_distance"`  // per user distance unit
	TotalCostPerDist *float64  `json:"total_cost_per_distance"` // fuel + service + other expenses over the logged odometer span, per user distance unit
	TrackedDistance  float64   `json:"tracked_distance"`        // user distance unit
	ExpenseCents     int64     `json:"expense_cents"`           // other expenses, all time
	TotalCents       int64     `json:"total_cents"`             // fuel + service + upgrades + other expenses, all time
	Access           string    `json:"access"`                  // owner, log or view
	// LastEntryAt is when the newest fill-up, service, upgrade or expense took
	// place (Unix time; the start of the day for those with only a date). Left
	// out are planned upgrades, expenses a schedule added by itself, and dates
	// in the future. Null without entries.
	LastEntryAt *int64 `json:"last_entry_at"`
}

// spend sums what one period cost and how far it went.
type spend struct {
	start time.Time
	in    func(month string) bool // "YYYY-MM"

	FuelCents, ServiceCents, UpgradeCents int64
	ExpenseCents                          int64
	Liters                                float64
	FillUps                               int
	PriceSum                              float64 // per the user's volume unit
	DistanceKm                            float64
	// Cost per distance counts only vehicles with fill-ups and distance in
	// the period, so that one without fuel does not distort it.
	CostKm              float64
	CostFuel, CostOther int64
	Estimated           bool
	CostEstimated       bool
	NoFuel              bool

	// The vehicle being summed.
	fuel, other int64
	trip        float64
	filled      bool
}

func newSpend(start time.Time, in func(string) bool) *spend {
	return &spend{start: start, in: in, NoFuel: true}
}

func (y *spend) json(u store.User) map[string]any {
	out := map[string]any{
		"fuel_cents":    y.FuelCents,
		"service_cents": y.ServiceCents,
		"upgrade_cents": y.UpgradeCents,
		"expense_cents": y.ExpenseCents,
		"total_cents":   y.FuelCents + y.ServiceCents + y.UpgradeCents + y.ExpenseCents,
		"fill_ups":      y.FillUps,
		"volume":        units.LitersTo(y.Liters, u.VolumeUnit),
		"distance":      units.FromKm(y.DistanceKm, u.DistanceUnit),
	}
	if y.FillUps > 0 {
		out["avg_price_per_unit"] = y.PriceSum / float64(y.FillUps)
	}
	out["distance_estimated"] = y.Estimated
	out["no_fuel"] = y.NoFuel
	if d := units.FromKm(y.CostKm, u.DistanceUnit); d > 0 {
		// Running cost: fuel, service and other expenses. Upgrades are
		// optional spending and stay out (see docs/DECISIONS.md).
		out["cost_per_distance"] = float64(y.CostFuel+y.CostOther) / 100 / d
		out["fuel_cost_per_distance"] = float64(y.CostFuel) / 100 / d
		out["cost_estimated"] = y.CostEstimated
	}
	return out
}

// recentTanks is how many measured tanks the home page's small chart shows.
const recentTanks = 10

// handleDashboard returns the home-page statistics. Optional ?vehicle_id=.
func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	u := p.User
	ctx := r.Context()
	var only int64
	if v := r.URL.Query().Get("vehicle_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			badRequest(w, "invalid vehicle_id")
			return
		}
		if _, ok := s.requireVehicle(w, r, id, levelView); !ok {
			return
		}
		only = id
	}
	// Every vehicle the caller can reach: their own plus any shared with them.
	avs, err := s.accessibleVehicles(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	levels := make(map[int64]accessLevel, len(avs))
	for _, av := range avs {
		levels[av.Vehicle.ID] = av.Level
	}
	logs, err := s.db.R.ListAccessibleFuelLogs(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	svcs, err := s.db.R.ListAccessibleServiceRecords(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	upgs, err := s.db.R.ListAccessibleUpgrades(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	exps, err := s.db.R.ListAccessibleExpenses(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}

	loc, err := time.LoadLocation(u.Timezone)
	if err != nil {
		loc = time.UTC
	}
	now := s.now().In(loc)
	year := strconv.Itoa(now.Year())

	// 12 month buckets ending this month.
	months := make([]*monthBucket, 12)
	idx := map[string]*monthBucket{}
	for i := 0; i < 12; i++ {
		m := time.Date(now.Year(), now.Month()-time.Month(11-i), 1, 0, 0, 0, 0, loc).Format("2006-01")
		months[i] = &monthBucket{Month: m}
		idx[m] = months[i]
	}

	// The sums are made twice: for the calendar year, which reports and the
	// API's ytd keep meaning, and for the months the chart shows.
	thisYear := newSpend(time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc),
		func(month string) bool { return strings.HasPrefix(month, year+"-") })
	lastYear := newSpend(time.Date(now.Year(), now.Month()-11, 1, 0, 0, 0, 0, loc),
		func(month string) bool { return idx[month] != nil })
	periods := []*spend{thisYear, lastYear}
	var stats []vehicleStats
	var allSegKm, allSegLiters float64

	for _, av := range avs {
		veh := av.Vehicle
		if only != 0 && veh.ID != only {
			continue
		}
		var vLogs []store.FuelLog
		for _, l := range logs {
			if l.VehicleID == veh.ID {
				vLogs = append(vLogs, l)
			}
		}
		var fuelCents, svcCents, upgCents, expCents int64
		minOdo, maxOdo := int64(-1), int64(-1)
		var readings []report.Reading
		for _, y := range periods {
			y.fuel, y.other, y.trip, y.filled = 0, 0, 0, false
		}
		var lastEntry *int64
		entered := func(t time.Time) {
			// A day of leeway, so a phone's fast clock doesn't hide a fill-up.
			if at := t.Unix(); !t.IsZero() && !t.After(now.AddDate(0, 0, 1)) && (lastEntry == nil || at > *lastEntry) {
				lastEntry = &at
			}
		}
		enteredOn := func(day *string) {
			if day == nil || *day > now.Format(time.DateOnly) {
				return
			}
			if t, err := time.ParseInLocation(time.DateOnly, *day, loc); err == nil {
				entered(t)
			}
		}
		see := func(odo *int64, t time.Time) {
			if odo == nil {
				return
			}
			if minOdo < 0 || *odo < minOdo {
				minOdo = *odo
			}
			if *odo > maxOdo {
				maxOdo = *odo
			}
			if !t.IsZero() {
				readings = append(readings, report.Reading{At: t, Odo: *odo})
			}
		}
		for _, l := range vLogs {
			t := time.Unix(l.FilledAt, 0).In(loc)
			fuelCents += l.TotalCostCents
			entered(t)
			see(l.Odometer, t)
			if b := idx[t.Format("2006-01")]; b != nil {
				b.FuelCents += l.TotalCostCents
				b.Volume += units.LitersTo(units.MilliToLiters(l.VolumeMilli, l.VolumeUnit), u.VolumeUnit)
			}
			for _, y := range periods {
				if !y.in(t.Format("2006-01")) {
					continue
				}
				y.FuelCents += l.TotalCostCents
				y.fuel += l.TotalCostCents
				y.filled = true
				y.Liters += units.MilliToLiters(l.VolumeMilli, l.VolumeUnit)
				y.FillUps++
				// Each fill's price is per the unit it was logged in.
				y.PriceSum += float64(l.PricePerUnitMills) / 1000 /
					units.MilliToLiters(1000, l.VolumeUnit) / units.LitersTo(1, u.VolumeUnit)
				if l.TripDistanceTenths != nil {
					y.trip += float64(*l.TripDistanceTenths) / 10
				}
			}
		}
		for _, sv := range svcs {
			if sv.VehicleID != veh.ID {
				continue
			}
			t, _ := time.ParseInLocation(time.DateOnly, sv.ServiceDate, loc)
			svcCents += sv.CostCents
			enteredOn(&sv.ServiceDate)
			see(sv.Odometer, t)
			if b := idx[sv.ServiceDate[:7]]; b != nil {
				b.ServiceCents += sv.CostCents
			}
			for _, y := range periods {
				if y.in(sv.ServiceDate[:7]) {
					y.ServiceCents += sv.CostCents
					y.other += sv.CostCents
				}
			}
		}
		for _, ug := range upgs {
			if ug.VehicleID != veh.ID || ug.Status == "planned" {
				continue
			}
			enteredOn(ug.InstallDate)
			enteredOn(ug.RemovedDate)
			if ug.InstallDate == nil && ug.RemovedDate == nil {
				entered(time.Unix(ug.CreatedAt, 0).In(loc))
			}
			if ug.CostCents == nil {
				continue
			}
			upgCents += *ug.CostCents
			d := time.Unix(ug.CreatedAt, 0).In(loc).Format(time.DateOnly)
			if ug.InstallDate != nil {
				d = *ug.InstallDate
			}
			if b := idx[d[:7]]; b != nil {
				b.UpgradeCents += *ug.CostCents
			}
			for _, y := range periods {
				if y.in(d[:7]) {
					y.UpgradeCents += *ug.CostCents
				}
			}
		}
		for _, ex := range exps {
			if ex.VehicleID != veh.ID {
				continue
			}
			t, _ := time.ParseInLocation(time.DateOnly, ex.ExpenseDate, loc)
			expCents += ex.AmountCents
			if ex.OccurrenceDate == nil {
				enteredOn(&ex.ExpenseDate)
			}
			see(ex.Odometer, t)
			if b := idx[ex.ExpenseDate[:7]]; b != nil {
				b.ExpenseCents += ex.AmountCents
			}
			for _, y := range periods {
				if y.in(ex.ExpenseDate[:7]) {
					y.ExpenseCents += ex.AmountCents
					y.other += ex.AmountCents
				}
			}
		}
		// Span covered by actual records. The purchase odometer is left out so
		// that miles driven before the first log don't dilute cost per distance.
		recMinOdo := minOdo
		if veh.PurchaseOdometer != nil {
			see(veh.PurchaseOdometer, time.Time{})
		}

		segs := economy.Segments(fills(vLogs))
		sum := economy.Summarize(segs, veh.OdometerUnit, u.EconomyUnit)
		for _, sg := range segs {
			km := units.ToKm(sg.Distance, veh.OdometerUnit)
			allSegKm += km
			allSegLiters += sg.Liters
			for _, l := range vLogs {
				if l.ID == sg.EndFillID {
					if b := idx[time.Unix(l.FilledAt, 0).In(loc).Format("2006-01")]; b != nil {
						b.km += km
						b.liters += sg.Liters
					}
					break
				}
			}
		}

		// Distance driven in each period, by the same rule as reports.
		for _, y := range periods {
			var km float64
			delta, estimated, ok := report.Driven(readings, y.start,
				func(t time.Time) bool { return y.in(t.In(loc).Format("2006-01")) })
			if ok {
				km = units.ToKm(delta, veh.OdometerUnit)
			} else if y.trip > 0 {
				km = units.ToKm(y.trip, veh.OdometerUnit)
			}
			y.DistanceKm += km
			y.Estimated = y.Estimated || estimated
			y.NoFuel = y.NoFuel && !y.filled
			if y.filled && km > 0 {
				y.CostKm += km
				y.CostFuel += y.fuel
				y.CostOther += y.other
				y.CostEstimated = y.CostEstimated || estimated
			}
		}

		vs := vehicleStats{VehicleID: veh.ID, Name: vehicleName(veh), OdometerUnit: veh.OdometerUnit, Access: av.Level.String(),
			LastEconomy: sum.Last, AvgEconomy: sum.Average, ExpenseCents: expCents, LastEntryAt: lastEntry,
			TotalCents: fuelCents + svcCents + upgCents + expCents}
		vs.RecentEconomy = []float64{}
		for _, sg := range segs[max(0, len(segs)-recentTanks):] {
			if e, ok := units.Economy(units.ToKm(sg.Distance, veh.OdometerUnit), sg.Liters, u.EconomyUnit); ok {
				vs.RecentEconomy = append(vs.RecentEconomy, e)
			}
		}
		if maxOdo > 0 {
			vs.CurrentOdometer = maxOdo
		}
		if sum.CostPerDist != nil {
			v := *sum.CostPerDist / units.ConvertDistance(1, veh.OdometerUnit, u.DistanceUnit)
			vs.FuelCostPerDist = &v
		}
		if maxOdo > recMinOdo && recMinOdo >= 0 {
			dist := units.ConvertDistance(float64(maxOdo-recMinOdo), veh.OdometerUnit, u.DistanceUnit)
			vs.TrackedDistance = dist
			v := float64(fuelCents+svcCents+expCents) / 100 / dist
			vs.TotalCostPerDist = &v
		} else if sum.Distance > 0 {
			vs.TrackedDistance = units.ConvertDistance(sum.Distance, veh.OdometerUnit, u.DistanceUnit)
		}
		if veh.ArchivedAt == nil || only != 0 {
			stats = append(stats, vs)
		}
	}

	for _, b := range months {
		b.Distance = units.FromKm(b.km, u.DistanceUnit)
		if e, ok := units.Economy(b.km, b.liters, u.EconomyUnit); ok {
			b.Economy = &e
		}
	}

	ytdOut := thisYear.json(u)
	ytdOut["year"] = now.Year()
	lastOut := lastYear.json(u)
	lastOut["from"] = lastYear.start.Format(time.DateOnly)
	var overall *float64
	if e, ok := units.Economy(allSegKm, allSegLiters, u.EconomyUnit); ok {
		overall = &e
	}

	// Reminders needing attention.
	var rems []store.Reminder
	all, err := s.db.R.ListAccessibleReminders(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	for _, rm := range all {
		if rm.CompletedAt == nil && (only == 0 || rm.VehicleID == only) {
			rems = append(rems, rm)
		}
	}
	evaluated, err := s.evaluateReminders(ctx, u, rems, levels)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	attention := []reminderDTO{}
	for _, d := range evaluated {
		if d.Status != reminders.StatusOK {
			attention = append(attention, d)
		}
	}
	sortReminders(attention)
	tireDue := []tireEntry{}
	schedule, err := s.tireSchedule(ctx, u, only)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	for _, e := range schedule {
		if e.Status != reminders.StatusOK {
			tireDue = append(tireDue, e)
		}
	}

	if stats == nil {
		stats = []vehicleStats{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"units": map[string]string{
			"distance": u.DistanceUnit, "volume": u.VolumeUnit, "economy": u.EconomyUnit, "currency": u.Currency,
		},
		"ytd":             ytdOut,
		"last_12_months":  lastOut,
		"overall_economy": overall,
		"vehicles":        stats,
		"months":          months,
		"reminders":       attention,
		"tire_schedule":   tireDue,
	})
}
