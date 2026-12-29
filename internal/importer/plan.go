package importer

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Drivestead/drivestead/internal/units"
)

// LitersPerUKGallon is the imperial gallon.
const LitersPerUKGallon = 4.54609

// Text limits, matching the API's validation of the same fields.
const (
	maxStation     = 120
	maxGrade       = 60
	maxFuelNotes   = 2000
	maxServiceType = 80
	maxUpgradeName = 120
	maxRecordNotes = 4000
	maxOdometer    = 10_000_000
)

// Target is the vehicle and user context rows are converted for.
type Target struct {
	OdometerUnit string         // the vehicle's mi | km
	Loc          *time.Location // the user's time zone
	Now          time.Time
}

// PlannedFuel is a fill-up ready to insert.
type PlannedFuel struct {
	File        string
	Line        int
	FilledAt    int64
	Day         string
	Odometer    *int64
	TripTenths  *int64
	VolumeMilli int64
	VolumeUnit  string // gal_us | l
	PriceMills  int64
	Cents       int64
	IsFull      bool
	Missed      bool
	Station     *string
	Grade       *string
	Notes       *string
	Unusual     bool
}

// Key is the dedupe key: same vehicle, day, odometer or trip, and cost.
func (p PlannedFuel) Key() string { return FuelKey(p.Day, p.Odometer, p.TripTenths, p.Cents) }

// FuelKey builds the fill-up dedupe key. Volume is left out on purpose: the
// same receipt entered in gallons in one app and litres in another rounds
// differently, while the money and the odometer match exactly.
func FuelKey(day string, odo, tripTenths *int64, cents int64) string {
	return fmt.Sprintf("fuel|%s|%s|%s|%d", day, i64(odo), i64(tripTenths), cents)
}

// PlannedRecord is a service record or upgrade ready to insert.
type PlannedRecord struct {
	File      string
	Line      int
	Kind      Kind   // service | repair | upgrade
	Date      string // YYYY-MM-DD
	Odometer  *int64
	Name      string // service type name, or upgrade name
	CostCents int64
	HasCost   bool
	Notes     *string
}

// Key is the dedupe key for a record.
func (p PlannedRecord) Key() string {
	return RecordKey(p.Kind, p.Date, p.Odometer, p.Name, p.CostCents)
}

// RecordKey builds the record dedupe key. Service and repair rows both
// become service records, so they share a namespace.
func RecordKey(kind Kind, date string, odo *int64, name string, cents int64) string {
	group := "service"
	if kind == KindUpgrade {
		group = "upgrade"
	}
	return fmt.Sprintf("%s|%s|%s|%s|%d", group, date, i64(odo), strings.ToLower(strings.TrimSpace(name)), cents)
}

func i64(p *int64) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprint(*p)
}

func checkDate(d Date, t Target) (time.Time, error) {
	at := d.In(t.Loc)
	if at.After(t.Now.Add(24 * time.Hour)) {
		return at, errors.New("date is in the future")
	}
	return at, nil
}

func convertDistance(v *float64, from, to string) *float64 {
	if v == nil {
		return nil
	}
	if from == "" {
		return v // the file's unit is unknown: take it as the vehicle's
	}
	c := units.ConvertDistance(*v, from, to)
	return &c
}

// PlanFuel converts fill-ups to one vehicle's units and the storage format.
// The result is sorted by time, then odometer.
func PlanFuel(rows []FuelRow, t Target) ([]PlannedFuel, []RowError) {
	var out []PlannedFuel
	var errs []RowError
	// Exports such as Fuelly's list the newest first. Fill-ups that share a
	// date and have no odometer can only be ordered by their place in the
	// file, so read such a file from the bottom up.
	if n := len(rows); n > 1 && rows[0].Date.In(time.UTC).After(rows[n-1].Date.In(time.UTC)) {
		rows = slices.Clone(rows)
		slices.Reverse(rows)
	}
	for _, r := range rows {
		p, err := planFuel(r, t)
		if err != nil {
			errs = append(errs, RowError{File: r.File, Line: r.Line, Msg: err.Error()})
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].FilledAt != out[j].FilledAt {
			return out[i].FilledAt < out[j].FilledAt
		}
		return i64v(out[i].Odometer) < i64v(out[j].Odometer)
	})
	return out, errs
}

