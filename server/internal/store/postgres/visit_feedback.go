package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/vendormodes"
)

// Post-visit feedback: which visits still need the "How was …?" card, and
// storing an answer or a dismissal (see migration 111).

// ErrFeedbackDone means the visit was already answered or dismissed.
var ErrFeedbackDone = errors.New("feedback already given for this visit")

// visitFeedbackVisitsSQL lists a user's visits ($1) that can be asked
// about at $2: deal codes the vendor redeemed, and reservations that
// started (or were checked in), between 1 hour and 14 days before $2. A
// deal code issued with a booking is the same visit as the booking, so only
// the booking counts. Cancelled, expired, no-show and unpaid bookings are
// not visits.
const visitFeedbackVisitsSQL = `
	WITH visits AS (
		SELECT 'claim' AS kind, c.id AS ref, c.place_id, c.vendor_id, c.redeemed_at AS visit_time,
		       c.id AS deal_claim_id
		FROM claims c
		WHERE c.traveller_id = $1 AND c.status = 'redeemed' AND c.redeemed_at IS NOT NULL
		  AND NOT EXISTS (SELECT 1 FROM booking_offers bo WHERE bo.claim_id = c.id)
		UNION ALL
		SELECT 'booking', b.id, b.place_id, b.vendor_id, COALESCE(b.checked_in_at, b.start_at),
		       (SELECT bo.claim_id FROM booking_offers bo WHERE bo.booking_id = b.id)
		FROM bookings b
		WHERE b.traveller_id = $1 AND b.status IN ('confirmed', 'completed')
	)
	SELECT v.kind, v.ref, v.visit_time,
	       COALESCE(p.id, v.place_id), COALESCE(v.vendor_id, ''),
	       COALESCE(NULLIF(p.name, ''), ven.name, ''),
	       COALESCE(p.data->'tags', '[]'::jsonb),
	       COALESCE(dc.id, ''), COALESCE(dc.offer_label, '')
	FROM visits v
	LEFT JOIN vendors ven ON ven.id = v.vendor_id
	-- Deals 4/8: the visit's coupon, while "Did you use this deal?" is
	-- still to ask (the card asks it too, so there is one prompt).
	LEFT JOIN claims dc ON dc.id = v.deal_claim_id AND dc.customer_asked_at IS NULL
		AND dc.status <> 'void' AND dc.traveller_id = $1
	LEFT JOIN LATERAL (
		SELECT pl.id, pl.name, pl.data FROM places pl
		WHERE (v.place_id <> '' AND pl.id = v.place_id)
		   OR (v.place_id = '' AND v.vendor_id IS NOT NULL AND pl.vendor_id = v.vendor_id)
		ORDER BY (pl.id = v.place_id) DESC
		LIMIT 1
	) p ON TRUE
	WHERE v.visit_time <= $2::timestamptz - make_interval(secs => $3)
	  AND v.visit_time >  $2::timestamptz - make_interval(secs => $4)
	  AND COALESCE(p.id, v.place_id) <> ''
	  AND NOT EXISTS (
		SELECT 1 FROM post_visit_feedback f
		WHERE f.user_id = $1 AND f.visit_kind = v.kind AND f.visit_ref = v.ref)`

