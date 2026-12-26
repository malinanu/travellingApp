package pdfdoc

import (
	"fmt"
	"strings"

	"github.com/spotto/server/internal/brand"
)

// Statement is the content of one financial document: a receipt, an
// invoice, a refund note or a payout statement. Every field is plain
// text, already formatted (amounts with their currency, dates in the
// reader's time zone), so the same Statement always renders the same PDF.
// It is stored as JSON when a document is issued.
type Statement struct {
	Brand  string `json:"brand"`  // shown in the header band
	Title  string `json:"title"`  // "Receipt", "Tax invoice", ...
	Number string `json:"number"` // document number, set when issued
	Date   string `json:"date"`   // issue date, formatted

	Seller Party `json:"seller"`
	// Customer is who the document is for ("Billed to", "Paid to").
	Customer Party `json:"customer"`
	// Meta are extra reference lines beside the number and date
	// (booking code, payment method, period).
	Meta []Pair `json:"meta,omitempty"`

	// Lines are the items; DescriptionLabel and AmountLabel head the two
	// columns ("Description" and "Amount" when empty).
	DescriptionLabel string `json:"descriptionLabel,omitempty"`
	AmountLabel      string `json:"amountLabel,omitempty"`
	Lines            []Line `json:"lines"`
	// Totals print under the lines, right-aligned; the last one is the
	// grand total and prints bold.
	Totals []Pair `json:"totals,omitempty"`

	Notes  []string `json:"notes,omitempty"`
	Footer string   `json:"footer,omitempty"`
}

// Party is a named block of address-like lines.
type Party struct {
	Label string   `json:"label"`
	Name  string   `json:"name"`
	Lines []string `json:"lines,omitempty"`
}

// Pair is a label and its value.
type Pair struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Line is one item row: a description, an optional smaller detail line
// under it, and its amount.
type Line struct {
	Description string `json:"description"`
	Detail      string `json:"detail,omitempty"`
	Amount      string `json:"amount"`
}

// Palette: the app's colours (app/lib/core/theme/palette.dart), as in the
// branded emails.
var (
	colTeal  = Hex("#0B4A54")
	colInk   = Hex("#103D3A")
	colMuted = Hex("#6C8582")
	colRule  = Hex("#E7E1D4")
	colSand  = Hex("#FBF6ED")
	colSun   = Hex("#F6B81E")
	colWhite = Color{1, 1, 1}
)

const (
	margin   = 48.0
	bottom   = PageHeight - 64 // content stops here; the footer sits below
	amountW  = 130.0           // width of the amount column
	bodySize = 10.0
)

// Render lays the statement out on A4 pages and returns the PDF.
func Render(s Statement) ([]byte, error) {
	title := strings.TrimSpace(s.Title + " " + s.Number)
	w := NewWriter(title)
	r := &renderer{w: w, s: s}
	r.header()
	r.parties()
	r.lines()
	r.totals()
	r.notes()
	r.footers()
	return w.Bytes()
}

type renderer struct {
	w *Writer
	s Statement
	y float64
}

// need starts a new page when h more points won't fit on this one.
func (r *renderer) need(h float64) {
	if r.y+h <= bottom {
		return
	}
	r.w.AddPage()
	r.continuationHeader()
}

func (r *renderer) header() {
	w := r.w
	w.Rect(0, 0, PageWidth, 96, colTeal)
	w.Rect(0, 96, PageWidth, 4, colSun)
	brandName := r.s.Brand
	if brandName == "" {
		brandName = brand.Name
	}
	w.Text(margin, 56, 26, true, colSand, brandName)
	w.Text(margin+TextWidth(brandName, 26, true), 56, 26, true, colSun, ".")
	w.TextRight(PageWidth-margin, 50, 18, true, colWhite, r.s.Title)
	if r.s.Number != "" {
		w.TextRight(PageWidth-margin, 70, 10, false, colSand, r.s.Number)
	}
	r.y = 132
}

func (r *renderer) continuationHeader() {
	w := r.w
	w.Rect(0, 0, PageWidth, 40, colTeal)
	w.Text(margin, 26, 12, true, colSand, r.s.Brand)
	w.TextRight(PageWidth-margin, 26, 10, false, colSand, strings.TrimSpace(r.s.Title+" "+r.s.Number)+" (continued)")
	r.y = 72
	if len(r.s.Lines) > 0 {
		r.tableHead()
	}
}

// party draws one block at x, at most width wide, and returns its height.
func (r *renderer) party(p Party, x, y, width float64) float64 {
	w := r.w
	h := 0.0
	if p.Label != "" {
		w.Text(x, y+h, 8, true, colMuted, strings.ToUpper(p.Label))
		h += 14
	}
	if p.Name != "" {
		for _, ln := range Wrap(p.Name, 11, true, width) {
			w.Text(x, y+h, 11, true, colInk, ln)
			h += 15
		}
	}
	for _, l := range p.Lines {
		for _, ln := range Wrap(l, 9, false, width) {
			w.Text(x, y+h, 9, false, colMuted, ln)
			h += 12
		}
	}
	return h
}

