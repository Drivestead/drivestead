package importer

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Drivestead/drivestead/internal/units"
)

// A price check for the import preview. Columns that are mixed up, such as
// volume and total swapped, show as a price per unit that makes no sense. It
// only warns: unusual prices are still imported.

// Prices are compared per liter, so gallons and liters can be mixed.
const (
	priceSpread      = 2.5 // times above or below the usual price
	minHistoryPrices = 3
	minFilePrices    = 5
	listedLines      = 5
)

// priceFloor is a price per liter below anything sold at the pump, for the
// currencies where that can be said safely. Elsewhere rows are only compared
// with each other and with the vehicle's history.
var priceFloor = map[string]float64{
	"USD": 0.3, "CAD": 0.4,
	"EUR": 0.7, "GBP": 0.7, "CHF": 0.7, "AUD": 0.7, "NZD": 0.7,
}

// PricePerLiter converts a stored price per unit.
func PricePerLiter(priceMills int64, unit string) float64 {
	return float64(priceMills) / 1000 / units.MilliToLiters(1000, unit)
}

// PriceCheck collects the unusual prices of one import.
type PriceCheck struct {
	currency         string
	total, swapped   int
	lines            []int
	gallons, litered bool
}

// NewPriceCheck starts a check for amounts in the given currency.
func NewPriceCheck(currency string) *PriceCheck {
	return &PriceCheck{currency: strings.ToUpper(currency)}
}

// Add checks one vehicle's new fill-ups. history holds that vehicle's saved
// prices per liter.
func (c *PriceCheck) Add(rows []PlannedFuel, history []float64) {
	floor := priceFloor[c.currency]
	// usual is the median of the prices that are at least believable.
	usual := func(prices []float64, need int) float64 {
		ok := slices.DeleteFunc(slices.Clone(prices), func(p float64) bool { return p <= 0 || p < floor })
		if len(ok) < need {
			return 0
		}
		slices.Sort(ok)
		return ok[len(ok)/2]
	}
	ref := usual(history, minHistoryPrices)
	if ref == 0 {
		prices := make([]float64, len(rows))
		for i, r := range rows {
			prices[i] = PricePerLiter(r.PriceMills, r.VolumeUnit)
		}
		ref = usual(prices, minFilePrices)
	}
	near := func(p float64) bool { return p <= ref*priceSpread && p >= ref/priceSpread }
	for _, r := range rows {
		c.total++
		p := PricePerLiter(r.PriceMills, r.VolumeUnit)
		if p >= floor && (ref == 0 || near(p)) {
			continue
		}
		c.lines = append(c.lines, r.Line)
		if r.VolumeUnit == units.Liters {
			c.litered = true
		} else {
			c.gallons = true
		}
		// With volume and total swapped, the price comes out upside down.
		perUnit := float64(r.PriceMills) / 1000
		if perUnit > 0 {
			flipped := PricePerLiter(int64(1000/perUnit), r.VolumeUnit)
			if (ref > 0 && near(flipped)) || (ref == 0 && perUnit < 1 && flipped >= floor) {
				c.swapped++
			}
		}
	}
}

// Warning is one line for the preview, or empty when every price looks usual.
func (c *PriceCheck) Warning() string {
	n := len(c.lines)
	if n == 0 {
		return ""
	}
	slices.Sort(c.lines)
	var at []string
	for _, l := range c.lines[:min(n, listedLines)] {
		at = append(at, fmt.Sprint(l))
	}
	where := "line " + at[0]
	if n > 1 {
		where = "lines " + strings.Join(at, ", ")
	}
	if n > listedLines {
		where += fmt.Sprintf(" and %d more", n-listedLines)
	}
	unit := "gallon"
	switch {
	case c.litered && c.gallons:
		unit = "unit"
	case c.litered:
		unit = "liter"
	}
	verb, noun := "have", "fill-ups"
	if n == 1 {
		verb = "has"
	}
	if c.total == 1 {
		noun = "fill-up"
	}
	if c.swapped*2 > n {
		return fmt.Sprintf("Volume and total look swapped on %d of %d %s (%s). Check the file's columns before importing.",
			n, c.total, noun, where)
	}
	return fmt.Sprintf("%d of %d %s %s an unusual price per %s (%s). Check the volume and total.",
		n, c.total, noun, verb, unit, where)
}
