// Package importer reads fuel and maintenance exports from other apps
// (Fuelly, LubeLogger) and turns them into Drivestead records.
//
// The flow is: Open (split an upload into CSV documents, zip-safe) ->
// Parse (map columns, detect date and number formats, parse rows into
// unit-neutral rows) -> Plan* (convert to one vehicle's units and to the
// integer storage representation, with a dedupe key per row).
//
// Nothing here touches the database, so every step is unit-testable and a
// new source only needs a column map (see sources.go).
package importer

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// Source names an app that produced the export.
type Source string

const (
	SourceAuto       Source = "auto"
	SourceFuelly     Source = "fuelly"
	SourceLubeLogger Source = "lubelogger"
)

// Kind is the record type a CSV holds.
type Kind string

const (
	KindAuto        Kind = "auto"
	KindFuel        Kind = "fuel"
	KindService     Kind = "service"
	KindRepair      Kind = "repair"
	KindUpgrade     Kind = "upgrade"
	KindUnsupported Kind = "unsupported"
	KindUnknown     Kind = "unknown" // could be service, repair or upgrade: the user has to say
	KindSkip        Kind = "skip"    // the user chose not to import this file
)

// Volume units as they may appear in a file. gal_uk is converted to litres.
const (
	VolAuto  = "auto"
	VolUSGal = "gal_us"
	VolUKGal = "gal_uk"
	VolL     = "l"
)

// Distance units.
const (
	DistAuto = "auto"
	DistMi   = "mi"
	DistKm   = "km"
)

// Options are the user's choices from the preview screen. "auto" (or empty)
// lets the importer decide.
type Options struct {
	Source Source `json:"source"`
	Kind   Kind   `json:"kind"` // record type for a CSV that doesn't say (LubeLogger generic records)
	// FileKinds is the user's choice per file name: service | repair |
	// upgrade | skip. It wins over anything detected.
	FileKinds    map[string]Kind `json:"file_kinds"`
	DateOrder    string          `json:"date_order"`    // auto | mdy | dmy
	Decimal      string          `json:"decimal"`       // auto | dot | comma
	VolumeUnit   string          `json:"volume_unit"`   // auto | gal_us | gal_uk | l
	DistanceUnit string          `json:"distance_unit"` // auto | mi | km
	// ColumnMap is the user's column matching for the "csv" source: file
	// name -> field name -> header.
	ColumnMap map[string]map[string]string `json:"column_map"`
}

// Defaults supply "auto" fallbacks that come from the user's preferences.
type Defaults struct {
	VolumeUnit string // gal_us | l
}

// FuelRow is one fill-up as read from a file, before unit conversion.
type FuelRow struct {
	File         string
	Line         int
	Vehicle      string // vehicle name column, if the file has one
	Date         Date
	Odometer     *float64
	Trip         *float64
	DistUnit     string // mi | km
	Volume       float64
	VolumeUnit   string // gal_us | gal_uk | l
	PricePerUnit *float64
	TotalCost    *float64
	Partial      bool
	Missed       bool
	Station      string
	Grade        string
	Notes        string
	Unusual      bool
}

// RecordRow is one service, repair or upgrade record.
type RecordRow struct {
	File        string
	Line        int
	Kind        Kind
	Vehicle     string
	Date        Date
	Odometer    *float64
	DistUnit    string
	Description string
	Cost        *float64
	Notes       string
}

// RowError is a row that couldn't be read.
type RowError struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Msg  string `json:"message"`
}

// FileReport describes how one CSV was understood.
type FileReport struct {
	Name     string      `json:"name"`
	Kind     Kind        `json:"kind"`
	Rows     int         `json:"rows"`
	Columns  []ColumnUse `json:"columns"`  // headers we read, in file order
	Unmapped []string    `json:"unmapped"` // headers we ignore
	Note     string      `json:"note,omitempty"`
	// Choosable marks a LubeLogger record file, whose columns are the same
	// for every tab, so the user can say or correct what it holds.
	Choosable bool `json:"choosable"`
}

// ColumnUse pairs a header in the file with the field it fills.
type ColumnUse struct {
	Header string `json:"header"`
	Field  string `json:"field"`
}

