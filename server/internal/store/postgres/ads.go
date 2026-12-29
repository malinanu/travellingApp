package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/spotto/server/internal/domain"
)

// ErrAdState means the campaign isn't in a state that allows the change.
var ErrAdState = errors.New("ad campaign is not in a state that allows this")

const adCampaignCols = `c.id, c.advertiser_vendor_id, COALESCE(v.name, ''), c.name, c.objective, c.offer_id, c.status, c.reject_reason,
	c.starts_at, c.ends_at, c.placements, c.keywords, c.category_ids, c.region_ids,
	c.total_impressions, c.daily_impression_cap, c.impressions_served, c.clicks, c.adults_only,
	c.price_minor, c.currency, c.paid_at, c.payment_ref, c.reviewed_by, c.reviewed_at, c.created_by, c.created_at, c.updated_at`

func scanAdCampaign(row pgx.Row) (domain.AdCampaign, error) {
	var c domain.AdCampaign
	err := row.Scan(&c.ID, &c.AdvertiserVendorID, &c.AdvertiserName, &c.Name, &c.Objective, &c.OfferID, &c.Status, &c.RejectReason,
		&c.StartsAt, &c.EndsAt, &c.Placements, &c.Keywords, &c.CategoryIDs, &c.RegionIDs,
		&c.TotalImpressions, &c.DailyImpressionCap, &c.ImpressionsServed, &c.Clicks, &c.AdultsOnly,
		&c.PriceMinor, &c.Currency, &c.PaidAt, &c.PaymentRef, &c.ReviewedBy, &c.ReviewedAt, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if c.Placements == nil {
		c.Placements = []string{}
	}
	if c.Keywords == nil {
		c.Keywords = []string{}
	}
	if c.CategoryIDs == nil {
		c.CategoryIDs = []string{}
	}
	if c.RegionIDs == nil {
		c.RegionIDs = []string{}
	}
	c.Creatives = []domain.AdCreative{}
	c.Venues = []domain.AdVenue{}
	return c, err
}

// CreateAdCampaign stores a new campaign. For a vendor or offer campaign
// the advertiser itself is its one venue.
func (s *Store) CreateAdCampaign(ctx context.Context, c domain.AdCampaign) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("CreateAdCampaign: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO ad_campaigns (id, advertiser_vendor_id, name, objective, offer_id, status, starts_at, ends_at,
			placements, keywords, category_ids, region_ids, total_impressions, daily_impression_cap, adults_only,
			currency, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		c.ID, c.AdvertiserVendorID, c.Name, c.Objective, c.OfferID, c.Status, c.StartsAt, c.EndsAt,
		c.Placements, c.Keywords, c.CategoryIDs, c.RegionIDs, c.TotalImpressions, c.DailyImpressionCap, c.AdultsOnly,
		c.Currency, c.CreatedBy); err != nil {
		return wrapErr("CreateAdCampaign: insert into ad_campaigns", err)
	}
	if c.Objective != domain.AdObjectiveBrand {
		if _, err := tx.Exec(ctx, `INSERT INTO ad_campaign_venues (campaign_id, vendor_id) VALUES ($1,$2)`, c.ID, c.AdvertiserVendorID); err != nil {
			return wrapErr("CreateAdCampaign: insert into ad_campaign_venues", err)
		}
	}
	return wrapErr("CreateAdCampaign: commit", tx.Commit(ctx))
}

