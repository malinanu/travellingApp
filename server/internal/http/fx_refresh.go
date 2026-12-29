package httpapi

// fx_refresh: the worker fetches public exchange rates for every currency a
// gateway charges in (PayPal's USD today), keeps them as suggestions beside
// the rates finance sets, and alerts loudly before a rate goes stale and
// checkouts in that currency stop. When a rate finance set is about to go
// stale and the public rate is close to it, the task refreshes it, so
// PayPal checkout doesn't stop because nobody typed a rate that week.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/spotto/server/internal/domain"
)

const (
	fxRefreshInterval = 6 * time.Hour
	// fxAutoApplyMaxDriftBps: the public rate replaces finance's only
	// within 10% of it. Further apart, a person decides.
	fxAutoApplyMaxDriftBps = 1000
	// fxSetByAuto marks a rate the task applied (set_by), followed by the
	// source's host.
	fxSetByAuto = "auto:"
)

var fxHTTPClient = &http.Client{Timeout: 20 * time.Second}

// fxSourceDoc is the open.er-api.com /v6/latest/<base> document.
type fxSourceDoc struct {
	Result   string             `json:"result"`
	BaseCode string             `json:"base_code"`
	Rates    map[string]float64 `json:"rates"`
}

// fetchFxRates returns LKR per unit, in micros, for each of currencies.
func fetchFxRates(ctx context.Context, sourceURL string, currencies []string) (map[string]int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return nil, fmt.Errorf("fx source: build request for %s: %w", sourceHost(sourceURL), err)
	}
	resp, err := fxHTTPClient.Do(req)
	if err != nil {
		// A *url.Error repeats the whole URL, which can carry the source's
		// API key in its path; keep only the host and the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("fx source: request to %s: %w", sourceHost(sourceURL), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fx source: %s answered HTTP %d", sourceHost(sourceURL), resp.StatusCode)
	}
	var doc fxSourceDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("fx source: decode answer from %s: %w", sourceHost(sourceURL), err)
	}
	if doc.Result != "" && doc.Result != "success" {
		return nil, fmt.Errorf("fx source: result %q", doc.Result)
	}
	lkr := doc.Rates[domain.CurrencyLKR]
	if lkr <= 0 {
		return nil, errors.New("fx source: no LKR rate")
	}
	out := make(map[string]int64, len(currencies))
	for _, c := range currencies {
		per := doc.Rates[c]
		if c == doc.BaseCode && per == 0 {
			per = 1
		}
		if per <= 0 {
			continue
		}
		micros := int64(math.Round(lkr / per * 1_000_000))
		// Same bounds finance's form takes: 1 to 100,000 LKR per unit.
		if micros < 1_000_000 || micros > 100_000*1_000_000 {
			continue
		}
		out[c] = micros
	}
	return out, nil
}

// fxDriftBps is how far suggested is from current, in basis points of
// current.
func fxDriftBps(current, suggested int64) int64 {
	if current <= 0 {
		return math.MaxInt64
	}
	d := suggested - current
	if d < 0 {
		d = -d
	}
	return d * 10_000 / current
}

// fxDecision is what the task does about one currency.
type fxDecision int

const (
	fxKeep        fxDecision = iota // rate is fresh, or nothing to do
	fxApply                         // refresh finance's rate with the public one
	fxAlertDrift                    // about to go stale, public rate too far off
	fxAlertNoRate                   // a gateway needs it and none was ever set
	fxAlertStale                    // about to go stale, nothing to refresh it with
)

func decideFx(current *domain.FxRate, suggested int64, autoApply bool, now time.Time) fxDecision {
	if current == nil {
		return fxAlertNoRate
	}
	if !current.StaleSoon(now) {
		return fxKeep
	}
	if suggested <= 0 || !autoApply {
		return fxAlertStale
	}
	if fxDriftBps(current.LKRPerUnitMicros, suggested) > fxAutoApplyMaxDriftBps {
		return fxAlertDrift
	}
	return fxApply
}

// fxCurrencies lists the currencies that need a rate: every enabled
// gateway's charge currency other than LKR, and any finance has set.
func (s *Server) fxCurrencies(rates []domain.FxRate) []string {
	set := map[string]bool{}
	if s.Payments != nil {
		for _, g := range s.Payments.Enabled() {
			if c := g.ChargeCurrency(); c != domain.CurrencyLKR {
				set[c] = true
			}
		}
	}
	for _, r := range rates {
		set[r.Currency] = true
	}
	out := make([]string, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// runFxRefresh is one pass of the fx_refresh task. It returns an error
// (so River retries) only when it couldn't fetch or store rates; alerts
// are logs with an "ALERT fx:" prefix for log-based alerting.
func (s *Server) runFxRefresh(ctx context.Context) error {
	rates, err := s.Store.FxRates(ctx)
	if err != nil {
		return fmt.Errorf("fx refresh: load current rates: %w", err)
	}
	currencies := s.fxCurrencies(rates)
	if len(currencies) == 0 {
		return nil
	}
	byCur := make(map[string]domain.FxRate, len(rates))
	for _, r := range rates {
		byCur[r.Currency] = r
	}

	source := s.FxSourceURL
	fetched := map[string]int64{}
	var fetchErr error
	if source != "" {
		fetched, fetchErr = fetchFxRates(ctx, source, currencies)
		if fetchErr != nil {
			log.Printf("fx refresh: fetch: %v", fetchErr)
		}
	}
	setBy := fxSetByAuto + sourceHost(source)
	now := time.Now()
	for _, c := range currencies {
		sug := fetched[c]
		if sug > 0 {
			if err := s.Store.SetFxSuggestion(ctx, c, sug, sourceHost(source)); err != nil {
				return fmt.Errorf("fx refresh: save %s suggestion: %w", c, err)
			}
		}
		var cur *domain.FxRate
		if r, ok := byCur[c]; ok {
			cur = &r
		}
		switch decideFx(cur, sug, s.FxAutoApply, now) {
		case fxApply:
			if _, err := s.Store.SetFxRate(ctx, c, sug, setBy); err != nil {
				return fmt.Errorf("fx refresh: apply %s rate: %w", c, err)
			}
			log.Printf("fx refresh: %s rate refreshed from %s to %s LKR (%s)", c,
				fmtRate(cur.LKRPerUnitMicros), fmtRate(sug), setBy)
		case fxAlertDrift:
			log.Printf("ALERT fx: %s rate %s LKR goes stale at %s; public rate %s LKR is %d%% away, so it was not applied. Set the rate in admin finance.",
				c, fmtRate(cur.LKRPerUnitMicros), cur.StaleAt().Format(time.RFC3339), fmtRate(sug), fxDriftBps(cur.LKRPerUnitMicros, sug)/100)
		case fxAlertStale:
			state := "goes stale"
			if cur.Stale(now) {
				state = "went stale"
			}
			log.Printf("ALERT fx: %s rate %s at %s and could not be refreshed automatically; %s checkout stops (or has stopped). Set the rate in admin finance.",
				c, state, cur.StaleAt().Format(time.RFC3339), c)
		case fxAlertNoRate:
			log.Printf("ALERT fx: no %s rate set, so gateways charging %s are off at checkout. Set one in admin finance (public rate: %s LKR).",
				c, c, fmtRate(sug))
		}
	}
	// A failed fetch is retried by River; the alerts above still went out.
	return fetchErr
}

func sourceHost(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

func fmtRate(micros int64) string {
	if micros <= 0 {
		return "none"
	}
	return fmt.Sprintf("%d.%02d", micros/1_000_000, (micros%1_000_000)/10_000)
}
