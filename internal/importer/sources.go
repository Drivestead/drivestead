package importer

import (
	"errors"
	"slices"
	"strings"
)

// Fields the importer understands.
const (
	fDate        = "date"
	fVehicle     = "vehicle"
	fOdometer    = "odometer"
	fTrip        = "trip_distance"
	fVolume      = "volume"
	fPrice       = "price_per_unit"
	fTotal       = "total_cost"
	fCost        = "cost"
	fFull        = "full"
	fPartial     = "partial"
	fMissed      = "missed_previous"
	fStation     = "station"
	fGrade       = "fuel_grade"
	fNotes       = "notes"
	fTags        = "tags"
	fDescription = "description"
)

// alias lists normalised header keys (see normKey) for each field, in
// priority order. Adding a source means adding a column map here.
type columnMap map[string][]string

// Fuelly's fuel-up export. Documented import columns:
// https://www.fuelly.com/csv-import ; export header as seen in real files:
// car_name, model, mpg | l/100km, odometer, miles | km, gallons | litres,
// price, city_percentage, fuelup_date, date_added, tags, notes,
// missed_fuelup, partial_fuelup, latitude, longitude, brand.
var fuellyFuel = columnMap{
	fDate:     {"fuelupdate", "date"},
	fVehicle:  {"carname", "vehiclename", "vehicle", "car"},
	fOdometer: {"odometer", "odo"},
	fTrip:     {"miles", "km", "kilometers", "kilometres", "distance", "tripdistance"},
	fVolume:   {"gallons", "litres", "liters", "volume", "quantity"},
	fPrice:    {"price", "priceperunit", "pricepergallon", "priceperlitre", "priceperliter"},
	fTotal:    {"totalcost", "totalprice", "total", "cost"},
	fPartial:  {"partialfuelup", "partial"},
	fMissed:   {"missedfuelup", "missed"},
	fStation:  {"brand", "station"},
	fGrade:    {"fueltype", "fuelgrade", "grade", "octane"},
	fNotes:    {"notes", "note"},
	fTags:     {"tags"},
}

// LubeLogger fuel tab export (Date, Odometer, FuelConsumed, Cost,
// FuelEconomy, IsFillToFull, MissedFuelUp, Notes, Tags, ExtraFields) plus
// the aliases its own CSV importer accepts
// (https://docs.lubelogger.com/Records/Fuel%20Records/). Cost is the total.
var lubeFuel = columnMap{
	fDate:     {"date", "fuelupdate"},
	fOdometer: {"odometer", "odo"},
	fVolume:   {"fuelconsumed", "gallons", "liters", "litres", "consumption", "quantity", "qty"},
	fTotal:    {"cost", "totalcost", "totalprice"},
	fPrice:    {"priceperunit", "unitcost"},
	fFull:     {"isfilltofull", "filledup", "filltofull"},
	fPartial:  {"partialfuelup", "partialtank", "partialfill"},
	fMissed:   {"missedfuelup", "missedfillup", "missedfill"},
	fNotes:    {"notes", "note"},
	fTags:     {"tags"},
}

// LubeLogger service, repair and upgrade tabs share one generic layout.
// These names are not documented by LubeLogger; they follow its record
// model (Date, Odometer, Description, Cost, Notes, Tags) and are matched
// tolerantly, with a preview before anything is saved.
var lubeRecord = columnMap{
	fDate:        {"date"},
	fOdometer:    {"odometer", "odo", "mileage"},
	fDescription: {"description", "desc", "name", "title"},
	fCost:        {"cost", "totalcost", "price"},
	fNotes:       {"notes", "note"},
	fTags:        {"tags"},
}

type mapping struct {
	choosable bool // generic LubeLogger records: the user may pick the type
	kind      Kind
	cols      map[string]int
	note      string
	volUnit   string // unit implied by the headers, if any
	distUnit  string
}

func (m *mapping) get(r Row, field string) string {
	i, ok := m.cols[field]
	if !ok || i >= len(r.Fields) {
		return ""
	}
	return r.Fields[i]
}

func (m *mapping) has(field string) bool { _, ok := m.cols[field]; return ok }