// UpdateAdCampaignDraft rewrites an editable campaign's settings. A
// rejected campaign goes back to draft.
func (s *Store) UpdateAdCampaignDraft(ctx context.Context, c domain.AdCampaign) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE ad_campaigns SET name=$2, offer_id=$3, starts_at=$4, ends_at=$5, placements=$6, keywords=$7,
			category_ids=$8, region_ids=$9, total_impressions=$10, daily_impression_cap=$11, adults_only=$12,
			status='draft', reject_reason='', updated_at=now()
		WHERE id=$1 AND status IN ('draft', 'rejected')`,
		c.ID, c.Name, c.OfferID, c.StartsAt, c.EndsAt, c.Placements, c.Keywords,
		c.CategoryIDs, c.RegionIDs, c.TotalImpressions, c.DailyImpressionCap, c.AdultsOnly)
	if err != nil {
		return wrapErr("UpdateAdCampaignDraft: update ad_campaigns", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAdState
	}
	return nil
}

// AdCampaignByID loads a campaign with its creatives and venues.
func (s *Store) AdCampaignByID(ctx context.Context, id string) (domain.AdCampaign, error) {
	c, err := scanAdCampaign(s.Pool.QueryRow(ctx, `SELECT `+adCampaignCols+`
		FROM ad_campaigns c LEFT JOIN vendors v ON v.id = c.advertiser_vendor_id WHERE c.id=$1`, id))
	if err != nil {
		return c, err
	}
	if c.Creatives, err = s.AdCreatives(ctx, id); err != nil {
		return c, err
	}
	c.Venues, err = s.AdCampaignVenues(ctx, id)
	return c, err
}

// ListAdCampaigns lists campaigns, newest first: one advertiser's when
// vendorID is set, and only the given statuses when any are.
func (s *Store) ListAdCampaigns(ctx context.Context, vendorID string, statuses []string) ([]domain.AdCampaign, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+adCampaignCols+`
		FROM ad_campaigns c LEFT JOIN vendors v ON v.id = c.advertiser_vendor_id
		WHERE ($1 = '' OR c.advertiser_vendor_id = $1) AND (cardinality($2::text[]) = 0 OR c.status = ANY($2))
		ORDER BY c.created_at DESC LIMIT 500`, vendorID, statuses)
	if err != nil {
		return nil, wrapErr("ListAdCampaigns: query", err)
	}
	defer rows.Close()
	out := []domain.AdCampaign{}
	for rows.Next() {
		c, err := scanAdCampaign(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteAdCampaignDraft removes a campaign that never went to review.
func (s *Store) DeleteAdCampaignDraft(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM ad_campaigns WHERE id=$1 AND status IN ('draft', 'rejected')`, id)
	if err != nil {
		return wrapErr("DeleteAdCampaignDraft: delete from ad_campaigns", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAdState
	}
	return nil
}

// SetAdCampaignStatus moves a campaign from one of the from statuses to
// to; ErrAdState when it isn't in any of them.
func (s *Store) SetAdCampaignStatus(ctx context.Context, id string, from []string, to string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE ad_campaigns SET status=$3, updated_at=now() WHERE id=$1 AND status = ANY($2)`, id, from, to)
	if err != nil {
		return wrapErr("SetAdCampaignStatus: update ad_campaigns", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAdState
	}
	return nil
}

// SubmitAdCampaign sends a draft to review at the quoted price.
func (s *Store) SubmitAdCampaign(ctx context.Context, id string, priceMinor int64) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE ad_campaigns SET status='pending_review', price_minor=$2, updated_at=now()
		WHERE id=$1 AND status='draft'`, id, priceMinor)
	if err != nil {
		return wrapErr("SubmitAdCampaign: update ad_campaigns", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAdState
	}
	return nil
}

// ApproveAdCampaign approves a campaign under review (or an admin's own
// draft). With an invoice reference, or when it's already paid, it is
// scheduled; otherwise it waits for the advertiser to pay.
func (s *Store) ApproveAdCampaign(ctx context.Context, id, reviewer, invoiceRef string, priceMinor int64) (string, error) {
	var status string
	err := s.Pool.QueryRow(ctx, `
		UPDATE ad_campaigns SET
			status = CASE WHEN paid_at IS NOT NULL OR $3 <> '' THEN 'scheduled' ELSE 'pending_payment' END,
			paid_at = CASE WHEN paid_at IS NULL AND $3 <> '' THEN now() ELSE paid_at END,
			payment_ref = CASE WHEN payment_ref = '' AND $3 <> '' THEN 'invoice:' || $3 ELSE payment_ref END,
			price_minor = CASE WHEN price_minor = 0 THEN $4 ELSE price_minor END,
			reviewed_by=$2, reviewed_at=now(), reject_reason='', updated_at=now()
		WHERE id=$1 AND (status='pending_review' OR (status='draft' AND created_by='admin'))
		RETURNING status`, id, reviewer, invoiceRef, priceMinor).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrAdState
	}
	return status, wrapErr("ApproveAdCampaign: update ad_campaigns", err)
}

// RejectAdCampaign sends a campaign under review back with a reason.
func (s *Store) RejectAdCampaign(ctx context.Context, id, reviewer, reason string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE ad_campaigns SET status='rejected', reject_reason=$3, reviewed_by=$2, reviewed_at=now(), updated_at=now()
		WHERE id=$1 AND status='pending_review'`, id, reviewer, reason)
	if err != nil {
		return wrapErr("RejectAdCampaign: update ad_campaigns", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAdState
	}
	return nil
}

// ---- creatives ----

func (s *Store) AdCreatives(ctx context.Context, campaignID string) ([]domain.AdCreative, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, campaign_id, kind, media_url, poster_url, headline, body, cta, duration_s, sort, created_at
		FROM ad_creatives WHERE campaign_id=$1 ORDER BY sort, created_at`, campaignID)
	if err != nil {
		return nil, wrapErr("AdCreatives: select from ad_creatives", err)
	}
	defer rows.Close()
	out := []domain.AdCreative{}
	for rows.Next() {
		var cr domain.AdCreative
		if err := rows.Scan(&cr.ID, &cr.CampaignID, &cr.Kind, &cr.MediaURL, &cr.PosterURL, &cr.Headline, &cr.Body, &cr.CTA, &cr.DurationS, &cr.Sort, &cr.CreatedAt); err != nil {
			return nil, wrapErr("AdCreatives: read row", err)
		}
		out = append(out, cr)
	}
	return out, rows.Err()
}

