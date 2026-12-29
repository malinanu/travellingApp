package httpapi

// Monthly vendor statement (email plan E16, V24).
//
// The hourly retention pass sends each approved business last month's
// statement once the set day and hour have passed (the 1st at 09:00
// Colombo time unless an admin changed it on the Email automations page).
// vendor_statement_sends makes it once per business per month. A month with
// nothing in it (no bookings, money or payouts) gets no email.
//
// The PDF is drawn when it is opened, from the same numbers, so nothing is
// stored: the email links to a signed, expiring URL, and the vendor portal
// can fetch any month with GET /vendor/monthly-statement.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

const vendorStatementLinkPath = "/vendor-statements/pdf"

// statementMonthStart is the first instant (Colombo) of t's month.
func statementMonthStart(t time.Time) time.Time {
	l := inSriLanka(t)
	return time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, l.Location())
}

// statementDue returns last month's first day and whether, at now, it's
// late enough to send its statements: on or after sendDay at sendHour.
func statementDue(now time.Time, sendDay, sendHour int) (time.Time, bool) {
	this := statementMonthStart(now)
	sendFrom := this.AddDate(0, 0, sendDay-1).Add(time.Duration(sendHour) * time.Hour)
	return this.AddDate(0, -1, 0), !now.Before(sendFrom)
}

// RunVendorStatements sends every statement due at now. Exported so tests
// can drive it with a fixed clock.
func (s *Server) RunVendorStatements(ctx context.Context, now time.Time) {
	auto := s.emailAutomation(ctx)
	if !auto.enabled(emailVendorMonthlyStatement) {
		return
	}
	month, due := statementDue(now,
		auto.timing(emailVendorMonthlyStatement, timingSendDay), auto.timing(emailVendorMonthlyStatement, timingSendHour))
	if !due {
		return
	}
	vendors, err := s.Store.Vendors(ctx, string(domain.VendorApproved))
	if err != nil {
		log.Printf("monthly statement: list approved vendors failed: %v", err)
		return
	}
	linkDays := auto.timing(emailVendorMonthlyStatement, timingLinkDays)
	for _, v := range vendors {
		if ctx.Err() != nil {
			return
		}
		s.sendVendorStatement(ctx, v, month, now, linkDays)
	}
}

func (s *Server) sendVendorStatement(ctx context.Context, v domain.Vendor, month, now time.Time, linkDays int) {
	owner, err := s.Store.VendorOwner(ctx, v.ID)
	if errors.Is(err, postgres.ErrNotFound) {
		return
	}
	if err != nil {
		log.Printf("monthly statement: load owner failed (vendor_id=%s): %v", v.ID, err)
		return
	}
	if owner.Email == "" || !owner.NotifyPayouts {
		return
	}
	claimed, err := s.Store.ClaimVendorStatement(ctx, v.ID, month)
	if err != nil || !claimed {
		if err != nil {
			log.Printf("monthly statement: claim month failed (vendor_id=%s month=%s): %v", v.ID, month.Format("2006-01"), err)
		}
		return
	}
	st, err := s.Store.VendorMonthStatement(ctx, v.ID, month, month.AddDate(0, 1, 0))
	if err == nil && !st.HasActivity() {
		return // nothing happened; the claim marks the month done
	}
	if err == nil {
		link := s.vendorStatementURL(v.ID, month, now.AddDate(0, 0, linkDays))
		err = s.queueEmail(ctx, outEmail{Key: emailVendorMonthlyStatement, To: owner.Email, ToUserID: owner.ID,
			Subject:        fmt.Sprintf("Your %s statement for %s — %s", brand.Name, month.Format("January 2006"), v.Name),
			HTML:           renderEmail(statementMail(liveEmailCopy, v.Name, st, link, s.VendorAppURL+"/earnings")),
			IdempotencyKey: emailVendorMonthlyStatement + ":" + v.ID + ":" + month.Format("2006-01")})
	}
	if err != nil {
		log.Printf("monthly statement: statement not sent, will retry (vendor_id=%s month=%s): %v", v.ID, month.Format("2006-01"), err)
		if rerr := s.Store.ReleaseVendorStatement(ctx, v.ID, month); rerr != nil {
			log.Printf("monthly statement: release month failed, it won't be retried (vendor_id=%s month=%s): %v", v.ID, month.Format("2006-01"), rerr)
		}
	}
}

// ---- the email ----

