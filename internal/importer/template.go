package importer

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"fmt"
	"slices"
	"strings"

	"github.com/Drivestead/drivestead/internal/brand"
)

// Drivestead's own CSV layout: the downloadable template, the CSV exports and
// any other CSV whose columns the user matches by hand. Sheets is the one
// definition of it; the template, the column guide in docs/IMPORT.md and the
// importer all come from it.

const (
	// SourceDrivestead is the template or a Drivestead export.
	SourceDrivestead Source = "drivestead"
	// SourceCSV is any other CSV, with columns matched by the user.
	SourceCSV Source = "csv"
)

// Kinds only the Drivestead layout has.
const (
	KindVehicle  Kind = "vehicle"
	KindExpense  Kind = "expense"
	KindReminder Kind = "reminder"
	KindWarranty Kind = "warranty"
)

// ExampleMark starts the first filled cell of a template's example row. Rows
// that start with it are ignored.
const ExampleMark = "EXAMPLE"

// Field is one column.
type Field struct {
	Name     string   `json:"name"` // the template and export header
	Aliases  []string `json:"-"`    // other headers that mean the same
	Label    string   `json:"label"`
	Required bool     `json:"required"`
	Help     string   `json:"help"`
	Example  string   `json:"example"`
}

// Sheet is one CSV of the template.
type Sheet struct {
	Kind   Kind    `json:"kind"`
	File   string  `json:"file"`
	Title  string  `json:"title"`
	About  string  `json:"about"`
	Fields []Field `json:"fields"`
}

const (
	helpDate    = "A date, best as YYYY-MM-DD."
	helpOdo     = "Whole number, in the vehicle's odometer unit."
	helpMoney   = "A number without a currency sign, such as 45.20."
	helpYesNo   = "yes or no (true and false work too). Blank means "
	helpVehicle = "Year, make and model (such as 2019 Sample Pickup), or the plate or VIN. " +
		"Blank means the vehicle you choose on the import screen."
	helpNotes = "Free text."
)

var vehicleColumn = Field{Name: "vehicle", Label: "Vehicle", Help: helpVehicle, Example: "2019 Sample Pickup"}

func text(name, label, help, example string, aliases ...string) Field {
	return Field{Name: name, Label: label, Help: help, Example: example, Aliases: aliases}
}

func required(f Field) Field { f.Required = true; return f }