func (r *renderer) parties() {
	colW := (PageWidth - 2*margin - 24) / 2
	left := r.party(r.s.Seller, margin, r.y, colW)

	// Right column: number, date and meta as label/value rows.
	x := margin + colW + 24
	meta := []Pair{}
	if r.s.Number != "" {
		meta = append(meta, Pair{"Number", r.s.Number})
	}
	if r.s.Date != "" {
		meta = append(meta, Pair{"Date", r.s.Date})
	}
	meta = append(meta, r.s.Meta...)
	right := 0.0
	labelW := 0.0
	for _, m := range meta {
		if lw := TextWidth(m.Label, 9, false); lw > labelW {
			labelW = lw
		}
	}
	if labelW > colW/2 {
		labelW = colW / 2
	}
	for _, m := range meta {
		vals := Wrap(m.Value, 9, true, colW-labelW-10)
		r.w.Text(x, r.y+right, 9, false, colMuted, m.Label)
		for _, v := range vals {
			r.w.Text(x+labelW+10, r.y+right, 9, true, colInk, v)
			right += 13
		}
		if len(vals) == 0 {
			right += 13
		}
	}
	r.y += max(left, right) + 18

	if r.s.Customer.Name != "" || len(r.s.Customer.Lines) > 0 {
		r.y += r.party(r.s.Customer, margin, r.y, PageWidth-2*margin) + 18
	}
}

func (r *renderer) tableHead() {
	w := r.w
	w.Rect(margin, r.y, PageWidth-2*margin, 22, colSand)
	desc := r.s.DescriptionLabel
	if desc == "" {
		desc = "Description"
	}
	amt := r.s.AmountLabel
	if amt == "" {
		amt = "Amount"
	}
	w.Text(margin+10, r.y+15, 8, true, colMuted, strings.ToUpper(desc))
	w.TextRight(PageWidth-margin-10, r.y+15, 8, true, colMuted, strings.ToUpper(amt))
	r.y += 30
}

func (r *renderer) lines() {
	if len(r.s.Lines) == 0 {
		return
	}
	r.need(60)
	r.tableHead()
	descW := PageWidth - 2*margin - amountW - 20
	for _, l := range r.s.Lines {
		desc := Wrap(l.Description, bodySize, false, descW)
		detail := []string{}
		if l.Detail != "" {
			detail = Wrap(l.Detail, 8.5, false, descW)
		}
		h := float64(len(desc))*13 + float64(len(detail))*11 + 10
		r.need(h)
		y := r.y + 2
		r.w.TextRight(PageWidth-margin-10, y+8, bodySize, false, colInk, l.Amount)
		for _, ln := range desc {
			r.w.Text(margin+10, y+8, bodySize, false, colInk, ln)
			y += 13
		}
		for _, ln := range detail {
			r.w.Text(margin+10, y+7, 8.5, false, colMuted, ln)
			y += 11
		}
		r.y += h
		r.w.Line(margin, r.y-4, PageWidth-margin, r.y-4, 0.5, colRule)
	}
	r.y += 6
}

func (r *renderer) totals() {
	if len(r.s.Totals) == 0 {
		return
	}
	r.need(float64(len(r.s.Totals))*18 + 10)
	right := PageWidth - margin - 10
	labelRight := right - amountW
	for i, t := range r.s.Totals {
		last := i == len(r.s.Totals)-1
		if last && len(r.s.Totals) > 1 {
			r.w.Line(labelRight-120, r.y-2, PageWidth-margin, r.y-2, 0.8, colInk)
			r.y += 6
		}
		size := bodySize
		if last {
			size = 12
		}
		r.w.TextRight(labelRight, r.y+10, size, last, colMuted, t.Label)
		r.w.TextRight(right, r.y+10, size, last, colInk, t.Value)
		r.y += 18
	}
	r.y += 10
}

func (r *renderer) notes() {
	width := PageWidth - 2*margin
	for _, n := range r.s.Notes {
		lines := Wrap(n, 9, false, width)
		r.need(float64(len(lines))*12 + 6)
		for _, ln := range lines {
			r.w.Text(margin, r.y+9, 9, false, colMuted, ln)
			r.y += 12
		}
		r.y += 6
	}
}

// footers writes the footer and page numbers once the page count is known.
func (r *renderer) footers() {
	n := r.w.PageCount()
	for i := 0; i < n; i++ {
		r.w.SetPage(i)
		r.w.Line(margin, PageHeight-44, PageWidth-margin, PageHeight-44, 0.5, colRule)
		footer := Wrap(r.s.Footer, 7.5, false, PageWidth-2*margin-70)
		if len(footer) > 2 {
			footer = footer[:2]
		}
		for j, ln := range footer {
			r.w.Text(margin, PageHeight-32+float64(j)*10, 7.5, false, colMuted, ln)
		}
		r.w.TextRight(PageWidth-margin, PageHeight-32, 7.5, false, colMuted, fmt.Sprintf("Page %d of %d", i+1, n))
	}
}
