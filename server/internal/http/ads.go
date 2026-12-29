package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/geo"
	"github.com/spotto/server/internal/store/postgres"
)

// Admin permissions for ads (see MasterCommandCenterFeatures).
const (
	PermAdsView   = "ads.view"
	PermAdsReview = "ads.review"
	PermAdsManage = "ads.manage"
)

const (
	adMaxCampaignDays   = 90
	adMaxImpressions    = 5_000_000
	adMaxVideoBytes     = 20 << 20
	adMaxKeywords       = 20
	adMaxVenues         = 200
	adServedVenues      = 5
	adAlcoholCategoryID = "alcohol-brand"
)

// ---- traveller: serving ----

// handleServeAds picks up to `limit` ads for a placement. Each comes with
// the campaign's venues nearest to the traveller, so a brand ad (Lion,
// Red Bull) can say which bar near you has it.
func (s *Server) handleServeAds(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	q := r.URL.Query()
	placement := q.Get("placement")
	if !domain.AdPlacements[placement] {
		writeErr(w, http.StatusBadRequest, "That ad placement isn't one we know.")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 {
		limit = 1
	}
	if limit > 3 {
		limit = 3
	}
	lat, latErr := strconv.ParseFloat(q.Get("lat"), 64)
	lng, lngErr := strconv.ParseFloat(q.Get("lng"), 64)
	hasLoc := latErr == nil && lngErr == nil && !(lat == 0 && lng == 0)
	query := strings.TrimSpace(q.Get("q"))
	if len(query) > 80 {
		query = query[:80]
	}
	category := q.Get("category")
	if placement == domain.AdPlacementSearch && query == "" && category == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ads": []domain.ServedAd{}})
		return
	}

	ctx := r.Context()
	adult, err := s.Store.UserAdultConfirmed(ctx, c.Subject)
	if err != nil {
		storeErr(w, err)
		return
	}
	now := time.Now()
	day := colomboToday(now)
	cands, err := s.Store.ServableAdCampaigns(ctx, placement, c.Subject, adult, now, day)
	if err != nil {
		storeErr(w, err)
		return
	}
	regionID := ""
	if hasLoc {
		regionID = s.nearestAdRegionID(ctx, lat, lng) // areas.go: same regions as the campaign editor
	}
	terms := adQueryTerms(query)
	var eligible []postgres.AdCandidate
	for _, cand := range cands {
		camp := cand.Campaign
		if len(camp.RegionIDs) > 0 && (regionID == "" || !containsStr(camp.RegionIDs, regionID)) {
			continue
		}
		if placement == domain.AdPlacementSearch && !adMatchesSearch(camp, terms, query, category) {
			continue
		}
		eligible = append(eligible, cand)
	}
	picked := pickAds(eligible, limit, now, rand.Float64)

	out := make([]domain.ServedAd, 0, len(picked))
	ids := make([]string, 0, len(picked))
	for _, cand := range picked {
		out = append(out, s.servedAd(cand, placement, hasLoc, lat, lng))
		ids = append(ids, cand.Campaign.ID)
	}
	if err := s.Store.RecordAdServes(ctx, c.Subject, ids, day); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ads": out})
}

// servedAd shapes one candidate for the app: one creative (rotated), and
// the venues nearest first.
func (s *Server) servedAd(cand postgres.AdCandidate, placement string, hasLoc bool, lat, lng float64) domain.ServedAd {
	camp := cand.Campaign
	cr := cand.Creatives[rand.IntN(len(cand.Creatives))]
	cr.MediaURL = s.signMediaPath(cr.MediaURL)
	if cr.PosterURL != "" {
		cr.PosterURL = s.signMediaPath(cr.PosterURL)
	}
	venues := append([]domain.AdVenue(nil), cand.Venues...)
	if hasLoc {
		for i := range venues {
			d := geo.HaversineKm(lat, lng, venues[i].Lat, venues[i].Lng)
			d = float64(int(d*10+0.5)) / 10
			venues[i].DistanceKm = &d
		}
		sort.SliceStable(venues, func(i, j int) bool { return *venues[i].DistanceKm < *venues[j].DistanceKm })
	}
	if len(venues) > adServedVenues {
		venues = venues[:adServedVenues]
	}
	ad := domain.ServedAd{
		CampaignID: camp.ID, Objective: camp.Objective, AdvertiserName: camp.AdvertiserName,
		Placement: placement, Creative: cr, OfferID: camp.OfferID, Venues: venues,
	}
	if len(venues) > 0 {
		ad.NearestVenue = &venues[0]
	}
	return ad
}

