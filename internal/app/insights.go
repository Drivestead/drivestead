package app

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/report"
	"github.com/Drivestead/drivestead/internal/units"
)

// Insights read the same records as the dashboard and reports, limited to
// the vehicles the caller can currently see. Nothing is stored.

// ---------- Fuel prices by station ----------

const (
	compareWindow = 30 * 24 * time.Hour // fill-ups this close in time are comparable
	minCompared   = 2                   // fill-ups needed to rank a station
	maxPricePoint = 60
)

type pricePoint struct {
	Date  string  `json:"date"`
	Price float64 `json:"price"`
}

type stationDTO struct {
	Name      string  `json:"name"`
	Fills     int     `json:"fills"`
	AvgPrice  float64 `json:"avg_price"` // per unit of the caller's volume unit
	MinPrice  float64 `json:"min_price"`
	MaxPrice  float64 `json:"max_price"`
	LastPrice float64 `json:"last_price"`
	LastDate  string  `json:"last_date"`
	// VsUsual is the average difference between what was paid here and what
	// was paid at other stations within 30 days, for the same grade.
	// Negative is cheaper. Null when there was nothing to compare with.
	VsUsual  *float64     `json:"vs_usual"`
	Compared int          `json:"compared"`
	Points   []pricePoint `json:"points"`
}

type priced struct {
	at      time.Time
	station string // lower case; "" = not recorded
	name    string
	grade   string // lower case
	price   float64
}

