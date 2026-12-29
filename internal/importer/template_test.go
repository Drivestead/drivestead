package importer

import (
	"os"
	"strings"
	"testing"
)

// The column guide in the documentation is Guide() word for word, so the
// guide, the template and the importer can't drift apart. To update it, paste
// the output printed here below the marker comment in docs/IMPORT.md.
func TestImportGuideIsUpToDate(t *testing.T) {
	b, err := os.ReadFile("../../docs/IMPORT.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !strings.HasSuffix(doc, "\n"+Guide()) {
		t.Fatalf("docs/IMPORT.md is out of date; it must end with:\n%s", Guide())
	}
}

func TestParseSheetsGuessesAndSkipsExamples(t *testing.T) {
	up, err := ParseSheets([]File{{Name: "my log.csv", Data: []byte("date,type,cost\nEXAMPLE (delete this row),x,1\n2026-01-01,Wash,'=1+1\n")}},
		SourceDrivestead, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if up.Files[0].Kind != KindService || len(up.Rows) != 1 || up.Rows[0].Values["cost"] != "=1+1" {
		t.Fatalf("%+v %+v", up.Files[0], up.Rows)
	}
	// Any other CSV is not guessed at.
	up, err = ParseSheets([]File{{Name: "fuel.csv", Data: []byte("date,volume\n2026-01-01,1\n")}}, SourceCSV, nil, nil)
	if err != nil || up.Files[0].Kind != KindUnknown || len(up.Rows) != 0 {
		t.Fatalf("%v %+v", err, up)
	}
}

func TestDecimalAmbiguous(t *testing.T) {
	for _, c := range []struct {
		values []string
		want   bool
	}{{[]string{"1,234"}, true}, {[]string{"1,234", "3.5"}, false}, {[]string{"12,5"}, false}, {[]string{"12.345", "40"}, false}} {
		if got := DecimalAmbiguous(c.values); got != c.want {
			t.Errorf("%v: %v", c.values, got)
		}
	}
}