// pickAds chooses up to n distinct campaigns, weighted by how far each is
// behind its even daily pace, so budgets spread over the whole flight.
func pickAds(cands []postgres.AdCandidate, n int, now time.Time, rnd func() float64) []postgres.AdCandidate {
	type weighted struct {
		c postgres.AdCandidate
		w float64
	}
	pool := make([]weighted, 0, len(cands))
	for _, c := range cands {
		pool = append(pool, weighted{c, adPaceWeight(c, now)})
	}
	var out []postgres.AdCandidate
	for len(out) < n && len(pool) > 0 {
		var total float64
		for _, p := range pool {
			total += p.w
		}
		x := rnd() * total
		idx := len(pool) - 1
		for i, p := range pool {
			if x < p.w {
				idx = i
				break
			}
			x -= p.w
		}
		out = append(out, pool[idx].c)
		pool = append(pool[:idx], pool[idx+1:]...)
	}
	return out
}

// adPaceWeight is how many impressions the campaign still needs today to
// stay on an even pace (at least 1).
func adPaceWeight(c postgres.AdCandidate, now time.Time) float64 {
	remaining := float64(c.Campaign.TotalImpressions - c.Campaign.ImpressionsServed)
	days := c.Campaign.EndsAt.Sub(now).Hours() / 24
	if days < 1 {
		days = 1
	}
	need := remaining/days - float64(c.ImpressionsToday)
	if need < 1 {
		return 1
	}
	return need
}

