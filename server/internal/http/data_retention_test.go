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
	"github.com/spotto/server/internal/media"
)

// listingUploader is the stub R2 with a bucket listing.
type listingUploader struct {
	stubUploader
	objects []media.StoredObject
}

func (u *listingUploader) List(_ context.Context, fn func(media.StoredObject) error) error {
	for _, o := range u.objects {
		if err := fn(o); err != nil {
			return err
		}
	}
	return nil
}

// A retention pass prunes what's past its period and records it; the
// weekly storage report counts objects nothing points at; admins with
// jobs.view see both, and keeping a table forever skips it.
func TestDataRetentionPassAndAdminView(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	sfx := fmt.Sprint(time.Now().UnixNano())

	pw, _ := auth.HashPassword("testpass123")
	superEmail := "super-" + sfx + "@drtest.dev"
	adminEmail := "admin-" + sfx + "@drtest.dev"
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_dr_super_" + sfx, Email: superEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	must(t, store.CreateUser(ctx, domain.User{ID: "usr_dr_admin_" + sfx, Email: adminEmail, PasswordHash: pw, Role: domain.RoleAdmin, CreatedAt: time.Now()}))
	oldCell, newCell := "dr-old-"+sfx, "dr-new-"+sfx
	_, err := store.Pool.Exec(ctx, `INSERT INTO weather_cache (cell_key, snapshot, expires_at) VALUES
		($1, '{}', now() - interval '3 days'), ($2, '{}', now() + interval '1 hour')`, oldCell, newCell)
	must(t, err)
	oldNote := "vn_dr_" + sfx
	var vendorID string
	if err := store.Pool.QueryRow(ctx, `SELECT id FROM vendors LIMIT 1`).Scan(&vendorID); err == nil {
		_, err = store.Pool.Exec(ctx, `INSERT INTO vendor_notifications (id, vendor_id, title, created_at)
			VALUES ($1, $2, 'old', now() - interval '400 days')`, oldNote, vendorID)
		must(t, err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = store.Pool.Exec(bg, `DELETE FROM weather_cache WHERE cell_key IN ($1, $2)`, oldCell, newCell)
		_, _ = store.Pool.Exec(bg, `DELETE FROM vendor_notifications WHERE id = $1`, oldNote)
		_, _ = store.Pool.Exec(bg, `DELETE FROM r2_orphan_reports WHERE error = '' AND objects = 3 AND orphans = 1`)
		_, _ = store.Pool.Exec(bg, `DELETE FROM users WHERE id LIKE 'usr_dr_%'`)
	})

	// Keeping vendor notifications forever skips them.
	t.Setenv("RETENTION_VENDOR_NOTIFICATIONS_DAYS", "off")
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		SuperAdminEmails: []string{superEmail}}
	srv := httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg)
	now := time.Now()
	reportAt := now.Add(24 * 365 * time.Hour) // newest report in a shared database
	up := &listingUploader{objects: []media.StoredObject{
		{Key: "user/u/kept-" + sfx + ".jpg", Size: 10, Modified: reportAt.Add(-30 * 24 * time.Hour)},
		{Key: "user/u/orphan-" + sfx + ".jpg", Size: 20, Modified: reportAt.Add(-30 * 24 * time.Hour)},
		{Key: "user/u/new-" + sfx + ".jpg", Size: 30, Modified: reportAt},
	}}
	srv.Media = up
	_, err = store.Pool.Exec(ctx, `UPDATE users SET avatar_url = $1 WHERE id = $2`, "/media/raw/user/u/kept-"+sfx+".jpg", "usr_dr_admin_"+sfx)
	must(t, err)

	must(t, srv.RunDataRetention(ctx, now))
	var n int
	must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM weather_cache WHERE cell_key IN ($1, $2)`, oldCell, newCell).Scan(&n))
	if n != 1 {
		t.Fatalf("weather cache rows left = %d, want 1", n)
	}
	if vendorID != "" {
		must(t, store.Pool.QueryRow(ctx, `SELECT count(*) FROM vendor_notifications WHERE id = $1`, oldNote).Scan(&n))
		if n != 1 {
			t.Fatal("vendor notification deleted while kept forever")
		}
	}
	must(t, srv.RunR2OrphanReport(ctx, reportAt))

	hs := httptest.NewServer(srv.Router(cfg))
	t.Cleanup(hs.Close)
	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/retention", loginAs(t, hs, adminEmail, "testpass123"), nil, nil); code != http.StatusForbidden {
		t.Fatalf("admin without jobs.view: want 403, got %d", code)
	}
	var view struct {
		Policies []struct {
			Name        string
			KeepDays    int
			Forever     bool
			LastRunAt   *time.Time
			LastDeleted int64
		}
		Elsewhere []struct{ Table, Keep string }
		Storage   struct {
			Configured bool
			Latest     *struct {
				Status           string
				Objects, Orphans int64
				TooNew           int64
				Sample           []struct{ Key string }
			}
		}
	}
	if code := doReqJSON(t, hs, http.MethodGet, "/admin/system/retention", loginAs(t, hs, superEmail, "testpass123"), nil, &view); code != http.StatusOK {
		t.Fatalf("retention view: %d", code)
	}
	byName := map[string]int{}
	for i, p := range view.Policies {
		byName[p.Name] = i
	}
	wc := view.Policies[byName["weather_cache"]]
	if wc.KeepDays != 1 || wc.LastRunAt == nil || wc.LastDeleted < 1 {
		t.Errorf("weather_cache row %+v", wc)
	}
	if vn := view.Policies[byName["vendor_notifications"]]; !vn.Forever {
		t.Errorf("vendor_notifications row %+v", vn)
	}
	if len(view.Elsewhere) == 0 {
		t.Error("no periods from other jobs listed")
	}
	l := view.Storage.Latest
	if !view.Storage.Configured || l == nil || l.Status != "ok" || l.Objects != 3 || l.Orphans != 1 || l.TooNew != 1 ||
		len(l.Sample) != 1 || l.Sample[0].Key != "user/u/orphan-"+sfx+".jpg" {
		t.Fatalf("storage %+v latest %+v", view.Storage, l)
	}
}