// Detected reports the formats the importer settled on.
type Detected struct {
	Source        Source `json:"source"`
	DateOrder     string `json:"date_order"`
	DateAmbiguous bool   `json:"date_ambiguous"`
	Decimal       string `json:"decimal"`
	VolumeUnit    string `json:"volume_unit"`
	DistanceUnit  string `json:"distance_unit"`
}

// Parsed is the result of reading every file in an upload.
type Parsed struct {
	Detected Detected     `json:"detected"`
	Files    []FileReport `json:"files"`
	Vehicles []string     `json:"vehicles"` // distinct vehicle names found in the files
	Fuel     []FuelRow    `json:"-"`
	Records  []RecordRow  `json:"-"`
	Errors   []RowError   `json:"errors"`
	Warnings []string     `json:"warnings"`
}

// Parse reads the CSV documents of one upload.
func Parse(files []File, opt Options, def Defaults) (*Parsed, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("no files to import")
	}
	p := &Parsed{}
	var tables []*Table
	rows := 0
	for _, f := range files {
		t, err := ReadCSV(f)
		if err != nil {
			return nil, err
		}
		if rows += len(t.Rows); rows > MaxTotalRows {
			return nil, fmt.Errorf("more than %d rows in one upload; import the files separately", MaxTotalRows)
		}
		tables = append(tables, t)
	}

	src := opt.Source
	if src == "" || src == SourceAuto {
		src = detectSource(tables)
	}
	if src != SourceFuelly && src != SourceLubeLogger {
		return nil, fmt.Errorf("can't tell which app made this file; choose Fuelly or LubeLogger")
	}
	p.Detected.Source = src

	// Classify each table and map its columns.
	mapped := make([]*mapping, len(tables))
	for i, t := range tables {
		m := classify(src, t, opt.FileKinds[t.Name], opt.Kind)
		mapped[i] = m
		rep := FileReport{Name: t.Name, Kind: m.kind, Rows: len(t.Rows), Columns: []ColumnUse{}, Note: m.note, Choosable: m.choosable}
		field := map[int]string{}
		for f, idx := range m.cols {
			field[idx] = f
		}
		for i, h := range t.Header {
			switch {
			case field[i] != "":
				rep.Columns = append(rep.Columns, ColumnUse{Header: h, Field: field[i]})
			case h != "":
				rep.Unmapped = append(rep.Unmapped, truncate(h, 60))
			}
		}
		p.Files = append(p.Files, rep)
	}

	// Detect formats across all files together: one export uses one locale.
	var dates, nums []string
	for i, t := range tables {
		m := mapped[i]
		if !m.kind.importable() {
			continue
		}
		for _, r := range t.Rows {
			dates = append(dates, m.get(r, fDate))
			for _, f := range []string{fOdometer, fTrip, fVolume, fPrice, fTotal, fCost} {
				if v := m.get(r, f); v != "" {
					nums = append(nums, v)
				}
			}
		}
	}
	p.Detected.DateOrder = opt.DateOrder
	if p.Detected.DateOrder != OrderMDY && p.Detected.DateOrder != OrderDMY {
		p.Detected.DateOrder, p.Detected.DateAmbiguous = DetectDateOrder(dates)
	}
	p.Detected.Decimal = opt.Decimal
	if p.Detected.Decimal != DecimalDot && p.Detected.Decimal != DecimalComma {
		p.Detected.Decimal = DetectDecimal(nums)
	}

	// Units: an explicit choice wins, then what the headers say, then the
	// user's preferences.
	p.Detected.VolumeUnit = pick(opt.VolumeUnit, []string{VolUSGal, VolUKGal, VolL}, headerVolume(mapped), def.VolumeUnit)
	// Odometer readings come from the car itself, so when the file doesn't
	// say and the user didn't choose, assume the vehicle's own unit (empty
	// here means "no conversion") rather than the user's display preference.
	p.Detected.DistanceUnit = pick(opt.DistanceUnit, []string{DistMi, DistKm}, headerDistance(mapped), "")
	if p.Detected.DateAmbiguous {
		p.Warnings = append(p.Warnings, "Every date in the file could be read as month/day or day/month. "+
			"Month/day is assumed; change it if that's wrong.")
	}

	vehicles := map[string]bool{}
	for i, t := range tables {
		m := mapped[i]
		switch m.kind {
		case KindUnsupported, KindUnknown, KindSkip:
			continue
		case KindFuel:
			for _, r := range t.Rows {
				fr, err := m.fuelRow(t.Name, r, p.Detected)
				if err != nil {
					p.Errors = append(p.Errors, RowError{File: t.Name, Line: r.Line, Msg: err.Error()})
					continue
				}
				if fr.Vehicle != "" {
					vehicles[fr.Vehicle] = true
				}
				p.Fuel = append(p.Fuel, fr)
			}
		default:
			for _, r := range t.Rows {
				rr, err := m.recordRow(t.Name, r, p.Detected)
				if err != nil {
					p.Errors = append(p.Errors, RowError{File: t.Name, Line: r.Line, Msg: err.Error()})
					continue
				}
				if rr.Vehicle != "" {
					vehicles[rr.Vehicle] = true
				}
				p.Records = append(p.Records, rr)
			}
		}
	}
	if src == SourceFuelly {
		if n, day := outOfSequence(p.Records); n > 0 {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%d service rows have odometer readings that don't follow their dates "+
				"(for example on %s), as happens when history is typed in later. They are imported as written.", n, day))
		}
	}
	for v := range vehicles {
		p.Vehicles = append(p.Vehicles, v)
	}
	sort.Strings(p.Vehicles)
	if len(p.Fuel) == 0 && len(p.Records) == 0 && len(p.Errors) == 0 && len(p.NeedsKind()) == 0 {
		p.Warnings = append(p.Warnings, "No importable rows were found.")
	}
	return p, nil
}