// adQueryTerms splits a search into lowercase words.
func adQueryTerms(q string) []string {
	return strings.FieldsFunc(strings.ToLower(q), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// adMatchesSearch: a search ad shows when one of its keywords is in the
// search (a word, or a phrase inside it) or its category was picked.
func adMatchesSearch(c domain.AdCampaign, terms []string, query, category string) bool {
	if category != "" && containsStr(c.CategoryIDs, category) {
		return true
	}
	lq := " " + strings.Join(terms, " ") + " "
	for _, k := range c.Keywords {
		k = strings.Join(adQueryTerms(k), " ")
		if k != "" && strings.Contains(lq, " "+k+" ") {
			return true
		}
	}
	return false
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// handleAdEvents records impressions, clicks and video views. Each is
// only counted against an ad actually served to this user today (see
// Store.RecordAdEvent), so a client can't inflate or drain a budget.
func (s *Server) handleAdEvents(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if !s.analyticsLimit.allowInc("ads:" + c.Subject) {
		writeTooManyRequests(w)
		return
	}
	var req struct {
		Events []struct {
			CampaignID string `json:"campaignId"`
			Kind       string `json:"kind"`
			VendorID   string `json:"vendorId"`
		} `json:"events"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Events) > maxEventsPerBatch {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("Send at most %d ad events at a time.", maxEventsPerBatch))
		return
	}
	day := colomboToday(time.Now())
	events := make([]postgres.AdEvent, 0, len(req.Events))
	for _, e := range req.Events {
		if e.CampaignID == "" || len(e.CampaignID) > 64 || len(e.VendorID) > 64 {
			continue
		}
		events = append(events, postgres.AdEvent{
			CampaignID: e.CampaignID,
			Kind:       e.Kind,
			VendorID:   e.VendorID,
			Day:        day,
		})
	}
	accepted, err := s.Store.RecordAdEvents(r.Context(), c.Subject, events)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"accepted": accepted})
}

// handleHideAd stops a campaign showing to this user ("Hide this ad").
func (s *Server) handleHideAd(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	if err := s.Store.HideAdCampaign(r.Context(), c.Subject, chi.URLParam(r, "id"), colomboToday(time.Now())); err != nil {
		storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSetAdultConfirmed records that the user is 18 or older, which
// age-restricted (alcohol) ads require.
func (s *Server) handleSetAdultConfirmed(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		Confirmed bool `json:"confirmed"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.Store.SetUserAdultConfirmed(r.Context(), c.Subject, req.Confirmed); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"adultConfirmed": req.Confirmed})
}

// ---- campaign input (vendor and admin) ----

type adCampaignReq struct {
	Name               string    `json:"name"`
	Objective          string    `json:"objective"`
	OfferID            *string   `json:"offerId"`
	StartsAt           time.Time `json:"startsAt"`
	EndsAt             time.Time `json:"endsAt"`
	Placements         []string  `json:"placements"`
	Keywords           []string  `json:"keywords"`
	CategoryIDs        []string  `json:"categoryIds"`
	RegionIDs          []string  `json:"regionIds"`
	TotalImpressions   int       `json:"totalImpressions"`
	DailyImpressionCap int       `json:"dailyImpressionCap"`
	AdultsOnly         bool      `json:"adultsOnly"`
	// AdvertiserVendorID is only read on admin-created campaigns.
	AdvertiserVendorID string `json:"advertiserVendorId"`
}

// validate checks and normalises a campaign for the advertiser v. It
// returns a user-facing message when something is wrong.
func (s *Server) validateAdCampaign(ctx context.Context, req *adCampaignReq, v domain.Vendor, isNew bool, minImpressions int) string {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 80 {
		return "Give the campaign a name (up to 80 characters)."
	}
	switch req.Objective {
	case domain.AdObjectiveVendor, domain.AdObjectiveOffer:
	case domain.AdObjectiveBrand:
		cat, ok := domain.CategoryByID(v.Category)
		if !ok || cat.Segment != domain.SegmentBrand {
			return "Brand campaigns are for brand partner accounts."
		}
	default:
		return "Pick what the campaign promotes."
	}
	if req.Objective == domain.AdObjectiveOffer {
		if req.OfferID == nil || *req.OfferID == "" {
			return "Pick the offer to promote."
		}
		o, err := s.Store.OfferByID(ctx, *req.OfferID)
		if err != nil || o.VendorID != v.ID {
			return "That offer isn't one of yours."
		}
	} else {
		req.OfferID = nil
	}
	now := time.Now()
	if req.StartsAt.IsZero() || req.EndsAt.IsZero() || !req.EndsAt.After(req.StartsAt) {
		return "The end date must be after the start date."
	}
	if isNew && req.EndsAt.Before(now) {
		return "The campaign must end in the future."
	}
	if req.EndsAt.Sub(req.StartsAt) > adMaxCampaignDays*24*time.Hour {
		return "A campaign can run for at most 90 days."
	}
	placements := map[string]bool{}
	for _, p := range req.Placements {
		if !domain.AdPlacements[p] {
			return "Unknown placement."
		}
		placements[p] = true
	}
	if len(placements) == 0 {
		return "Pick at least one place in the app to show the ad."
	}
	req.Placements = req.Placements[:0]
	for _, p := range []string{domain.AdPlacementSpotsFeed, domain.AdPlacementSearch, domain.AdPlacementDiscover} {
		if placements[p] {
			req.Placements = append(req.Placements, p)
		}
	}
	req.Keywords = cleanTerms(req.Keywords, adMaxKeywords, 40, true)
	req.CategoryIDs = cleanTerms(req.CategoryIDs, 20, 64, false)
	req.RegionIDs = cleanTerms(req.RegionIDs, 50, 64, false)
	if placements[domain.AdPlacementSearch] && len(req.Keywords) == 0 && len(req.CategoryIDs) == 0 {
		return "Search ads need at least one keyword or category."
	}
	if req.TotalImpressions < minImpressions || req.TotalImpressions > adMaxImpressions {
		return "Choose between " + strconv.Itoa(minImpressions) + " and 5,000,000 impressions."
	}
	if req.DailyImpressionCap < 0 || (req.DailyImpressionCap > 0 && req.DailyImpressionCap > req.TotalImpressions) {
		return "The daily cap can't be more than the total."
	}
	// Alcohol brands are always age-restricted.
	if v.Category == adAlcoholCategoryID {
		req.AdultsOnly = true
	}
	return ""
}

// cleanTerms trims, de-duplicates and bounds a list of short strings.
func cleanTerms(in []string, maxN, maxLen int, lower bool) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.TrimSpace(t)
		if lower {
			t = strings.ToLower(t)
		}
		if t == "" || len(t) > maxLen || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
		if len(out) == maxN {
			break
		}
	}
	return out
}

func (req adCampaignReq) toCampaign() domain.AdCampaign {
	return domain.AdCampaign{
		Name: req.Name, Objective: req.Objective, OfferID: req.OfferID, StartsAt: req.StartsAt, EndsAt: req.EndsAt,
		Placements: req.Placements, Keywords: req.Keywords, CategoryIDs: req.CategoryIDs, RegionIDs: req.RegionIDs,
		TotalImpressions: req.TotalImpressions, DailyImpressionCap: req.DailyImpressionCap, AdultsOnly: req.AdultsOnly,
		Currency: "LKR",
	}
}

// writeAdErr maps the store's errors to responses.
func writeAdErr(w http.ResponseWriter, err error) {
	if errors.Is(err, postgres.ErrAdState) {
		writeErr(w, http.StatusConflict, "This campaign can't be changed in its current state.")
		return
	}
	storeErr(w, err)
}

// signCampaign signs a campaign's creative URLs for viewing.
func (s *Server) signCampaign(c domain.AdCampaign) domain.AdCampaign {
	for i := range c.Creatives {
		c.Creatives[i].MediaURL = s.signMediaPath(c.Creatives[i].MediaURL)
		if c.Creatives[i].PosterURL != "" {
			c.Creatives[i].PosterURL = s.signMediaPath(c.Creatives[i].PosterURL)
		}
	}
	return c
}