func statementTemplate() *emailTemplateDef {
	return &emailTemplateDef{
		Key: emailVendorMonthlyStatement,
		Vars: []copyVar{varBusiness,
			{"month", "The statement's month", "December 2026"}},
		Slots: standard("Your {brand} statement for {month} — {business}",
			"Bookings, commission and payouts for {month}.",
			"Your statement for {month}",
			"Here is how {month} went for {business} on {brand}: the bookings that took place, what you earned after commission, and the payouts we sent.",
			"Download the PDF statement",
			"The download link works for a limited time. You can always see your earnings in the vendor portal.",
			"You're receiving this monthly statement as the owner of a {brand} business. Turn it off under Account > Notifications > Payout emails."),
		Preview: one(func(src copySource) mail.Email {
			return statementMail(src, sampleBusiness, sampleStatement(), sampleLink, samplePortalURL+"/earnings")
		}),
	}
}

func sampleStatement() postgres.VendorMonthStatement {
	from := statementMonthStart(sampleTime).AddDate(0, -1, 0)
	return postgres.VendorMonthStatement{
		From: from, To: from.AddDate(0, 1, 0), Currency: domain.CurrencyLKR,
		Bookings: 14, CheckedIn: 12, NoShows: 1, Cancelled: 2, Guests: 31,
		PaidBookings: 9, GrossMinor: 8100000, CommissionMinor: 810000,
		BookingNetMinor: 7290000, PerGuestFeesMinor: -60000, RefundsMinor: -45000, EarningsMinor: 7185000, LedgerEntries: 12,
		Payouts:      []postgres.StatementPayout{{ID: "sample-payout", PaidAt: from.AddDate(0, 0, 14), AmountMinor: 4500000, BankReference: "REF-0001"}},
		PaidOutMinor: 4500000, BalanceMinor: 2685000,
	}
}

// signedMoney is formatMoney with a minus sign for negative amounts.
func signedMoney(minor int64, currency string) string {
	if minor < 0 {
		return "-" + formatMoney(-minor, currency)
	}
	return formatMoney(minor, currency)
}

// statementLines are the statement's figures, shared by the email and
// the PDF so they always agree.
func statementLines(st postgres.VendorMonthStatement) (bookings, money []mail.Detail) {
	bookings = []mail.Detail{
		{Label: "Bookings that took place", Value: strconv.Itoa(st.Bookings)},
		{Label: "Checked in", Value: strconv.Itoa(st.CheckedIn)},
		{Label: "No-shows", Value: strconv.Itoa(st.NoShows)},
		{Label: "Cancelled", Value: strconv.Itoa(st.Cancelled)},
		{Label: "Guests", Value: strconv.Itoa(st.Guests)},
	}
	cur := st.Currency
	money = []mail.Detail{
		{Label: fmt.Sprintf("Paid bookings (%d), total paid by guests", st.PaidBookings), Value: formatMoney(st.GrossMinor, cur)},
		{Label: brand.Name + " commission", Value: signedMoney(-st.CommissionMinor, cur)},
		{Label: "Your share of paid bookings", Value: signedMoney(st.BookingNetMinor, cur)},
	}
	if st.PerGuestFeesMinor != 0 {
		money = append(money, mail.Detail{Label: "Per-guest fees", Value: signedMoney(st.PerGuestFeesMinor, cur)})
	}
	if st.RefundsMinor != 0 {
		money = append(money, mail.Detail{Label: "Refunds to guests (your share)", Value: signedMoney(st.RefundsMinor, cur)})
	}
	if st.AdjustmentsMinor != 0 {
		money = append(money, mail.Detail{Label: "Adjustments", Value: signedMoney(st.AdjustmentsMinor, cur)})
	}
	money = append(money,
		mail.Detail{Label: "Net earnings this month", Value: signedMoney(st.EarningsMinor, cur)},
		mail.Detail{Label: fmt.Sprintf("Payouts sent (%d)", len(st.Payouts)), Value: formatMoney(st.PaidOutMinor, cur)},
		mail.Detail{Label: balanceLabel(st), Value: formatMoney(abs64(st.BalanceMinor), cur)},
	)
	return bookings, money
}