// Sheets lists the template's files in the order they are imported.
var Sheets = []Sheet{
	{KindVehicle, "vehicles.csv", "Vehicles", "Vehicles to add. One you already have (same VIN, or same year, make, model and plate) is skipped.", []Field{
		text("year", "Year", "Four digits.", "2019"),
		required(text("make", "Make", "Up to 60 characters.", ExampleMark+" (delete this row)")),
		required(text("model", "Model", "Up to 60 characters.", "Pickup")),
		text("trim", "Trim", "Up to 60 characters.", "XL"),
		text("vin", "VIN", "Up to 17 characters.", ""),
		text("plate", "License plate", "Up to 20 characters.", "ABC123"),
		text("odometer_unit", "Odometer unit", "mi or km. Blank means your distance setting.", "mi"),
		text("purchase_date", "Purchase date", helpDate, "2019-03-15"),
		text("purchase_price", "Purchase price", helpMoney, "28500.00"),
		text("purchase_odometer", "Odometer at purchase", helpOdo, "12"),
		text("archived", "Archived", helpYesNo+"no.", "no"),
		text("notes", "Notes", helpNotes, ""),
	}},
	{KindFuel, "fuel.csv", "Fill-ups", "Each row needs an odometer or a trip distance, and at least two of volume, price per unit and total cost.", []Field{
		vehicleColumn,
		required(text("date", "Date", "A date, best as YYYY-MM-DD, with an optional time (YYYY-MM-DD 17:30).", "2026-03-14", "filled_at_utc", "filled_at")),
		text("odometer", "Odometer", helpOdo, "42150"),
		text("trip_distance", "Trip distance", "Distance since the last fill-up.", "312.4"),
		required(text("volume", "Volume", "Amount of fuel.", "14.2")),
		text("volume_unit", "Volume unit", "gal_us, gal_uk or l. Blank means your volume setting, or what you choose on the import screen.", "gal_us"),
		text("price_per_unit", "Price per gallon or liter", helpMoney, "3.259"),
		text("total_cost", "Total cost", helpMoney, "46.28"),
		text("full", "Filled the tank", helpYesNo+"yes.", "yes", "full_tank"),
		text("missed_previous", "Missed the previous fill-up", helpYesNo+"no.", "no"),
		text("station", "Station", "Up to 120 characters.", "Main Street Fuel"),
		text("fuel_grade", "Fuel grade", "Up to 60 characters.", "87"),
		text("notes", "Notes", helpNotes, ""),
		text("unusual_tank", "Unusual tank", helpYesNo+"no. Leaves the tank out of the fuel economy drop alert.", "no"),
	}},
	{KindService, "services.csv", "Service records", "Maintenance and repairs.", []Field{
		vehicleColumn,
		required(text("date", "Date", helpDate, "2026-02-01", "service_date")),
		required(text("type", "Service type", "Up to 80 characters. New types are added.", "Oil & filter change", "service_type")),
		text("odometer", "Odometer", helpOdo, "41200"),
		text("performed_by", "Done by", "diy or shop. Blank means what you choose on the import screen.", "shop"),
		text("shop", "Shop", "Up to 120 characters.", "Corner Garage"),
		text("cost", "Cost", helpMoney, "89.95"),
		text("parts", "Parts", "Parts separated by semicolons, each like 2x Name (Brand) #PartNumber.", "Oil filter (Acme) #OF-1"),
		text("notes", "Notes", helpNotes, ""),
		text("repair", "Repair", helpYesNo+"no, which is maintenance.", "no"),
	}},
	{KindUpgrade, "upgrades.csv", "Upgrades", "Upgrades and modifications.", []Field{
		vehicleColumn,
		text("category", "Category", "Up to 60 characters. Blank means Imported.", "Accessories"),
		required(text("name", "Name", "Up to 120 characters.", "Bed liner")),
		text("brand", "Brand", "Up to 80 characters.", "Acme"),
		text("part_number", "Part number", "Up to 80 characters.", "BL-200"),
		text("cost", "Cost", helpMoney, "199.00"),
		text("status", "Status", "planned, installed or removed. Blank means installed.", "installed"),
		text("install_date", "Installed on", helpDate, "2025-11-20", "date"),
		text("install_odometer", "Odometer at install", helpOdo, "38900"),
		text("removed_date", "Removed on", helpDate, ""),
		text("removed_odometer", "Odometer at removal", helpOdo, ""),
		text("notes", "Notes", helpNotes, ""),
	}},
	{KindExpense, "expenses.csv", "Other expenses", "Insurance, registration, tolls and other costs. Repeating costs come in as single entries.", []Field{
		vehicleColumn,
		required(text("date", "Date", helpDate, "2026-01-05")),
		required(text("category", "Category", "Up to 80 characters. New categories are added, private to you.", "Insurance")),
		required(text("amount", "Amount", helpMoney, "612.00")),
		text("odometer", "Odometer", helpOdo, ""),
		text("vendor", "Paid to", "Up to 120 characters.", "Sample Mutual"),
		text("notes", "Notes", helpNotes, ""),
	}},
	{KindReminder, "scheduled_services.csv", "Scheduled services", "Services that come due by mileage, date or both.", []Field{
		vehicleColumn,
		required(text("title", "Title", "Up to 120 characters.", "Tire rotation")),
		text("due_mode", "Due by", "distance, date or either. Blank means worked out from the two columns below.", "either"),
		text("due_odometer", "Due at odometer", helpOdo, "47000"),
		text("due_date", "Due on", helpDate, "2026-09-01"),
		text("interval_distance", "Repeat every (distance)", "Whole number, in the vehicle's odometer unit.", "5000"),
		text("interval_months", "Repeat every (months)", "1 to 240.", "6"),
		text("completed", "Done", helpYesNo+"no.", "no"),
		text("notes", "Notes", helpNotes, ""),
	}},
	{KindWarranty, "warranties.csv", "Warranties", "Warranties on a whole vehicle. Add a warranty on a single service or upgrade from that record.", []Field{
		vehicleColumn,
		required(text("name", "Name", "Up to 120 characters.", "Powertrain")),
		text("covers", "Covers", "Blank or Whole vehicle. Other values are skipped.", "Whole vehicle"),
		text("end_date", "Ends on", helpDate+" A warranty needs an end date, an end mileage or both.", "2029-03-15"),
		text("end_odometer", "Ends at odometer", helpOdo, "60000"),
		text("notes", "Notes", helpNotes, ""),
	}},
}

