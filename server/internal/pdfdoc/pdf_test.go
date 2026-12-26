package pdfdoc

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// contentText inflates every content stream so tests can look for drawn text.
func contentText(t *testing.T, pdf []byte) string {
	t.Helper()
	var all strings.Builder
	rest := pdf
	for {
		i := bytes.Index(rest, []byte(">>\nstream\n"))
		if i < 0 {
			break
		}
		rest = rest[i+len(">>\nstream\n"):]
		j := bytes.Index(rest, []byte("\nendstream"))
		if j < 0 {
			t.Fatal("unterminated stream")
		}
		zr, err := zlib.NewReader(bytes.NewReader(rest[:j]))
		if err != nil {
			t.Fatalf("inflate: %v", err)
		}
		b, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("inflate: %v", err)
		}
		all.Write(b)
		rest = rest[j:]
	}
	return all.String()
}

// checkStructure verifies the header, trailer and that every xref offset
// points at its object.
func checkStructure(t *testing.T, pdf []byte) {
	t.Helper()
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) {
		t.Fatal("missing PDF header")
	}
	if !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatal("missing EOF marker")
	}
	m := regexp.MustCompile(`startxref\n(\d+)\n`).FindSubmatch(pdf)
	if m == nil {
		t.Fatal("no startxref")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	if !bytes.HasPrefix(pdf[xref:], []byte("xref\n")) {
		t.Fatalf("startxref %d doesn't point at the xref table", xref)
	}
	lines := strings.Split(string(pdf[xref:]), "\n")
	var count int
	fmt.Sscanf(lines[1], "0 %d", &count)
	if count < 6 {
		t.Fatalf("xref lists %d objects", count)
	}
	for i := 1; i < count; i++ {
		entry := lines[2+i]
		if len(entry)+1 != 20 { // each entry is exactly 20 bytes with its newline
			t.Fatalf("xref entry %d is %d bytes", i, len(entry)+1)
		}
		off, _ := strconv.Atoi(entry[:10])
		want := fmt.Sprintf("%d 0 obj\n", i)
		if !bytes.HasPrefix(pdf[off:], []byte(want)) {
			t.Fatalf("object %d: offset %d doesn't start %q", i, off, want)
		}
	}
}

func TestWriterProducesValidStructure(t *testing.T) {
	w := NewWriter("Receipt (test)")
	w.Text(50, 50, 12, true, Color{}, `A (tricky) \ string`)
	w.AddPage()
	w.Rect(10, 10, 100, 20, Hex("#0B4A54"))
	w.Line(0, 0, 100, 100, 1, Hex("#000000"))
	pdf, err := w.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	checkStructure(t, pdf)
	if !bytes.Contains(pdf, []byte("/Count 2")) {
		t.Fatal("expected two pages")
	}
	if !bytes.Contains(pdf, []byte(`/Title (Receipt \(test\))`)) {
		t.Fatal("title not escaped in metadata")
	}
	if got := contentText(t, pdf); !strings.Contains(got, `(A \(tricky\) \\ string) Tj`) {
		t.Fatalf("text not escaped: %s", got)
	}
}

func TestEncode(t *testing.T) {
	cases := map[string]string{
		"Café":         "Caf\xe9",
		"a – b":        "a \x96 b",
		"Rs. 1,000":    "Rs. 1,000",
		"line\nbreak":  "line break",
		"ශ්‍රී":        "????",
		"“quoted”":     "\x93quoted\x94",
		"price · time": "price \xb7 time",
	}
	for in, want := range cases {
		if got := string(encode(in)); got != want {
			t.Errorf("encode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTextWidthAndWrap(t *testing.T) {
	if w := TextWidth("0", 10, false); w != 5.56 {
		t.Fatalf("width of 0 at 10pt = %v", w)
	}
	if TextWidth("Spotto", 10, true) <= TextWidth("Spotto", 10, false) {
		t.Fatal("bold should be wider")
	}
	lines := Wrap("the quick brown fox jumps over the lazy dog", 10, false, 80)
	if len(lines) < 3 {
		t.Fatalf("expected wrapping, got %q", lines)
	}
	for _, l := range lines {
		if TextWidth(l, 10, false) > 80 {
			t.Fatalf("line %q is too wide", l)
		}
	}
	long := Wrap(strings.Repeat("x", 200), 10, false, 50)
	for _, l := range long {
		if l == "" || TextWidth(l, 10, false) > 50 {
			t.Fatalf("bad broken word line %q", l)
		}
	}
	if strings.Join(long, "") != strings.Repeat("x", 200) {
		t.Fatal("breaking a long word lost characters")
	}
}

func sample(lines int) Statement {
	s := Statement{
		Brand: "Spotto", Title: "Receipt", Number: "BR-000042", Date: "26 Dec 2026",
		Seller:   Party{Name: "Spotto", Lines: []string{"Colombo", "support@spotto.app"}},
		Customer: Party{Label: "Billed to", Name: "Ama Perera"},
		Meta:     []Pair{{"Booking code", "BOOK-AB12"}},
		Totals:   []Pair{{"Subtotal", "LKR 4,500"}, {"Total paid", "LKR 4,500"}},
		Notes:    []string{"Thank you for booking with Spotto."},
		Footer:   "Spotto · support@spotto.app",
	}
	for i := 0; i < lines; i++ {
		s.Lines = append(s.Lines, Line{Description: fmt.Sprintf("Sunset kayak tour #%d", i+1), Detail: "Sat, Dec 26 · 5:00 PM · party of 2", Amount: "LKR 4,500"})
	}
	return s
}

func TestRenderStatement(t *testing.T) {
	pdf, err := Render(sample(1))
	if err != nil {
		t.Fatal(err)
	}
	checkStructure(t, pdf)
	text := contentText(t, pdf)
	for _, want := range []string{"(Receipt)", "(BR-000042)", "(Ama Perera)", "(BOOK-AB12)", "(Total paid)", "(Page 1 of 1)"} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered PDF is missing %s", want)
		}
	}
	again, _ := Render(sample(1))
	if !bytes.Equal(pdf, again) {
		t.Fatal("rendering is not deterministic")
	}
}

func TestRenderManyLinesSpansPages(t *testing.T) {
	pdf, err := Render(sample(120))
	if err != nil {
		t.Fatal(err)
	}
	checkStructure(t, pdf)
	text := contentText(t, pdf)
	if !strings.Contains(text, "(Sunset kayak tour #120)") {
		t.Fatal("last line missing")
	}
	if !strings.Contains(text, `\(continued\)`) || strings.Contains(text, "(Page 1 of 1)") {
		t.Fatal("expected several pages")
	}
	if !regexp.MustCompile(`\(Page (\d+) of (\d+)\)`).MatchString(text) {
		t.Fatal("no page numbers")
	}
}
