// Package pdfdoc writes small PDF documents (receipts, invoices,
// statements) in pure Go, with no external renderer and no third-party
// dependency. It uses the two standard Helvetica fonts every PDF reader
// ships with, so nothing is embedded and files stay a few kilobytes.
//
// Text is encoded as WinAnsi (Windows-1252): Latin letters, digits, common
// punctuation and accented Latin characters print as written; any other
// character (for example Sinhala or Tamil script) prints as "?". Embedding
// a Unicode font is a later step if documents ever need other scripts.
package pdfdoc

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strconv"
	"strings"

	"github.com/spotto/server/internal/brand"
)

// A4 page size in points (1/72 inch).
const (
	PageWidth  = 595.28
	PageHeight = 841.89
)

// Color is an RGB colour with components from 0 to 1.
type Color struct{ R, G, B float64 }

// Hex parses "#RRGGBB"; a malformed value is black.
func Hex(s string) Color {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return Color{}
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return Color{}
	}
	return Color{float64(v>>16&0xff) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255}
}

// Writer builds a PDF page by page. Coordinates are in points from the
// page's top-left corner, y growing downwards, which suits flowing text;
// the writer flips them into PDF's bottom-left space.
type Writer struct {
	pages []*bytes.Buffer
	cur   *bytes.Buffer
	title string
}

// NewWriter starts a document with one empty page. title goes into the
// file's metadata (shown in a reader's title bar).
func NewWriter(title string) *Writer {
	w := &Writer{title: title}
	w.AddPage()
	return w
}

// AddPage starts a new page; later drawing goes onto it.
func (w *Writer) AddPage() {
	w.cur = &bytes.Buffer{}
	w.pages = append(w.pages, w.cur)
}

// PageCount is the number of pages so far.
func (w *Writer) PageCount() int { return len(w.pages) }

// SetPage moves drawing back to page i (0-based), e.g. to add footers once
// the page count is known.
func (w *Writer) SetPage(i int) {
	if i >= 0 && i < len(w.pages) {
		w.cur = w.pages[i]
	}
}

func num(f float64) string {
	return strconv.FormatFloat(f, 'f', 2, 64)
}

// Text draws s with its baseline at y, starting at x.
func (w *Writer) Text(x, y float64, size float64, bold bool, c Color, s string) {
	font := "F1"
	if bold {
		font = "F2"
	}
	fmt.Fprintf(w.cur, "BT /%s %s Tf %s %s %s rg %s %s Td (%s) Tj ET\n",
		font, num(size), num(c.R), num(c.G), num(c.B), num(x), num(PageHeight-y), escape(encode(s)))
}

// TextRight draws s so that it ends at x.
func (w *Writer) TextRight(x, y float64, size float64, bold bool, c Color, s string) {
	w.Text(x-TextWidth(s, size, bold), y, size, bold, c, s)
}

// Rect fills a rectangle whose top-left corner is (x, y).
func (w *Writer) Rect(x, y, width, height float64, c Color) {
	fmt.Fprintf(w.cur, "%s %s %s rg %s %s %s %s re f\n",
		num(c.R), num(c.G), num(c.B), num(x), num(PageHeight-y-height), num(width), num(height))
}

// Line draws a straight line.
func (w *Writer) Line(x1, y1, x2, y2, width float64, c Color) {
	fmt.Fprintf(w.cur, "%s %s %s RG %s w %s %s m %s %s l S\n",
		num(c.R), num(c.G), num(c.B), num(width), num(x1), num(PageHeight-y1), num(x2), num(PageHeight-y2))
}

// Bytes returns the finished PDF. The output depends only on what was
// drawn, so the same document always produces the same bytes.
func (w *Writer) Bytes() ([]byte, error) {
	var out bytes.Buffer
	offsets := []int{0} // object 0 is the free-list head
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(offsets)-1, body)
	}
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")

	// Fixed objects: 1 catalog, 2 page tree, 3-4 fonts, 5 info; then each
	// page as a page object followed by its content stream.
	n := len(w.pages)
	kids := make([]string, n)
	for i := range w.pages {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>")
	obj(fmt.Sprintf("<< /Title (%s) /Producer (%s) >>", escape(encode(w.title)), escape(encode(brand.Name))))
	for i, p := range w.pages {
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		if _, err := zw.Write(p.Bytes()); err != nil {
			return nil, err
		}
		if err := zw.Close(); err != nil {
			return nil, err
		}
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %s %s] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents %d 0 R >>",
			num(PageWidth), num(PageHeight), 7+2*i))
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d /Filter /FlateDecode >>\nstream\n", len(offsets)-1, z.Len())
		out.Write(z.Bytes())
		out.WriteString("\nendstream\nendobj\n")
	}

	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, off := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 5 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return out.Bytes(), nil
}

// winAnsiExtra maps the characters Windows-1252 places in 0x80-0x9F.
var winAnsiExtra = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87, 'ˆ': 0x88,
	'‰': 0x89, 'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E, '‘': 0x91, '’': 0x92, '“': 0x93,
	'”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97, '˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B,
	'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

// encode turns UTF-8 text into WinAnsi bytes. Control characters become
// spaces; characters WinAnsi can't show become "?".
func encode(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r == 0x200b || r == 0x200c || r == 0x200d || r == 0xfeff:
			// zero-width characters print nothing
		case r == '\t' || r == '\n' || r == '\r':
			out = append(out, ' ')
		case r >= 0x20 && r < 0x7f:
			out = append(out, byte(r))
		case r >= 0xa0 && r <= 0xff:
			out = append(out, byte(r))
		default:
			if b, ok := winAnsiExtra[r]; ok {
				out = append(out, b)
			} else if r < 0x20 || r == 0x7f {
				out = append(out, ' ')
			} else {
				out = append(out, '?')
			}
		}
	}
	return out
}

// escape makes encoded bytes safe inside a PDF literal string.
func escape(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch c {
		case '\\', '(', ')':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		default:
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// TextWidth is how wide s is, in points, at the given size.
func TextWidth(s string, size float64, bold bool) float64 {
	widths := &helvetica
	if bold {
		widths = &helveticaBold
	}
	total := 0
	for _, c := range encode(s) {
		if c >= 32 && c <= 126 {
			total += int(widths[c-32])
		} else if c == 0xb7 || c == 0x95 {
			total += 278 // middle dot, bullet
		} else {
			total += 556
		}
	}
	return float64(total) * size / 1000
}

// Glyph widths (1/1000 em) for characters 32-126, from the Adobe font
// metrics of the standard Helvetica and Helvetica-Bold fonts.
var helvetica = [95]uint16{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

var helveticaBold = [95]uint16{
	278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611,
	975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556,
	333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611,
	611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584,
}

// Wrap splits s into lines no wider than width at the given size,
// breaking at spaces; a single word wider than width is broken by
// characters.
func Wrap(s string, size float64, bold bool, width float64) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		line := ""
		for _, word := range words {
			for TextWidth(word, size, bold) > width {
				// Break an over-long word: flush the line, then the
				// longest prefix of the word that fits.
				if line != "" {
					lines = append(lines, line)
					line = ""
				}
				rs := []rune(word)
				cut := 1
				for cut < len(rs) && TextWidth(string(rs[:cut+1]), size, bold) <= width {
					cut++
				}
				lines = append(lines, string(rs[:cut]))
				word = string(rs[cut:])
			}
			if word == "" {
				continue
			}
			try := word
			if line != "" {
				try = line + " " + word
			}
			if TextWidth(try, size, bold) <= width {
				line = try
			} else {
				lines = append(lines, line)
				line = word
			}
		}
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}
