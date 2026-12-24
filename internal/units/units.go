// Package units holds unit conversions and integer money math.
//
// Storage conventions:
//   - money: integer cents; fuel unit price: integer mills (1/1000 of a currency unit)
//   - fuel volume: integer thousandths ("milli") of the unit it was entered in
//   - odometer: integer, in the vehicle's own odometer unit
package units

import (
	"errors"
	"math"
)

const (
	LitersPerUSGallon = 3.785411784
	KmPerMile         = 1.609344
)

// Distance units.
const (
	Miles      = "mi"
	Kilometers = "km"
)

// Volume units.
const (
	USGallons = "gal_us"
	Liters    = "l"
)

// Economy units.
const (
	MPGUS     = "mpg_us"
	LPer100Km = "l_100km"
	KmPerL    = "km_l"
)

func ValidDistance(u string) bool { return u == Miles || u == Kilometers }
func ValidVolume(u string) bool   { return u == USGallons || u == Liters }
func ValidEconomy(u string) bool  { return u == MPGUS || u == LPer100Km || u == KmPerL }

// ToKm converts a distance in unit u to kilometres.
func ToKm(d float64, u string) float64 {
	if u == Miles {
		return d * KmPerMile
	}
	return d
}

// FromKm converts kilometres to unit u.
func FromKm(km float64, u string) float64 {
	if u == Miles {
		return km / KmPerMile
	}
	return km
}

// ConvertDistance converts between distance units.
func ConvertDistance(d float64, from, to string) float64 {
	if from == to {
		return d
	}
	return FromKm(ToKm(d, from), to)
}

// MilliToLiters converts a stored volume (thousandths of unit) to litres.
func MilliToLiters(milli int64, u string) float64 {
	v := float64(milli) / 1000
	if u == USGallons {
		return v * LitersPerUSGallon
	}
	return v
}

// LitersTo converts litres to the given volume unit.
func LitersTo(l float64, u string) float64 {
	if u == USGallons {
		return l / LitersPerUSGallon
	}
	return l
}

// Economy converts a distance (km) and volume (litres) to the requested economy unit.
// It returns false if the inputs can't produce a meaningful figure.
func Economy(km, liters float64, unit string) (float64, bool) {
	if km <= 0 || liters <= 0 || math.IsNaN(km) || math.IsNaN(liters) {
		return 0, false
	}
	switch unit {
	case MPGUS:
		return (km / KmPerMile) / (liters / LitersPerUSGallon), true
	case LPer100Km:
		return liters / km * 100, true
	case KmPerL:
		return km / liters, true
	}
	return 0, false
}

// divRoundHalfUp returns round(a / b) with halves rounded away from zero, for a >= 0, b > 0.
func divRoundHalfUp(a, b int64) int64 {
	return (a + b/2) / b
}

// FuelTotalCents computes total cost from volume (milli-units) and price (mills per unit).
//
//	cents = volume/1000 * price/1000 * 100 = volume*price/10000
func FuelTotalCents(volumeMilli, priceMills int64) int64 {
	return divRoundHalfUp(volumeMilli*priceMills, 10000)
}

// FuelPriceMills derives unit price (mills) from total cost and volume.
func FuelPriceMills(totalCents, volumeMilli int64) int64 {
	return divRoundHalfUp(totalCents*10000, volumeMilli)
}

// FuelVolumeMilli derives volume (milli-units) from total cost and unit price.
func FuelVolumeMilli(totalCents, priceMills int64) int64 {
	return divRoundHalfUp(totalCents*10000, priceMills)
}

// FuelTolerance is how far (in cents) an entered total may differ from
// volume x price and still be kept as entered. Pumps compute the total from
// an unrounded volume, so a small difference is normal.
const FuelTolerance = 2

// priceWasShortened reports whether a price typed to whole cents can stand for
// implied, the price that volume and total work out to (both in mills). Pumps
// price to a tenth of a cent, so "3.47" covers a price rounded or cut to two
// decimals: 3.465 up to 3.480.
func priceWasShortened(priceMills, implied int64) bool {
	d := implied - priceMills
	return priceMills%10 == 0 && d >= -5 && d <= 10
}

// Upper bounds keep integer math far away from overflow and catch typos.
const (
	MaxVolumeMilli = 2_000_000     // 2000 units per fill-up
	MaxPriceMills  = 100_000       // 100.000 per unit
	MaxCostCents   = 10_000_000_00 // 10 million
)

// ErrFuelMismatch is returned, together with the values as given, when all
// three are present and rounding can't explain the difference. The caller may
// ask for confirmation and save them anyway.
var ErrFuelMismatch = errors.New("total cost does not match volume x price")

// ResolveFuel takes any two (or all three) of volume, price and total and
// returns all three. Zero means "not provided". The total is never changed
// once given. When all three differ only by rounding, the price is worked out
// again from the total.
func ResolveFuel(volumeMilli, priceMills, totalCents int64) (int64, int64, int64, error) {
	if volumeMilli < 0 || priceMills < 0 || totalCents < 0 {
		return 0, 0, 0, errors.New("values must not be negative")
	}
	if volumeMilli > MaxVolumeMilli || priceMills > MaxPriceMills || totalCents > MaxCostCents {
		return 0, 0, 0, errors.New("value out of range")
	}
	n := 0
	for _, v := range []int64{volumeMilli, priceMills, totalCents} {
		if v > 0 {
			n++
		}
	}
	if n < 2 {
		return 0, 0, 0, errors.New("enter at least two of volume, price per unit and total cost")
	}
	switch {
	case n == 3:
		calc := FuelTotalCents(volumeMilli, priceMills)
		if d := calc - totalCents; d <= FuelTolerance && d >= -FuelTolerance {
			break
		}
		// A price that was itself worked out from this total and volume
		// (large fills can then be several cents off) or typed short.
		implied := FuelPriceMills(totalCents, volumeMilli)
		if implied != priceMills && !priceWasShortened(priceMills, implied) {
			return volumeMilli, priceMills, totalCents, ErrFuelMismatch
		}
		priceMills = implied
	case totalCents == 0:
		totalCents = FuelTotalCents(volumeMilli, priceMills)
	case priceMills == 0:
		priceMills = FuelPriceMills(totalCents, volumeMilli)
	case volumeMilli == 0:
		volumeMilli = FuelVolumeMilli(totalCents, priceMills)
	}
	if volumeMilli <= 0 || priceMills <= 0 {
		return 0, 0, 0, errors.New("computed value is zero; check the numbers")
	}
	return volumeMilli, priceMills, totalCents, nil
}
