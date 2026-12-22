package importer

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Drivestead/drivestead/internal/brand"
)

// Limits for untrusted uploads. Everything is parsed in memory and nothing
// from an upload is ever written to disk.
const (
	MaxUploadBytes     = 20 << 20 // the uploaded file itself
	MaxZipEntries      = 200      // entries listed in a zip's directory
	MaxZipCSVFiles     = 20       // CSV entries actually read from a zip
	MaxEntryBytes      = 10 << 20 // one decompressed CSV
	MaxTotalBytes      = 25 << 20 // all decompressed CSVs together
	MaxCompressionRate = 100      // decompressed:compressed ratio above which an entry is a suspected zip bomb
	MaxRows            = 20_000   // data rows per CSV
	MaxTotalRows       = 30_000   // data rows across every CSV in one upload
	MaxColumns         = 64
	MaxFieldBytes      = 4 << 10
)

// File is one CSV document taken from the upload.
type File struct {
	Name string
	Data []byte
}

// Table is a parsed CSV: a header and its data rows with 1-based line numbers.
type Table struct {
	Name   string
	Header []string // as written in the file, trimmed
	Keys   []string // normalized header keys, same order as Header
	Rows   []Row
}

// Row is one data row.
type Row struct {
	Line   int
	Fields []string
}

var zipMagic = []byte("PK\x03\x04")

// ErrNoCSV is returned for a zip that holds no CSV files.
var ErrNoCSV = errors.New("the zip file contains no CSV files")

// Open splits an upload into CSV documents. A zip is opened in memory and
// only its .csv entries are read; anything else is treated as one CSV.
func Open(name string, data []byte) ([]File, error) {
	if len(data) > MaxUploadBytes {
		return nil, fmt.Errorf("file is larger than %d MB", MaxUploadBytes>>20)
	}
	if !bytes.HasPrefix(data, zipMagic) {
		return []File{{Name: cleanName(name), Data: data}}, nil
	}
	return openZip(data)
}

func openZip(data []byte) ([]File, error) {
	// zip.NewReader allocates a record for every entry in the central
	// directory before we can count them, so check the declared count first:
	// a small file can declare hundreds of thousands of entries.
	if n, err := zipEntryCount(data); err != nil {
		return nil, err
	} else if n > MaxZipEntries {
		return nil, fmt.Errorf("zip has more than %d entries", MaxZipEntries)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("not a readable zip file")
	}
	if len(zr.File) > MaxZipEntries {
		return nil, fmt.Errorf("zip has more than %d entries", MaxZipEntries)
	}
	var (
		out      []File
		total    int64
		sawDB    bool
		csvCount int
	)
	for _, zf := range zr.File {
		name := zf.Name
		// Entry names are only used as labels, never as paths, but reject
		// anything path-like that a careless consumer could misuse.
		if strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") ||
			strings.ContainsRune(name, 0) || !utf8.ValidString(name) {
			return nil, fmt.Errorf("zip entry has an unsafe name: %q", truncate(name, 80))
		}
		if zf.FileInfo().IsDir() {
			continue
		}
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".db") || strings.HasSuffix(lower, ".litedb") {
			sawDB = true
		}
		if !strings.HasSuffix(lower, ".csv") {
			continue
		}
		csvCount++
		if csvCount > MaxZipCSVFiles {
			return nil, fmt.Errorf("zip has more than %d CSV files", MaxZipCSVFiles)
		}
		if zf.UncompressedSize64 > MaxEntryBytes {
			return nil, fmt.Errorf("%s is larger than %d MB", path.Base(name), MaxEntryBytes>>20)
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, fmt.Errorf("can't read %s from the zip", path.Base(name))
		}
		// The declared size can lie: enforce the cap on the bytes actually produced.
		buf, err := io.ReadAll(io.LimitReader(rc, MaxEntryBytes+1))
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("can't read %s from the zip: corrupt entry", path.Base(name))
		}
		if len(buf) > MaxEntryBytes {
			return nil, fmt.Errorf("%s is larger than %d MB", path.Base(name), MaxEntryBytes>>20)
		}
		if len(buf) > 1<<20 && zf.CompressedSize64 > 0 && uint64(len(buf))/zf.CompressedSize64 > MaxCompressionRate {
			return nil, fmt.Errorf("%s is compressed suspiciously well; refusing a possible zip bomb", path.Base(name))
		}
		total += int64(len(buf))
		if total > MaxTotalBytes {
			return nil, fmt.Errorf("zip expands to more than %d MB of CSV", MaxTotalBytes>>20)
		}
		label := cleanName(name)
		for n := 2; slices.ContainsFunc(out, func(f File) bool { return f.Name == label }); n++ {
			label = fmt.Sprintf("%s (%d)", cleanName(name), n)
		}
		out = append(out, File{Name: label, Data: buf})
	}
	if len(out) == 0 {
		if sawDB {
			return nil, errors.New("this looks like a LubeLogger backup: it holds LubeLogger's own database, which " + brand.Name + " can't read. " +
				"In LubeLogger, export each tab (Fuel, Service, Repairs, Upgrades) to CSV and import those files, or zip them together")
		}
		return nil, ErrNoCSV
	}
	return out, nil
}