// stationStats summarises fills (oldest first) per station.
func stationStats(fills []priced) []stationDTO {
	by := map[string]*stationDTO{}
	diffs := map[string]float64{}
	var order []string
	for i, f := range fills {
		if f.station == "" {
			continue
		}
		s := by[f.station]
		if s == nil {
			s = &stationDTO{MinPrice: f.price, MaxPrice: f.price, Points: []pricePoint{}}
			by[f.station] = s
			order = append(order, f.station)
		}
		s.Name = f.name // the latest spelling wins
		s.Fills++
		s.AvgPrice += f.price
		s.MinPrice, s.MaxPrice = min(s.MinPrice, f.price), max(s.MaxPrice, f.price)
		s.LastPrice, s.LastDate = f.price, f.at.Format(time.DateOnly)
		s.Points = append(s.Points, pricePoint{Date: s.LastDate, Price: f.price})

		// Compare with the same grade elsewhere around the same time, so a
		// station isn't "cheap" only because it was used when prices were low.
		sum, n := 0.0, 0
		for dir := -1; dir <= 1; dir += 2 {
			for j := i + dir; j >= 0 && j < len(fills); j += dir {
				o := fills[j]
				if o.at.Sub(f.at).Abs() > compareWindow {
					break
				}
				if o.grade == f.grade && o.station != f.station {
					sum, n = sum+o.price, n+1
				}
			}
		}
		if n > 0 {
			diffs[f.station] += f.price - sum/float64(n)
			s.Compared++
		}
	}
	out := make([]stationDTO, 0, len(order))
	for _, k := range order {
		s := by[k]
		s.AvgPrice = round3(s.AvgPrice / float64(s.Fills))
		if s.Compared > 0 {
			v := round3(diffs[k] / float64(s.Compared))
			s.VsUsual = &v
		}
		if len(s.Points) > maxPricePoint {
			s.Points = s.Points[len(s.Points)-maxPricePoint:]
		}
		out = append(out, *s)
	}
	slices.SortStableFunc(out, func(a, b stationDTO) int {
		return cmp.Or(cmp.Compare(b.Fills, a.Fills), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	return out
}

// cheapestStation names the station that is usually cheapest, when at least
// two have enough comparable fill-ups to say.
func cheapestStation(st []stationDTO) string {
	best, ranked := "", 0
	low := math.Inf(1)
	for _, s := range st {
		if s.VsUsual == nil || s.Compared < minCompared {
			continue
		}
		ranked++
		if *s.VsUsual < low {
			best, low = s.Name, *s.VsUsual
		}
	}
	if ranked < 2 {
		return ""
	}
	return best
}

type monthPrice struct {
	Month string   `json:"month"` // YYYY-MM
	Price *float64 `json:"price"`
}

// monthlyPrices is the average price paid in each of the twelve months ending
// with the current one. A month without fill-ups has no price.
func monthlyPrices(fills []priced, now time.Time) []monthPrice {
	sum, n := map[string]float64{}, map[string]int{}
	for _, f := range fills {
		m := f.at.Format("2006-01")
		sum[m], n[m] = sum[m]+f.price, n[m]+1
	}
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	out := make([]monthPrice, 0, 12)
	for i := 11; i >= 0; i-- {
		m := first.AddDate(0, -i, 0).Format("2006-01")
		p := monthPrice{Month: m}
		if n[m] > 0 {
			v := round3(sum[m] / float64(n[m]))
			p.Price = &v
		}
		out = append(out, p)
	}
	return out
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func (s *Server) handleFuelPrices(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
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
	wantGrade := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("grade")))
	logs, err := s.db.R.ListAccessibleFuelLogs(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	slices.SortStableFunc(logs, func(a, b store.FuelLog) int { return cmp.Compare(a.FilledAt, b.FilledAt) })
	loc := userLoc(u)
	perUnit := 1 / units.LitersTo(1, u.VolumeUnit) // liters in one of the caller's units
	grades := map[string]string{}
	var fills []priced
	for _, l := range logs {
		if only != 0 && l.VehicleID != only {
			continue
		}
		grade := strings.TrimSpace(sp(l.FuelGrade))
		key := strings.ToLower(grade)
		if grade != "" {
			grades[key] = grade
		}
		if wantGrade != "" && key != wantGrade {
			continue
		}
		liters := units.MilliToLiters(1000, l.VolumeUnit) // liters in the logged unit
		name := strings.TrimSpace(sp(l.Station))
		fills = append(fills, priced{
			at: time.Unix(l.FilledAt, 0).In(loc), station: strings.ToLower(name), name: name, grade: key,
			price: round3(float64(l.PricePerUnitMills) / 1000 / liters * perUnit),
		})
	}
	gradeList := make([]string, 0, len(grades))
	for _, g := range grades {
		gradeList = append(gradeList, g)
	}
	slices.Sort(gradeList)
	stations := stationStats(fills)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"volume_unit": u.VolumeUnit, "currency": u.Currency, "grades": gradeList,
		"stations": stations, "cheapest": cheapestStation(stations),
		"monthly": monthlyPrices(fills, s.now().In(loc)),
	})
}

// ---------- Year in review ----------

const topRepairs = 5

type repairDTO struct {
	VehicleID   int64  `json:"vehicle_id"`
	VehicleName string `json:"vehicle_name"`
	Date        string `json:"date"`
	Title       string `json:"title"`
	CostCents   int64  `json:"cost_cents"`
	Repair      bool   `json:"repair"`
}

var yearMetrics = []string{
	report.MDistance, report.MTotalSpend, report.MFuelSpend, report.MServiceSpend, report.MMaintenanceSpend, report.MRepairSpend, report.MUpgradeSpend, report.MOtherSpend,
	report.MCostPerDistance, report.MFillUps, report.MServiceCount, report.MEconomy, report.MBestEconomy, report.MWorstEconomy,
}

func (s *Server) handleYearReview(w http.ResponseWriter, r *http.Request) {
	u := principal(r).User
	ctx := r.Context()
	now := s.now().In(userLoc(u))
	year := now.Year()
	if v := r.URL.Query().Get("year"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1900 || n > now.Year() {
			badRequest(w, "invalid year")
			return
		}
		year = n
	}
	// The same loading and sharing rules as reports.
	in, err := s.reportInput(ctx, u, "all", nil)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	kind, at := report.PeriodYTD, now
	if year < now.Year() {
		kind, at = report.PeriodPrevYear, time.Date(year+1, 1, 1, 12, 0, 0, 0, now.Location())
	}
	res, err := report.Compute(report.Definition{
		Name: "Year in review", Metrics: yearMetrics, PeriodKind: kind, ComparePrevious: true, PerVehicle: true,
	}, in, at)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}

	names := map[int64]string{}
	for _, v := range in.Vehicles {
		names[v.ID] = v.Name
	}
	years := map[int]bool{} // with something logged
	addYear := func(date string) {
		if len(date) >= 4 {
			if y, err := strconv.Atoi(date[:4]); err == nil && y >= 1900 && y <= now.Year() {
				years[y] = true
			}
		}
	}
	for _, f := range in.Fills {
		years[min(f.At.Year(), now.Year())] = true
	}
	for _, x := range in.Upgrades {
		addYear(x.Date)
	}
	for _, x := range in.Expenses {
		addYear(x.Date)
	}
	svcs, err := s.db.R.ListAccessibleServiceRecords(ctx, u.ID)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	repairs := []repairDTO{}
	for _, sv := range svcs {
		name, visible := names[sv.VehicleID]
		if !visible {
			continue
		}
		addYear(sv.ServiceDate)
		if sv.CostCents > 0 && strings.HasPrefix(sv.ServiceDate, strconv.Itoa(year)+"-") {
			repairs = append(repairs, repairDTO{VehicleID: sv.VehicleID, VehicleName: name, Date: sv.ServiceDate, Title: sv.TypeName, CostCents: sv.CostCents, Repair: sv.IsRepair == 1})
		}
	}
	slices.SortStableFunc(repairs, func(a, b repairDTO) int { return cmp.Compare(b.CostCents, a.CostCents) })
	if len(repairs) > topRepairs {
		repairs = repairs[:topRepairs]
	}
	// The page opens on the latest year with anything in it, so that a new
	// year doesn't start as a page of zeros.
	opening := now.Year()
	if len(years) > 0 {
		opening = slices.Max(slices.Collect(maps.Keys(years)))
	}
	years[now.Year()] = true
	yl := make([]int, 0, len(years))
	for y := range years {
		yl = append(yl, y)
	}
	slices.Sort(yl)
	slices.Reverse(yl)
	// Spending month by month, against the year before.
	until := now
	if year < now.Year() {
		until = time.Date(year, 12, 31, 12, 0, 0, 0, now.Location())
	}
	months := report.Months(in, year, until)
	var before []report.Point
	if years[year-1] {
		before = report.Months(in, year-1, time.Date(year-1, 12, 31, 12, 0, 0, 0, now.Location()))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"year": year, "years": yl, "default_year": opening, "report": res, "biggest_services": repairs,
		"months": months, "previous_months": before})
}

func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteByte('-')
		}
	}
	return strings.Trim(truncate(b.String(), 60), "-")
}

func formatMoney(cents int64, currency string) string {
	return fmt.Sprintf("%s %s", currency, money(cents))
}