func i64v(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

func planFuel(r FuelRow, t Target) (PlannedFuel, error) {
	p := PlannedFuel{File: r.File, Line: r.Line, IsFull: !r.Partial, Missed: r.Missed, Unusual: r.Unusual}
	at, err := checkDate(r.Date, t)
	if err != nil {
		return p, err
	}
	p.FilledAt = at.Unix()
	p.Day = at.Format(time.DateOnly)

	if odo := convertDistance(r.Odometer, r.DistUnit, t.OdometerUnit); odo != nil {
		n := int64(math.Round(*odo))
		if n < 0 || n > maxOdometer {
			return p, errors.New("odometer reading is out of range")
		}
		p.Odometer = &n
	}
	if trip := convertDistance(r.Trip, r.DistUnit, t.OdometerUnit); trip != nil {
		n := int64(math.Round(*trip * 10))
		if n <= 0 || n > 100_000 {
			return p, errors.New("trip distance must be between 0.1 and 10,000")
		}
		p.TripTenths = &n
	}
	if p.Odometer == nil && p.TripTenths == nil {
		return p, errors.New("no odometer reading or trip distance")
	}

	vol, price, total := r.Volume, r.PricePerUnit, r.TotalCost
	switch r.VolumeUnit {
	case VolUKGal:
		// Work out the total in the file's own units first, then derive the
		// per-litre price from it, so the amount paid survives conversion.
		if total == nil && price != nil {
			t := vol * *price
			total = &t
		}
		vol *= LitersPerUKGallon
		p.VolumeUnit = units.Liters
	case VolL:
		p.VolumeUnit = units.Liters
	default:
		p.VolumeUnit = units.USGallons
	}
	volMilli := int64(math.Round(vol * 1000))
	var priceMills, cents int64
	// Prefer the recorded total: it is what was actually paid. Derive the
	// unit price from it instead of risking a rounding mismatch.
	if total != nil {
		cents = int64(math.Round(*total * 100))
	} else if price != nil {
		priceMills = int64(math.Round(*price * 1000))
	}
	volMilli, priceMills, cents, err = units.ResolveFuel(volMilli, priceMills, cents)
	if err != nil {
		return p, err
	}
	p.VolumeMilli, p.PriceMills, p.Cents = volMilli, priceMills, cents
	p.Station = Text(r.Station, maxStation)
	p.Grade = Text(r.Grade, maxGrade)
	p.Notes = Text(r.Notes, maxFuelNotes)
	return p, nil
}

// PlanRecords converts service, repair and upgrade rows for one vehicle.
func PlanRecords(rows []RecordRow, t Target) ([]PlannedRecord, []RowError) {
	var out []PlannedRecord
	var errs []RowError
	for _, r := range rows {
		p, err := planRecord(r, t)
		if err != nil {
			errs = append(errs, RowError{File: r.File, Line: r.Line, Msg: err.Error()})
			continue
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out, errs
}

func planRecord(r RecordRow, t Target) (PlannedRecord, error) {
	p := PlannedRecord{File: r.File, Line: r.Line, Kind: r.Kind}
	if _, err := checkDate(r.Date, t); err != nil {
		return p, err
	}
	p.Date = r.Date.String()
	if odo := convertDistance(r.Odometer, r.DistUnit, t.OdometerUnit); odo != nil {
		n := int64(math.Round(*odo))
		if n < 0 || n > maxOdometer {
			return p, errors.New("odometer reading is out of range")
		}
		p.Odometer = &n
	}
	if r.Cost != nil {
		c := int64(math.Round(*r.Cost * 100))
		if c < 0 || c > units.MaxCostCents {
			return p, errors.New("cost is out of range")
		}
		p.CostCents, p.HasCost = c, true
	}
	limit := maxServiceType
	fallback := "Imported service"
	switch r.Kind {
	case KindUpgrade:
		limit, fallback = maxUpgradeName, "Imported upgrade"
	case KindRepair:
		fallback = "Imported repair"
	}
	desc := sanitizeText(strings.ReplaceAll(r.Description, "\n", " "))
	notes := r.Notes
	switch {
	case desc == "":
		desc = fallback
	case utf8.RuneCountInString(desc) > limit:
		// Keep the full text in the notes rather than lose it.
		notes = joinNotes(desc, notes)
		desc = strings.TrimSpace(truncate(desc, limit-1)) + "…"
	}
	p.Name = desc
	p.Notes = Text(notes, maxRecordNotes)
	return p, nil
}