func mapColumns(t *Table, cm columnMap) map[string]int {
	cols := map[string]int{}
	taken := map[int]bool{}
	// Resolve in a fixed field order so a header is claimed by the field
	// that lists it with the highest priority.
	fields := make([]string, 0, len(cm))
	for f := range cm {
		fields = append(fields, f)
	}
	slices.Sort(fields)
	maxRank := 0
	for _, a := range cm {
		maxRank = max(maxRank, len(a))
	}
	for rank := 0; rank < maxRank; rank++ {
		for _, f := range fields {
			if _, done := cols[f]; done || rank >= len(cm[f]) {
				continue
			}
			for i, k := range t.Keys {
				if k == cm[f][rank] && !taken[i] {
					cols[f] = i
					taken[i] = true
					break
				}
			}
		}
	}
	return cols
}

func hasKey(t *Table, keys ...string) bool {
	for _, k := range t.Keys {
		if slices.Contains(keys, k) {
			return true
		}
	}
	return false
}

// detectSource guesses the app from distinctive headers.
func detectSource(tables []*Table) Source {
	for _, t := range tables {
		switch {
		case hasKey(t, "fuelupdate", "carname", "citypercentage", "dateadded"):
			return SourceFuelly
		case hasKey(t, "fuelconsumed", "isfilltofull", "fueleconomy", "extrafields", "description"):
			return SourceLubeLogger
		}
	}
	return ""
}

// classify decides what a CSV holds. choice is the user's answer for this
// file; want is the fallback type for files that don't say.
func classify(src Source, t *Table, choice, want Kind) *mapping {
	if src == SourceFuelly {
		m := &mapping{kind: KindFuel, cols: mapColumns(t, fuellyFuel)}
		if !m.has(fDate) || !m.has(fVolume) {
			m.kind = KindUnsupported
			m.note = "Not a Fuelly fuel-up export: it needs a date and a gallons or liters column."
			return m
		}
		m.volUnit = volumeFromHeader(t.Keys[m.cols[fVolume]])
		if i, ok := m.cols[fTrip]; ok {
			m.distUnit = distanceFromHeader(t.Keys[i])
		}
		if m.distUnit == "" && hasKey(t, "mpg") {
			m.distUnit = DistMi
		}
		if m.distUnit == "" && hasKey(t, "l100km") {
			m.distUnit = DistKm
		}
		return m
	}

	// LubeLogger: fuel has its own layout; everything else is generic.
	if hasKey(t, "fuelconsumed", "isfilltofull", "missedfuelup", "fueleconomy") ||
		(want == KindFuel && hasKey(t, "gallons", "liters", "litres")) {
		m := &mapping{kind: KindFuel, cols: mapColumns(t, lubeFuel)}
		if !m.has(fDate) || !m.has(fVolume) {
			m.kind = KindUnsupported
			m.note = "Fuel file without a date or fuel amount column."
			return m
		}
		m.volUnit = volumeFromHeader(t.Keys[m.cols[fVolume]])
		return m
	}
	// Service, repair and upgrade exports have identical columns, so only
	// the user's choice or the file name can tell them apart. Never guess:
	// treating upgrades as services also floods the service-type list.
	m := &mapping{cols: mapColumns(t, lubeRecord)}
	name := strings.ToLower(t.Name)
	switch {
	case hasKey(t, "partnumber", "partsupplier", "partquantity"):
		m.kind, m.note = KindUnsupported, "Supplies aren't imported."
		return m
	case hasKey(t, "priority", "progress"):
		m.kind, m.note = KindUnsupported, "Planner records aren't imported."
		return m
	case hasKey(t, "initialodometer"):
		m.kind, m.note = KindUnsupported, "Odometer records aren't imported."
		return m
	case !m.has(fDate) || !m.has(fDescription):
		m.kind, m.note = KindUnsupported, "Not a LubeLogger export: no Date and Description columns."
		return m
	}
	m.choosable = true
	switch {
	case choice == KindService || choice == KindRepair || choice == KindUpgrade || choice == KindSkip:
		m.kind = choice
	case strings.Contains(name, "upgrade"):
		m.kind = KindUpgrade
	case strings.Contains(name, "repair"):
		m.kind = KindRepair
	case strings.Contains(name, "service"):
		m.kind = KindService
	case strings.Contains(name, "tax"):
		m.kind, m.note = KindSkip, "Tax records aren't imported."
	case strings.Contains(name, "note"):
		m.kind, m.note = KindSkip, "Notes aren't imported."
	case want == KindService || want == KindRepair || want == KindUpgrade:
		m.kind = want
	default:
		m.kind = KindUnknown
		m.note = "LubeLogger uses the same columns for services, repairs and upgrades. Choose what this file holds."
	}
	return m
}