// outOfSequence counts records whose odometer is higher than one dated later,
// or that share a date with a different reading, per vehicle. It also returns
// the date with the most of them.
func outOfSequence(rows []RecordRow) (n int, day string) {
	sorted := make([]RecordRow, 0, len(rows))
	for _, r := range rows {
		if r.Odometer != nil {
			sorted = append(sorted, r)
		}
	}
	// Newest first, so the lowest reading dated later is known on the way.
	slices.SortStableFunc(sorted, func(a, b RecordRow) int {
		return cmp.Or(cmp.Compare(a.Vehicle, b.Vehicle), cmp.Compare(b.Date.String(), a.Date.String()))
	})
	perDay := map[string]int{}
	var lowestLater float64
	for i := 0; i < len(sorted); {
		j, lo, hi := i, *sorted[i].Odometer, *sorted[i].Odometer
		for ; j < len(sorted) && sorted[j].Vehicle == sorted[i].Vehicle && sorted[j].Date.String() == sorted[i].Date.String(); j++ {
			lo, hi = min(lo, *sorted[j].Odometer), max(hi, *sorted[j].Odometer)
		}
		if i == 0 || sorted[i-1].Vehicle != sorted[i].Vehicle {
			lowestLater = math.MaxFloat64
		}
		for _, r := range sorted[i:j] {
			if lo != hi || *r.Odometer > lowestLater {
				n++
				d := r.Date.String()
				perDay[d]++
				if perDay[d] > perDay[day] {
					day = d
				}
			}
		}
		lowestLater = min(lowestLater, lo)
		i = j
	}
	return n, day
}

func (k Kind) importable() bool {
	return k == KindFuel || k == KindService || k == KindRepair || k == KindUpgrade
}

// NeedsKind lists the files whose record type the user still has to choose.
func (p *Parsed) NeedsKind() []string {
	var out []string
	for _, f := range p.Files {
		if f.Kind == KindUnknown {
			out = append(out, f.Name)
		}
	}
	return out
}

func pick(explicit string, allowed []string, fromHeader, fallback string) string {
	if slices.Contains(allowed, explicit) {
		return explicit
	}
	if fromHeader != "" {
		return fromHeader
	}
	return fallback
}

func headerVolume(ms []*mapping) string {
	for _, m := range ms {
		if m.volUnit != "" {
			return m.volUnit
		}
	}
	return ""
}

func headerDistance(ms []*mapping) string {
	for _, m := range ms {
		if m.distUnit != "" {
			return m.distUnit
		}
	}
	return ""
}

func joinNotes(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}
