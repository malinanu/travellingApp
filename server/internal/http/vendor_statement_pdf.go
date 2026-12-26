package httpapi

// The monthly statement as a PDF, written in pure Go with the two standard
// Helvetica fonts every PDF reader has, so nothing is embedded and a
// statement is a few kilobytes.
//
// Text is WinAnsi: Latin letters, digits and punctuation print as written,
// other scripts (Sinhala, Tamil) print as "?". When the shared PDF package
// from the receipts work (E11) is merged, this can move onto it.

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// A4 in points.
const (
	pdfPageW = 595.28
	pdfPageH = 841.89
	pdfLeft  = 48.0
	pdfRight = pdfPageW - 48.0
)

type pdfRGB struct{ r, g, b float64 }

var (
	pdfDeepTeal = pdfRGB{0.043, 0.290, 0.329} // #0B4A54
	pdfInk      = pdfRGB{0.063, 0.239, 0.227} // #103D3A
	pdfMuted    = pdfRGB{0.424, 0.522, 0.510} // #6C8582
	pdfSun      = pdfRGB{0.965, 0.722, 0.118} // #F6B81E
	pdfSand     = pdfRGB{0.984, 0.965, 0.929} // #FBF6ED
	pdfRule     = pdfRGB{0.906, 0.882, 0.831} // #E7E1D4
)

// Glyph widths (1/1000 em) of Helvetica and Helvetica-Bold for ASCII 32-126.
var (
	helvW = [95]int{278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
		556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
		1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
		667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
		333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
		556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584}
	helvBoldW = [95]int{278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
		556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
		975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
		667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
		333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
		611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584}
)

// pdfASCII keeps printable ASCII and turns everything else into "?" (or a
// plain hyphen for dashes), so the text is valid in the font's encoding.
func pdfASCII(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 32 && r <= 126:
			b.WriteRune(r)
		case r == '\u2013' || r == '\u2014':
			b.WriteByte('-')
		case r == '\u2018' || r == '\u2019':
			b.WriteByte('\'')
		case r == '\n' || r == '\t':
			b.WriteByte(' ')
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

func pdfTextWidth(s string, size float64, bold bool) float64 {
	widths := &helvW
	if bold {
		widths = &helvBoldW
	}
	total := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 32 || c > 126 {
			c = '?'
		}
		total += widths[c-32]
	}
	return float64(total) * size / 1000
}

func pdfEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`)
	return r.Replace(s)
}

// pdfFit shortens s with "..." until it fits in width.
func pdfFit(s string, size float64, bold bool, width float64) string {
	if pdfTextWidth(s, size, bold) <= width {
		return s
	}
	for len(s) > 0 && pdfTextWidth(s+"...", size, bold) > width {
		s = s[:len(s)-1]
	}
	return s + "..."
}

func pdfNum(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

// pdfWriter draws pages with y measured from the top of the page.
type pdfWriter struct {
	pages []*bytes.Buffer
	cur   *bytes.Buffer
}

func newPDFWriter() *pdfWriter {
	w := &pdfWriter{}
	w.addPage()
	return w
}

func (w *pdfWriter) addPage() {
	w.cur = &bytes.Buffer{}
	w.pages = append(w.pages, w.cur)
}

func (w *pdfWriter) text(x, y, size float64, bold bool, c pdfRGB, s string) {
	font := "F1"
	if bold {
		font = "F2"
	}
	fmt.Fprintf(w.cur, "BT /%s %s Tf %s %s %s rg %s %s Td (%s) Tj ET\n", font, pdfNum(size),
		pdfNum(c.r), pdfNum(c.g), pdfNum(c.b), pdfNum(x), pdfNum(pdfPageH-y), pdfEscape(pdfASCII(s)))
}

func (w *pdfWriter) textRight(xRight, y, size float64, bold bool, c pdfRGB, s string) {
	s = pdfASCII(s)
	w.text(xRight-pdfTextWidth(s, size, bold), y, size, bold, c, s)
}

func (w *pdfWriter) rect(x, y, width, height float64, c pdfRGB) {
	fmt.Fprintf(w.cur, "%s %s %s rg %s %s %s %s re f\n", pdfNum(c.r), pdfNum(c.g), pdfNum(c.b),
		pdfNum(x), pdfNum(pdfPageH-y-height), pdfNum(width), pdfNum(height))
}

func (w *pdfWriter) hline(x1, x2, y float64, c pdfRGB) {
	fmt.Fprintf(w.cur, "%s %s %s RG 0.75 w %s %s m %s %s l S\n", pdfNum(c.r), pdfNum(c.g), pdfNum(c.b),
		pdfNum(x1), pdfNum(pdfPageH-y), pdfNum(x2), pdfNum(pdfPageH-y))
}

// bytes assembles the document: catalog, page tree, the two fonts, the
// info dictionary, then a page and a content stream per page.
func (w *pdfWriter) bytes(title string) []byte {
	var out bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	n := len(w.pages)
	kids := make([]string, n)
	for i := range w.pages {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (%s) >>", pdfEscape(pdfASCII(title)), pdfEscape(brand.Name)))
	for i, p := range w.pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			pdfNum(pdfPageW), pdfNum(pdfPageH), 7+2*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", p.Len(), p.String()))
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return out.Bytes()
}

// statementPDF draws one vendor's month.
func statementPDF(v domain.Vendor, st postgres.VendorMonthStatement, now time.Time) []byte {
	w := newPDFWriter()
	monthLabel := st.From.Format("January 2006")
	y := 0.0

	header := func(cont bool) {
		w.rect(0, 0, pdfPageW, 86, pdfDeepTeal)
		w.text(pdfLeft, 50, 26, true, pdfSand, brand.Name)
		w.text(pdfLeft+pdfTextWidth(brand.Name, 26, true), 50, 26, true, pdfSun, ".")
		label := "Monthly statement"
		if cont {
			label += " (continued)"
		}
		w.textRight(pdfRight, 44, 12, true, pdfSand, label)
		w.textRight(pdfRight, 62, 10, false, pdfSand, monthLabel)
		y = 120
	}
	newPage := func() {
		w.addPage()
		header(true)
	}
	need := func(h float64) {
		if y+h > pdfPageH-70 {
			newPage()
		}
	}
	section := func(title string) {
		need(48)
		y += 10
		w.text(pdfLeft, y, 13, true, pdfInk, title)
		y += 10
		w.hline(pdfLeft, pdfRight, y, pdfRule)
		y += 18
	}
	row := func(label, value string, bold bool) {
		need(20)
		w.text(pdfLeft, y, 10, bold, pdfInk, pdfFit(label, 10, bold, 330))
		w.textRight(pdfRight, y, 10, true, pdfInk, value)
		y += 8
		w.hline(pdfLeft, pdfRight, y, pdfRule)
		y += 14
	}

	header(false)
	w.text(pdfLeft, y, 18, true, pdfInk, pdfFit(v.Name, 18, true, pdfRight-pdfLeft))
	y += 20
	last := st.To.AddDate(0, 0, -1)
	w.text(pdfLeft, y, 10, false, pdfMuted, fmt.Sprintf("Statement period: %s to %s (Sri Lanka time)",
		st.From.Format("2 January 2006"), last.Format("2 January 2006")))
	y += 14
	w.text(pdfLeft, y, 10, false, pdfMuted, fmt.Sprintf("Business ID: %s    Prepared: %s", v.ID, inSriLanka(now).Format("2 January 2006")))
	y += 14
	if now.Before(st.To) {
		w.text(pdfLeft, y, 10, true, pdfInk, "This month isn't over yet: the figures are the month so far.")
		y += 14
	}

	bookings, money := statementLines(st)
	section("Bookings")
	for _, d := range bookings {
		row(d.Label, d.Value, false)
	}
	section("Money (" + st.Currency + ")")
	for _, d := range money {
		row(d.Label, d.Value, d.Label == "Net earnings this month" || strings.HasPrefix(d.Label, "Owed") || strings.HasPrefix(d.Label, "You owed"))
	}

	section("Payouts sent this month")
	if len(st.Payouts) == 0 {
		need(20)
		w.text(pdfLeft, y, 10, false, pdfMuted, "No payouts were sent this month.")
		y += 22
	} else {
		need(20)
		w.text(pdfLeft, y, 9, true, pdfMuted, "Date")
		w.text(pdfLeft+110, y, 9, true, pdfMuted, "Bank reference")
		w.textRight(pdfRight, y, 9, true, pdfMuted, "Amount")
		y += 16
		for _, p := range st.Payouts {
			need(20)
			w.text(pdfLeft, y, 10, false, pdfInk, inSriLanka(p.PaidAt).Format("2 Jan 2006"))
			w.text(pdfLeft+110, y, 10, false, pdfInk, pdfFit(p.BankReference, 10, false, 220))
			w.textRight(pdfRight, y, 10, true, pdfInk, formatMoney(p.AmountMinor, st.Currency))
			y += 8
			w.hline(pdfLeft, pdfRight, y, pdfRule)
			y += 14
		}
		row("Total paid out", formatMoney(st.PaidOutMinor, st.Currency), true)
	}

	notes := []string{
		"Commission is " + brand.Name + "'s share of paid bookings, worked out when each booking was paid.",
		"Money is counted in the month it was recorded; bookings are counted in the month they took place.",
		"Questions about this statement? Contact " + brand.SupportEmail + " or use support in the vendor portal.",
	}
	need(float64(16*len(notes) + 16))
	y += 10
	for _, n := range notes {
		w.text(pdfLeft, y, 8.5, false, pdfMuted, pdfFit(n, 8.5, false, pdfRight-pdfLeft))
		y += 13
	}

	// Page numbers, once the count is known.
	total := len(w.pages)
	for i := range w.pages {
		w.cur = w.pages[i]
		w.text(pdfLeft, pdfPageH-36, 8, false, pdfMuted, brand.Name+" - "+brand.Tagline)
		w.textRight(pdfRight, pdfPageH-36, 8, false, pdfMuted, fmt.Sprintf("Page %d of %d", i+1, total))
	}
	return w.bytes(fmt.Sprintf("%s statement %s - %s", brand.Name, monthLabel, v.Name))
}
