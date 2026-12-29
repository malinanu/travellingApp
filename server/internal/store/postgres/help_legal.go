package postgres

// Help centre FAQ entries and versioned legal documents (migration
// 181_help_legal.sql). Handlers: internal/http/help_legal.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/domain"
)

// ErrNoLegalDraft is returned when publishing or deleting a draft that
// doesn't exist.
var ErrNoLegalDraft = errors.New("no draft to publish")

const helpArticleCols = `id, audience, category, question, answer, sort_order, active, translations, created_at, updated_at, updated_by`

func scanHelpArticle(row pgx.Row) (domain.HelpArticle, error) {
	var a domain.HelpArticle
	var tr []byte
	err := row.Scan(&a.ID, &a.Audience, &a.Category, &a.Question, &a.Answer, &a.SortOrder, &a.Active, &tr,
		&a.CreatedAt, &a.UpdatedAt, &a.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, wrapErr("scanHelpArticle: read row", err)
	}
	_ = json.Unmarshal(tr, &a.Translations)
	if a.Translations == nil {
		a.Translations = map[string]domain.HelpTranslation{}
	}
	return a, nil
}

// HelpArticles lists FAQ entries in display order. audience "" lists every
// audience; activeOnly keeps only the published ones.
func (s *Store) HelpArticles(ctx context.Context, audience string, activeOnly bool) ([]domain.HelpArticle, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+helpArticleCols+` FROM help_articles
		WHERE ($1 = '' OR audience = $1) AND (NOT $2 OR active)
		ORDER BY audience, sort_order, created_at, id`, audience, activeOnly)
	if err != nil {
		return nil, wrapErr("HelpArticles: query", err)
	}
	defer rows.Close()
	out := []domain.HelpArticle{}
	for rows.Next() {
		a, err := scanHelpArticle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// HelpArticle returns one FAQ entry.
func (s *Store) HelpArticle(ctx context.Context, id string) (domain.HelpArticle, error) {
	return scanHelpArticle(s.Pool.QueryRow(ctx, `SELECT `+helpArticleCols+` FROM help_articles WHERE id = $1`, id))
}

// CreateHelpArticle adds an FAQ entry. A SortOrder of 0 or less puts it
// after the audience's last entry.
func (s *Store) CreateHelpArticle(ctx context.Context, a domain.HelpArticle) (domain.HelpArticle, error) {
	return scanHelpArticle(s.Pool.QueryRow(ctx, `
		INSERT INTO help_articles (id, audience, category, question, answer, sort_order, active, translations, updated_by)
		VALUES ($1, $2, $3, $4, $5,
			CASE WHEN $6 > 0 THEN $6 ELSE (SELECT COALESCE(MAX(sort_order), 0) + 10 FROM help_articles WHERE audience = $2) END,
			$7, $8, $9)
		RETURNING `+helpArticleCols,
		a.ID, a.Audience, a.Category, a.Question, a.Answer, a.SortOrder, a.Active, jsonb(nonNilTranslations(a.Translations)), a.UpdatedBy))
}

// UpdateHelpArticle replaces an FAQ entry's editable fields.
func (s *Store) UpdateHelpArticle(ctx context.Context, a domain.HelpArticle) (domain.HelpArticle, error) {
	return scanHelpArticle(s.Pool.QueryRow(ctx, `
		UPDATE help_articles SET audience = $2, category = $3, question = $4, answer = $5, sort_order = $6,
			active = $7, translations = $8, updated_by = $9, updated_at = now()
		WHERE id = $1
		RETURNING `+helpArticleCols,
		a.ID, a.Audience, a.Category, a.Question, a.Answer, a.SortOrder, a.Active, jsonb(nonNilTranslations(a.Translations)), a.UpdatedBy))
}

// DeleteHelpArticle removes an FAQ entry.
func (s *Store) DeleteHelpArticle(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM help_articles WHERE id = $1`, id)
	if err != nil {
		return wrapErr("DeleteHelpArticle: delete from help_articles", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func nonNilTranslations(m map[string]domain.HelpTranslation) map[string]domain.HelpTranslation {
	if m == nil {
		return map[string]domain.HelpTranslation{}
	}
	return m
}

const legalDocCols = `id, doc_type, version, title, body, change_note, published_at, published_by, created_at, updated_at, updated_by`

func scanLegalDoc(row pgx.Row) (domain.LegalDocument, error) {
	var d domain.LegalDocument
	err := row.Scan(&d.ID, &d.Type, &d.Version, &d.Title, &d.Body, &d.ChangeNote, &d.PublishedAt, &d.PublishedBy,
		&d.CreatedAt, &d.UpdatedAt, &d.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, wrapErr("scanLegalDoc: read row", err)
}

// LegalVersions lists every version of a document, newest first (the draft,
// if any, comes first).
func (s *Store) LegalVersions(ctx context.Context, docType string) ([]domain.LegalDocument, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+legalDocCols+` FROM legal_documents WHERE doc_type = $1 ORDER BY version DESC`, docType)
	if err != nil {
		return nil, wrapErr("LegalVersions: query", err)
	}
	defer rows.Close()
	out := []domain.LegalDocument{}
	for rows.Next() {
		d, err := scanLegalDoc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PublishedLegal returns the newest published version of a document, or
// ErrNotFound when none has been published.
func (s *Store) PublishedLegal(ctx context.Context, docType string) (domain.LegalDocument, error) {
	return scanLegalDoc(s.Pool.QueryRow(ctx, `SELECT `+legalDocCols+` FROM legal_documents
		WHERE doc_type = $1 AND published_at IS NOT NULL ORDER BY version DESC LIMIT 1`, docType))
}

// SaveLegalDraft creates the document's draft (numbered one above the
// newest version) or updates the existing one.
func (s *Store) SaveLegalDraft(ctx context.Context, id, docType, title, body, changeNote, by string) (domain.LegalDocument, error) {
	d, err := scanLegalDoc(s.Pool.QueryRow(ctx, `
		UPDATE legal_documents SET title = $2, body = $3, change_note = $4, updated_by = $5, updated_at = now()
		WHERE doc_type = $1 AND published_at IS NULL
		RETURNING `+legalDocCols, docType, title, body, changeNote, by))
	if !errors.Is(err, ErrNotFound) {
		return d, err
	}
	d, err = scanLegalDoc(s.Pool.QueryRow(ctx, `
		INSERT INTO legal_documents (id, doc_type, version, title, body, change_note, updated_by)
		VALUES ($1, $2, (SELECT COALESCE(MAX(version), 0) + 1 FROM legal_documents WHERE doc_type = $2), $3, $4, $5, $6)
		RETURNING `+legalDocCols, id, docType, title, body, changeNote, by))
	if IsUniqueViolation(err) {
		// Another admin created the draft at the same moment.
		return d, fmt.Errorf("legal draft for %s was created by someone else, reload: %w", docType, err)
	}
	return d, err
}

// DeleteLegalDraft throws away the document's draft.
func (s *Store) DeleteLegalDraft(ctx context.Context, docType string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM legal_documents WHERE doc_type = $1 AND published_at IS NULL`, docType)
	if err != nil {
		return wrapErr("DeleteLegalDraft: delete from legal_documents", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNoLegalDraft
	}
	return nil
}

// PublishLegalDraft makes the document's draft the current version.
func (s *Store) PublishLegalDraft(ctx context.Context, docType, by string) (domain.LegalDocument, error) {
	d, err := scanLegalDoc(s.Pool.QueryRow(ctx, `
		UPDATE legal_documents SET published_at = now(), published_by = $2, updated_at = now()
		WHERE doc_type = $1 AND published_at IS NULL
		RETURNING `+legalDocCols, docType, by))
	if errors.Is(err, ErrNotFound) {
		return d, ErrNoLegalDraft
	}
	return d, err
}

// legalUserColumns maps a document a user must accept to the users columns
// that hold the accepted version and time. Only these two are ever put
// into SQL.
func legalUserColumns(docType string) (version, at string, ok bool) {
	switch docType {
	case domain.LegalTerms:
		return "accepted_terms_version", "accepted_terms_at", true
	case domain.LegalVendorTerms:
		return "accepted_vendor_terms_version", "accepted_vendor_terms_at", true
	}
	return "", "", false
}

// legalRecordColumns is legalUserColumns plus the privacy policy, whose
// version is recorded when a user reads it at sign-up (privacy_seen_*) but
// is never "accepted": it is left out of the accept prompt and the counts.
func legalRecordColumns(docType string) (version, at string, ok bool) {
	if docType == domain.LegalPrivacy {
		return "privacy_seen_version", "privacy_seen_at", true
	}
	return legalUserColumns(docType)
}

// AcceptedLegalVersion returns the version of docType the user last
// accepted, or 0 when they never accepted one.
func (s *Store) AcceptedLegalVersion(ctx context.Context, userID, docType string) (int, time.Time, error) {
	vcol, acol, ok := legalUserColumns(docType)
	if !ok {
		return 0, time.Time{}, fmt.Errorf("%s is not accepted by users", docType)
	}
	var v *int
	var at *time.Time
	err := s.Pool.QueryRow(ctx, `SELECT `+vcol+`, `+acol+` FROM users WHERE id = $1`, userID).Scan(&v, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, time.Time{}, ErrNotFound
	}
	if err != nil || v == nil {
		return 0, time.Time{}, wrapErr("AcceptedLegalVersion: query row", err)
	}
	if at == nil {
		return *v, time.Time{}, nil
	}
	return *v, *at, nil
}

// AcceptLegal records that the user accepted a version of docType (for the
// privacy policy: read it to the end at sign-up). The users column only
// moves forward; every acceptance is kept in legal_acceptances.
func (s *Store) AcceptLegal(ctx context.Context, userID, docType string, version int, source string) error {
	vcol, acol, ok := legalRecordColumns(docType)
	if !ok {
		return fmt.Errorf("%s is not accepted by users", docType)
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("AcceptLegal: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE users SET `+vcol+` = $2, `+acol+` = now()
		WHERE id = $1 AND (`+vcol+` IS NULL OR `+vcol+` < $2)`, userID, version)
	if err != nil {
		return wrapErr("AcceptLegal: exec", err)
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id = $1)`, userID).Scan(&exists); err != nil {
			return wrapErr("AcceptLegal: select", err)
		}
		if !exists {
			return ErrNotFound
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO legal_acceptances (user_id, doc_type, version, source)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, userID, docType, version, source); err != nil {
		return wrapErr("AcceptLegal: insert into legal_acceptances", err)
	}
	return wrapErr("AcceptLegal: commit", tx.Commit(ctx))
}

// LegalAcceptanceCounts returns how many accounts of the role that must
// accept docType have accepted version (or later), and how many such
// accounts there are.
func (s *Store) LegalAcceptanceCounts(ctx context.Context, docType string, version int) (accepted, total int, err error) {
	vcol, _, ok := legalUserColumns(docType)
	if !ok {
		return 0, 0, nil
	}
	role := domain.RoleTraveller
	if docType == domain.LegalVendorTerms {
		role = domain.RoleVendor
	}
	err = s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE `+vcol+` >= $2), count(*) FROM users WHERE role = $1`,
		role, version).Scan(&accepted, &total)
	return accepted, total, wrapErr("LegalAcceptanceCounts: query row", err)
}
