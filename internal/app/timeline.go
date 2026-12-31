package app

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Drivestead/drivestead/internal/db/store"
	"github.com/Drivestead/drivestead/internal/economy"
	"github.com/Drivestead/drivestead/internal/httpx"
	"github.com/Drivestead/drivestead/internal/reminders"
	"github.com/Drivestead/drivestead/internal/units"
)

// The timeline of one vehicle: everything logged on it in date order. Nothing
// is stored for it. It reads the same queries as the lists and merges them in
// memory, like search. Kinds that an admin has hidden stay out, and private
// expenses stay with the owner.

const (
	featureTimeline = "timeline"
	timelinePage    = 50
	timelineMaxPage = 200
)

// timelineTypes in the order of the filters. The second value is the feature
// that hides the type ("" = always shown).
var timelineTypes = [][2]string{{"fuel", ""}, {"service", ""}, {"upgrades", "upgrades"}, {"expenses", "expenses"},
	{featureTires, featureTires}, {featureIssues, featureIssues}}

type timelineNote struct {
	Type   string `json:"type"` // tires | issues
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

type timelineEntry struct {
	Type       string         `json:"type"`
	Kind       string         `json:"kind"` // what happened, where a type has several: installed, removed, noticed, fixed, a tire change
	ID         int64          `json:"id"`   // of the record; 0 for a tire change
	Date       string         `json:"date"`
	Odometer   *int64         `json:"odometer"`
	Title      string         `json:"title"`
	Detail     string         `json:"detail"`
	CostCents  *int64         `json:"cost_cents"`
	Volume     *float64       `json:"volume"` // fill-ups
	VolumeUnit string         `json:"volume_unit"`
	Economy    *float64       `json:"economy"`   // in the user's unit
	LowestUm   *int64         `json:"lowest_um"` // tread readings
	Priority   string         `json:"priority"`  // issues
	Open       bool           `json:"open"`      // an issue that is not fixed yet
	Notes      []timelineNote `json:"notes"`     // tire changes and fixed issues that belong to a service
}

type timelineDTO struct {
	Types        []string        `json:"types"` // the ones that can be chosen
	Entries      []timelineEntry `json:"entries"`
	Total        int             `json:"total"`
	OdometerUnit string          `json:"odometer_unit"`
	EconomyUnit  string          `json:"economy_unit"`
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "id")
	if !ok {
		notFound(w)
		return
	}
	acc, ok := s.requireVehicle(w, r, id, levelView)
	if !ok {
		return
	}
	q := r.URL.Query()
	number := func(name string, def, min, max int) (int, bool) {
		if q.Get(name) == "" {
			return def, true
		}
		n, err := strconv.Atoi(q.Get(name))
		if err != nil || n < min || n > max {
			badRequest(w, "invalid "+name)
			return 0, false
		}
		return n, true
	}
	limit, ok := number("limit", timelinePage, 1, timelineMaxPage)
	if !ok {
		return
	}
	offset, ok := number("offset", 0, 0, 10_000_000)
	if !ok {
		return
	}
	hidden, err := hiddenFeatures(r.Context(), s.db.R)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	u := principal(r).User
	out := timelineDTO{Types: []string{}, OdometerUnit: acc.Vehicle.OdometerUnit, EconomyUnit: u.EconomyUnit}
	known := map[string]bool{}
	for _, t := range timelineTypes {
		known[t[0]] = true
		if t[1] == "" || !slices.Contains(hidden, t[1]) {
			out.Types = append(out.Types, t[0])
		}
	}
	want := map[string]bool{}
	if q.Get("types") == "" {
		for _, t := range out.Types {
			want[t] = true
		}
	} else {
		for t := range strings.SplitSeq(q.Get("types"), ",") {
			if !known[t] {
				badRequest(w, "invalid types")
				return
			}
			want[t] = slices.Contains(out.Types, t)
		}
	}
	all, err := s.timeline(r.Context(), u, acc, want)
	if err != nil {
		s.dbErr(w, r, err)
		return
	}
	out.Total = len(all)
	from := min(offset, len(all))
	out.Entries = all[from:min(from+limit, len(all))]
	httpx.JSON(w, http.StatusOK, out)
}