func volumeFromHeader(k string) string {
	switch k {
	case "gallons":
		return VolUSGal
	case "litres", "liters":
		return VolL
	}
	return ""
}

func distanceFromHeader(k string) string {
	switch k {
	case "miles":
		return DistMi
	case "km", "kilometers", "kilometres":
		return DistKm
	}
	return ""
}

func (m *mapping) num(r Row, field, decimal string) (*float64, error) {
	v, ok, err := ParseNumber(m.get(r, field), decimal)
	if err != nil {
		return nil, errors.New(field + ": " + err.Error())
	}
	if !ok {
		return nil, nil
	}
	if v < 0 {
		return nil, errors.New(field + " is negative")
	}
	return &v, nil
}

func (m *mapping) flag(r Row, field string) (bool, error) {
	b, err := ParseBool(m.get(r, field))
	if err != nil {
		return false, errors.New(field + ": " + err.Error())
	}
	return b, nil
}

func positive(p *float64) *float64 {
	if p == nil || *p <= 0 {
		return nil
	}
	return p
}

func tagsNote(tags string) string {
	if tags = strings.TrimSpace(tags); tags == "" {
		return ""
	}
	return "Tags: " + tags
}

func (m *mapping) fuelRow(file string, r Row, d Detected) (FuelRow, error) {
	fr := FuelRow{File: file, Line: r.Line, DistUnit: d.DistanceUnit, VolumeUnit: d.VolumeUnit}
	var err error
	if fr.Date, err = ParseDate(m.get(r, fDate), d.DateOrder); err != nil {
		return fr, err
	}
	fr.Vehicle = truncate(sanitizeText(m.get(r, fVehicle)), 120)
	if fr.Odometer, err = m.num(r, fOdometer, d.Decimal); err != nil {
		return fr, err
	}
	if fr.Trip, err = m.num(r, fTrip, d.Decimal); err != nil {
		return fr, err
	}
	// A zero reading means "not recorded" in both apps.
	fr.Odometer, fr.Trip = positive(fr.Odometer), positive(fr.Trip)
	vol, err := m.num(r, fVolume, d.Decimal)
	if err != nil {
		return fr, err
	}
	if vol == nil || *vol <= 0 {
		return fr, errors.New("fuel amount is missing or zero")
	}
	fr.Volume = *vol
	if fr.PricePerUnit, err = m.num(r, fPrice, d.Decimal); err != nil {
		return fr, err
	}
	if fr.TotalCost, err = m.num(r, fTotal, d.Decimal); err != nil {
		return fr, err
	}
	fr.PricePerUnit, fr.TotalCost = positive(fr.PricePerUnit), positive(fr.TotalCost)
	if fr.PricePerUnit == nil && fr.TotalCost == nil {
		return fr, errors.New("no price or cost, so the fill-up can't be costed")
	}
	full := true
	switch {
	case m.has(fFull):
		if full, err = m.flag(r, fFull); err != nil {
			return fr, err
		}
	case m.has(fPartial):
		partial, err := m.flag(r, fPartial)
		if err != nil {
			return fr, err
		}
		full = !partial
	}
	fr.Partial = !full
	if fr.Missed, err = m.flag(r, fMissed); err != nil {
		return fr, err
	}
	if fr.Odometer == nil && fr.Trip == nil {
		return fr, errors.New("no odometer reading or trip distance")
	}
	fr.Station = m.get(r, fStation)
	fr.Grade = m.get(r, fGrade)
	fr.Notes = joinNotes(m.get(r, fNotes), tagsNote(m.get(r, fTags)))
	return fr, nil
}

func (m *mapping) recordRow(file string, r Row, d Detected) (RecordRow, error) {
	rr := RecordRow{File: file, Line: r.Line, Kind: m.kind, DistUnit: d.DistanceUnit}
	var err error
	if rr.Date, err = ParseDate(m.get(r, fDate), d.DateOrder); err != nil {
		return rr, err
	}
	if rr.Odometer, err = m.num(r, fOdometer, d.Decimal); err != nil {
		return rr, err
	}
	rr.Odometer = positive(rr.Odometer)
	if rr.Cost, err = m.num(r, fCost, d.Decimal); err != nil {
		return rr, err
	}
	rr.Description = m.get(r, fDescription)
	rr.Notes = joinNotes(m.get(r, fNotes), tagsNote(m.get(r, fTags)))
	if strings.TrimSpace(rr.Description) == "" && strings.TrimSpace(rr.Notes) == "" {
		return rr, errors.New("no description")
	}
	return rr, nil
}
