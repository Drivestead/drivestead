package pdf

import (
	"bytes"
	"strconv"
	"strings"
	"testing"
)

func TestDocument(t *testing.T) {
	d := New()
	d.Footer = "footer (x)"
	d.Text("Café — “quotes” \\ (brackets) 漢", Title)
	for i := range 200 {
		d.Row("Line "+strconv.Itoa(i)+" "+strings.Repeat("long ", 30), "USD 1.00", Body)
	}
	d.Text(strings.Repeat("x", 500), Body)
	b := d.Bytes()
	if len(d.pages) < 3 {
		t.Fatalf("%d pages", len(d.pages))
	}
	// Every cross-reference offset must point at its object.
	at := bytes.LastIndex(b, []byte("startxref\n"))
	off, err := strconv.Atoi(strings.Fields(string(b[at:]))[1])
	if err != nil || !bytes.HasPrefix(b[off:], []byte("xref\n")) {
		t.Fatal("bad startxref")
	}
	lines := strings.Split(string(b[off:at]), "\n")[3:]
	for i, l := range lines {
		if !strings.HasSuffix(l, " n ") {
			break
		}
		o, _ := strconv.Atoi(l[:10])
		if !bytes.HasPrefix(b[o:], []byte(strconv.Itoa(i+1)+" 0 obj")) {
			t.Fatalf("object %d offset wrong", i+1)
		}
	}
}
