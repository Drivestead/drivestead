package units

import (
	"errors"
	"math"
	"testing"
)

func TestResolveFuel(t *testing.T) {
	tests := []struct {
		name                string
		vol, price, total   int64
		wantV, wantP, wantT int64
		wantErr             bool
	}{
		{"volume and price", 12_345, 3_499, 0, 12_345, 3_499, 4320, false}, // 12.345 x 3.499 = 43.195
		{"volume and total", 10_000, 0, 3500, 10_000, 3_500, 3500, false},
		{"price and total", 0, 3_500, 3500, 10_000, 3_500, 3500, false},
		{"all three agree", 10_000, 3_500, 3500, 10_000, 3_500, 3500, false},
		{"all three within tolerance", 10_000, 3_500, 3502, 10_000, 3_500, 3502, false},
		{"all three disagree", 10_000, 3_500, 3600, 0, 0, 0, true},
		{"only one value", 10_000, 0, 0, 0, 0, 0, true},
		{"negative", -1, 3_500, 3500, 0, 0, 0, true},
		{"volume too large", MaxVolumeMilli + 1, 1000, 0, 0, 0, 0, true},
		{"price too large", 1000, MaxPriceMills + 1, 0, 0, 0, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, p, tot, err := ResolveFuel(tc.vol, tc.price, tc.total)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %d %d %d", v, p, tot)
				}
				return
			}
			if err != nil || v != tc.wantV || p != tc.wantP || tot != tc.wantT {
				t.Fatalf("got %d %d %d %v, want %d %d %d", v, p, tot, err, tc.wantV, tc.wantP, tc.wantT)
			}
		})
	}
	if _, _, _, err := ResolveFuel(10_000, 3_500, 3600); !errors.Is(err, ErrFuelMismatch) {
		t.Fatalf("mismatch should wrap ErrFuelMismatch: %v", err)
	}
}

func TestEconomyConversions(t *testing.T) {
	// 300 miles on 10 US gallons = 30 MPG
	km := ToKm(300, Miles)
	l := 10 * LitersPerUSGallon
	if e, _ := Economy(km, l, MPGUS); math.Abs(e-30) > 1e-9 {
		t.Fatalf("mpg = %v", e)
	}
	// 30 MPG US is about 7.84 L/100km
	if e, _ := Economy(km, l, LPer100Km); math.Abs(e-7.8405) > 0.001 {
		t.Fatalf("l/100km = %v", e)
	}
	if _, ok := Economy(0, l, MPGUS); ok {
		t.Fatal("zero distance must not produce economy")
	}
	if _, ok := Economy(km, 0, MPGUS); ok {
		t.Fatal("zero volume must not produce economy")
	}
	if _, ok := Economy(km, l, "furlongs"); ok {
		t.Fatal("unknown unit")
	}
	if got := ConvertDistance(100, Kilometers, Miles); math.Abs(got-62.1371) > 0.001 {
		t.Fatalf("km->mi = %v", got)
	}
	if got := MilliToLiters(1000, USGallons); math.Abs(got-LitersPerUSGallon) > 1e-9 {
		t.Fatalf("gal->l = %v", got)
	}
}

func TestResolveFuelRounding(t *testing.T) {
	for _, tc := range []struct {
		name              string
		vol, price, total int64
		wantPrice         int64
		mismatch          bool
	}{
		{"pump rounding keeps the price", 10_000, 3_499, 3_500, 3_499, false},
		{"price typed to cents, rounded up price", 20_000, 3_470, 6_958, 3_479, false},
		{"price typed to cents, rounded down total", 20_000, 3_500, 6_990, 3_495, false},
		{"price derived from total on a large fill", 150_337, 1_334, 20_050, 1_334, false},
		{"beyond a cent", 20_000, 3_470, 6_962, 3_470, true},
		{"three decimals are exact", 20_000, 3_471, 6_958, 3_471, true},
		{"typo", 10_000, 3_500, 35_000, 3_500, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, p, tot, err := ResolveFuel(tc.vol, tc.price, tc.total)
			if errors.Is(err, ErrFuelMismatch) != tc.mismatch || (err != nil && !tc.mismatch) {
				t.Fatalf("err = %v", err)
			}
			want := tc.wantPrice
			if tc.mismatch {
				want = tc.price
			}
			if v != tc.vol || p != want || tot != tc.total {
				t.Fatalf("got %d %d %d, want price %d", v, p, tot, want)
			}
		})
	}
}