func balanceLabel(st postgres.VendorMonthStatement) string {
	if st.BalanceMinor < 0 {
		return "You owed " + brand.Name + " at month end"
	}
	return "Owed to you at month end"
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func statementMail(src copySource, business string, st postgres.VendorMonthStatement, pdfURL, earningsURL string) mail.Email {
	c := copyOf(src, emailVendorMonthlyStatement, copyVars{"business": business, "month": st.From.Format("January 2006")})
	bookings, money := statementLines(st)
	e := mail.Email{
		Preheader: c.T("preheader"),
		Title:     c.T("title"),
		Intro:     c.P("intro"),
		Details:   append(bookings, money...),
		Note:      c.T("note"),
		Footer:    c.T("footer"),
	}
	if pdfURL != "" {
		e.Button = mail.Button{Label: c.T("button"), URL: pdfURL}
	} else {
		e.Button = mail.Button{Label: c.T("button"), URL: earningsURL}
	}
	return e
}

// ---- signed PDF links ----

func (s *Server) vendorStatementLinkKey() []byte { return s.Tokens.DeriveKey("vendor-statement-link") }

func vendorStatementSig(key []byte, vendorID, month string, exp int64) string {
	m := hmac.New(sha256.New, key)
	fmt.Fprintf(m, "1|%s|%s|%d", vendorID, month, exp)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

// vendorStatementURL is a signed link to the month's PDF that works until
// exp, or "" when links can't be made (no signing secret or no public
// https API URL).
func (s *Server) vendorStatementURL(vendorID string, month, exp time.Time) string {
	key := s.vendorStatementLinkKey()
	if len(key) == 0 || !strings.HasPrefix(s.PublicAPIURL, "https://") {
		return ""
	}
	m := month.Format("2006-01")
	q := url.Values{"v": {vendorID}, "m": {m}, "e": {strconv.FormatInt(exp.Unix(), 10)}}
	q.Set("s", vendorStatementSig(key, vendorID, m, exp.Unix()))
	return strings.TrimRight(s.PublicAPIURL, "/") + vendorStatementLinkPath + "?" + q.Encode()
}

// verifyVendorStatementLink checks a link's signature and expiry.
func verifyVendorStatementLink(key []byte, q url.Values, now time.Time) (vendorID string, month time.Time, expired, ok bool) {
	vendorID, m, sig := q.Get("v"), q.Get("m"), q.Get("s")
	exp, err := strconv.ParseInt(q.Get("e"), 10, 64)
	if len(key) == 0 || vendorID == "" || err != nil || len(vendorID) > 100 {
		return "", time.Time{}, false, false
	}
	if !hmac.Equal([]byte(sig), []byte(vendorStatementSig(key, vendorID, m, exp))) {
		return "", time.Time{}, false, false
	}
	month, err = parseStatementMonth(m)
	if err != nil {
		return "", time.Time{}, false, false
	}
	return vendorID, month, now.Unix() > exp, true
}

// parseStatementMonth reads "2026-11" as the first instant of that month
// in Sri Lanka.
func parseStatementMonth(m string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01", m, sriLankaLocation)
	if err != nil {
		return time.Time{}, err
	}
	return t, nil
}

func (s *Server) registerVendorStatementLinkRoute(r chi.Router) {
	r.Get(vendorStatementLinkPath, s.handleVendorStatementLink)
}

// handleVendorStatementLink serves the PDF behind an emailed link. The
// signature is the only credential, so the response is never cached and
// sends no Referer.
func (s *Server) handleVendorStatementLink(w http.ResponseWriter, r *http.Request) {
	vendorID, month, expired, ok := verifyVendorStatementLink(s.vendorStatementLinkKey(), r.URL.Query(), time.Now())
	switch {
	case !ok:
		writeErr(w, http.StatusNotFound, "This statement link isn't valid.")
		return
	case expired:
		writeErr(w, http.StatusGone, "This statement link has expired. You can download your statements from the vendor portal.")
		return
	}
	v, err := s.Store.VendorByID(r.Context(), vendorID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "This statement link isn't valid.")
			return
		}
		storeErr(w, err)
		return
	}
	s.writeStatementPDF(w, r, v, month)
}

// handleVendorMonthlyStatement is the portal's statement for ?month=
// (YYYY-MM, default last month): JSON, or the PDF with ?format=pdf. The
// current month is allowed and shows the month so far.
func (s *Server) handleVendorMonthlyStatement(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	now := time.Now()
	month := statementMonthStart(now).AddDate(0, -1, 0)
	if m := r.URL.Query().Get("month"); m != "" {
		t, err := parseStatementMonth(m)
		if err != nil || t.After(now) || t.Year() < 2020 {
			writeErr(w, http.StatusBadRequest, "Choose this month or an earlier one (as YYYY-MM).")
			return
		}
		month = t
	}
	if r.URL.Query().Get("format") == "pdf" {
		s.writeStatementPDF(w, r, v, month)
		return
	}
	st, err := s.Store.VendorMonthStatement(r.Context(), v.ID, month, month.AddDate(0, 1, 0))
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) writeStatementPDF(w http.ResponseWriter, r *http.Request, v domain.Vendor, month time.Time) {
	st, err := s.Store.VendorMonthStatement(r.Context(), v.ID, month, month.AddDate(0, 1, 0))
	if err != nil {
		storeErr(w, err)
		return
	}
	body := statementPDF(v, st, time.Now())
	h := w.Header()
	h.Set("Content-Type", "application/pdf")
	h.Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s-statement-%s.pdf"`, strings.ToLower(brand.Name), month.Format("2006-01")))
	h.Set("Cache-Control", "private, no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
