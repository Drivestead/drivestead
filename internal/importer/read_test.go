package importer

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func makeZip(t *testing.T, entries map[string][]byte, method uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestZipSlipNamesRejected(t *testing.T) {
	for _, name := range []string{"../evil.csv", "/etc/passwd.csv", "a\\..\\b.csv"} {
		z := makeZip(t, map[string][]byte{name: []byte("date\n")}, zip.Deflate)
		if _, err := Open("x.zip", z); err == nil || !strings.Contains(err.Error(), "unsafe name") {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestZipBombRejected(t *testing.T) {
	// 9 MB of one repeated byte compresses ~1000:1.
	z := makeZip(t, map[string][]byte{"big.csv": bytes.Repeat([]byte("a"), 9<<20)}, zip.Deflate)
	_, err := Open("x.zip", z)
	if err == nil || !strings.Contains(err.Error(), "zip bomb") {
		t.Fatalf("got %v", err)
	}
}

func TestZipEntryTooLarge(t *testing.T) {
	// Stored (no compression), so the ratio check doesn't fire first.
	z := makeZip(t, map[string][]byte{"big.csv": bytes.Repeat([]byte("a,"), (MaxEntryBytes/2)+1)}, zip.Store)
	_, err := Open("x.zip", z)
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("got %v", err)
	}
}

func TestZipTooManyCSVs(t *testing.T) {
	e := map[string][]byte{}
	for i := 0; i <= MaxZipCSVFiles; i++ {
		e[strings.Repeat("a", i+1)+".csv"] = []byte("date\n")
	}
	if _, err := Open("x.zip", makeZip(t, e, zip.Deflate)); err == nil {
		t.Fatal("accepted too many CSVs")
	}
}

func TestZipWithOnlyDatabase(t *testing.T) {
	z := makeZip(t, map[string][]byte{"data/cartracker.db": []byte("LiteDB"), "images/a.png": {1}}, zip.Deflate)
	_, err := Open("backup.zip", z)
	if err == nil || !strings.Contains(err.Error(), "LubeLogger backup") {
		t.Fatalf("got %v", err)
	}
}

func TestUploadTooLarge(t *testing.T) {
	if _, err := Open("x.csv", make([]byte, MaxUploadBytes+1)); err == nil {
		t.Fatal("accepted oversize upload")
	}
}

func TestCSVCaps(t *testing.T) {
	wide := strings.Repeat("a,", MaxColumns) + "a\n"
	if _, err := ReadCSV(File{Name: "w.csv", Data: []byte(wide)}); err == nil {
		t.Error("accepted too many columns")
	}
	long := "a\n" + strings.Repeat("x", MaxFieldBytes+1) + "\n"
	if _, err := ReadCSV(File{Name: "l.csv", Data: []byte(long)}); err == nil {
		t.Error("accepted oversize field")
	}
	var sb strings.Builder
	sb.WriteString("a\n")
	for i := 0; i <= MaxRows; i++ {
		sb.WriteString("1\n")
	}
	if _, err := ReadCSV(File{Name: "r.csv", Data: []byte(sb.String())}); err == nil {
		t.Error("accepted too many rows")
	}
}

func TestCSVBOMSemicolonLatin1(t *testing.T) {
	data := append([]byte("\xef\xbb\xbfDate;Notes\n"), []byte("1/1/2024;Caf\xe9 \x80\n")...)
	tb, err := ReadCSV(File{Name: "x.csv", Data: data})
	if err != nil {
		t.Fatal(err)
	}
	if tb.Keys[0] != "date" || tb.Rows[0].Fields[1] != "Café €" {
		t.Fatalf("%+v", tb)
	}
}

func TestCleanName(t *testing.T) {
	if got := cleanName(`C:\Users\me\..\fuel.csv`); got != "fuel.csv" {
		t.Fatal(got)
	}
}

func TestZipEntryCountCheckedBeforeParsing(t *testing.T) {
	e := map[string][]byte{}
	for i := 0; i <= MaxZipEntries; i++ {
		e[fmt.Sprintf("img/%04d.png", i)] = []byte{1}
	}
	_, err := Open("x.zip", makeZip(t, e, zip.Store))
	if err == nil || !strings.Contains(err.Error(), "entries") {
		t.Fatalf("got %v", err)
	}
	// A lying central directory count is caught by the pre-check too.
	z := makeZip(t, map[string][]byte{"a.csv": []byte("date\n")}, zip.Deflate)
	eocd := bytes.LastIndex(z, []byte("PK\x05\x06"))
	z[eocd+10], z[eocd+11] = 0xFF, 0xFF
	if _, err := Open("x.zip", z); err == nil || !strings.Contains(err.Error(), "ZIP64") {
		t.Fatalf("zip64 marker: %v", err)
	}
	if _, err := Open("x.zip", []byte("PK\x03\x04garbage")); err == nil {
		t.Fatal("garbage zip accepted")
	}
}

func TestTotalRowsAcrossFiles(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("fuelup_date,odometer,gallons,price\n")
	for i := 0; i < MaxRows; i++ {
		sb.WriteString("2024-01-01,1,1,1\n")
	}
	f := File{Name: "a.csv", Data: []byte(sb.String())}
	files := []File{f, f, f}
	if _, err := Parse(files, Options{Source: SourceFuelly}, usDefaults); err == nil || !strings.Contains(err.Error(), "rows in one upload") {
		t.Fatalf("got %v", err)
	}
}

func TestZipDuplicateBaseNamesStayDistinct(t *testing.T) {
	z := makeZip(t, map[string][]byte{"a/export.csv": []byte("x\n"), "b/export.csv": []byte("y\n")}, zip.Deflate)
	files, err := Open("x.zip", z)
	if err != nil || len(files) != 2 || files[0].Name == files[1].Name {
		t.Fatalf("%v %+v", err, files)
	}
}