func scanPendingVisits(rows pgx.Rows) ([]domain.PendingVisitFeedback, error) {
	defer rows.Close()
	out := []domain.PendingVisitFeedback{}
	for rows.Next() {
		var p domain.PendingVisitFeedback
		var tagsRaw []byte
		if err := rows.Scan(&p.VisitKind, &p.VisitRef, &p.VisitTime, &p.PlaceID, &p.VendorID, &p.Name, &tagsRaw,
			&p.DealClaimID, &p.DealLabel); err != nil {
			return nil, wrapErr("scanPendingVisits: read row", err)
		}
		p.Tags = []string{}
		var tags []any
		if json.Unmarshal(tagsRaw, &tags) == nil {
			for _, t := range tags {
				if s, ok := t.(string); ok && s != "" {
					p.Tags = append(p.Tags, s)
				}
			}
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PendingVisitFeedback lists the visits userID can still be asked about at
// now, newest first (at most limit).
func (s *Store) PendingVisitFeedback(ctx context.Context, userID string, now time.Time, limit int) ([]domain.PendingVisitFeedback, error) {
	if limit <= 0 {
		limit = 5
	}
	rows, err := s.Pool.Query(ctx, visitFeedbackVisitsSQL+` ORDER BY v.visit_time DESC LIMIT $5`,
		userID, now, domain.VisitFeedbackDelay.Seconds(), domain.VisitFeedbackWindow.Seconds(), limit)
	if err != nil {
		return nil, wrapErr("PendingVisitFeedback: query", err)
	}
	return scanPendingVisits(rows)
}

// pendingVisit is one visit of userID's that can be asked about at now, or
// ErrNotFound (not theirs, too recent, too old, or already done).
func (s *Store) pendingVisit(ctx context.Context, userID, kind, ref string, now time.Time) (domain.PendingVisitFeedback, error) {
	rows, err := s.Pool.Query(ctx, visitFeedbackVisitsSQL+` AND v.kind = $5 AND v.ref = $6`,
		userID, now, domain.VisitFeedbackDelay.Seconds(), domain.VisitFeedbackWindow.Seconds(), kind, ref)
	if err != nil {
		return domain.PendingVisitFeedback{}, wrapErr("pendingVisit: query", err)
	}
	list, err := scanPendingVisits(rows)
	if err != nil {
		return domain.PendingVisitFeedback{}, err
	}
	if len(list) == 0 {
		return domain.PendingVisitFeedback{}, ErrNotFound
	}
	return list[0], nil
}

// visitFeedbackDone reports whether userID already answered or dismissed
// the visit.
func (s *Store) visitFeedbackDone(ctx context.Context, userID, kind, ref string) (bool, error) {
	var done bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM post_visit_feedback
		WHERE user_id=$1 AND visit_kind=$2 AND visit_ref=$3)`, userID, kind, ref).Scan(&done)
	return done, wrapErr("visitFeedbackDone: select", err)
}

// SaveVisitFeedback stores fb (an answer, or a dismissal when fb.Dismissed)
// for one of fb.UserID's visits that can be asked about at now. It fills
// the place, vendor and visit time from the visit itself. Returns
// ErrFeedbackDone when the visit was already answered or dismissed, and
// ErrNotFound when it isn't a visit of theirs that can be asked about.
func (s *Store) SaveVisitFeedback(ctx context.Context, fb domain.VisitFeedback, now time.Time) (domain.VisitFeedback, error) {
	visit, err := s.pendingVisit(ctx, fb.UserID, fb.VisitKind, fb.VisitRef, now)
	if errors.Is(err, ErrNotFound) {
		if done, derr := s.visitFeedbackDone(ctx, fb.UserID, fb.VisitKind, fb.VisitRef); derr == nil && done {
			return fb, ErrFeedbackDone
		}
	}
	if err != nil {
		return fb, err
	}
	fb.PlaceID = visit.PlaceID
	fb.VendorID = nil
	if visit.VendorID != "" {
		v := visit.VendorID
		fb.VendorID = &v
	}
	fb.VisitTime = visit.VisitTime
	if fb.ModeID == nil && visit.VendorID != "" && !fb.Dismissed {
		// The mode that was on at the visit, so each mode's vibe is
		// corrected on its own answers.
		if modes, merr := s.VendorModesFor(ctx, []string{visit.VendorID}); merr == nil {
			if m, ok := vendormodes.ActiveMode(modes[visit.VendorID], visit.VisitTime); ok {
				id := m.ID
				fb.ModeID = &id
			}
		}
	}
	fb.CreatedAt = now
	if fb.Dismissed {
		fb.VibeAnswer, fb.WouldReturn, fb.Rating, fb.AnsweredAt = nil, nil, nil, nil
	} else {
		at := now
		fb.AnsweredAt = &at
	}
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO post_visit_feedback (id, user_id, place_id, vendor_id, mode_id, visit_kind, visit_ref,
			visit_time, vibe_answer, would_return, rating, dismissed, answered_at, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$14)
		ON CONFLICT (user_id, visit_kind, visit_ref) DO NOTHING`,
		fb.ID, fb.UserID, fb.PlaceID, fb.VendorID, fb.ModeID, fb.VisitKind, fb.VisitRef,
		fb.VisitTime, fb.VibeAnswer, fb.WouldReturn, fb.Rating, fb.Dismissed, fb.AnsweredAt, now)
	if err != nil {
		return fb, wrapErr("SaveVisitFeedback: insert into post_visit_feedback", err)
	}
	if tag.RowsAffected() == 0 {
		return fb, ErrFeedbackDone
	}
	return fb, nil
}

// VendorVibeFeedback sums up the answers guests gave about vendorID's
// place: the whole place first, then one entry per mode that has answers.
func (s *Store) VendorVibeFeedback(ctx context.Context, vendorID string) (domain.VibeFeedbackSummary, []domain.VibeFeedbackSummary, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT COALESCE(mode_id, ''),
			count(*) FILTER (WHERE NOT dismissed),
			count(*) FILTER (WHERE vibe_answer = 'quieter'),
			count(*) FILTER (WHERE vibe_answer = 'as_expected'),
			count(*) FILTER (WHERE vibe_answer = 'livelier'),
			count(*) FILTER (WHERE would_return),
			count(*) FILTER (WHERE would_return = false),
			count(rating),
			COALESCE(sum(rating), 0)::float8,
			count(*) FILTER (WHERE dismissed),
			GROUPING(mode_id)
		FROM post_visit_feedback
		WHERE vendor_id = $1
		GROUP BY GROUPING SETS ((), (mode_id))
		ORDER BY GROUPING(mode_id) DESC, mode_id`, vendorID)
	if err != nil {
		return domain.VibeFeedbackSummary{}, nil, wrapErr("VendorVibeFeedback: select from post_visit_feedback", err)
	}
	defer rows.Close()
	var total domain.VibeFeedbackSummary
	modes := []domain.VibeFeedbackSummary{}
	for rows.Next() {
		var sm domain.VibeFeedbackSummary
		var ratingSum float64
		var grouping int
		if err := rows.Scan(&sm.ModeID, &sm.Answers, &sm.Quieter, &sm.AsExpected, &sm.Livelier,
			&sm.WouldReturnYes, &sm.WouldReturnNo, &sm.Ratings, &ratingSum, &sm.Dismissed, &grouping); err != nil {
			return total, nil, wrapErr("VendorVibeFeedback: read row", err)
		}
		sm.FinishVibeSummary(ratingSum)
		if grouping == 1 {
			sm.ModeID = ""
			total = sm
		} else if sm.ModeID != "" && sm.Answers > 0 {
			modes = append(modes, sm)
		}
	}
	return total, modes, rows.Err()
}

// RecentVisitFeedback lists vendorID's latest answers for the admin panel,
// newest first. Who answered is left out.
func (s *Store) RecentVisitFeedback(ctx context.Context, vendorID string, limit int) ([]domain.VisitFeedback, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, place_id, vendor_id, mode_id, visit_kind, visit_ref, visit_time,
			vibe_answer, would_return, rating::int, dismissed, answered_at, created_at
		FROM post_visit_feedback
		WHERE vendor_id = $1 AND NOT dismissed
		ORDER BY created_at DESC
		LIMIT $2`, vendorID, limit)
	if err != nil {
		return nil, wrapErr("RecentVisitFeedback: select from post_visit_feedback", err)
	}
	defer rows.Close()
	out := []domain.VisitFeedback{}
	for rows.Next() {
		var f domain.VisitFeedback
		if err := rows.Scan(&f.ID, &f.PlaceID, &f.VendorID, &f.ModeID, &f.VisitKind, &f.VisitRef, &f.VisitTime,
			&f.VibeAnswer, &f.WouldReturn, &f.Rating, &f.Dismissed, &f.AnsweredAt, &f.CreatedAt); err != nil {
			return nil, wrapErr("RecentVisitFeedback: read row", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GuestRatings combines each place's Spotto ratings: visible written
// reviews plus star ratings from the post-visit card (one per visit). The
// card adds a number, never a review, so review lists are unchanged.
// Places with no ratings are left out.
func (s *Store) GuestRatings(ctx context.Context, placeIDs []string) (map[string]domain.GuestRating, error) {
	out := make(map[string]domain.GuestRating, len(placeIDs))
	if len(placeIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT place_id, sum(rating)::float8, count(*)::int FROM (
			SELECT place_id, rating FROM reviews
			WHERE place_id = ANY($1) AND hidden_at IS NULL
			UNION ALL
			SELECT place_id, rating FROM post_visit_feedback
			WHERE place_id = ANY($1) AND rating IS NOT NULL
		) r
		GROUP BY place_id`, placeIDs)
	if err != nil {
		return nil, wrapErr("GuestRatings: select", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var sum float64
		var n int
		if err := rows.Scan(&id, &sum, &n); err != nil {
			return nil, wrapErr("GuestRatings: read row", err)
		}
		out[id] = domain.NewGuestRating(sum, n)
	}
	return out, rows.Err()
}

// DuePostVisitPush is one visit whose "How was …?" push is due.
type DuePostVisitPush struct {
	UserID    string
	VisitKind string
	VisitRef  string
	PlaceID   string
	Name      string
}

// DuePostVisitPushes lists visits (a redeemed deal QR code, or a
// reservation that started) that happened between delay+maxLate and delay
// before now, by travellers who haven't answered or closed the card and
// haven't had the push yet, oldest first (at most limit). A deal code
// issued with a booking is the booking's visit.
func (s *Store) DuePostVisitPushes(ctx context.Context, now time.Time, delay, maxLate time.Duration, limit int) ([]DuePostVisitPush, error) {
	rows, err := s.Pool.Query(ctx, `
		WITH visits AS (
			SELECT 'claim' AS kind, c.id AS ref, c.traveller_id AS user_id, c.place_id, c.vendor_id, c.redeemed_at AS visit_time
			FROM claims c
			WHERE c.status = 'redeemed' AND c.traveller_id <> ''
			  AND c.redeemed_at >  $1::timestamptz - make_interval(secs => $2::float8 + $3::float8)
			  AND c.redeemed_at <= $1::timestamptz - make_interval(secs => $2::float8)
			  AND NOT EXISTS (SELECT 1 FROM booking_offers bo WHERE bo.claim_id = c.id)
			UNION ALL
			SELECT 'booking', b.id, b.traveller_id, b.place_id, b.vendor_id, COALESCE(b.checked_in_at, b.start_at)
			FROM bookings b
			WHERE b.status IN ('confirmed', 'completed') AND b.traveller_id <> ''
			  AND COALESCE(b.checked_in_at, b.start_at) >  $1::timestamptz - make_interval(secs => $2::float8 + $3::float8)
			  AND COALESCE(b.checked_in_at, b.start_at) <= $1::timestamptz - make_interval(secs => $2::float8)
		)
		SELECT v.user_id, v.kind, v.ref, COALESCE(p.id, v.place_id), COALESCE(NULLIF(p.name, ''), ven.name, '')
		FROM visits v
		JOIN users u ON u.id = v.user_id
		LEFT JOIN vendors ven ON ven.id = v.vendor_id
		LEFT JOIN LATERAL (
			SELECT pl.id, pl.name FROM places pl
			WHERE (v.place_id <> '' AND pl.id = v.place_id)
			   OR (v.place_id = '' AND v.vendor_id IS NOT NULL AND pl.vendor_id = v.vendor_id)
			ORDER BY (pl.id = v.place_id) DESC
			LIMIT 1
		) p ON TRUE
		WHERE NOT EXISTS (SELECT 1 FROM post_visit_feedback f
			WHERE f.user_id = v.user_id AND f.visit_kind = v.kind AND f.visit_ref = v.ref)
		  AND NOT EXISTS (SELECT 1 FROM post_visit_pushes pp
			WHERE pp.user_id = v.user_id AND pp.visit_kind = v.kind AND pp.visit_ref = v.ref)
		ORDER BY v.visit_time
		LIMIT $4`, now, delay.Seconds(), maxLate.Seconds(), limit)
	if err != nil {
		return nil, wrapErr("DuePostVisitPushes: query visits", err)
	}
	defer rows.Close()
	var out []DuePostVisitPush
	for rows.Next() {
		var d DuePostVisitPush
		if err := rows.Scan(&d.UserID, &d.VisitKind, &d.VisitRef, &d.PlaceID, &d.Name); err != nil {
			return nil, wrapErr("DuePostVisitPushes: read row", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MarkPostVisitPush records that the push for a visit is going out. False
// when it already went (another pass got there first), so it's sent once.
func (s *Store) MarkPostVisitPush(ctx context.Context, userID, kind, ref string, now time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `INSERT INTO post_visit_pushes (user_id, visit_kind, visit_ref, sent_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, userID, kind, ref, now)
	return err == nil && tag.RowsAffected() == 1, wrapErr("MarkPostVisitPush: insert into post_visit_pushes", err)
}

// PrunePostVisitPushes deletes push records sent before cutoff (by then
// the visit is past the card's 14-day window).
func (s *Store) PrunePostVisitPushes(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM post_visit_pushes WHERE sent_at < $1`, cutoff)
	return tag.RowsAffected(), wrapErr("PrunePostVisitPushes: delete from post_visit_pushes", err)
}
