package httpapi_test

// Website leads page (admin_leads.go): contact messages with status,
// newsletter subscribers with state, one row per address, CSV export, the
// permission gate and the audit trail. Real Postgres; skips without one.

import (
	"context"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/store/postgres"
)

type contactLeadsPayload struct {
	Items  []postgres.ContactLead `json:"items"`
	Total  int                    `json:"total"`
	Counts map[string]int         `json:"counts"`
}

type newsletterLeadsPayload struct {
	Items  []postgres.NewsletterLead `json:"items"`
	Total  int                       `json:"total"`
	Counts map[string]int            `json:"counts"`
}

func TestAdminLeads(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	cfg := config.Config{
		CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32),
		VendorAppURL: "http://localhost:3000", SuperAdminEmails: []string{"super@leadtest.dev"},
	}
	srv := httptest.NewServer(httpapi.New(store, auth.NewTokens("test-secret-"+t.Name()), cfg).Router(cfg))
	t.Cleanup(srv.Close)

	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM admin_audit_log WHERE target_type='public_lead' AND (target_id LIKE 'lead_%' OR target_id IN ('contact','newsletter')) AND actor_id LIKE 'usr_leadtest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM public_leads WHERE email LIKE '%@leadtest.dev'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_leadtest_%'`)
	}
	purge()
	t.Cleanup(purge)

	pw, _ := auth.HashPassword("testpass123")
	for _, u := range []domain.User{
		{ID: "usr_leadtest_super", Email: "super@leadtest.dev", Role: domain.RoleAdmin},
		{ID: "usr_leadtest_admin", Email: "admin@leadtest.dev", Role: domain.RoleAdmin},
	} {
		u.PasswordHash, u.CreatedAt = pw, time.Now()
		must(t, store.CreateUser(ctx, u))
	}
	superTok := loginAs(t, srv, "super@leadtest.dev", "testpass123")
	adminTok := loginAs(t, srv, "admin@leadtest.dev", "testpass123")

	post := func(path string, body map[string]any) {
		t.Helper()
		if code := doReqJSON(t, srv, http.MethodPost, path, "", body, nil); code != http.StatusCreated {
			t.Fatalf("POST %s: %d", path, code)
		}
	}
	post("/public/contact", map[string]any{"name": "Ann", "email": "ann@leadtest.dev", "message": "zzleadtest hello", "who": "traveller"})
	post("/public/contact", map[string]any{"name": "Bo", "email": "bo@leadtest.dev", "message": "zzleadtest partner question", "who": "vendor"})
	post("/public/newsletter", map[string]any{"email": "news@leadtest.dev", "source": "footer"})
	post("/public/newsletter", map[string]any{"email": "NEWS@leadtest.dev", "source": "footer"}) // repeat, other case
	post("/public/newsletter", map[string]any{"email": "other@leadtest.dev"})

	t.Run("needs the permission", func(t *testing.T) {
		for _, path := range []string{"/admin/leads/contacts", "/admin/leads/newsletter", "/admin/leads/contacts/export.csv"} {
			if code := doReqJSON(t, srv, http.MethodGet, path, adminTok, nil, nil); code != http.StatusForbidden {
				t.Errorf("GET %s without leads.view: want 403, got %d", path, code)
			}
		}
		if code := doReqJSON(t, srv, http.MethodPut, "/admin/leads/contacts/lead_x", adminTok, map[string]any{"status": "closed"}, nil); code != http.StatusForbidden {
			t.Errorf("PUT without leads.manage: want 403, got %d", code)
		}
	})

	var annID string
	t.Run("contact messages: list, search, status", func(t *testing.T) {
		var p contactLeadsPayload
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/leads/contacts?q=zzleadtest", superTok, nil, &p); code != http.StatusOK {
			t.Fatalf("list: %d", code)
		}
		if p.Total != 2 || len(p.Items) != 2 || p.Items[0].Email != "bo@leadtest.dev" {
			t.Fatalf("want 2 newest-first, got total %d %+v", p.Total, p.Items)
		}
		for _, c := range p.Items {
			if c.Status != postgres.LeadNew {
				t.Errorf("new message status = %q", c.Status)
			}
			if c.Email == "ann@leadtest.dev" {
				annID = c.ID
			}
		}
		if p.Counts[postgres.LeadNew] < 2 {
			t.Errorf("counts = %v", p.Counts)
		}

		var got map[string]string
		code := doReqJSON(t, srv, http.MethodPut, "/admin/leads/contacts/"+annID, superTok, map[string]any{"status": "replied", "note": "  emailed back  "}, &got)
		if code != http.StatusOK || got["status"] != "replied" || got["note"] != "emailed back" {
			t.Fatalf("set status: %d %v", code, got)
		}
		if code := doReqJSON(t, srv, http.MethodPut, "/admin/leads/contacts/"+annID, superTok, map[string]any{"status": "done"}, nil); code != http.StatusBadRequest {
			t.Errorf("unknown status: want 400, got %d", code)
		}
		if code := doReqJSON(t, srv, http.MethodPut, "/admin/leads/contacts/lead_nope", superTok, map[string]any{"status": "closed"}, nil); code != http.StatusNotFound {
			t.Errorf("unknown id: want 404, got %d", code)
		}
		// Status only, note left as it was.
		doReqJSON(t, srv, http.MethodPut, "/admin/leads/contacts/"+annID, superTok, map[string]any{"status": "closed"}, &got)
		if got["note"] != "emailed back" {
			t.Errorf("note dropped when not sent: %v", got)
		}

		p = contactLeadsPayload{}
		doReqJSON(t, srv, http.MethodGet, "/admin/leads/contacts?status=closed&q=ann%40leadtest", superTok, nil, &p)
		if len(p.Items) != 1 || p.Items[0].StatusChangedByEmail != "super@leadtest.dev" || p.Items[0].StatusChangedAt == nil {
			t.Fatalf("closed filter: %+v", p.Items)
		}
		if code := doReqJSON(t, srv, http.MethodGet, "/admin/leads/contacts?status=bogus", superTok, nil, nil); code != http.StatusBadRequest {
			t.Errorf("bad status filter: want 400, got %d", code)
		}
		var n int
		store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action='lead.status' AND target_id=$1`, annID).Scan(&n)
		if n != 2 {
			t.Errorf("audit rows for status changes = %d, want 2", n)
		}
	})

	var newsID string
	t.Run("newsletter: one row per address, states, unsubscribe", func(t *testing.T) {
		var p newsletterLeadsPayload
		doReqJSON(t, srv, http.MethodGet, "/admin/leads/newsletter?q=news%40leadtest", superTok, nil, &p)
		if p.Total != 1 || p.Items[0].State != postgres.SubscriberUnconfirmed {
			t.Fatalf("want one unconfirmed row for a repeated sign-up, got %+v", p.Items)
		}
		newsID = p.Items[0].ID

		code := doReqJSON(t, srv, http.MethodPost, "/admin/leads/newsletter/"+newsID+"/unsubscribe", superTok, nil, nil)
		if code != http.StatusOK {
			t.Fatalf("unsubscribe: %d", code)
		}
		p = newsletterLeadsPayload{}
		doReqJSON(t, srv, http.MethodGet, "/admin/leads/newsletter?status=unsubscribed&q=leadtest.dev", superTok, nil, &p)
		if len(p.Items) != 1 || p.Items[0].ID != newsID || p.Items[0].UnsubscribeSource != "admin" || p.Items[0].UnsubscribedAt == nil {
			t.Fatalf("unsubscribed filter: %+v", p.Items)
		}

		// Confirmed (as the double opt-in link will set it).
		store.Pool.Exec(ctx, `UPDATE public_leads SET confirmed_at = now() WHERE email = 'other@leadtest.dev'`)
		p = newsletterLeadsPayload{}
		doReqJSON(t, srv, http.MethodGet, "/admin/leads/newsletter?status=confirmed&q=leadtest.dev", superTok, nil, &p)
		if len(p.Items) != 1 || p.Items[0].Email != "other@leadtest.dev" {
			t.Fatalf("confirmed filter: %+v", p.Items)
		}

		// Signing up again after unsubscribing subscribes again, same row.
		post("/public/newsletter", map[string]any{"email": "news@leadtest.dev"})
		p = newsletterLeadsPayload{}
		doReqJSON(t, srv, http.MethodGet, "/admin/leads/newsletter?q=news%40leadtest", superTok, nil, &p)
		if p.Total != 1 || p.Items[0].State != postgres.SubscriberUnconfirmed {
			t.Fatalf("re-subscribe: %+v", p.Items)
		}
		if code := doReqJSON(t, srv, http.MethodPost, "/admin/leads/newsletter/lead_nope/unsubscribe", superTok, nil, nil); code != http.StatusNotFound {
			t.Errorf("unknown id: want 404, got %d", code)
		}
	})

	t.Run("CSV export", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/admin/leads/contacts/export.csv?q=zzleadtest", nil)
		req.Header.Set("Authorization", "Bearer "+superTok)
		res, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/csv") {
			t.Fatalf("export: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
		}
		rows, err := csv.NewReader(res.Body).ReadAll()
		must(t, err)
		if len(rows) != 3 || rows[0][3] != "email" || rows[1][3] != "bo@leadtest.dev" {
			t.Fatalf("csv rows: %v", rows)
		}

		req, _ = http.NewRequest(http.MethodGet, srv.URL+"/admin/leads/newsletter/export.csv?q=leadtest.dev", nil)
		req.Header.Set("Authorization", "Bearer "+superTok)
		res2, err := http.DefaultClient.Do(req)
		must(t, err)
		defer res2.Body.Close()
		rows, err = csv.NewReader(res2.Body).ReadAll()
		must(t, err)
		if len(rows) != 3 || rows[0][4] != "state" {
			t.Fatalf("newsletter csv rows: %v", rows)
		}
		var n int
		store.Pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action='lead.export' AND actor_id='usr_leadtest_super'`).Scan(&n)
		if n != 2 {
			t.Errorf("export audit rows = %d, want 2", n)
		}
	})
}
