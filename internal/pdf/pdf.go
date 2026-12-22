// Package pdf writes simple text documents as PDF files using only the
// standard library: headings, wrapped paragraphs, label/amount rows and rules
// on US Letter pages, in the built-in Helvetica fonts.
//
// Text is encoded as Windows-1252, which covers Western European languages.
// Anything outside it prints as "?".
package pdf

import (
	"bytes"
	"fmt"
	"strings"
	"unicode"
)

const (
	pageW, pageH = 612.0, 792.0
	margin       = 54.0
	textW        = pageW - 2*margin
)

// Style is how a piece of text looks.
type Style struct {
	Size float64
	Bold bool
	Gray bool
}

// Common styles.
var (
	Title   = Style{Size: 18, Bold: true}
	Heading = Style{Size: 13, Bold: true}
	Strong  = Style{Size: 10, Bold: true}
	Body    = Style{Size: 10}
	Small   = Style{Size: 9, Gray: true}
)

// Doc is a document being laid out from top to bottom.
type Doc struct {
	pages []*bytes.Buffer
	y     float64
	// Footer is printed at the bottom left of every page.
	Footer string
}

// New returns an empty document.
func New() *Doc {
	d := &Doc{}
	d.newPage()
	return d
}

func (d *Doc) newPage() {
	d.pages = append(d.pages, &bytes.Buffer{})
	d.y = pageH - margin
}

// Keep starts a new page unless h points still fit on this one, so a heading
// isn't left alone at the foot of a page.
func (d *Doc) Keep(h float64) {
	if d.y-h < margin {
		d.newPage()
	}
}

// Space leaves a vertical gap.
func (d *Doc) Space(h float64) { d.y -= h }

// Rule draws a thin horizontal line.
func (d *Doc) Rule() {
	d.Keep(8)
	d.y -= 4
	fmt.Fprintf(d.pages[len(d.pages)-1], "0.8 G 0.5 w %.2f %.2f m %.2f %.2f l S\n", margin, d.y, pageW-margin, d.y)
	d.y -= 4
}

// Text writes a paragraph, wrapped to the page width.
func (d *Doc) Text(s string, st Style) { d.Row(s, "", st) }

// Row writes text on the left with an optional short value on the right of
// the first line.
func (d *Doc) Row(left, right string, st Style) {
	avail := textW
	rb := encode(right)
	if len(rb) > 0 {
		avail -= width(rb, st) + 12
	}
	for i, line := range wrap(encode(left), st, avail) {
		lead := st.Size * 1.35
		d.Keep(lead)
		d.y -= lead
		d.draw(margin, d.y, line, st)
		if i == 0 && len(rb) > 0 {
			d.draw(pageW-margin-width(rb, st), d.y, rb, st)
		}
	}
}

func (d *Doc) draw(x, y float64, b []byte, st Style) {
	drawOn(d.pages[len(d.pages)-1], x, y, b, st)
}

func drawOn(w *bytes.Buffer, x, y float64, b []byte, st Style) {
	font, gray := "F1", "0"
	if st.Bold {
		font = "F2"
	}
	if st.Gray {
		gray = "0.4"
	}
	fmt.Fprintf(w, "BT /%s %.1f Tf %s g %.2f %.2f Td (", font, st.Size, gray, x, y)
	for _, c := range b {
		switch {
		case c == '(' || c == ')' || c == '\\':
			w.WriteByte('\\')
			w.WriteByte(c)
		case c < 32 || c > 126:
			fmt.Fprintf(w, "\\%03o", c)
		default:
			w.WriteByte(c)
		}
	}
	w.WriteString(") Tj ET\n")
}

// wrap splits b into lines no wider than avail. Line breaks are kept, and a
// word longer than a line is cut.
func wrap(b []byte, st Style, avail float64) [][]byte {
	var out [][]byte
	for _, para := range bytes.Split(b, []byte("\n")) {
		var line []byte
		for _, word := range bytes.Fields(para) {
			try := word
			if len(line) > 0 {
				try = append(append(append([]byte{}, line...), ' '), word...)
			}
			if width(try, st) <= avail {
				line = try
				continue
			}
			if len(line) > 0 {
				out = append(out, line)
			}
			for width(word, st) > avail && len(word) > 1 {
				n := 1
				for n < len(word)-1 && width(word[:n+1], st) <= avail {
					n++
				}
				out = append(out, word[:n])
				word = word[n:]
			}
			line = word
		}
		out = append(out, line)
	}
	return out
}

// Advance widths of characters 32 to 126, in thousandths of the font size.
var regular = [95]int{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

var bold = [95]int{
	278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584,
}

func width(b []byte, st Style) float64 {
	table := &regular
	if st.Bold {
		table = &bold
	}
	total := 0
	for _, c := range b {
		if c >= 32 && c <= 126 {
			total += table[c-32]
		} else {
			total += 611 // close enough for accented letters
		}
	}
	return float64(total) * st.Size / 1000
}

// Windows-1252 bytes for characters that aren't at their Unicode code point.
var special = map[rune]byte{
	'€': 0x80, '‚': 0x82, '„': 0x84, '…': 0x85, '‘': 0x91, '’': 0x92,
	'“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97, '™': 0x99,
}

func encode(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range strings.ReplaceAll(s, "\r\n", "\n") {
		switch {
		case r == '\n':
			out = append(out, '\n')
		case unicode.IsSpace(r):
			out = append(out, ' ')
		case (r >= 32 && r <= 126) || (r >= 160 && r <= 255):
			out = append(out, byte(r)) // #nosec G115 -- the case limits r to 0..255
		case special[r] != 0:
			out = append(out, special[r])
		case unicode.IsControl(r):
		default:
			out = append(out, '?')
		}
	}
	return out
}

// Bytes returns the finished file.
func (d *Doc) Bytes() []byte {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	// 1 catalog, 2 page tree, 3 and 4 fonts, then a page and its content each.
	kids := make([]string, len(d.pages))
	for i := range d.pages {
		kids[i] = fmt.Sprintf("%d 0 R", 5+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(d.pages)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	for i, p := range d.pages {
		content := bytes.NewBuffer(append([]byte(nil), p.Bytes()...))
		page := encode(fmt.Sprintf("Page %d of %d", i+1, len(d.pages)))
		drawOn(content, pageW-margin-width(page, Small), margin-24, page, Small)
		if d.Footer != "" {
			drawOn(content, margin, margin-24, encode(d.Footer), Small)
		}
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.0f %.0f] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			pageW, pageH, 6+2*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", content.Len(), content.String()))
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}
