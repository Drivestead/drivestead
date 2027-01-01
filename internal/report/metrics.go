package report

import (
	"strconv"
	"strings"
)

// Kinds of value, which decide units and formatting.
const (
	KindDistance        = "distance"          // user's distance unit
	KindVolume          = "volume"            // user's volume unit
	KindEconomy         = "economy"           // user's economy unit
	KindMoney           = "money"             // currency units
	KindPrice           = "price_per_volume"  // currency per user volume unit
	KindCostPerDistance = "cost_per_distance" // currency per user distance unit
	KindCount           = "count"
)

// Metric describes one selectable figure.
type Metric struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Help  string `json:"help"`
	// Snapshot metrics describe the state at run time rather than the
	// period, so they have no comparison value.
	Snapshot bool `json:"snapshot,omitempty"`
}

// Metric keys. Keys are stored in the database; never rename one.
const (
	MDistance          = "distance"
	MFillUps           = "fill_ups"
	MFillUpDays        = "fill_up_days"
	MFuelSpend         = "fuel_spend"
	MFuelVolume        = "fuel_volume"
	MEconomy           = "fuel_economy"
	MBestEconomy       = "best_economy"
	MWorstEconomy      = "worst_economy"
	MAvgPrice          = "avg_fuel_price"
	MServiceSpend      = "service_spend"
	MMaintenanceSpend  = "maintenance_spend"
	MRepairSpend       = "repair_spend"
	MServiceCount      = "service_count"
	MUpgradeSpend      = "upgrade_spend"
	MRemindersDue      = "reminders_attention"
	MTotalSpend        = "total_spend"
	MCostPerDistance   = "cost_per_distance"
	MFuelCostPerDist   = "fuel_cost_per_distance"
	MOtherSpend        = "other_spend"
	expenseCategoryKey = "expense_category:"
)

// Groups, in display order.
var Groups = []string{"Driving", "Fuel", "Maintenance", "Totals", "Other expenses"}

var builtin = []Metric{
	{Key: MDistance, Label: "Distance driven", Group: "Driving", Kind: KindDistance,
		Help: "Highest odometer reading in the period minus the last reading before it, plus trip-meter distance for vehicles without odometer readings."},
	{Key: MFillUps, Label: "Fill-ups", Group: "Driving", Kind: KindCount},
	{Key: MFillUpDays, Label: "Days with a fill-up", Group: "Driving", Kind: KindCount},
	{Key: MFuelSpend, Label: "Fuel spend", Group: "Fuel", Kind: KindMoney},
	{Key: MFuelVolume, Label: "Fuel volume", Group: "Fuel", Kind: KindVolume},
	{Key: MEconomy, Label: "Average fuel economy", Group: "Fuel", Kind: KindEconomy,
		Help: "Total distance over total fuel for full-to-full fill-up segments that end in the period (the dashboard rule)."},
	{Key: MBestEconomy, Label: "Best fill-up economy", Group: "Fuel", Kind: KindEconomy},
	{Key: MWorstEconomy, Label: "Worst fill-up economy", Group: "Fuel", Kind: KindEconomy},
	{Key: MAvgPrice, Label: "Average fuel price", Group: "Fuel", Kind: KindPrice,
		Help: "Fuel spend divided by fuel volume."},
	{Key: MServiceSpend, Label: "Service spend", Group: "Maintenance", Kind: KindMoney,
		Help: "Maintenance and repairs together."},
	{Key: MMaintenanceSpend, Label: "Maintenance spend", Group: "Maintenance", Kind: KindMoney,
		Help: "Service records that are not marked as repairs."},
	{Key: MRepairSpend, Label: "Repair spend", Group: "Maintenance", Kind: KindMoney,
		Help: "Service records marked as repairs."},
	{Key: MServiceCount, Label: "Services done", Group: "Maintenance", Kind: KindCount},
	{Key: MUpgradeSpend, Label: "Upgrade spend", Group: "Maintenance", Kind: KindMoney,
		Help: "Installed or removed upgrades, by install date. Planned upgrades are left out."},
	{Key: MRemindersDue, Label: "Scheduled services needing attention", Group: "Maintenance", Kind: KindCount, Snapshot: true,
		Help: "Scheduled services that are approaching, due or overdue when the report is generated."},
	{Key: MTotalSpend, Label: "Total spend", Group: "Totals", Kind: KindMoney,
		Help: "Fuel + service + upgrades + other expenses."},
	{Key: MCostPerDistance, Label: "Running cost per distance", Group: "Totals", Kind: KindCostPerDistance,
		Help: "Fuel + service + other expenses divided by distance driven. Upgrades are left out, as on the dashboard."},
	{Key: MFuelCostPerDist, Label: "Fuel cost per distance", Group: "Totals", Kind: KindCostPerDistance},
}

// Category is a user-defined expense category, offered as its own metric.
type Category struct {
	ID   int64
	Name string
}

// Catalogue returns every metric available to a user: the built-in ones plus
// one per expense category of theirs.
func Catalogue(categories []Category) []Metric {
	out := append([]Metric(nil), builtin...)
	out = append(out, Metric{Key: MOtherSpend, Label: "Other expenses (all categories)", Group: "Other expenses", Kind: KindMoney})
	for _, c := range categories {
		out = append(out, Metric{Key: CategoryKey(c.ID), Label: c.Name, Group: "Other expenses", Kind: KindMoney})
	}
	return out
}

// CategoryKey is the metric key for one expense category.
func CategoryKey(id int64) string { return expenseCategoryKey + strconv.FormatInt(id, 10) }

// categoryID parses a category metric key.
func categoryID(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(key, expenseCategoryKey)
	if !ok || rest == "" || strings.TrimLeft(rest, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(rest, 10, 64)
	return n, err == nil && n > 0
}

// Index maps keys to metrics for lookups.
func Index(cat []Metric) map[string]Metric {
	m := make(map[string]Metric, len(cat))
	for _, x := range cat {
		m[x.Key] = x
	}
	return m
}

// MaxMetrics bounds how many metrics one report may hold.
const MaxMetrics = 40
