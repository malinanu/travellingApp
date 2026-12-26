package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestIssueDocumentNumbersAndIdempotency(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	suffix := fmt.Sprint(time.Now().UnixNano())
	vendorID := "ven_doc_" + suffix
	t.Cleanup(func() { s.Pool.Exec(ctx, `DELETE FROM documents WHERE vendor_id=$1`, vendorID) })

	nd := func(source string) NewDocument {
		return NewDocument{Type: DocPayoutStatement, SourceID: source, VendorID: vendorID, Title: "Payout " + source,
			AmountMinor: 1000, Content: json.RawMessage(`{"title":"Remittance statement"}`),
			Number: func(seq int64) string { return fmt.Sprintf("T%s-PS-%06d", suffix, seq) }}
	}

	// Many concurrent issues for one source make exactly one document.
	var wg sync.WaitGroup
	ids := make([]string, 8)
	errs := make([]error, 8)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			d, _, err := s.IssueDocument(ctx, nd("pay_a_"+suffix))
			ids[i], errs[i] = d.ID, err
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("issue %d: %v", i, err)
		}
		if ids[i] != ids[0] {
			t.Fatalf("concurrent issues made two documents: %s and %s", ids[0], ids[i])
		}
	}
	first, err := s.DocumentByID(ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if first.Number != fmt.Sprintf("T%s-PS-%06d", suffix, first.Seq) || first.Currency != "LKR" || first.VendorID != vendorID {
		t.Fatalf("unexpected document %+v", first)
	}

	// The next two sources take the next two numbers: no gap from the
	// concurrent attempts above.
	b, created, err := s.IssueDocument(ctx, nd("pay_b_"+suffix))
	if err != nil || !created {
		t.Fatalf("second: created=%v err=%v", created, err)
	}
	c, _, err := s.IssueDocument(ctx, nd("pay_c_"+suffix))
	if err != nil {
		t.Fatal(err)
	}
	if b.Seq <= first.Seq || c.Seq != b.Seq+1 {
		t.Fatalf("numbers not sequential: %d, %d, %d", first.Seq, b.Seq, c.Seq)
	}
	var gaps int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM generate_series($1::bigint, $2::bigint) g
		WHERE NOT EXISTS (SELECT 1 FROM documents WHERE doc_type=$3 AND seq=g)`, first.Seq, c.Seq, DocPayoutStatement).Scan(&gaps); err != nil {
		t.Fatal(err)
	}
	if gaps != 0 {
		t.Fatalf("%d numbers skipped between %d and %d", gaps, first.Seq, c.Seq)
	}

	// Issuing again returns the original, content unchanged.
	again, created, err := s.IssueDocument(ctx, NewDocument{Type: DocPayoutStatement, SourceID: "pay_b_" + suffix,
		Content: json.RawMessage(`{"title":"changed"}`), Number: func(int64) string { return "X" }})
	if err != nil || created || again.ID != b.ID || string(again.Content) != string(b.Content) {
		t.Fatalf("re-issue: created=%v err=%v doc=%+v", created, err, again)
	}

	// Storage is recorded once.
	if err := s.MarkDocumentStored(ctx, b.ID, "documents/x.pdf", 123); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDocumentStored(ctx, b.ID, "documents/y.pdf", 456); err != nil {
		t.Fatal(err)
	}
	got, _ := s.DocumentByID(ctx, b.ID)
	if got.ObjectKey != "documents/x.pdf" || got.Size != 123 || got.StoredAt == nil {
		t.Fatalf("stored: %+v", got)
	}

	list, err := s.Documents(ctx, DocumentFilter{VendorID: vendorID})
	if err != nil || len(list) != 3 {
		t.Fatalf("list: %d %v", len(list), err)
	}
	if none, _ := s.Documents(ctx, DocumentFilter{}); len(none) != 0 {
		t.Fatal("a filter without an owner must list nothing")
	}
	if _, err := s.DocumentByID(ctx, "doc_missing"); err != ErrNotFound {
		t.Fatalf("missing: %v", err)
	}
}