// AddAdCreative adds a creative to an editable campaign (at most 5).
func (s *Store) AddAdCreative(ctx context.Context, cr domain.AdCreative) error {
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO ad_creatives (id, campaign_id, kind, media_url, poster_url, headline, body, cta, duration_s, sort)
		SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9, COALESCE((SELECT max(sort)+1 FROM ad_creatives WHERE campaign_id=$2), 0)
		WHERE EXISTS (SELECT 1 FROM ad_campaigns WHERE id=$2 AND status IN ('draft', 'rejected'))
		  AND (SELECT count(*) FROM ad_creatives WHERE campaign_id=$2) < 5`,
		cr.ID, cr.CampaignID, cr.Kind, cr.MediaURL, cr.PosterURL, cr.Headline, cr.Body, cr.CTA, cr.DurationS)
	if err != nil {
		return wrapErr("AddAdCreative: insert into ad_creatives", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAdState
	}
	return nil
}

func (s *Store) DeleteAdCreative(ctx context.Context, campaignID, creativeID string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM ad_creatives cr USING ad_campaigns c
		WHERE cr.id=$2 AND cr.campaign_id=$1 AND c.id=cr.campaign_id AND c.status IN ('draft', 'rejected')`, campaignID, creativeID)
	if err != nil {
		return wrapErr("DeleteAdCreative: delete from ad_creatives", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrAdState
	}
	return nil
}

// ---- venues ----

// AdCampaignVenues lists a campaign's venues with their place.
func (s *Store) AdCampaignVenues(ctx context.Context, campaignID string) ([]domain.AdVenue, error) {
	venues, err := s.adVenuesFor(ctx, []string{campaignID}, true)
	if err != nil {
		return nil, err
	}
	out := venues[campaignID]
	if out == nil {
		out = []domain.AdVenue{}
	}
	return out, nil
}

