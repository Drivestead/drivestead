package importer

import (
	"strings"
	"testing"
)

func TestPriceCheck(t *testing.T) {
	rows := func(unit string, mills ...int64) []PlannedFuel {
		out := make([]PlannedFuel, len(mills))
		for i, m := range mills {
			out[i] = PlannedFuel{Line: i + 2, PriceMills: m, VolumeUnit: unit}
		}
		return out
	}
	for _, tc := range []struct {
		name, currency, unit string
		mills                []int64
		history              []float64
		want                 string // part of the warning; empty for none
	}{
		{"US gallons", "USD", "gal_us", []int64{3299, 3499, 2899, 4999, 3199}, nil, ""},
		{"euros per liter", "EUR", "l", []int64{1699, 1849, 1559, 2199, 1749}, nil, ""},
		{"dinars per liter", "KWD", "l", []int64{105, 105, 85, 165, 105}, nil, ""},
		{"yen per liter", "JPY", "l", []int64{100_000, 98_000, 100_000, 99_000, 97_000}, nil, ""},
		{"dollars per liter", "USD", "l", []int64{850, 920, 990}, nil, ""},
		{"every row swapped", "USD", "gal_us", []int64{290, 310, 270, 300, 280}, nil, "swapped on 5 of 5"},
		{"every row swapped, liters", "EUR", "l", []int64{590, 560, 610}, nil, "swapped on 3 of 3"},
		{"one swapped row", "USD", "gal_us", []int64{3299, 3499, 290, 3399, 3199, 3099}, nil, "swapped on 1 of 6 fill-ups (line 4)"},
		{"one typo", "USD", "gal_us", []int64{3299, 3499, 34_990, 3399, 3199, 3099}, nil, "1 of 6 fill-ups has an unusual price per gallon (line 4)"},
		{"against history", "JPY", "l", []int64{6}, []float64{170, 165, 172}, "swapped on 1 of 1 fill-up"},
		{"many lines", "USD", "gal_us", []int64{290, 290, 290, 290, 290, 290, 290}, nil, "(lines 2, 3, 4, 5, 6 and 2 more)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewPriceCheck(tc.currency)
			c.Add(rows(tc.unit, tc.mills...), tc.history)
			got := c.Warning()
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Fatalf("warning = %q, want %q", got, tc.want)
			}
		})
	}
}
