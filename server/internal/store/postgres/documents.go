package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Document types (migration 182).
const (
	DocBookingReceipt      = "booking_receipt"
	DocPurchaseReceipt     = "purchase_receipt"
	DocSubscriptionInvoice = "subscription_invoice"
	DocRefundNote          = "refund_note"
	DocPayoutStatement     = "payout_statement"
)

// Document is an issued PDF document: its number and what it prints.
type Document struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Seq         int64           `json:"-"`
	Number      string          `json:"number"`
	SourceID    string          `json:"sourceId"`
	UserID      string          `json:"-"`
	VendorID    string          `json:"-"`
	Title       string          `json:"title"`
	AmountMinor int64           `json:"amountMinor"`
	Currency    string          `json:"currency"`
	Content     json.RawMessage `json:"-"`
	ObjectKey   string          `json:"-"`
	Size        int             `json:"-"`
	StoredAt    *time.Time      `json:"-"`
	IssuedAt    time.Time       `json:"issuedAt"`
}

// NewDocument is a document to issue. Number turns the sequence number
// the store allocates into the printed number (e.g. 42 -> "INV-000042").
type NewDocument struct {
	Type        string
	SourceID    string
	UserID      string
	VendorID    string
	Title       string
	AmountMinor int64
	Currency    string
	Content     json.RawMessage
	Number      func(seq int64) string
}

const documentCols = `id, doc_type, seq, number, source_id, COALESCE(user_id,''), COALESCE(vendor_id,''), title,
	amount_minor, currency, content, pdf_object_key, pdf_size, stored_at, issued_at`

func scanDocument(row pgx.Row) (Document, error) {
	var d Document
	var content []byte
	err := row.Scan(&d.ID, &d.Type, &d.Seq, &d.Number, &d.SourceID, &d.UserID, &d.VendorID, &d.Title,
		&d.AmountMinor, &d.Currency, &content, &d.ObjectKey, &d.Size, &d.StoredAt, &d.IssuedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	d.Content = content
	return d, err
}

// IssueDocument returns the document for (Type, SourceID), issuing it with
// the next number of its type if there is none yet. created is false when
// it already existed; its content is then left as first issued.
//
// Numbers have no gaps: the counter row is locked and bumped in the same
// transaction as the insert, and the existence check runs after taking
// that lock, so two concurrent issues for one source can't both use a
// number.
func (s *Store) IssueDocument(ctx context.Context, nd NewDocument) (doc Document, created bool, err error) {
	if d, err := s.DocumentBySource(ctx, nd.Type, nd.SourceID); err == nil {
		return d, false, nil
	} else if !errors.Is(err, ErrNotFound) {
		return Document{}, false, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Document{}, false, wrapErr("IssueDocument: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	var seq int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO document_counters (doc_type, last_number) VALUES ($1, 1)
		ON CONFLICT (doc_type) DO UPDATE SET last_number = document_counters.last_number + 1
		RETURNING last_number`, nd.Type).Scan(&seq); err != nil {
		return Document{}, false, wrapErr("IssueDocument: insert into document_counters", err)
	}
	existing, err := scanDocument(tx.QueryRow(ctx, `SELECT `+documentCols+` FROM documents WHERE doc_type=$1 AND source_id=$2`, nd.Type, nd.SourceID))
	if err == nil {
		return existing, false, nil // rolling back returns the number
	}
	if !errors.Is(err, ErrNotFound) {
		return Document{}, false, err
	}
	if nd.Currency == "" {
		nd.Currency = "LKR"
	}
	number := nd.Number(seq)
	doc, err = scanDocument(tx.QueryRow(ctx, `
		INSERT INTO documents (id, doc_type, seq, number, source_id, user_id, vendor_id, title, amount_minor, currency, content)
		VALUES ($1, $2, $3, $4, $5, NULLIF($6,''), NULLIF($7,''), $8, $9, $10, $11)
		RETURNING `+documentCols,
		newStoreID("doc"), nd.Type, seq, number, nd.SourceID, nd.UserID, nd.VendorID, nd.Title, nd.AmountMinor, nd.Currency, []byte(nd.Content)))
	if err != nil {
		return Document{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Document{}, false, wrapErr("IssueDocument: commit", err)
	}
	return doc, true, nil
}

func (s *Store) DocumentByID(ctx context.Context, id string) (Document, error) {
	return scanDocument(s.Pool.QueryRow(ctx, `SELECT `+documentCols+` FROM documents WHERE id=$1`, id))
}

func (s *Store) DocumentBySource(ctx context.Context, docType, sourceID string) (Document, error) {
	return scanDocument(s.Pool.QueryRow(ctx, `SELECT `+documentCols+` FROM documents WHERE doc_type=$1 AND source_id=$2`, docType, sourceID))
}

// MarkDocumentStored records where the rendered PDF was stored. It only
// sets it once: a second render racing the first keeps the first key.
func (s *Store) MarkDocumentStored(ctx context.Context, id, key string, size int) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE documents SET pdf_object_key=$2, pdf_size=$3, stored_at=now()
		WHERE id=$1 AND pdf_object_key=''`, id, key, size)
	return wrapErr("MarkDocumentStored: update documents", err)
}

// DocumentFilter selects one owner's documents: a user's or a vendor's.
type DocumentFilter struct {
	UserID   string
	VendorID string
	Type     string // "" for any
	Limit    int
}

// Documents lists an owner's documents, newest first. A filter with
// neither owner set returns nothing.
func (s *Store) Documents(ctx context.Context, f DocumentFilter) ([]Document, error) {
	out := []Document{}
	if f.UserID == "" && f.VendorID == "" {
		return out, nil
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+documentCols+` FROM documents
		WHERE ($1 = '' OR user_id = $1) AND ($2 = '' OR vendor_id = $2) AND ($3 = '' OR doc_type = $3)
		ORDER BY issued_at DESC, seq DESC LIMIT $4`, f.UserID, f.VendorID, f.Type, limit)
	if err != nil {
		return nil, wrapErr("Documents: query", err)
	}
	defer rows.Close()
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