// SheetFor returns the definition of a kind, or nil.
func SheetFor(k Kind) *Sheet {
	for i := range Sheets {
		if Sheets[i].Kind == k {
			return &Sheets[i]
		}
	}
	return nil
}

// TemplateCSV is one template file: the headers and an example row.
func TemplateCSV(s Sheet) []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	head := make([]string, len(s.Fields))
	row := make([]string, len(s.Fields))
	for i, f := range s.Fields {
		head[i], row[i] = f.Name, f.Example
	}
	// The mark goes in the first column, except for vehicles, whose first
	// column is a number: there the make carries it.
	if s.Kind != KindVehicle {
		row[0] = ExampleMark + " (delete this row)"
	}
	_ = w.Write(head)
	_ = w.Write(row)
	w.Flush()
	return b.Bytes()
}

// TemplateZip holds every template file and a short note.
func TemplateZip() ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	add := func(name string, data []byte) error {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write(data)
		}
		return err
	}
	var readme strings.Builder
	fmt.Fprintf(&readme, "%s import template\n\nFill in the files you need and delete the rest. Keep the header row. "+
		"Rows starting with %s are ignored.\nUpload one CSV, or zip several together, under Settings > Data > Import.\n", brand.Name, ExampleMark)
	for _, s := range Sheets {
		if err := add(s.File, TemplateCSV(s)); err != nil {
			return nil, err
		}
		fmt.Fprintf(&readme, "\n%s (%s)\n%s\n", s.File, s.Title, s.About)
		for _, f := range s.Fields {
			req := ""
			if f.Required {
				req = ", required"
			}
			fmt.Fprintf(&readme, "  %s%s: %s\n", f.Name, req, f.Help)
		}
	}
	if err := add("README.txt", []byte(readme.String())); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Guide is the column reference in Markdown; docs/IMPORT.md contains it.
