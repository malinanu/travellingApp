package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spotto/server/internal/domain"
)

// Place visit details (domain.PlaceVisit in places.data->'visit') and the
// attraction import's review queue (place_visit_proposals, migration 142).

// Proposal statuses.
const (
	VisitProposalPending  = "pending"
	VisitProposalApproved = "approved"
	VisitProposalRejected = "rejected"
)

// SetPlaceVisit replaces a place's visit details; a zero value removes
// them. Unlike PatchPlaceData it keeps the search embedding, which doesn't
// use them.
func (s *Store) SetPlaceVisit(ctx context.Context, id string, v domain.PlaceVisit) error {
	var tag interface{ RowsAffected() int64 }
	var err error
	if v.IsZero() {
		tag, err = s.Pool.Exec(ctx, `
			UPDATE places SET data = COALESCE(data, '{}'::jsonb) - 'visit', admin_updated_at = now()
			WHERE id = $1`, id)
	} else {
		raw, merr := json.Marshal(v)
		if merr != nil {
			return merr
		}
		tag, err = s.Pool.Exec(ctx, `
			UPDATE places SET data = COALESCE(data, '{}'::jsonb) || jsonb_build_object('visit', $2::jsonb),
				admin_updated_at = now()
			WHERE id = $1`, id, raw)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// VisitImportCandidate is a place the attraction import asks about.
type VisitImportCandidate struct {
	ID         string
	Name       string
	CategoryID string
	Town       string
	Region     string
	Address    string
	Blurb      string
	Lat, Lng   float64
}

// VisitImportCandidates returns up to limit places in the app, in one of
// categories, with no visit details and no pending or rejected proposal,
// the most reviewed first.
func (s *Store) VisitImportCandidates(ctx context.Context, categories []string, limit int) ([]VisitImportCandidate, error) {
	if limit <= 0 || len(categories) == 0 {
		return []VisitImportCandidate{}, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT p.id, p.name, COALESCE(p.data->>'categoryId', ''), COALESCE(p.data->>'town', ''),
			COALESCE(p.data->>'region', ''), COALESCE(p.data->>'address', ''), COALESCE(p.data->>'blurb', ''),
			CASE WHEN jsonb_typeof(p.data->'lat') = 'number' THEN (p.data->>'lat')::float8 ELSE 0 END,
			CASE WHEN jsonb_typeof(p.data->'lng') = 'number' THEN (p.data->>'lng')::float8 ELSE 0 END
		FROM places p
		WHERE p.hidden_at IS NULL AND p.merged_into IS NULL
			AND p.data->>'categoryId' = ANY($1)
			AND NOT (COALESCE(p.data, '{}'::jsonb) ? 'visit')
			AND NOT EXISTS (
				SELECT 1 FROM place_visit_proposals q
				WHERE q.place_id = p.id AND q.status IN ('pending', 'rejected'))
		ORDER BY (SELECT count(*) FROM reviews r WHERE r.place_id = p.id) DESC, p.id
		LIMIT $2`, categories, limit)
	if err != nil {
		return nil, wrapErr("VisitImportCandidates: select from places", err)
	}
	defer rows.Close()
	out := []VisitImportCandidate{}
	for rows.Next() {
		var c VisitImportCandidate
		if err := rows.Scan(&c.ID, &c.Name, &c.CategoryID, &c.Town, &c.Region, &c.Address, &c.Blurb, &c.Lat, &c.Lng); err != nil {
			return nil, wrapErr("VisitImportCandidates: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// InsertPlaceVisitProposal queues a proposal for staff review. It returns
// false (and queues nothing) when the place already has one pending.
func (s *Store) InsertPlaceVisitProposal(ctx context.Context, placeID string, v domain.PlaceVisit) (bool, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return false, wrapErr("InsertPlaceVisitProposal: encode json", err)
	}
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO place_visit_proposals (place_id, proposal)
		VALUES ($1, $2::jsonb)
		ON CONFLICT (place_id) WHERE status = 'pending' DO NOTHING`, placeID, raw)
	if err != nil {
		return false, wrapErr("InsertPlaceVisitProposal: insert into place_visit_proposals", err)
	}
	return tag.RowsAffected() == 1, nil
}

// PlaceVisitProposal is one row of the review queue with its place.
type PlaceVisitProposal struct {
	ID         int64              `json:"id"`
	PlaceID    string             `json:"placeId"`
	PlaceName  string             `json:"placeName"`
	CategoryID string             `json:"categoryId,omitempty"`
	Town       string             `json:"town,omitempty"`
	Region     string             `json:"region,omitempty"`
	Proposal   domain.PlaceVisit  `json:"proposal"`
	Current    *domain.PlaceVisit `json:"current,omitempty"` // the place's visit details now
	Status     string             `json:"status"`
	ReviewedBy *string            `json:"reviewedBy,omitempty"`
	ReviewedAt *time.Time         `json:"reviewedAt,omitempty"`
	CreatedAt  time.Time          `json:"createdAt"`
}

// PlaceVisitProposals lists the queue by status ("" for every status),
// newest first, with the total for that status.
func (s *Store) PlaceVisitProposals(ctx context.Context, status string, limit, offset int) ([]PlaceVisitProposal, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.Pool.QueryRow(ctx,
		`SELECT count(*) FROM place_visit_proposals WHERE ($1 = '' OR status = $1)`, status).Scan(&total); err != nil {
		return nil, 0, wrapErr("PlaceVisitProposals: select from place_visit_proposals", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT q.id, q.place_id, p.name, COALESCE(p.data->>'categoryId', ''), COALESCE(p.data->>'town', ''),
			COALESCE(p.data->>'region', ''), q.proposal, p.data, q.status, q.reviewed_by, q.reviewed_at, q.created_at
		FROM place_visit_proposals q
		JOIN places p ON p.id = q.place_id
		WHERE ($1 = '' OR q.status = $1)
		ORDER BY q.created_at DESC, q.id DESC
		LIMIT $2 OFFSET $3`, status, limit, offset)
	if err != nil {
		return nil, 0, wrapErr("PlaceVisitProposals: select from place_visit_proposals", err)
	}
	defer rows.Close()
	out := []PlaceVisitProposal{}
	for rows.Next() {
		var p PlaceVisitProposal
		var proposal, data []byte
		if err := rows.Scan(&p.ID, &p.PlaceID, &p.PlaceName, &p.CategoryID, &p.Town, &p.Region,
			&proposal, &data, &p.Status, &p.ReviewedBy, &p.ReviewedAt, &p.CreatedAt); err != nil {
			return nil, 0, wrapErr("PlaceVisitProposals: read row", err)
		}
		if err := json.Unmarshal(proposal, &p.Proposal); err != nil {
			return nil, 0, fmt.Errorf("proposal %d: %w", p.ID, err)
		}
		if v, ok := domain.PlaceVisitFromData(data); ok {
			p.Current = &v
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

// ApprovePlaceVisitProposals approves the pending proposals among ids and
// writes each one into its place's data->'visit' (replacing what was
// there), in one statement. It returns the IDs of the places changed.
// Proposals that aren't pending are skipped.
func (s *Store) ApprovePlaceVisitProposals(ctx context.Context, ids []int64, reviewerID string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	rows, err := s.Pool.Query(ctx, `
		WITH done AS (
			UPDATE place_visit_proposals
			SET status = 'approved', reviewed_by = NULLIF($2, ''), reviewed_at = now()
			WHERE id = ANY($1) AND status = 'pending'
			RETURNING place_id, proposal
		)
		UPDATE places p
		SET data = COALESCE(p.data, '{}'::jsonb) || jsonb_build_object('visit', d.proposal),
			admin_updated_at = now()
		FROM done d
		WHERE p.id = d.place_id
		RETURNING p.id`, ids, reviewerID)
	if err != nil {
		return nil, wrapErr("ApprovePlaceVisitProposals: update places", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapErr("ApprovePlaceVisitProposals: read row", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// RejectPlaceVisitProposals rejects the pending proposals among ids and
// returns how many it rejected. Places are left as they are.
func (s *Store) RejectPlaceVisitProposals(ctx context.Context, ids []int64, reviewerID string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE place_visit_proposals
		SET status = 'rejected', reviewed_by = NULLIF($2, ''), reviewed_at = now()
		WHERE id = ANY($1) AND status = 'pending'`, ids, reviewerID)
	if err != nil {
		return 0, wrapErr("RejectPlaceVisitProposals: update place_visit_proposals", err)
	}
	return int(tag.RowsAffected()), nil
}