// ---- vendor ----

// ownAdCampaign loads a campaign of the calling vendor.
func (s *Server) ownAdCampaign(w http.ResponseWriter, r *http.Request) (domain.AdCampaign, bool) {
	c := auth.FromContext(r.Context())
	camp, err := s.Store.AdCampaignByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, fmt.Errorf("load ad campaign %s: %w", chi.URLParam(r, "id"), err), "vendor ad campaign")
		return camp, false
	}
	if err != nil || c.VendorID == "" || camp.AdvertiserVendorID != c.VendorID {
		writeErr(w, http.StatusNotFound, "That campaign couldn't be found.")
		return camp, false
	}
	return camp, true
}

func (s *Server) handleVendorAdCampaigns(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	list, err := s.Store.ListAdCampaigns(r.Context(), c.VendorID, nil)
	if err != nil {
		storeErr(w, err)
		return
	}
	pricing, err := s.Store.GetAdPricing(r.Context())
	if err != nil {
		log.Printf("vendor ad campaigns vendor=%s: load pricing (sent empty): %v", c.VendorID, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaigns": list, "pricing": pricing})
}

func (s *Server) handleVendorAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.ownAdCampaign(w, r)
	if !ok {
		return
	}
	s.writeCampaignDetail(w, r, camp)
}

// writeCampaignDetail sends a campaign with its stats and price quote.
func (s *Server) writeCampaignDetail(w http.ResponseWriter, r *http.Request, camp domain.AdCampaign) {
	days, err := s.Store.AdDailySeries(r.Context(), camp.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	venueClicks, err := s.Store.AdVenueClickTotals(r.Context(), camp.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	pricing, err := s.Store.GetAdPricing(r.Context())
	if err != nil {
		log.Printf("vendor ad campaign %s: load pricing (sent empty): %v", camp.ID, err)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"campaign": s.signCampaign(camp), "days": days, "venueClicks": venueClicks,
		"quoteMinor": pricing.Quote(camp.TotalImpressions, camp.Placements, campaignHasVideo(camp)),
	})
}

func campaignHasVideo(c domain.AdCampaign) bool {
	for _, cr := range c.Creatives {
		if cr.Kind == "video" {
			return true
		}
	}
	return false
}

func (s *Server) handleVendorCreateAdCampaign(w http.ResponseWriter, r *http.Request) {
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	var req adCampaignReq
	if !readJSON(w, r, &req) {
		return
	}
	// The minimum order comes from pricing; without it nothing can be checked.
	pricing, err := s.Store.GetAdPricing(r.Context())
	if err != nil {
		storeErr(w, fmt.Errorf("vendor ad campaign: load pricing: %w", err))
		return
	}
	if msg := s.validateAdCampaign(r.Context(), &req, v, true, pricing.MinImpressions); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	camp := req.toCampaign()
	camp.ID, camp.AdvertiserVendorID, camp.Status, camp.CreatedBy = newID("cmp"), v.ID, domain.AdDraft, "vendor"
	if err := s.Store.CreateAdCampaign(r.Context(), camp); err != nil {
		storeErr(w, err)
		return
	}
	created, err := s.Store.AdCampaignByID(r.Context(), camp.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleVendorUpdateAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.ownAdCampaign(w, r)
	if !ok {
		return
	}
	v, ok := s.requireApprovedVendor(w, r)
	if !ok {
		return
	}
	var req adCampaignReq
	if !readJSON(w, r, &req) {
		return
	}
	req.Objective = camp.Objective // fixed once created
	// The minimum order comes from pricing; without it nothing can be checked.
	pricing, err := s.Store.GetAdPricing(r.Context())
	if err != nil {
		storeErr(w, fmt.Errorf("vendor ad campaign: load pricing: %w", err))
		return
	}
	if msg := s.validateAdCampaign(r.Context(), &req, v, true, pricing.MinImpressions); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	upd := req.toCampaign()
	upd.ID = camp.ID
	if err := s.Store.UpdateAdCampaignDraft(r.Context(), upd); err != nil {
		writeAdErr(w, err)
		return
	}
	s.handleVendorAdCampaign(w, r)
}

func (s *Server) handleVendorDeleteAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.ownAdCampaign(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteAdCampaignDraft(r.Context(), camp.ID); err != nil {
		writeAdErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type adCreativeReq struct {
	MediaID       string `json:"mediaId"`
	PosterMediaID string `json:"posterMediaId"`
	Headline      string `json:"headline"`
	Body          string `json:"body"`
	CTA           string `json:"cta"`
	DurationS     int    `json:"durationS"`
}

// addCreative attaches an uploaded image or video (owner "ad", the
// campaign) as a creative.
func (s *Server) addCreative(w http.ResponseWriter, r *http.Request, camp domain.AdCampaign) {
	var req adCreativeReq
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	m, err := s.Store.MediaByID(ctx, req.MediaID)
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, fmt.Errorf("ad creative campaign=%s: load media %s: %w", camp.ID, req.MediaID, err), "add ad creative")
		return
	}
	if err != nil || m.OwnerType != "ad" || m.OwnerID != camp.ID || (m.Role != "ad_image" && m.Role != "ad_video") {
		writeErr(w, http.StatusBadRequest, "Upload the image or video for this campaign first.")
		return
	}
	req.Headline, req.Body = strings.TrimSpace(req.Headline), strings.TrimSpace(req.Body)
	if req.Headline == "" || len([]rune(req.Headline)) > 40 || len([]rune(req.Body)) > 90 {
		writeErr(w, http.StatusBadRequest, "Add a headline (up to 40 characters) and a short line (up to 90).")
		return
	}
	if req.CTA == "" {
		req.CTA = "View"
	}
	if !domain.AdCTAs[req.CTA] {
		writeErr(w, http.StatusBadRequest, "Please pick a button label from the list.")
		return
	}
	cr := domain.AdCreative{ID: newID("crv"), CampaignID: camp.ID, Kind: "image", MediaURL: m.URL,
		Headline: req.Headline, Body: req.Body, CTA: req.CTA}
	if m.Role == "ad_video" {
		if m.Size > adMaxVideoBytes {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("Videos can be at most %d MB.", adMaxVideoBytes>>20))
			return
		}
		if req.DurationS < 1 || req.DurationS > domain.AdMaxVideoSeconds {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("Videos can be at most %d seconds.", domain.AdMaxVideoSeconds))
			return
		}
		poster, err := s.Store.MediaByID(ctx, req.PosterMediaID)
		if err != nil && !errors.Is(err, postgres.ErrNotFound) {
			writeInternalErr(w, fmt.Errorf("ad creative campaign=%s: load cover %s: %w", camp.ID, req.PosterMediaID, err), "add ad creative")
			return
		}
		if err != nil || poster.OwnerType != "ad" || poster.OwnerID != camp.ID || poster.Role != "ad_poster" {
			writeErr(w, http.StatusBadRequest, "A video needs a cover image.")
			return
		}
		cr.Kind, cr.PosterURL, cr.DurationS = "video", poster.URL, req.DurationS
	}
	if err := s.Store.AddAdCreative(ctx, cr); err != nil {
		writeAdErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.signCampaign(domain.AdCampaign{Creatives: []domain.AdCreative{cr}}).Creatives[0])
}

func (s *Server) handleVendorAddAdCreative(w http.ResponseWriter, r *http.Request) {
	if camp, ok := s.ownAdCampaign(w, r); ok {
		s.addCreative(w, r, camp)
	}
}

func (s *Server) handleVendorDeleteAdCreative(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.ownAdCampaign(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteAdCreative(r.Context(), camp.ID, chi.URLParam(r, "creativeId")); err != nil {
		writeAdErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setVenues replaces a brand campaign's venues and tells newly added
// venues they're featured (they can opt out).
func (s *Server) setVenues(w http.ResponseWriter, r *http.Request, camp domain.AdCampaign) {
	var req struct {
		Venues []struct {
			VendorID  string `json:"vendorId"`
			OfferNote string `json:"offerNote"`
		} `json:"venues"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if len(req.Venues) > adMaxVenues {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("A campaign can list at most %d venues.", adMaxVenues))
		return
	}
	in := make([]postgres.AdVenueInput, 0, len(req.Venues))
	for _, v := range req.Venues {
		note := strings.TrimSpace(v.OfferNote)
		if len([]rune(note)) > 80 {
			writeErr(w, http.StatusBadRequest, "Keep each venue's offer note under 80 characters.")
			return
		}
		in = append(in, postgres.AdVenueInput{VendorID: v.VendorID, OfferNote: note})
	}
	added, err := s.Store.SetAdCampaignVenues(r.Context(), camp.ID, in)
	if err != nil {
		writeAdErr(w, err)
		return
	}
	for _, vid := range added {
		s.Store.UpsertVendorNotification(r.Context(), vid, domain.VendorNotification{
			ID: "notif_adv_" + camp.ID, Icon: "Megaphone", Tone: "teal",
			Title: camp.AdvertiserName + " is featuring your venue",
			Sub:   "Your venue appears in their \"" + camp.Name + "\" ads. You can opt out under Ads.", Time: "just now", Unread: true,
		})
	}
	venues, err := s.Store.AdCampaignVenues(r.Context(), camp.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"venues": venues})
}

func (s *Server) handleVendorSetAdVenues(w http.ResponseWriter, r *http.Request) {
	if camp, ok := s.ownAdCampaign(w, r); ok {
		s.setVenues(w, r, camp)
	}
}

func (s *Server) handleVendorAdVenueSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 || len(q) > 60 {
		writeJSON(w, http.StatusOK, map[string]any{"venues": []postgres.AdVenueCandidate{}})
		return
	}
	list, err := s.Store.SearchAdVenueCandidates(r.Context(), q)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"venues": list})
}

// handleVendorSubmitAdCampaign sends a draft to review at today's price.
func (s *Server) handleVendorSubmitAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.ownAdCampaign(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireApprovedVendor(w, r); !ok {
		return
	}
	if msg := readyForReview(camp); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	pricing, err := s.Store.GetAdPricing(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	if err := s.Store.SubmitAdCampaign(r.Context(), camp.ID, pricing.Quote(camp.TotalImpressions, camp.Placements, campaignHasVideo(camp))); err != nil {
		writeAdErr(w, err)
		return
	}
	s.handleVendorAdCampaign(w, r)
}

// readyForReview: a campaign needs a creative and a venue to send people to.
func readyForReview(c domain.AdCampaign) string {
	if len(c.Creatives) == 0 {
		return "Add at least one image or video."
	}
	active := 0
	for _, v := range c.Venues {
		if v.OptedOutAt == nil {
			active++
		}
	}
	if active == 0 {
		return "Add at least one venue the ad sends people to."
	}
	if !c.EndsAt.After(time.Now()) {
		return "The campaign's end date has passed."
	}
	return ""
}

// handleVendorAdCheckout starts paying for an approved campaign.
func (s *Server) handleVendorAdCheckout(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.ownAdCampaign(w, r)
	if !ok {
		return
	}
	if camp.Status != domain.AdPendingPayment || camp.PaidAt != nil {
		writeErr(w, http.StatusConflict, "This campaign isn't waiting for payment.")
		return
	}
	c := auth.FromContext(r.Context())
	info, err := s.startPurchase(r, c.Subject, postgres.PurchaseAdCampaign, camp.ID, brand.Name+" ad campaign: "+camp.Name, camp.PriceMinor, camp.Currency)
	if err != nil {
		writePurchaseErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// handleVendorPauseAdCampaign pauses or resumes the vendor's own campaign.
func (s *Server) handleVendorPauseAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.ownAdCampaign(w, r)
	if !ok {
		return
	}
	s.pauseOrResume(w, r, camp)
}

func (s *Server) pauseOrResume(w http.ResponseWriter, r *http.Request, camp domain.AdCampaign) {
	var req struct {
		Paused bool `json:"paused"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	var err error
	if req.Paused {
		err = s.Store.SetAdCampaignStatus(r.Context(), camp.ID, []string{domain.AdLive, domain.AdScheduled}, domain.AdPaused)
	} else {
		to := domain.AdScheduled // the scheduler makes it live within a minute
		err = s.Store.SetAdCampaignStatus(r.Context(), camp.ID, []string{domain.AdPaused}, to)
	}
	if err != nil {
		writeAdErr(w, err)
		return
	}
	updated, err := s.Store.AdCampaignByID(r.Context(), camp.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.signCampaign(updated))
}

// handleVendorAdsFeaturingMe lists brand campaigns that feature this venue.
func (s *Server) handleVendorAdsFeaturingMe(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	list, err := s.Store.AdCampaignsFeaturingVendor(r.Context(), c.VendorID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaigns": list})
}

// handleVendorAdOptOut lets a venue leave (or rejoin) a brand campaign.
func (s *Server) handleVendorAdOptOut(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		OptOut bool `json:"optOut"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.Store.SetAdVenueOptOut(r.Context(), chi.URLParam(r, "id"), c.VendorID, req.OptOut); err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"optedOut": req.OptOut})
}

// handleAdRegions lists the regions a campaign can be limited to.
func (s *Server) handleAdRegions(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.Regions(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	out := make([]map[string]string, 0, len(list))
	for _, rg := range list {
		out = append(out, map[string]string{"id": rg.ID, "name": rg.Name})
	}
	writeJSON(w, http.StatusOK, map[string]any{"regions": out})
}

// ---- admin ----

func (s *Server) adminAdCampaign(w http.ResponseWriter, r *http.Request) (domain.AdCampaign, bool) {
	camp, err := s.Store.AdCampaignByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		storeErr(w, err)
		return camp, false
	}
	return camp, true
}

func (s *Server) handleAdminAdCampaigns(w http.ResponseWriter, r *http.Request) {
	var statuses []string
	if st := r.URL.Query().Get("status"); st != "" {
		statuses = strings.Split(st, ",")
	}
	list, err := s.Store.ListAdCampaigns(r.Context(), r.URL.Query().Get("vendorId"), statuses)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaigns": list})
}

func (s *Server) handleAdminAdCampaign(w http.ResponseWriter, r *http.Request) {
	if camp, ok := s.adminAdCampaign(w, r); ok {
		s.writeCampaignDetail(w, r, camp)
	}
}

// handleAdminCreateAdCampaign creates a campaign for an advertiser, for
// deals agreed and invoiced outside the app.
func (s *Server) handleAdminCreateAdCampaign(w http.ResponseWriter, r *http.Request) {
	var req adCampaignReq
	if !readJSON(w, r, &req) {
		return
	}
	v, err := s.Store.VendorByID(r.Context(), req.AdvertiserVendorID)
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		writeInternalErr(w, fmt.Errorf("admin ad campaign: load advertiser %s: %w", req.AdvertiserVendorID, err), "admin create ad campaign")
		return
	}
	if err != nil || v.Status != domain.VendorApproved {
		writeErr(w, http.StatusBadRequest, "Pick an approved advertiser.")
		return
	}
	if msg := s.validateAdCampaign(r.Context(), &req, v, true, 1); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	camp := req.toCampaign()
	camp.ID, camp.AdvertiserVendorID, camp.Status, camp.CreatedBy = newID("cmp"), v.ID, domain.AdDraft, "admin"
	if err := s.Store.CreateAdCampaign(r.Context(), camp); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "ad.create", "ad_campaign", camp.ID, map[string]any{"advertiser": v.ID})
	created, err := s.Store.AdCampaignByID(r.Context(), camp.ID)
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleAdminUpdateAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.adminAdCampaign(w, r)
	if !ok {
		return
	}
	v, err := s.Store.VendorByID(r.Context(), camp.AdvertiserVendorID)
	if err != nil {
		storeErr(w, err)
		return
	}
	var req adCampaignReq
	if !readJSON(w, r, &req) {
		return
	}
	req.Objective = camp.Objective
	if msg := s.validateAdCampaign(r.Context(), &req, v, true, 1); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	upd := req.toCampaign()
	upd.ID = camp.ID
	if err := s.Store.UpdateAdCampaignDraft(r.Context(), upd); err != nil {
		writeAdErr(w, err)
		return
	}
	s.handleAdminAdCampaign(w, r)
}

func (s *Server) handleAdminAddAdCreative(w http.ResponseWriter, r *http.Request) {
	if camp, ok := s.adminAdCampaign(w, r); ok {
		s.addCreative(w, r, camp)
	}
}

func (s *Server) handleAdminDeleteAdCreative(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteAdCreative(r.Context(), chi.URLParam(r, "id"), chi.URLParam(r, "creativeId")); err != nil {
		writeAdErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminSetAdVenues(w http.ResponseWriter, r *http.Request) {
	if camp, ok := s.adminAdCampaign(w, r); ok {
		s.setVenues(w, r, camp)
	}
}

// handleAdminApproveAdCampaign approves a campaign. An invoice reference
// marks it paid outside the app (admin-sold deals), so it is scheduled
// straight away; otherwise the advertiser is asked to pay.
func (s *Server) handleAdminApproveAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.adminAdCampaign(w, r)
	if !ok {
		return
	}
	var req struct {
		InvoiceRef string `json:"invoiceRef"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.InvoiceRef = strings.TrimSpace(req.InvoiceRef)
	if len(req.InvoiceRef) > 80 {
		writeErr(w, http.StatusBadRequest, "Invoice reference is too long.")
		return
	}
	if camp.CreatedBy == "admin" && req.InvoiceRef == "" {
		writeErr(w, http.StatusBadRequest, "Add the invoice reference for this deal.")
		return
	}
	if msg := readyForReview(camp); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	c := auth.FromContext(r.Context())
	// The price is fixed at approval; a missing price list must not price it at 0.
	pricing, err := s.Store.GetAdPricing(r.Context())
	if err != nil {
		storeErr(w, fmt.Errorf("approve ad campaign %s: load pricing: %w", camp.ID, err))
		return
	}
	status, err := s.Store.ApproveAdCampaign(r.Context(), camp.ID, c.Subject, req.InvoiceRef,
		pricing.Quote(camp.TotalImpressions, camp.Placements, campaignHasVideo(camp)))
	if err != nil {
		writeAdErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "ad.approve", "ad_campaign", camp.ID, map[string]any{"invoiceRef": req.InvoiceRef, "status": status})
	sub := "It goes live on " + inSriLanka(camp.StartsAt).Format("Jan 2") + "."
	if status == domain.AdPendingPayment {
		sub = "Pay for it under Ads to schedule it."
	}
	s.Store.UpsertVendorNotification(r.Context(), camp.AdvertiserVendorID, domain.VendorNotification{
		ID: "notif_ad_ok_" + camp.ID, Icon: "Megaphone", Tone: "teal",
		Title: "Ad approved: " + camp.Name, Sub: sub, Time: "just now", Unread: true,
	})
	s.emailAdDecision(r.Context(), camp, status, "") // email_lifecycle_send.go
	s.handleAdminAdCampaign(w, r)
}

func (s *Server) handleAdminRejectAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.adminAdCampaign(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Reason == "" || len(req.Reason) > 500 {
		writeErr(w, http.StatusBadRequest, "Say why (up to 500 characters).")
		return
	}
	c := auth.FromContext(r.Context())
	if err := s.Store.RejectAdCampaign(r.Context(), camp.ID, c.Subject, req.Reason); err != nil {
		writeAdErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "ad.reject", "ad_campaign", camp.ID, map[string]any{"reason": req.Reason})
	s.Store.UpsertVendorNotification(r.Context(), camp.AdvertiserVendorID, domain.VendorNotification{
		ID: "notif_ad_rej_" + camp.ID, Icon: "Megaphone", Tone: "red",
		Title: "Ad needs changes: " + camp.Name, Sub: req.Reason, Time: "just now", Unread: true,
	})
	s.emailAdDecision(r.Context(), camp, domain.AdRejected, req.Reason) // email_lifecycle_send.go
	s.handleAdminAdCampaign(w, r)
}

func (s *Server) handleAdminPauseAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.adminAdCampaign(w, r)
	if !ok {
		return
	}
	s.logAdminAction(r.Context(), "ad.pause", "ad_campaign", camp.ID, nil)
	s.pauseOrResume(w, r, camp)
}

// handleAdminEndAdCampaign stops a campaign for good.
func (s *Server) handleAdminEndAdCampaign(w http.ResponseWriter, r *http.Request) {
	camp, ok := s.adminAdCampaign(w, r)
	if !ok {
		return
	}
	if err := s.Store.SetAdCampaignStatus(r.Context(), camp.ID,
		[]string{domain.AdScheduled, domain.AdLive, domain.AdPaused, domain.AdPendingPayment, domain.AdPendingReview}, domain.AdEnded); err != nil {
		writeAdErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "ad.end", "ad_campaign", camp.ID, nil)
	s.handleAdminAdCampaign(w, r)
}

func (s *Server) handleAdminGetAdPricing(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.GetAdPricing(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleAdminSaveAdPricing(w http.ResponseWriter, r *http.Request) {
	var p domain.AdPricing
	if !readJSON(w, r, &p) {
		return
	}
	p.Currency = "LKR"
	for k, v := range p.CPMMinor {
		if !domain.AdPlacements[k] || v < 0 {
			writeErr(w, http.StatusBadRequest, "Prices can't be negative, and every placement must be one we know.")
			return
		}
	}
	for pl := range domain.AdPlacements {
		if _, ok := p.CPMMinor[pl]; !ok {
			writeErr(w, http.StatusBadRequest, "Set a price for every placement.")
			return
		}
	}
	if p.VideoSurchargeBps < 0 || p.VideoSurchargeBps > 50000 || p.MinSpendMinor < 0 || p.MinImpressions < 1 {
		writeErr(w, http.StatusBadRequest, "Please check the prices: the video surcharge must be 0 to 50000 basis points, the minimum spend 0 or more, and the minimum order at least 1 impression.")
		return
	}
	if err := s.Store.SaveAdPricing(r.Context(), p); err != nil {
		storeErr(w, err)
		return
	}
	s.logAdminAction(r.Context(), "ad.pricing", "settings", "ad_pricing", p)
	writeJSON(w, http.StatusOK, p)
}

// ---- scheduler ----

// RunAdSchedules starts and ends campaigns. Exported for tests; the
// offer scheduler's loop calls it every minute.
func (s *Server) RunAdSchedules(ctx context.Context, now time.Time) (postgres.AdScheduleCounts, error) {
	res, err := s.Store.ReconcileAdSchedules(ctx, now, colomboToday(now))
	if err == nil && (res.Started > 0 || res.Ended > 0) {
		log.Printf("ad scheduler: started=%d ended=%d", res.Started, res.Ended)
	}
	return res, err
}
