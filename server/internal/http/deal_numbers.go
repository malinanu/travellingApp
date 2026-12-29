package httpapi

// Deals 5/8: per deal and per month, coupons claimed, visits the customer
// confirmed and visits staff scanned, always shown apart and never added
// together (domain/deal_numbers.go). Vendors see their own on the offer
// stats (GET /vendor/deal-numbers); admin sees every vendor for a month
// with the scan rate, flagging many claims with few scans
// (GET /admin/deal-numbers). Both read Store.DealMonthNumbers, which the
// monthly vendor report (Deals 7/8) uses too.

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

const (
	// dealNumbersMaxMonths caps how far back the vendor view goes.
	dealNumbersMaxMonths = 24
	dealNumbersDefMonths = 6
)

// dealScanAlert is when admin flags a vendor's month: at least MinClaims
// coupons claimed and a scan rate under RatePercent.
type dealScanAlert struct {
	RatePercent int `json:"threshold"`
	MinClaims   int `json:"minClaims"`
}

// dealScanAlertDefaults reads DEAL_SCAN_RATE_ALERT_PERCENT (default 30)
// and DEAL_SCAN_ALERT_MIN_CLAIMS (default 10).
func dealScanAlertDefaults() dealScanAlert {
	return dealScanAlert{
		RatePercent: envIntInRange("DEAL_SCAN_RATE_ALERT_PERCENT", 30, 0, 100),
		MinClaims:   envIntInRange("DEAL_SCAN_ALERT_MIN_CLAIMS", 10, 1, 100000),
	}
}

// flagged reports a low scan rate: enough claims and too few scans.
func (a dealScanAlert) flagged(n domain.DealNumbers) bool {
	r := n.ScanRate()
	return r != nil && n.Claimed >= a.MinClaims && *r < a.RatePercent
}

// dealMonths lists n months ending with now's month (Sri Lanka), oldest
// first, with the first instant of the oldest and of the month after now's.
func dealMonths(now time.Time, n int) (months []string, from, to time.Time) {
	this := statementMonthStart(now)
	from = this.AddDate(0, -(n - 1), 0)
	for m := from; m.Before(this.AddDate(0, 1, 0)); m = m.AddDate(0, 1, 0) {
		months = append(months, m.Format("2006-01"))
	}
	return months, from, this.AddDate(0, 1, 0)
}

type vendorDealNumbers struct {
	OfferID string                    `json:"offerId"`
	Title   string                    `json:"title"`
	Months  []domain.DealMonthNumbers `json:"months"`
}

type vendorDealNumbersResponse struct {
	Months []string                  `json:"months"`
	Deals  []vendorDealNumbers       `json:"deals"`
	Totals []domain.DealMonthNumbers `json:"totals"`
}

// vendorDealNumbersFrom groups rows (one vendor) by deal, one entry per
// month (zero when nothing happened), with per-month totals across deals.
func vendorDealNumbersFrom(months []string, rows []domain.DealMonthNumbers) vendorDealNumbersResponse {
	idx := map[string]int{}
	for i, m := range months {
		idx[m] = i
	}
	empty := func(offerID, title string) []domain.DealMonthNumbers {
		out := make([]domain.DealMonthNumbers, len(months))
		for i, m := range months {
			out[i] = domain.DealMonthNumbers{OfferID: offerID, OfferTitle: title, Month: m}
		}
		return out
	}
	res := vendorDealNumbersResponse{Months: months, Deals: []vendorDealNumbers{}, Totals: empty("", "")}
	byOffer := map[string]int{}
	for _, r := range rows {
		i, ok := idx[r.Month]
		if !ok {
			continue
		}
		d, ok := byOffer[r.OfferID]
		if !ok {
			d = len(res.Deals)
			byOffer[r.OfferID] = d
			res.Deals = append(res.Deals, vendorDealNumbers{OfferID: r.OfferID, Title: r.OfferTitle, Months: empty(r.OfferID, r.OfferTitle)})
		}
		if res.Deals[d].Title == "" {
			res.Deals[d].Title = r.OfferTitle
		}
		res.Deals[d].Months[i].VendorID = r.VendorID
		res.Deals[d].Months[i].DealNumbers = r.DealNumbers
		res.Totals[i].VendorID = r.VendorID
		res.Totals[i].DealNumbers = res.Totals[i].Add(r.DealNumbers)
	}
	sort.SliceStable(res.Deals, func(a, b int) bool {
		return strings.ToLower(res.Deals[a].Title) < strings.ToLower(res.Deals[b].Title)
	})
	return res
}