// zipEntryCount reads the entry count from the end-of-central-directory
// record. ZIP64 archives are refused: a CSV export never needs one.
func zipEntryCount(data []byte) (int, error) {
	const eocdLen = 22
	if len(data) < eocdLen {
		return 0, errors.New("not a readable zip file")
	}
	// The record sits at the end, followed by a comment of up to 64 KB.
	start := max(0, len(data)-eocdLen-0xFFFF)
	i := bytes.LastIndex(data[start:], []byte("PK\x05\x06"))
	if i < 0 || start+i+eocdLen > len(data) {
		return 0, errors.New("not a readable zip file")
	}
	rec := data[start+i:]
	total := int(binary.LittleEndian.Uint16(rec[10:12]))
	if total == 0xFFFF || binary.LittleEndian.Uint32(rec[16:20]) == 0xFFFFFFFF {
		return 0, errors.New("ZIP64 archives aren't supported; zip the CSV files with a standard zip tool")
	}
	return total, nil
}

// ReadCSV parses one CSV document with caps on size and shape.
func ReadCSV(f File) (*Table, error) {
	data := toUTF8(bytes.TrimPrefix(f.Data, []byte("\xef\xbb\xbf")))
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("%s is empty", f.Name)
	}
	r := csv.NewReader(bytes.NewReader(data))
	r.Comma = sniffDelimiter(data)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true
	r.ReuseRecord = false

	t := &Table{Name: f.Name}
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			line, _ := r.FieldPos(0)
			return nil, fmt.Errorf("%s line %d: not valid CSV", f.Name, line)
		}
		line, _ := r.FieldPos(0)
		if len(rec) > MaxColumns {
			return nil, fmt.Errorf("%s line %d: more than %d columns", f.Name, line, MaxColumns)
		}
		for i := range rec {
			if len(rec[i]) > MaxFieldBytes {
				return nil, fmt.Errorf("%s line %d: a value is longer than %d bytes", f.Name, line, MaxFieldBytes)
			}
			rec[i] = strings.TrimSpace(rec[i])
		}
		if t.Header == nil {
			if allEmpty(rec) {
				continue
			}
			t.Header = rec
			t.Keys = make([]string, len(rec))
			for i, h := range rec {
				t.Keys[i] = normKey(h)
			}
			continue
		}
		if allEmpty(rec) {
			continue
		}
		if len(t.Rows) >= MaxRows {
			return nil, fmt.Errorf("%s has more than %d rows; split it into smaller files", f.Name, MaxRows)
		}
		t.Rows = append(t.Rows, Row{Line: line, Fields: rec})
	}
	if t.Header == nil {
		return nil, fmt.Errorf("%s has no header row", f.Name)
	}
	return t, nil
}

// sniffDelimiter picks comma, semicolon or tab by counting them in the
// first line outside quotes. Comma wins ties.
func sniffDelimiter(data []byte) rune {
	counts := map[rune]int{}
	inQ := false
	for _, c := range string(data) {
		if c == '"' {
			inQ = !inQ
			continue
		}
		if inQ {
			continue
		}
		if c == '\n' {
			break
		}
		if c == ',' || c == ';' || c == '\t' {
			counts[c]++
		}
	}
	best := ','
	for _, c := range []rune{';', '\t'} {
		if counts[c] > counts[best] {
			best = c
		}
	}
	return best
}

// toUTF8 passes valid UTF-8 through and otherwise decodes the bytes as
// Windows-1252/Latin-1, which is what spreadsheet apps usually write.
func toUTF8(b []byte) []byte {
	if utf8.Valid(b) {
		return b
	}
	var sb strings.Builder
	sb.Grow(len(b) + len(b)/8)
	for _, c := range b {
		if r, ok := cp1252[c]; ok {
			sb.WriteRune(r)
		} else {
			sb.WriteRune(rune(c))
		}
	}
	return []byte(sb.String())
}

// cp1252 maps the 0x80-0x9F range where Windows-1252 differs from Latin-1.
var cp1252 = map[byte]rune{
	0x80: '€', 0x82: '‚', 0x83: 'ƒ', 0x84: '„', 0x85: '…', 0x86: '†', 0x87: '‡', 0x88: 'ˆ', 0x89: '‰',
	0x8A: 'Š', 0x8B: '‹', 0x8C: 'Œ', 0x8E: 'Ž', 0x91: '‘', 0x92: '’', 0x93: '“', 0x94: '”', 0x95: '•',
	0x96: '–', 0x97: '—', 0x98: '˜', 0x99: '™', 0x9A: 'š', 0x9B: '›', 0x9C: 'œ', 0x9E: 'ž', 0x9F: 'Ÿ',
}

// normKey lowercases a header and drops spaces, underscores, hyphens,
// slashes and dots, so "Fuelup Date", "fuelup_date" and "FuelupDate" match.
func normKey(h string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(h) {
		switch r {
		case ' ', '_', '-', '/', '.', '\t', '(', ')':
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func allEmpty(rec []string) bool {
	for _, f := range rec {
		if strings.TrimSpace(f) != "" {
			return false
		}
	}
	return true
}

// DisplayName returns a safe label for an uploaded file's name.
func DisplayName(name string) string { return cleanName(name) }

// cleanName keeps only the last path element of an upload's name, for display.
func cleanName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	if name == "." || name == "/" || name == "" {
		name = "upload.csv"
	}
	return truncate(sanitizeText(name), 120)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}
