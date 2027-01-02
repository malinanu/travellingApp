package httpapi

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/passersby"
)

// Vendor "People passing by" (package passersby, migration 218): a weekly
// count of different travellers who came near a vendor's place, how many
// stopped in, and an offer idea for the traveller type that passes most.
// Only travellers with "Learn my taste" on (and Nearby alerts on, since the
// phone's geofences are what notice a pass) are counted, and no number
// under the admin's minimum is ever shown, to a vendor or an admin.

// Admin permissions (admin_access_control.go, feature "passers_by").
const (
	PermPassersByView = "passers_by.view"
	PermPassersByEdit = "passers_by.edit"
)

func (s *Server) registerPassersByAdminRoutes(r chi.Router) {
	r.With(s.RequireAdminPermission(PermPassersByView)).Get("/admin/passers-by", s.handleAdminPassersBy)
	r.With(s.RequireAdminPermission(PermPassersByView)).Get("/admin/settings/passers-by", s.handleAdminPassersBySettings)
	r.With(s.RequireAdminPermission(PermPassersByEdit)).Put("/admin/settings/passers-by", s.handleAdminPutPassersBySettings)
}

// passersByAllowed reports whether a vendor's plan reaches level ("none"
// means every plan).
func passersByAllowed(ent VendorEntitlements, level string) bool {
	switch level {
	case passersby.LevelNone:
		return true
	case passersby.LevelBasic:
		return ent.AtLeast(AnalyticsBasic)
	}
	return ent.AtLeast(AnalyticsFull)
}

// passersByWindow is the counting window: the last windowDays whole days
// in Sri Lanka, ending at the start of today.
func passersByWindow(now time.Time, windowDays int) (from, to time.Time) {
	to = colomboToday(now)
	return to.AddDate(0, 0, -windowDays), to
}

func vendorSegment(category string) string {
	if c, ok := domain.CategoryByID(category); ok {
		return string(c.Segment)
	}
	return ""
}

// vendorPassersBy is the vendor-facing view.
type vendorPassersBy struct {
	Enabled     bool               `json:"enabled"`
	From        string             `json:"from"`
	To          string             `json:"to"` // last day counted
	WindowDays  int                `json:"windowDays"`
	MinPeople   int                `json:"minPeople"`
	PassedBy    *int               `json:"passedBy"`
	StoppedIn   *int               `json:"stoppedIn"`
	TopType     *passersby.TopType `json:"topType"`
	Offer       *passersby.Offer   `json:"offer"`
	OfferLocked bool               `json:"offerLocked"` // the plan doesn't include offer ideas
}

// passersByForVendor builds a vendor's numbers. ok is false when the
// feature is off or the plan doesn't include the counts.
func (s *Server) passersByForVendor(ctx context.Context, v domain.Vendor, cfg passersby.Config, from, to time.Time) (vendorPassersBy, bool, error) {
	out := vendorPassersBy{
		Enabled: cfg.Enabled, WindowDays: cfg.WindowDays, MinPeople: cfg.MinPeople,
		From: from.Format("2006-01-02"), To: to.AddDate(0, 0, -1).Format("2006-01-02"),
	}
	ent := s.resolveVendorEntitlements(ctx, v)
	if !cfg.Enabled || !passersByAllowed(ent, cfg.CountLevel) {
		return out, false, nil
	}
	withOffer := passersByAllowed(ent, cfg.OfferLevel)
	out.OfferLocked = !withOffer
	counts, err := s.Store.PassersByCounts(ctx, v.ID, from, to, cfg.VisitMinMinutes)
	if err != nil {
		return out, false, err
	}
	r := cfg.Build(counts, v.Category, vendorSegment(v.Category), withOffer)
	out.PassedBy, out.StoppedIn, out.TopType, out.Offer = r.PassedBy, r.StoppedIn, r.TopType, r.Offer
	return out, true, nil
}