// timeline merges the wanted types, newest first.
func (s *Server) timeline(ctx context.Context, u store.User, acc vehicleAccess, want map[string]bool) ([]timelineEntry, error) {
	veh, owner := acc.Vehicle, acc.OwnerID()
	out := []timelineEntry{}
	add := func(e timelineEntry) {
		if e.Notes == nil {
			e.Notes = []timelineNote{}
		}
		out = append(out, e)
	}

	if want["fuel"] {
		logs, err := s.db.R.ListFuelLogs(ctx, store.ListFuelLogsParams{VehicleID: veh.ID, UserID: owner})
		if err != nil {
			return nil, err
		}
		closes := map[int64]economy.Segment{}
		for _, sg := range economy.Segments(fills(logs)) {
			closes[sg.EndFillID] = sg
		}
		for _, l := range logs {
			volume, cents := float64(l.VolumeMilli)/1000, l.TotalCostCents
			e := timelineEntry{Type: "fuel", ID: l.ID, Odometer: l.Odometer, Title: "Fill-up", Detail: sp(l.Station),
				CostCents: &cents, Volume: &volume, VolumeUnit: l.VolumeUnit,
				Date: reminders.Today(time.Unix(l.FilledAt, 0), u.Timezone).Format(time.DateOnly)}
			if sg, ok := closes[l.ID]; ok {
				if v, ok := units.Economy(units.ToKm(sg.Distance, veh.OdometerUnit), sg.Liters, u.EconomyUnit); ok {
					e.Economy = &v
				}
			}
			add(e)
		}
	}

	// Tire changes and fixed issues that point to a service are told with it,
	// so one visit to the shop is one entry.
	services, err := s.db.R.ListServiceRecords(ctx, store.ListServiceRecordsParams{VehicleID: veh.ID, UserID: owner})
	if err != nil {
		return nil, err
	}
	notes := map[int64][]timelineNote{}
	withService := func(id *int64) bool { return id != nil && want["service"] }

	if want[featureTires] {
		d, err := loadTires(ctx, s.db.R, veh)
		if err != nil {
			return nil, err
		}
		for _, e := range d.events(acc, services) {
			if withService(e.ServiceID) {
				if e.Kind != "rotation_open" {
					notes[*e.ServiceID] = append(notes[*e.ServiceID], timelineNote{featureTires, e.Kind, e.Detail})
				}
				continue
			}
			add(timelineEntry{Type: featureTires, Kind: e.Kind, Date: e.Date, Odometer: e.Odometer, Detail: e.Detail, LowestUm: e.LowestUm})
		}
	}

	if want[featureIssues] {
		issues, err := s.issuesFor(ctx, u.ID, veh.ID)
		if err != nil {
			return nil, err
		}
		for _, x := range issues {
			add(timelineEntry{Type: featureIssues, Kind: "noticed", ID: x.ID, Date: x.NoticedOn, Odometer: x.Odometer,
				Title: x.Title, Detail: sp(x.Notes), Priority: x.Priority, Open: x.FixedOn == nil})
			switch {
			case x.FixedOn == nil:
			case withService(x.ServiceRecordID):
				notes[*x.ServiceRecordID] = append(notes[*x.ServiceRecordID], timelineNote{featureIssues, "fixed", x.Title})
			default:
				add(timelineEntry{Type: featureIssues, Kind: "fixed", ID: x.ID, Date: *x.FixedOn, Title: x.Title, Detail: x.ServiceName})
			}
		}
	}

	if want["service"] {
		for _, x := range services {
			detail := sp(x.ShopName)
			if detail == "" && x.PerformedBy == "diy" {
				detail = "DIY"
			}
			cents := x.CostCents
			add(timelineEntry{Type: "service", ID: x.ID, Date: x.ServiceDate, Odometer: x.Odometer, Title: x.TypeName,
				Detail: detail, CostCents: &cents, Notes: notes[x.ID]})
		}
	}

	if want["upgrades"] {
		rows, err := s.db.R.ListUpgrades(ctx, store.ListUpgradesParams{VehicleID: veh.ID, UserID: owner})
		if err != nil {
			return nil, err
		}
		for _, x := range rows {
			if x.Status == "planned" {
				continue
			}
			if x.InstallDate != nil {
				add(timelineEntry{Type: "upgrades", Kind: "installed", ID: x.ID, Date: *x.InstallDate, Odometer: x.InstallOdometer,
					Title: x.Name, Detail: x.Category, CostCents: x.CostCents})
			}
			if x.Status == "removed" && x.RemovedDate != nil {
				add(timelineEntry{Type: "upgrades", Kind: "removed", ID: x.ID, Date: *x.RemovedDate, Odometer: x.RemovedOdometer,
					Title: x.Name, Detail: x.Category})
			}
		}
	}

	if want["expenses"] {
		rows, err := s.db.R.ListVehicleExpenses(ctx, store.ListVehicleExpensesParams{VehicleID: veh.ID, UserID: owner})
		if err != nil {
			return nil, err
		}
		for _, x := range rows {
			if x.CategoryShared == 0 && !acc.IsOwner() {
				continue
			}
			cents := x.AmountCents
			add(timelineEntry{Type: "expenses", ID: x.ID, Date: x.ExpenseDate, Odometer: x.Odometer, Title: x.CategoryName,
				Detail: sp(x.Vendor), CostCents: &cents})
		}
	}

	odo := func(e timelineEntry) int64 {
		if e.Odometer == nil {
			return -1
		}
		return *e.Odometer
	}
	slices.SortStableFunc(out, func(a, b timelineEntry) int {
		return cmp.Or(strings.Compare(b.Date, a.Date), cmp.Compare(odo(b), odo(a)), strings.Compare(a.Type, b.Type), cmp.Compare(b.ID, a.ID),
			strings.Compare(a.Kind, b.Kind))
	})
	return out, nil
}