// handleVendorDealNumbers is GET /vendor/deal-numbers?months=6 (1-24).
func (s *Server) handleVendorDealNumbers(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	n := dealNumbersDefMonths
	if raw := r.URL.Query().Get("months"); raw != "" {
		m, err := strconv.Atoi(raw)
		if err != nil || m < 1 || m > dealNumbersMaxMonths {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("Months must be a whole number from 1 to %d.", dealNumbersMaxMonths))
			return
		}
		n = m
	}
	months, from, to := dealMonths(time.Now(), n)
	rows, err := s.Store.DealMonthNumbers(r.Context(), postgres.DealNumbersFilter{VendorID: v.ID, From: from, To: to})
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, vendorDealNumbersFrom(months, rows))
}

type adminVendorDealNumbers struct {
	VendorID   string `json:"vendorId"`
	VendorName string `json:"vendorName"`
	domain.DealNumbers
	Deals       int  `json:"deals"`
	ScanRate    *int `json:"scanRate"`
	LowScanRate bool `json:"lowScanRate"`
}

type adminDealNumbersResponse struct {
	Month string `json:"month"`
	dealScanAlert
	Vendors []adminVendorDealNumbers `json:"vendors"`
	Totals  domain.DealNumbers       `json:"totals"`
}

// adminDealNumbersFrom totals rows per vendor (all deals) and flags low
// scan rates, most claims first.
func adminDealNumbersFrom(month string, alert dealScanAlert, rows []domain.DealMonthNumbers, names map[string]string) adminDealNumbersResponse {
	res := adminDealNumbersResponse{Month: month, dealScanAlert: alert, Vendors: []adminVendorDealNumbers{}}
	at := map[string]int{}
	for _, r := range rows {
		i, ok := at[r.VendorID]
		if !ok {
			i = len(res.Vendors)
			at[r.VendorID] = i
			res.Vendors = append(res.Vendors, adminVendorDealNumbers{VendorID: r.VendorID, VendorName: names[r.VendorID]})
		}
		res.Vendors[i].DealNumbers = res.Vendors[i].Add(r.DealNumbers)
		res.Vendors[i].Deals++
		res.Totals = res.Totals.Add(r.DealNumbers)
	}
	for i := range res.Vendors {
		res.Vendors[i].ScanRate = res.Vendors[i].DealNumbers.ScanRate()
		res.Vendors[i].LowScanRate = alert.flagged(res.Vendors[i].DealNumbers)
	}
	sort.SliceStable(res.Vendors, func(a, b int) bool {
		if res.Vendors[a].Claimed != res.Vendors[b].Claimed {
			return res.Vendors[a].Claimed > res.Vendors[b].Claimed
		}
		return res.Vendors[a].VendorName < res.Vendors[b].VendorName
	})
	return res
}

// handleAdminDealNumbers is GET /admin/deal-numbers?month=2026-12
// &threshold=30&minClaims=10 (month defaults to this month; the alert to
// DEAL_SCAN_RATE_ALERT_PERCENT and DEAL_SCAN_ALERT_MIN_CLAIMS).
func (s *Server) handleAdminDealNumbers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from := statementMonthStart(time.Now())
	if m := q.Get("month"); m != "" {
		t, err := parseStatementMonth(m)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "The month must look like 2026-12.")
			return
		}
		from = t
	}
	alert := dealScanAlertDefaults()
	if raw := q.Get("threshold"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 100 {
			writeErr(w, http.StatusBadRequest, "The threshold must be a percent from 0 to 100.")
			return
		}
		alert.RatePercent = n
	}
	if raw := q.Get("minClaims"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100000 {
			writeErr(w, http.StatusBadRequest, "Minimum claims must be a whole number from 1 to 100000.")
			return
		}
		alert.MinClaims = n
	}
	rows, err := s.Store.DealMonthNumbers(r.Context(), postgres.DealNumbersFilter{From: from, To: from.AddDate(0, 1, 0)})
	if err != nil {
		storeErr(w, err)
		return
	}
	var ids []string
	seen := map[string]bool{}
	for _, row := range rows {
		if !seen[row.VendorID] {
			seen[row.VendorID] = true
			ids = append(ids, row.VendorID)
		}
	}
	vendors, err := s.Store.VendorsByIDs(r.Context(), ids)
	if err != nil {
		storeErr(w, err)
		return
	}
	names := map[string]string{}
	for id, v := range vendors {
		names[id] = v.Name
	}
	writeJSON(w, http.StatusOK, adminDealNumbersFrom(from.Format("2006-01"), alert, rows, names))
}