// handleVendorPassersBy: GET /vendor/insights/passers-by.
func (s *Server) handleVendorPassersBy(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireVendor(w, r)
	if !ok {
		return
	}
	cfg, err := s.Store.PassersBySettings(r.Context())
	if err != nil {
		writeInternalErr(w, err, "passers-by settings")
		return
	}
	from, to := passersByWindow(time.Now(), cfg.WindowDays)
	out, allowed, err := s.passersByForVendor(r.Context(), v, cfg, from, to)
	if err != nil {
		writeInternalErr(w, err, "vendor passers-by")
		return
	}
	if cfg.Enabled && !allowed {
		writeErr(w, http.StatusPaymentRequired, "People passing by comes with plans that include analytics. See the Subscription page.")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// passersByEmailLines are the weekly report email's rows, empty when there
// is nothing safe to show.
func passersByEmailLines(p *vendorPassersBy) (passed, offer string) {
	if p == nil || p.PassedBy == nil {
		return "", ""
	}
	passed = strconv.Itoa(*p.PassedBy)
	if p.StoppedIn != nil {
		passed += " (" + strconv.Itoa(*p.StoppedIn) + " stopped in)"
	}
	if p.Offer != nil {
		offer = p.Offer.Text + " (for " + p.Offer.TypeLabel + ")"
	}
	return passed, offer
}

// adminPassersByRow is one vendor on the admin page. Counts under the
// minimum stay hidden here too.
type adminPassersByRow struct {
	VendorID   string             `json:"vendorId"`
	VendorName string             `json:"vendorName"`
	Category   string             `json:"category"`
	PassedBy   *int               `json:"passedBy"`
	StoppedIn  *int               `json:"stoppedIn"`
	TopType    *passersby.TopType `json:"topType"`
	Offer      *passersby.Offer   `json:"offer"`
}

// handleAdminPassersBy: GET /admin/passers-by. Every vendor with at least
// the minimum number of passers-by in the window, most first.
func (s *Server) handleAdminPassersBy(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.PassersBySettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	from, to := passersByWindow(time.Now(), cfg.WindowDays)
	all, err := s.Store.PassersByAllVendors(r.Context(), from, to, cfg.VisitMinMinutes)
	if err != nil {
		storeErr(w, err)
		return
	}
	ids := make([]string, 0, len(all))
	for id, c := range all {
		if c.PassedBy >= cfg.MinPeople {
			ids = append(ids, id)
		}
	}
	vendors, err := s.Store.VendorsByIDs(r.Context(), ids)
	if err != nil {
		storeErr(w, err)
		return
	}
	rows := make([]adminPassersByRow, 0, len(ids))
	for _, id := range ids {
		v := vendors[id]
		res := cfg.Build(all[id], v.Category, vendorSegment(v.Category), true)
		if res.PassedBy == nil {
			continue
		}
		rows = append(rows, adminPassersByRow{VendorID: id, VendorName: v.Name, Category: v.Category,
			PassedBy: res.PassedBy, StoppedIn: res.StoppedIn, TopType: res.TopType, Offer: res.Offer})
	}
	sort.Slice(rows, func(i, j int) bool {
		if *rows[i].PassedBy != *rows[j].PassedBy {
			return *rows[i].PassedBy > *rows[j].PassedBy
		}
		return rows[i].VendorName < rows[j].VendorName
	})
	if len(rows) > 500 {
		rows = rows[:500]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": cfg.Enabled, "from": from.Format("2006-01-02"), "to": to.AddDate(0, 0, -1).Format("2006-01-02"),
		"windowDays": cfg.WindowDays, "minPeople": cfg.MinPeople, "vendors": rows,
	})
}

// handleAdminPassersBySettings: GET /admin/settings/passers-by.
func (s *Server) handleAdminPassersBySettings(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.PassersBySettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": cfg, "defaults": passersby.Defaults(), "floorPeople": passersby.FloorPeople,
		"levels": []string{passersby.LevelNone, passersby.LevelBasic, passersby.LevelFull},
	})
}

// handleAdminPutPassersBySettings: PUT /admin/settings/passers-by.
func (s *Server) handleAdminPutPassersBySettings(w http.ResponseWriter, r *http.Request) {
	var cfg passersby.Config
	if !readJSON(w, r, &cfg) {
		return
	}
	cfg.Clean()
	if err := cfg.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+".")
		return
	}
	before, err := s.Store.PassersBySettings(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SetPassersBySettings(r.Context(), cfg); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "settings.passers_by", "settings", passersby.SettingsKey, map[string]any{"from": before, "to": cfg})
	s.handleAdminPassersBySettings(w, r)
}
