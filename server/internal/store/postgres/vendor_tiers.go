package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// TierChange is an admin's request to put vendors into a tier.
type TierChange struct {
	VendorIDs  []string
	Tier       string // a package slug the caller has checked is in the catalogue
	Source     string // domain.TierSource*
	Reason     string
	ActorID    string
	ActorEmail string
	ActorName  string
}

// TierChangeResult says what a tier change did.
type TierChangeResult struct {
	// Changed are the vendors whose tier changed, one history row each.
	Changed []domain.VendorTierChange
	// Unchanged counts vendors already on the tier (nothing recorded).
	Unchanged int
	// Missing are requested ids that are no vendor.
	Missing []string
}

// SetVendorTiers puts the vendors into ch.Tier in one transaction, and
// records each real change (with when and who) in vendor_tier_changes.
// Vendors already on the tier are left alone. The vendor rows are locked,
// so two admins changing the same vendor can't lose a history row.
func (s *Store) SetVendorTiers(ctx context.Context, ch TierChange) (TierChangeResult, error) {
	var res TierChangeResult
	if len(ch.VendorIDs) == 0 {
		return res, nil
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return res, wrapErr("SetVendorTiers: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `SELECT id, tier FROM vendors WHERE id = ANY($1) ORDER BY id FOR UPDATE`, ch.VendorIDs)
	if err != nil {
		return res, wrapErr("SetVendorTiers: select from vendors", err)
	}
	current := map[string]string{}
	for rows.Next() {
		var id, tier string
		if err := rows.Scan(&id, &tier); err != nil {
			rows.Close()
			return res, wrapErr("SetVendorTiers: read row", err)
		}
		current[id] = tier
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return res, wrapErr("SetVendorTiers: read rows", err)
	}

	var actor *string
	if ch.ActorID != "" {
		actor = &ch.ActorID
	}
	seen := map[string]bool{}
	for _, id := range ch.VendorIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		from, ok := current[id]
		if !ok {
			res.Missing = append(res.Missing, id)
			continue
		}
		if from == ch.Tier {
			res.Unchanged++
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE vendors SET tier = $2 WHERE id = $1`, id, ch.Tier); err != nil {
			return res, wrapErr("SetVendorTiers: update vendors", err)
		}
		c := domain.VendorTierChange{VendorID: id, FromTier: from, ToTier: ch.Tier, Source: ch.Source,
			Reason: ch.Reason, ChangedBy: actor, ChangedByEmail: ch.ActorEmail, ChangedByName: ch.ActorName}
		// A deleted admin (users row gone) still leaves the email and name.
		if err := tx.QueryRow(ctx, `
			INSERT INTO vendor_tier_changes (vendor_id, from_tier, to_tier, source, reason, changed_by, changed_by_email, changed_by_name)
			VALUES ($1, $2, $3, $4, $5, (SELECT id FROM users WHERE id = $6), $7, $8)
			RETURNING id, created_at`,
			id, from, ch.Tier, ch.Source, ch.Reason, actor, ch.ActorEmail, ch.ActorName).Scan(&c.ID, &c.CreatedAt); err != nil {
			return res, wrapErr("SetVendorTiers: insert into vendor_tier_changes", err)
		}
		if _, err := insertOutboxEvent(ctx, tx, domain.TopicBilling, id, "vendor.tier_changed", map[string]any{
			"vendorId": id, "from": from, "to": ch.Tier, "source": ch.Source,
		}); err != nil {
			return res, err
		}
		res.Changed = append(res.Changed, c)
	}
	return res, tx.Commit(ctx)
}

// VendorTierHistory lists a vendor's tier changes, newest first.
func (s *Store) VendorTierHistory(ctx context.Context, vendorID string, limit int) ([]domain.VendorTierChange, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, vendor_id, from_tier, to_tier, source, reason, changed_by, changed_by_email, changed_by_name, created_at
		FROM vendor_tier_changes WHERE vendor_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2`, vendorID, limit)
	if err != nil {
		return nil, wrapErr("VendorTierHistory: select from vendor_tier_changes", err)
	}
	defer rows.Close()
	out := []domain.VendorTierChange{}
	for rows.Next() {
		var c domain.VendorTierChange
		if err := rows.Scan(&c.ID, &c.VendorID, &c.FromTier, &c.ToTier, &c.Source, &c.Reason, &c.ChangedBy,
			&c.ChangedByEmail, &c.ChangedByName, &c.CreatedAt); err != nil {
			return nil, wrapErr("VendorTierHistory: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// VendorCountsByTier counts vendors per tier slug.
func (s *Store) VendorCountsByTier(ctx context.Context) (map[string]int, error) {
	if s == nil || s.Pool == nil {
		return map[string]int{}, nil // memory store (tests): no vendors
	}
	rows, err := s.Pool.Query(ctx, `SELECT tier, count(*) FROM vendors GROUP BY tier`)
	if err != nil {
		return nil, wrapErr("VendorCountsByTier: select from vendors", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var tier string
		var n int
		if err := rows.Scan(&tier, &n); err != nil {
			return nil, wrapErr("VendorCountsByTier: read row", err)
		}
		out[tier] = n
	}
	return out, rows.Err()
}

// VendorTier returns the vendor's tier slug.
func (s *Store) VendorTier(ctx context.Context, vendorID string) (string, error) {
	var tier string
	err := s.Pool.QueryRow(ctx, `SELECT tier FROM vendors WHERE id = $1`, vendorID).Scan(&tier)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return tier, wrapErr("VendorTier: select from vendors", err)
}
