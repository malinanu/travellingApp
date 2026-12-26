package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

// The Processing queues page lists failed thumbnails, vendors stuck at the
// certificate read or eROC check and every audio transcript; managers can
// send a failed one round again, and only a failed one.
func TestAdminProcessingQueues(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	sfx := fmt.Sprint(time.Now().UnixNano())

	pw, _ := auth.HashPassword("testpass123")
	superEmail := "super-" + sfx + "@pqtest.dev"
	adminEmail := "admin-" + sfx + "@pqtest.dev"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_pq_super_" + sfx, Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_pq_admin_" + sfx, Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))

	// Vendors: one whose certificate read failed (file still there) and whose
	// check needs manual review; one verified (nothing to retry).
	stuck := domain.Vendor{ID: "ven_pq_stuck_" + sfx, Name: "PQ Stuck", Status: domain.VendorPending, Tier: "Free", Flags: []string{}, SubmittedAt: time.Now()}
	fine := domain.Vendor{ID: "ven_pq_fine_" + sfx, Name: "PQ Fine", Status: domain.VendorApproved, Tier: "Free", Flags: []string{}, SubmittedAt: time.Now()}
	must(t, store.UpsertVendor(ctx, stuck))
	must(t, store.UpsertVendor(ctx, fine))
	_, err := store.Pool.Exec(ctx, `UPDATE vendors SET br_cert_number='PV 1234', br_cert_ocr_status='error', br_cert_ocr_error='gemini: 429',
		br_cert_verify_status='manual_review', br_cert_attempts=5, br_cert_message='eroc: timeout' WHERE id=$1`, stuck.ID)
	must(t, err)
	_, err = store.Pool.Exec(ctx, `UPDATE vendors SET br_cert_number='PV 9', br_cert_ocr_status='done', br_cert_verify_status='verified' WHERE id=$1`, fine.ID)
	must(t, err)

	now := time.Now()
	thumbID := "med_pq_thumb_" + sfx
	certID := "med_pq_cert_" + sfx
	must(t, store.InsertMedia(ctx, domain.Media{ID: thumbID, OwnerType: "vendor", OwnerID: stuck.ID, Kind: "image", Role: "gallery",
		ObjectKey: "pq/" + sfx + ".jpg", ContentType: "image/jpeg", Size: 10, Status: "ready", ThumbStatus: "pending", CreatedAt: now}))
	must(t, store.InsertMedia(ctx, domain.Media{ID: certID, OwnerType: "vendor", OwnerID: stuck.ID, Kind: "doc", Role: "br_cert",
		ObjectKey: "pq/" + sfx + ".pdf", ContentType: "application/pdf", Size: 10, Status: "ready", CreatedAt: now}))
	must(t, store.SetMediaThumbnailError(ctx, thumbID, "image: unknown format"))

	failedPost, missingPost, donePost := "cnt_pq_failed_"+sfx, "cnt_pq_missing_"+sfx, "cnt_pq_done_"+sfx
	for _, id := range []string{failedPost, missingPost, donePost} {
		_, err := store.Pool.Exec(ctx, `INSERT INTO content_items (id, type, slug, title, audio_path) VALUES ($1, 'audio', $1, $1, '/media/raw/'||$1||'.mp3')`, id)
		must(t, err)
	}
	_, err = store.Pool.Exec(ctx, `INSERT INTO content_transcripts (content_id, audio_path, status, attempts, error)
		VALUES ($1, '/media/raw/'||$1||'.mp3', 'failed', 3, 'Gemini refused this audio'), ($2, '/media/raw/'||$2||'.mp3', 'done', 1, '')`, failedPost, donePost)
	must(t, err)

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool.Exec(bg, `DELETE FROM content_items WHERE id LIKE 'cnt_pq_%'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM media WHERE id LIKE 'med_pq_%'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM vendors WHERE id LIKE 'ven_pq_%'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM admin_audit_log WHERE action LIKE 'processing.%'`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM users WHERE id LIKE 'usr_pq_%'`)
	})

	newServer := func(geminiKey string) (*httptest.Server, string, string) {
		cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
			SuperAdminEmails: []string{superEmail}, GeminiAPIKey: geminiKey}
		hs := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
		t.Cleanup(hs.Close)
		return hs, loginAs(t, hs, superEmail, "testpass123"), loginAs(t, hs, adminEmail, "testpass123")
	}
	hs, superTok, adminTok := newServer("")

	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/processing", adminTok, nil, nil); code != http.StatusForbidden {
		t.Fatalf("admin without jobs.view: want 403, got %d", code)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/processing/thumbnails/"+thumbID+"/retry", adminTok, nil, nil); code != http.StatusForbidden {
		t.Fatalf("admin without jobs.manage retry: want 403, got %d", code)
	}
	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/processing?transcriptStatus=bogus", superTok, nil, nil); code != http.StatusBadRequest {
		t.Fatalf("bad transcript filter: want 400, got %d", code)
	}

	var view struct {
		Thumbnails struct {
			Failed      int64 `json:"failed"`
			FailedItems []struct {
				ID, OwnerName, Error string
			} `json:"failedItems"`
		} `json:"thumbnails"`
		BRCert struct {
			Items []struct {
				VendorID, OCRError, VerifyStatus string
				Retryable                        bool
			} `json:"items"`
		} `json:"brCert"`
		Transcripts struct {
			Enabled bool `json:"enabled"`
			Items   []struct {
				ContentID, Status, Error string
			} `json:"items"`
		} `json:"transcripts"`
	}
	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/processing?limit=500", superTok, nil, &view); code != http.StatusOK {
		t.Fatalf("processing view: %d", code)
	}
	foundThumb := false
	for _, f := range view.Thumbnails.FailedItems {
		if f.ID == thumbID {
			foundThumb = f.OwnerName == "PQ Stuck" && f.Error == "image: unknown format"
		}
	}
	if !foundThumb {
		t.Errorf("failed thumbnail missing or wrong: %+v", view.Thumbnails.FailedItems)
	}
	seenStuck, seenFine := false, false
	for _, it := range view.BRCert.Items {
		switch it.VendorID {
		case stuck.ID:
			seenStuck = it.Retryable && it.OCRError == "gemini: 429" && it.VerifyStatus == "manual_review"
		case fine.ID:
			seenFine = true
		}
	}
	if !seenStuck || seenFine {
		t.Errorf("br-cert list: stuck ok=%v, verified listed=%v: %+v", seenStuck, seenFine, view.BRCert.Items)
	}
	statuses := map[string]string{}
	for _, it := range view.Transcripts.Items {
		statuses[it.ContentID] = it.Status
	}
	if statuses[failedPost] != "failed" || statuses[missingPost] != "none" || statuses[donePost] != "done" || view.Transcripts.Enabled {
		t.Errorf("transcripts: %v enabled=%v", statuses, view.Transcripts.Enabled)
	}

	// Thumbnail: retry once, then it's no longer failed.
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/processing/thumbnails/"+thumbID+"/retry", superTok, nil, nil); code != http.StatusOK {
		t.Fatalf("thumbnail retry: %d", code)
	}
	var thumbStatus, thumbErr string
	var thumbAttempts int
	must(t, store.Pool.QueryRow(ctx, `SELECT thumb_status, thumb_error, thumb_attempts FROM media WHERE id=$1`, thumbID).Scan(&thumbStatus, &thumbErr, &thumbAttempts))
	if thumbStatus != "pending" || thumbErr != "" || thumbAttempts != 0 {
		t.Errorf("after thumbnail retry: status=%q error=%q attempts=%d", thumbStatus, thumbErr, thumbAttempts)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/processing/thumbnails/"+thumbID+"/retry", superTok, nil, nil); code != http.StatusConflict {
		t.Errorf("second thumbnail retry: want 409, got %d", code)
	}

	// Certificate: both failed steps go back to their queues.
	var certRes struct {
		Retried struct{ OCR, Verify bool } `json:"retried"`
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/processing/br-cert/"+stuck.ID+"/retry", superTok, nil, &certRes); code != http.StatusOK {
		t.Fatalf("br-cert retry: %d", code)
	}
	if !certRes.Retried.OCR || !certRes.Retried.Verify {
		t.Errorf("br-cert retry result: %+v", certRes)
	}
	var ocr, verify, number, msg string
	var attempts int
	must(t, store.Pool.QueryRow(ctx, `SELECT br_cert_ocr_status, br_cert_verify_status, br_cert_number, br_cert_message, br_cert_attempts FROM vendors WHERE id=$1`,
		stuck.ID).Scan(&ocr, &verify, &number, &msg, &attempts))
	if ocr != "pending" || verify != "pending" || number != "PV 1234" || msg != "" || attempts != 0 {
		t.Errorf("after br-cert retry: ocr=%q verify=%q number=%q msg=%q attempts=%d", ocr, verify, number, msg, attempts)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/processing/br-cert/"+fine.ID+"/retry", superTok, nil, nil); code != http.StatusConflict {
		t.Errorf("br-cert retry on a verified vendor: want 409, got %d", code)
	}
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/processing/br-cert/ven_pq_nobody/retry", superTok, nil, nil); code != http.StatusNotFound {
		t.Errorf("br-cert retry on unknown vendor: want 404, got %d", code)
	}

	// Transcripts: off without a Gemini key; with one, failed and missing
	// ones can be retried, a finished one can't.
	if code := doReqJSON(t, hs, http.MethodPost, "/admin/system/processing/transcripts/"+failedPost+"/retry", superTok, nil, nil); code != http.StatusServiceUnavailable {
		t.Errorf("transcript retry without Gemini: want 503, got %d", code)
	}
	hs2, superTok2, _ := newServer("test-key")
	for _, id := range []string{failedPost, missingPost} {
		if code := doReqJSON(t, hs2, http.MethodPost, "/admin/system/processing/transcripts/"+id+"/retry", superTok2, nil, nil); code != http.StatusOK {
			t.Errorf("transcript retry %s: %d", id, code)
		}
		var st string
		must(t, store.Pool.QueryRow(ctx, `SELECT status FROM content_transcripts WHERE content_id=$1`, id).Scan(&st))
		if st != "queued" {
			t.Errorf("transcript %s after retry: %q", id, st)
		}
	}
	if code := doReqJSON(t, hs2, http.MethodPost, "/admin/system/processing/transcripts/"+donePost+"/retry", superTok2, nil, nil); code != http.StatusConflict {
		t.Errorf("transcript retry on a done one: want 409, got %d", code)
	}

	var audits int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action LIKE 'processing.%' AND target_id IN ($1, $2, $3, $4)`,
		thumbID, stuck.ID, failedPost, missingPost).Scan(&audits))
	if audits != 4 {
		t.Errorf("audit rows: got %d, want 4", audits)
	}
}