func Guide() string {
	var b strings.Builder
	cell := strings.NewReplacer("|", "\\|")
	for _, s := range Sheets {
		fmt.Fprintf(&b, "### %s (`%s`)\n\n%s\n\n| Column | Required | Accepted | Example |\n|---|---|---|---|\n", s.Title, s.File, s.About)
		for _, f := range s.Fields {
			req, ex := "", f.Example
			if f.Required {
				req = "Yes"
			}
			if strings.HasPrefix(ex, ExampleMark) {
				ex = "Toyota"
			}
			if ex != "" {
				ex = "`" + ex + "`"
			}
			fmt.Fprintf(&b, "| `%s` | %s | %s | %s |\n", f.Name, req, cell.Replace(f.Help), cell.Replace(ex))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Unquote removes the apostrophe the CSV export puts before text a
// spreadsheet would run as a formula, so an export imports unchanged.
func Unquote(s string) string {
	rest, ok := strings.CutPrefix(s, "'")
	if !ok {
		return s
	}
	t := strings.TrimLeft(rest, " \u00a0")
	for _, p := range []string{"=", "+", "-", "@", "|", "\t", "\r", "\n", "＝", "＋", "－", "＠"} {
		if strings.HasPrefix(t, p) {
			return rest
		}
	}
	return s
}

// SheetRow is one data row of a Drivestead-layout file, by field name.
type SheetRow struct {
	File   string
	Line   int
	Kind   Kind
	Values map[string]string
}

// SheetFile reports how one file was understood.
type SheetFile struct {
	Name    string            `json:"name"`
	Kind    Kind              `json:"kind"` // KindUnknown until the user says
	Rows    int               `json:"rows"`
	Headers []string          `json:"headers"` // as written in the file
	Columns map[string]string `json:"columns"` // field name -> header used
	Missing []string          `json:"missing"` // required fields with no column
}

// SheetUpload is a parsed upload.
type SheetUpload struct {
	Files []SheetFile
	Rows  []SheetRow
}

func fieldKeys(f Field) []string {
	out := []string{normKey(f.Name), normKey(f.Label)}
	for _, a := range f.Aliases {
		out = append(out, normKey(a))
	}
	return out
}

// matchColumns pairs fields with headers: the exact name first, then the
// label and aliases.
func matchColumns(s *Sheet, keys []string) map[string]int {
	cols, taken := map[string]int{}, map[int]bool{}
	for rank := 0; rank < 6; rank++ {
		for _, f := range s.Fields {
			k := fieldKeys(f)
			if _, done := cols[f.Name]; done || rank >= len(k) {
				continue
			}
			if i := slices.Index(keys, k[rank]); i >= 0 && !taken[i] {
				cols[f.Name], taken[i] = i, true
			}
		}
	}
	return cols
}

// guessKind names a file of the Drivestead layout from its name, or else from
// which sheet explains most of its headers.
func guessKind(t *Table) Kind {
	name := strings.ToLower(t.Name)
	for _, p := range []struct {
		word string
		kind Kind
	}{{"schedul", KindReminder}, {"reminder", KindReminder}, {"warrant", KindWarranty}, {"vehicle", KindVehicle},
		{"fuel", KindFuel}, {"upgrade", KindUpgrade}, {"expense", KindExpense}, {"service", KindService}} {
		if strings.Contains(name, p.word) {
			return p.kind
		}
	}
	best, score, tie := KindUnknown, 0.0, false
	for i := range Sheets {
		s := &Sheets[i]
		cols := matchColumns(s, t.Keys)
		if slices.ContainsFunc(s.Fields, func(f Field) bool { _, ok := cols[f.Name]; return f.Required && !ok }) {
			continue
		}
		switch v := float64(len(cols)) / float64(len(t.Keys)); {
		case v > score:
			best, score, tie = s.Kind, v, false
		case v == score:
			tie = true
		}
	}
	if tie || score < 0.6 {
		return KindUnknown
	}
	return best
}

// ParseSheets reads files of the Drivestead layout. For SourceCSV nothing is
// assumed about a file until kinds names what it holds; columns, when given
// for a file, maps field names to that file's headers and replaces the guess.
func ParseSheets(files []File, src Source, kinds map[string]Kind, columns map[string]map[string]string) (*SheetUpload, error) {
	out := &SheetUpload{}
	total := 0
	for _, f := range files {
		t, err := ReadCSV(f)
		if err != nil {
			return nil, err
		}
		if total += len(t.Rows); total > MaxTotalRows {
			return nil, fmt.Errorf("more than %d rows in one upload; import the files separately", MaxTotalRows)
		}
		kind := kinds[t.Name]
		if kind == "" && src == SourceDrivestead {
			kind = guessKind(t)
		}
		rep := SheetFile{Name: t.Name, Kind: kind, Rows: len(t.Rows), Headers: []string{}, Columns: map[string]string{}, Missing: []string{}}
		for _, h := range t.Header {
			rep.Headers = append(rep.Headers, truncate(h, 60))
		}
		sheet := SheetFor(kind)
		if sheet == nil {
			if kind != KindSkip {
				rep.Kind = KindUnknown
			}
			out.Files = append(out.Files, rep)
			continue
		}
		var cols map[string]int
		if chosen, ok := columns[t.Name]; ok {
			cols = map[string]int{}
			for _, fl := range sheet.Fields {
				if i := slices.Index(rep.Headers, chosen[fl.Name]); chosen[fl.Name] != "" && i >= 0 {
					cols[fl.Name] = i
				}
			}
		} else {
			cols = matchColumns(sheet, t.Keys)
		}
		for _, fl := range sheet.Fields {
			if i, ok := cols[fl.Name]; ok {
				rep.Columns[fl.Name] = rep.Headers[i]
			} else if fl.Required {
				rep.Missing = append(rep.Missing, fl.Name)
			}
		}
		out.Files = append(out.Files, rep)
		if len(rep.Missing) > 0 {
			continue
		}
		for _, r := range t.Rows {
			v := map[string]string{}
			example := false
			// The vehicle export also lists vehicles shared with you; those
			// belong to someone else and are not to be copied.
			if i := slices.Index(t.Keys, "access"); kind == KindVehicle && i >= 0 && i < len(r.Fields) {
				v["access"] = strings.ToLower(strings.TrimSpace(r.Fields[i]))
			}
			for name, i := range cols {
				if i < len(r.Fields) {
					v[name] = Unquote(r.Fields[i])
				}
			}
			for _, c := range r.Fields {
				if c != "" && strings.HasPrefix(c, ExampleMark+" (") {
					example = true
				}
			}
			if !example {
				out.Rows = append(out.Rows, SheetRow{File: t.Name, Line: r.Line, Kind: kind, Values: v})
			}
		}
	}
	return out, nil
}