// adVenuesFor loads the venues of several campaigns. Without
// includeOptedOut, venues that opted out, aren't approved, or have no
// place are left out (what travellers may be sent to).
func (s *Store) adVenuesFor(ctx context.Context, campaignIDs []string, includeOptedOut bool) (map[string][]domain.AdVenue, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT cv.campaign_id, cv.vendor_id, v.name, v.town, cv.offer_note, cv.opted_out_at,
		       COALESCE(p.id, ''), COALESCE((p.data->>'lat')::float8, v.lat), COALESCE((p.data->>'lng')::float8, v.lng),
		       CASE WHEN (p.data->'deal'->>'active')::boolean THEN COALESCE(p.data->'deal'->>'label', '') ELSE '' END,
		       (p.data->>'openNow')::boolean
		FROM ad_campaign_venues cv
		JOIN vendors v ON v.id = cv.vendor_id
		LEFT JOIN places p ON p.vendor_id = cv.vendor_id
		WHERE cv.campaign_id = ANY($1)
		  AND ($2 OR (cv.opted_out_at IS NULL AND v.status = 'approved' AND p.id IS NOT NULL))
		ORDER BY cv.added_at, v.name`, campaignIDs, includeOptedOut)
	if err != nil {
		return nil, wrapErr("adVenuesFor: select from ad_campaign_venues", err)
	}
	defer rows.Close()
	out := map[string][]domain.AdVenue{}
	for rows.Next() {
		var cid string
		var av domain.AdVenue
		if err := rows.Scan(&cid, &av.VendorID, &av.Name, &av.Town, &av.OfferNote, &av.OptedOutAt, &av.PlaceID, &av.Lat, &av.Lng, &av.Deal, &av.OpenNow); err != nil {
			return nil, wrapErr("adVenuesFor: read row", err)
		}
		out[cid] = append(out[cid], av)
	}
	return out, rows.Err()
}

// AdVenueInput is one venue for a brand campaign.
type AdVenueInput struct {
	VendorID  string
	OfferNote string
}

// SetAdCampaignVenues replaces a brand campaign's venue list (draft or
// rejected only). Venues that had opted out stay opted out. Returns the
// vendor ids that are newly added.
func (s *Store) SetAdCampaignVenues(ctx context.Context, campaignID string, venues []AdVenueInput) ([]string, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, wrapErr("SetAdCampaignVenues: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	var status, objective string
	if err := tx.QueryRow(ctx, `SELECT status, objective FROM ad_campaigns WHERE id=$1 FOR UPDATE`, campaignID).Scan(&status, &objective); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, wrapErr("SetAdCampaignVenues: select from ad_campaigns", err)
	}
	if objective != domain.AdObjectiveBrand || (status != domain.AdDraft && status != domain.AdRejected) {
		return nil, ErrAdState
	}
	ids := make([]string, len(venues))
	notes := make([]string, len(venues))
	for i, v := range venues {
		ids[i], notes[i] = v.VendorID, v.OfferNote
	}
	if _, err := tx.Exec(ctx, `DELETE FROM ad_campaign_venues WHERE campaign_id=$1 AND NOT (vendor_id = ANY($2))`, campaignID, ids); err != nil {
		return nil, wrapErr("SetAdCampaignVenues: delete from ad_campaign_venues", err)
	}
	rows, err := tx.Query(ctx, `
		INSERT INTO ad_campaign_venues (campaign_id, vendor_id, offer_note)
		SELECT $1, x.vendor_id, x.note FROM unnest($2::text[], $3::text[]) AS x(vendor_id, note)
		JOIN vendors v ON v.id = x.vendor_id AND v.status = 'approved'
		ON CONFLICT (campaign_id, vendor_id) DO UPDATE SET offer_note = EXCLUDED.offer_note
		RETURNING vendor_id, (xmax = 0)`, campaignID, ids, notes)
	if err != nil {
		return nil, wrapErr("SetAdCampaignVenues: insert into ad_campaign_venues", err)
	}
	var added []string
	for rows.Next() {
		var vid string
		var inserted bool
		if err := rows.Scan(&vid, &inserted); err != nil {
			rows.Close()
			return nil, wrapErr("SetAdCampaignVenues: read row", err)
		}
		if inserted {
			added = append(added, vid)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, wrapErr("SetAdCampaignVenues: read rows", err)
	}
	return added, tx.Commit(ctx)
}

// AdCampaignsFeaturingVendor lists the brand campaigns a venue is part of.
func (s *Store) AdCampaignsFeaturingVendor(ctx context.Context, vendorID string) ([]domain.AdCampaign, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+adCampaignCols+`, cv.opted_out_at, cv.offer_note
		FROM ad_campaign_venues cv
		JOIN ad_campaigns c ON c.id = cv.campaign_id AND c.objective = 'brand'
		LEFT JOIN vendors v ON v.id = c.advertiser_vendor_id
		WHERE cv.vendor_id = $1 AND c.status NOT IN ('rejected')
		ORDER BY c.starts_at DESC LIMIT 100`, vendorID)
	if err != nil {
		return nil, wrapErr("AdCampaignsFeaturingVendor: query", err)
	}
	defer rows.Close()
	out := []domain.AdCampaign{}
	for rows.Next() {
		var c domain.AdCampaign
		var optedOut *time.Time
		var note string
		if err := rows.Scan(&c.ID, &c.AdvertiserVendorID, &c.AdvertiserName, &c.Name, &c.Objective, &c.OfferID, &c.Status, &c.RejectReason,
			&c.StartsAt, &c.EndsAt, &c.Placements, &c.Keywords, &c.CategoryIDs, &c.RegionIDs,
			&c.TotalImpressions, &c.DailyImpressionCap, &c.ImpressionsServed, &c.Clicks, &c.AdultsOnly,
			&c.PriceMinor, &c.Currency, &c.PaidAt, &c.PaymentRef, &c.ReviewedBy, &c.ReviewedAt, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
			&optedOut, &note); err != nil {
			return nil, wrapErr("AdCampaignsFeaturingVendor: read row", err)
		}
		c.Venues = []domain.AdVenue{{VendorID: vendorID, OptedOutAt: optedOut, OfferNote: note}}
		c.Creatives = []domain.AdCreative{}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetAdVenueOptOut opts a venue out of (or back into) a brand campaign.
func (s *Store) SetAdVenueOptOut(ctx context.Context, campaignID, vendorID string, optOut bool) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE ad_campaign_venues SET opted_out_at = CASE WHEN $3 THEN now() ELSE NULL END
		WHERE campaign_id=$1 AND vendor_id=$2
		  AND EXISTS (SELECT 1 FROM ad_campaigns c WHERE c.id=$1 AND c.objective='brand')`, campaignID, vendorID, optOut)
	if err != nil {
		return wrapErr("SetAdVenueOptOut: update ad_campaign_venues", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AdVenueCandidate is an approved vendor with a listing, for a brand's
// venue picker.
type AdVenueCandidate struct {
	VendorID string `json:"vendorId"`
	Name     string `json:"name"`
	Town     string `json:"town"`
	Category string `json:"category"`
}

// SearchAdVenueCandidates finds approved, listed vendors by name or town.
func (s *Store) SearchAdVenueCandidates(ctx context.Context, q string) ([]AdVenueCandidate, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT v.id, v.name, v.town, v.category FROM vendors v
		JOIN places p ON p.vendor_id = v.id
		WHERE v.status = 'approved' AND (v.name ILIKE '%' || $1 || '%' OR v.town ILIKE '%' || $1 || '%')
		ORDER BY v.name LIMIT 20`, q)
	if err != nil {
		return nil, wrapErr("SearchAdVenueCandidates: select from vendors", err)
	}
	defer rows.Close()
	out := []AdVenueCandidate{}
	for rows.Next() {
		var c AdVenueCandidate
		if err := rows.Scan(&c.VendorID, &c.Name, &c.Town, &c.Category); err != nil {
			return nil, wrapErr("SearchAdVenueCandidates: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- serving ----

// AdCandidate is a live campaign that may be shown to one user now.
type AdCandidate struct {
	Campaign         domain.AdCampaign
	ImpressionsToday int
	Creatives        []domain.AdCreative
	Venues           []domain.AdVenue
}

// AdFrequencyCap is how many times one campaign is served to one user a day.
const AdFrequencyCap = 3

// ServableAdCampaigns returns the live campaigns for a placement this user
// may see today: in their dates, under budget and the daily cap, under the
// per-user frequency cap, not hidden by them, age-appropriate, with at
// least one creative and one venue travellers can be sent to. Targeting by
// region and keyword is left to the caller.
func (s *Store) ServableAdCampaigns(ctx context.Context, placement, userID string, adult bool, now time.Time, day time.Time) ([]AdCandidate, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+adCampaignCols+`, COALESCE(d.impressions, 0)
		FROM ad_campaigns c
		JOIN vendors v ON v.id = c.advertiser_vendor_id AND v.status = 'approved'
		LEFT JOIN ad_daily d ON d.campaign_id = c.id AND d.day = $4
		LEFT JOIN ad_serves sv ON sv.campaign_id = c.id AND sv.user_id = $2 AND sv.day = $4
		WHERE c.status = 'live' AND c.starts_at <= $3 AND c.ends_at > $3
		  AND $1 = ANY(c.placements)
		  AND c.impressions_served < c.total_impressions
		  AND (c.daily_impression_cap = 0 OR COALESCE(d.impressions, 0) < c.daily_impression_cap)
		  AND COALESCE(sv.served, 0) < $5
		  AND (NOT c.adults_only OR $6)
		  AND NOT EXISTS (SELECT 1 FROM ad_hides h WHERE h.user_id = $2 AND h.campaign_id = c.id)
		  AND EXISTS (SELECT 1 FROM ad_creatives cr WHERE cr.campaign_id = c.id)
		LIMIT 200`, placement, userID, now, day, AdFrequencyCap, adult)
	if err != nil {
		return nil, wrapErr("ServableAdCampaigns: query", err)
	}
	var out []AdCandidate
	var ids []string
	for rows.Next() {
		var cand AdCandidate
		var c domain.AdCampaign
		if err := rows.Scan(&c.ID, &c.AdvertiserVendorID, &c.AdvertiserName, &c.Name, &c.Objective, &c.OfferID, &c.Status, &c.RejectReason,
			&c.StartsAt, &c.EndsAt, &c.Placements, &c.Keywords, &c.CategoryIDs, &c.RegionIDs,
			&c.TotalImpressions, &c.DailyImpressionCap, &c.ImpressionsServed, &c.Clicks, &c.AdultsOnly,
			&c.PriceMinor, &c.Currency, &c.PaidAt, &c.PaymentRef, &c.ReviewedBy, &c.ReviewedAt, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt,
			&cand.ImpressionsToday); err != nil {
			rows.Close()
			return nil, wrapErr("ServableAdCampaigns: read row", err)
		}
		cand.Campaign = c
		out = append(out, cand)
		ids = append(ids, c.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return nil, wrapErr("ServableAdCampaigns: read rows", err)
	}
	venues, err := s.adVenuesFor(ctx, ids, false)
	if err != nil {
		return nil, err
	}
	crRows, err := s.Pool.Query(ctx, `SELECT id, campaign_id, kind, media_url, poster_url, headline, body, cta, duration_s, sort, created_at
		FROM ad_creatives WHERE campaign_id = ANY($1) ORDER BY sort`, ids)
	if err != nil {
		return nil, wrapErr("ServableAdCampaigns: select from ad_creatives", err)
	}
	creatives := map[string][]domain.AdCreative{}
	for crRows.Next() {
		var cr domain.AdCreative
		if err := crRows.Scan(&cr.ID, &cr.CampaignID, &cr.Kind, &cr.MediaURL, &cr.PosterURL, &cr.Headline, &cr.Body, &cr.CTA, &cr.DurationS, &cr.Sort, &cr.CreatedAt); err != nil {
			crRows.Close()
			return nil, wrapErr("ServableAdCampaigns: read row", err)
		}
		creatives[cr.CampaignID] = append(creatives[cr.CampaignID], cr)
	}
	crRows.Close()
	if err := crRows.Err(); err != nil {
		return nil, wrapErr("ServableAdCampaigns: read rows", err)
	}
	kept := out[:0]
	for _, cand := range out {
		cand.Venues = venues[cand.Campaign.ID]
		cand.Creatives = creatives[cand.Campaign.ID]
		if len(cand.Venues) == 0 || len(cand.Creatives) == 0 {
			continue
		}
		kept = append(kept, cand)
	}
	return kept, nil
}

// RecordAdServes notes that these campaigns were served to the user today.
func (s *Store) RecordAdServes(ctx context.Context, userID string, campaignIDs []string, day time.Time) error {
	if len(campaignIDs) == 0 {
		return nil
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO ad_serves (user_id, campaign_id, day, served, last_served_at)
		SELECT $1, x, $3, 1, now() FROM unnest($2::text[]) AS x
		ON CONFLICT (user_id, campaign_id, day) DO UPDATE SET served = ad_serves.served + 1, last_served_at = now()`,
		userID, campaignIDs, day)
	return wrapErr("RecordAdServes: insert into ad_serves", err)
}

// AdEvent is one interaction the app reports.
type AdEvent struct {
	CampaignID string
	Kind       string // impression | click | video_view
	VendorID   string // the venue tapped, for clicks
	Day        time.Time
}

// RecordAdEvent counts one event if it matches a serve: an impression only
// up to the number of times the campaign was served to this user that day,
// a click or video view only after an impression, and a venue click (a
// venue picked from a brand ad's list) only after a click. Returns whether it
// was counted.
func (s *Store) RecordAdEvent(ctx context.Context, userID string, e AdEvent) (bool, error) {
	n, err := s.RecordAdEvents(ctx, userID, []AdEvent{e})
	return n > 0, err
}

// RecordAdEvents counts a batch of ad events in a single transaction and
// pgx.Batch round trip, preserving sequential ordering so an impression
// followed by a click in the same batch is evaluated accurately.
func (s *Store) RecordAdEvents(ctx context.Context, userID string, events []AdEvent) (int, error) {
	if len(events) == 0 {
		return 0, nil
	}
	var batch pgx.Batch
	for _, e := range events {
		switch e.Kind {
		case "impression":
			batch.Queue(`
				WITH updated AS (
					UPDATE ad_serves SET impressions = impressions + 1
					WHERE user_id=$1 AND campaign_id=$2 AND day=$3 AND impressions < served
					RETURNING 1
				),
				daily AS (
					INSERT INTO ad_daily (campaign_id, day, impressions)
					SELECT $2, $3, 1 FROM updated
					ON CONFLICT (campaign_id, day) DO UPDATE SET impressions = ad_daily.impressions + 1
				),
				camp AS (
					UPDATE ad_campaigns SET impressions_served = impressions_served + 1,
						status = CASE WHEN impressions_served + 1 >= total_impressions AND status = 'live' THEN 'ended' ELSE status END
					FROM updated WHERE ad_campaigns.id = $2
				)
				SELECT count(*) FROM updated`,
				userID, e.CampaignID, e.Day)
		case "click":
			if e.VendorID != "" {
				batch.Queue(`
					WITH updated AS (
						UPDATE ad_serves SET clicks = clicks + 1
						WHERE user_id=$1 AND campaign_id=$2 AND day=$3 AND clicks < impressions
						RETURNING 1
					),
					daily AS (
						INSERT INTO ad_daily (campaign_id, day, clicks)
						SELECT $2, $3, 1 FROM updated
						ON CONFLICT (campaign_id, day) DO UPDATE SET clicks = ad_daily.clicks + 1
					),
					camp AS (
						UPDATE ad_campaigns SET clicks = clicks + 1
						FROM updated WHERE ad_campaigns.id = $2
					),
					venue AS (
						INSERT INTO ad_venue_clicks (campaign_id, vendor_id, day, clicks)
						SELECT $2, $4, $3, 1 FROM updated
						WHERE EXISTS (SELECT 1 FROM ad_campaign_venues WHERE campaign_id=$2 AND vendor_id=$4)
						ON CONFLICT (campaign_id, vendor_id, day) DO UPDATE SET clicks = ad_venue_clicks.clicks + 1
					)
					SELECT count(*) FROM updated`,
					userID, e.CampaignID, e.Day, e.VendorID)
			} else {
				batch.Queue(`
					WITH updated AS (
						UPDATE ad_serves SET clicks = clicks + 1
						WHERE user_id=$1 AND campaign_id=$2 AND day=$3 AND clicks < impressions
						RETURNING 1
					),
					daily AS (
						INSERT INTO ad_daily (campaign_id, day, clicks)
						SELECT $2, $3, 1 FROM updated
						ON CONFLICT (campaign_id, day) DO UPDATE SET clicks = ad_daily.clicks + 1
					),
					camp AS (
						UPDATE ad_campaigns SET clicks = clicks + 1
						FROM updated WHERE ad_campaigns.id = $2
					)
					SELECT count(*) FROM updated`,
					userID, e.CampaignID, e.Day)
			}
		case "video_view":
			batch.Queue(`
				WITH updated AS (
					UPDATE ad_serves SET served = served
					WHERE user_id=$1 AND campaign_id=$2 AND day=$3 AND impressions > 0
					RETURNING 1
				),
				daily AS (
					INSERT INTO ad_daily (campaign_id, day, video_views)
					SELECT $2, $3, 1 FROM updated
					ON CONFLICT (campaign_id, day) DO UPDATE SET video_views = ad_daily.video_views + 1
				)
				SELECT count(*) FROM updated`,
				userID, e.CampaignID, e.Day)
		case "venue_click":
			if e.VendorID == "" {
				continue
			}
			batch.Queue(`
				WITH updated AS (
					UPDATE ad_serves SET served = served
					WHERE user_id=$1 AND campaign_id=$2 AND day=$3 AND clicks > 0
					RETURNING 1
				),
				venue AS (
					INSERT INTO ad_venue_clicks (campaign_id, vendor_id, day, clicks)
					SELECT $2, $4, $3, 1 FROM updated
					WHERE EXISTS (SELECT 1 FROM ad_campaign_venues WHERE campaign_id=$2 AND vendor_id=$4)
					ON CONFLICT (campaign_id, vendor_id, day) DO UPDATE SET clicks = ad_venue_clicks.clicks + 1
				)
				SELECT count(*) FROM updated`,
				userID, e.CampaignID, e.Day, e.VendorID)
		}
	}
	if batch.Len() == 0 {
		return 0, nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, wrapErr("RecordAdEvents: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	br := tx.SendBatch(ctx, &batch)
	var accepted int
	for i := 0; i < batch.Len(); i++ {
		var cnt int
		if err := br.QueryRow().Scan(&cnt); err != nil {
			_ = br.Close()
			return 0, wrapErr("RecordAdEvents: query row", err)
		}
		if cnt > 0 {
			accepted++
		}
	}
	if err := br.Close(); err != nil {
		return 0, wrapErr("RecordAdEvents: close batch", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, wrapErr("RecordAdEvents: commit", err)
	}
	return accepted, nil
}

// HideAdCampaign stops a campaign being shown to this user.
func (s *Store) HideAdCampaign(ctx context.Context, userID, campaignID string, day time.Time) error {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO ad_hides (user_id, campaign_id)
		SELECT $1, $2 WHERE EXISTS (SELECT 1 FROM ad_campaigns WHERE id=$2) ON CONFLICT DO NOTHING`, userID, campaignID)
	if err != nil {
		return wrapErr("HideAdCampaign: insert into ad_hides", err)
	}
	if tag.RowsAffected() == 1 {
		_, err = s.Pool.Exec(ctx, `INSERT INTO ad_daily (campaign_id, day, hides) VALUES ($1, $2, 1)
			ON CONFLICT (campaign_id, day) DO UPDATE SET hides = ad_daily.hides + 1`, campaignID, day)
	}
	return wrapErr("HideAdCampaign: count hide in ad_daily", err)
}

// AdDailySeries returns a campaign's counters per day, oldest first.
func (s *Store) AdDailySeries(ctx context.Context, campaignID string) ([]domain.AdDay, error) {
	rows, err := s.Pool.Query(ctx, `SELECT to_char(day, 'YYYY-MM-DD'), impressions, clicks, video_views, hides
		FROM ad_daily WHERE campaign_id=$1 ORDER BY day`, campaignID)
	if err != nil {
		return nil, wrapErr("AdDailySeries: select from ad_daily", err)
	}
	defer rows.Close()
	out := []domain.AdDay{}
	for rows.Next() {
		var d domain.AdDay
		if err := rows.Scan(&d.Day, &d.Impressions, &d.Clicks, &d.VideoViews, &d.Hides); err != nil {
			return nil, wrapErr("AdDailySeries: read row", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// AdVenueClickTotal is one venue's total clicks on a campaign.
type AdVenueClickTotal struct {
	VendorID string `json:"vendorId"`
	Name     string `json:"name"`
	Clicks   int    `json:"clicks"`
}

func (s *Store) AdVenueClickTotals(ctx context.Context, campaignID string) ([]AdVenueClickTotal, error) {
	rows, err := s.Pool.Query(ctx, `SELECT vc.vendor_id, COALESCE(v.name, ''), sum(vc.clicks)::int
		FROM ad_venue_clicks vc LEFT JOIN vendors v ON v.id = vc.vendor_id
		WHERE vc.campaign_id=$1 GROUP BY vc.vendor_id, v.name ORDER BY 3 DESC`, campaignID)
	if err != nil {
		return nil, wrapErr("AdVenueClickTotals: select from ad_venue_clicks", err)
	}
	defer rows.Close()
	out := []AdVenueClickTotal{}
	for rows.Next() {
		var t AdVenueClickTotal
		if err := rows.Scan(&t.VendorID, &t.Name, &t.Clicks); err != nil {
			return nil, wrapErr("AdVenueClickTotals: read row", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// AdScheduleCounts reports one scheduler sweep.
type AdScheduleCounts struct {
	Started int
	Ended   int
}

// ReconcileAdSchedules starts paid, scheduled campaigns whose start has
// come, ends live or paused ones whose end has passed or whose budget is
// spent, and drops serving state older than two days.
func (s *Store) ReconcileAdSchedules(ctx context.Context, now time.Time, today time.Time) (AdScheduleCounts, error) {
	var out AdScheduleCounts
	tag, err := s.Pool.Exec(ctx, `UPDATE ad_campaigns SET status='ended', updated_at=now()
		WHERE status IN ('live', 'paused', 'scheduled') AND (ends_at <= $1 OR impressions_served >= total_impressions)`, now)
	if err != nil {
		return out, wrapErr("ReconcileAdSchedules: update ad_campaigns", err)
	}
	out.Ended = int(tag.RowsAffected())
	tag, err = s.Pool.Exec(ctx, `UPDATE ad_campaigns SET status='live', updated_at=now()
		WHERE status='scheduled' AND paid_at IS NOT NULL AND starts_at <= $1 AND ends_at > $1`, now)
	if err != nil {
		return out, wrapErr("ReconcileAdSchedules: update ad_campaigns", err)
	}
	out.Started = int(tag.RowsAffected())
	_, err = s.Pool.Exec(ctx, `DELETE FROM ad_serves WHERE day < $1`, today.AddDate(0, 0, -1))
	return out, wrapErr("ReconcileAdSchedules: delete from ad_serves", err)
}

// ---- pricing ----

func (s *Store) GetAdPricing(ctx context.Context) (domain.AdPricing, error) {
	var val string
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = 'ad_pricing'`).Scan(&val)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.DefaultAdPricing(), nil
	}
	if err != nil {
		return domain.DefaultAdPricing(), wrapErr("GetAdPricing: select from platform_settings", err)
	}
	var p domain.AdPricing
	if json.Unmarshal([]byte(val), &p) != nil || p.CPMMinor == nil {
		return domain.DefaultAdPricing(), nil
	}
	return p, nil
}

func (s *Store) SaveAdPricing(ctx context.Context, p domain.AdPricing) error {
	b, err := json.Marshal(p)
	if err != nil {
		return wrapErr("SaveAdPricing: encode json", err)
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO platform_settings (key, value) VALUES ('ad_pricing', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, string(b))
	return wrapErr("SaveAdPricing: insert into platform_settings", err)
}

// ---- age ----

// SetUserAdultConfirmed records (or clears) a user's 18+ confirmation.
func (s *Store) SetUserAdultConfirmed(ctx context.Context, userID string, confirmed bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET adult_confirmed_at = CASE WHEN $2 THEN COALESCE(adult_confirmed_at, now()) ELSE NULL END WHERE id=$1`, userID, confirmed)
	return wrapErr("SetUserAdultConfirmed: update users", err)
}

func (s *Store) UserAdultConfirmed(ctx context.Context, userID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT adult_confirmed_at IS NOT NULL FROM users WHERE id=$1`, userID).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return ok, wrapErr("UserAdultConfirmed: select from users", err)
}
