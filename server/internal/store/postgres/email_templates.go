package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// EmailTemplateVersion is one saved state of an email's copy blocks.
type EmailTemplateVersion struct {
	Key     string `json:"key"`
	Version int    `json:"version"`
	// Blocks maps a slot to its edited text; only slots that differ from
	// the code's default are kept, so an empty map is the default copy.
	Blocks         map[string]string `json:"blocks"`
	Action         string            `json:"action"` // edit, reset, restore
	RestoredFrom   *int              `json:"restoredFrom,omitempty"`
	Note           string            `json:"note,omitempty"`
	CreatedBy      string            `json:"createdBy,omitempty"`
	CreatedByEmail string            `json:"createdByEmail,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
}

// Email template actions.
const (
	EmailTemplateEdit    = "edit"
	EmailTemplateReset   = "reset"
	EmailTemplateRestore = "restore"
)

// ErrEmailTemplateConflict means someone saved the template since the
// version the caller started from.
var ErrEmailTemplateConflict = errors.New("store: email template changed since it was loaded")

const emailTemplateCols = `email_key, version, blocks, action, restored_from, note, COALESCE(created_by, ''), created_by_email, created_at`

func scanEmailTemplateVersion(row pgx.Row) (EmailTemplateVersion, error) {
	var v EmailTemplateVersion
	var raw []byte
	if err := row.Scan(&v.Key, &v.Version, &raw, &v.Action, &v.RestoredFrom, &v.Note, &v.CreatedBy, &v.CreatedByEmail, &v.CreatedAt); err != nil {
		return v, wrapErr("scanEmailTemplateVersion: read row", err)
	}
	v.Blocks = map[string]string{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &v.Blocks); err != nil {
			return v, fmt.Errorf("email template %s v%d blocks: %w", v.Key, v.Version, err)
		}
	}
	return v, nil
}

// EmailTemplateHeads returns the newest version of every email that has
// one, by key. Emails never edited are missing (they use the default).
func (s *Store) EmailTemplateHeads(ctx context.Context) (map[string]EmailTemplateVersion, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT DISTINCT ON (email_key) `+emailTemplateCols+`
		FROM email_template_versions
		ORDER BY email_key, version DESC`)
	if err != nil {
		return nil, wrapErr("EmailTemplateHeads: query", err)
	}
	defer rows.Close()
	out := map[string]EmailTemplateVersion{}
	for rows.Next() {
		v, err := scanEmailTemplateVersion(rows)
		if err != nil {
			return nil, err
		}
		out[v.Key] = v
	}
	return out, rows.Err()
}

// EmailTemplateVersions lists an email's versions, newest first.
func (s *Store) EmailTemplateVersions(ctx context.Context, key string, limit int) ([]EmailTemplateVersion, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT `+emailTemplateCols+`
		FROM email_template_versions
		WHERE email_key = $1
		ORDER BY version DESC
		LIMIT $2`, key, limit)
	if err != nil {
		return nil, wrapErr("EmailTemplateVersions: query", err)
	}
	defer rows.Close()
	out := []EmailTemplateVersion{}
	for rows.Next() {
		v, err := scanEmailTemplateVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// EmailTemplateVersionByNumber returns one version of an email.
func (s *Store) EmailTemplateVersionByNumber(ctx context.Context, key string, version int) (EmailTemplateVersion, error) {
	v, err := scanEmailTemplateVersion(s.Pool.QueryRow(ctx, `
		SELECT `+emailTemplateCols+`
		FROM email_template_versions
		WHERE email_key = $1 AND version = $2`, key, version))
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

// AddEmailTemplateVersion saves v as the next version of v.Key. base is the
// version the caller loaded (0 for "never edited"); when the template has
// moved on since, nothing is saved and ErrEmailTemplateConflict is
// returned, so two admins editing at once can't overwrite each other.
func (s *Store) AddEmailTemplateVersion(ctx context.Context, v EmailTemplateVersion, base int) (EmailTemplateVersion, error) {
	switch v.Action {
	case EmailTemplateEdit, EmailTemplateReset, EmailTemplateRestore:
	default:
		return v, fmt.Errorf("store: unknown email template action %q", v.Action)
	}
	if v.Blocks == nil {
		v.Blocks = map[string]string{}
	}
	raw, err := json.Marshal(v.Blocks)
	if err != nil {
		return v, wrapErr("AddEmailTemplateVersion: encode json", err)
	}
	var createdBy *string
	if v.CreatedBy != "" {
		createdBy = &v.CreatedBy
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return v, wrapErr("AddEmailTemplateVersion: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	// Serialise saves of one key: two saves from the same base can't both
	// pass the check below.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('email_template:' || $1))`, v.Key); err != nil {
		return v, wrapErr("AddEmailTemplateVersion: select", err)
	}
	var current int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM email_template_versions WHERE email_key = $1`, v.Key).Scan(&current); err != nil {
		return v, wrapErr("AddEmailTemplateVersion: select from email_template_versions", err)
	}
	if current != base {
		return v, ErrEmailTemplateConflict
	}
	saved, err := scanEmailTemplateVersion(tx.QueryRow(ctx, `
		INSERT INTO email_template_versions (email_key, version, blocks, action, restored_from, note, created_by, created_by_email)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING `+emailTemplateCols,
		v.Key, current+1, raw, v.Action, v.RestoredFrom, v.Note, createdBy, v.CreatedByEmail))
	if err != nil {
		return v, err
	}
	return saved, tx.Commit(ctx)
}
