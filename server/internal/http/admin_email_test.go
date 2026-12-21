package httpapi_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/spotto/server/internal/store/postgres"
)

// The admin email log: search, read, resend, export and the suppression
// list, with security emails never shown or resent.
func TestAdminEmailLogAndSuppressions(t *testing.T) {
	f, superTk, plainAdminTk := financeFixture(t)
	dom := "emladmin" + f.suffix + ".test"
	cleanup := func() {
		f.store.Pool.Exec(f.ctx, `DELETE FROM river_job WHERE kind = 'email.message' AND args->>'message_id' IN
			(SELECT id FROM email_messages WHERE to_address LIKE '%@'||$1)`, dom)
		f.store.Pool.Exec(f.ctx, `DELETE FROM email_messages WHERE to_address LIKE '%@'||$1`, dom)
		f.store.Pool.Exec(f.ctx, `DELETE FROM email_suppressions WHERE address LIKE '%@'||$1`, dom)
	}
	cleanup()
	t.Cleanup(cleanup)

	to := "guest@" + dom
	queue := func(key, category, subject, html string) string {
		t.Helper()
		id, queued, err := f.store.QueueEmail(f.ctx, postgres.NewEmail{Key: key, Category: category, To: to,
			Subject: subject, HTML: html, Text: "text " + subject})
		if err != nil || !queued {
			t.Fatalf("queue %s: %v %v", key, queued, err)
		}
		return id
	}
	bookingID := queue("booking.confirmed", postgres.EmailTransactional, "=HYPERLINK(\"x\") Booked", "<p>Your table is booked</p>")
	resetID := queue("auth.password_reset", postgres.EmailSecurity, "Reset", "<p>https://spotto.app/reset?token=SECRET</p>")

	// Admins without the email permissions are refused.
	if code, _ := doJSON(t, http.MethodGet, f.url("/admin/emails"), plainAdminTk, nil); code != http.StatusForbidden {
		t.Fatalf("plain admin list: want 403, got %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/email-suppressions"), plainAdminTk, map[string]any{"address": "x@" + dom}); code != http.StatusForbidden {
		t.Fatalf("plain admin suppress: want 403, got %d", code)
	}

	list := func(query string) map[string]any {
		t.Helper()
		code, out := doJSON(t, http.MethodGet, f.url("/admin/emails?"+query), superTk, nil)
		if code != http.StatusOK {
			t.Fatalf("list %s: %d %v", query, code, out)
		}
		return out
	}
	items := func(page map[string]any) []any { a, _ := page["items"].([]any); return a }

	page := list("to=" + url.QueryEscape(to))
	if n := len(items(page)); n != 2 {
		t.Fatalf("want 2 emails to %s, got %d", to, n)
	}
	if page["counts"] == nil {
		t.Error("the first page should carry status counts")
	}
	if first := items(page)[0].(map[string]any); first["html"] != nil || first["text"] != nil {
		t.Errorf("list rows must not carry bodies: %v", first)
	}
	if n := len(items(list("to=" + url.QueryEscape("@"+dom) + "&status=queued&key=auth.password_reset"))); n != 1 {
		t.Errorf("filter by part of the address, status and key: got %d", n)
	}
	// Paging: one per page, newest first, then the older one.
	p1 := list("to=" + url.QueryEscape(to) + "&limit=1")
	next, _ := p1["next"].(string)
	if len(items(p1)) != 1 || next == "" {
		t.Fatalf("page 1: %v", p1)
	}
	p2 := list("to=" + url.QueryEscape(to) + "&limit=1&before=" + next)
	if len(items(p2)) != 1 || p2["next"] != nil || items(p2)[0].(map[string]any)["id"] == items(p1)[0].(map[string]any)["id"] {
		t.Fatalf("page 2: %v", p2)
	}

	detail := func(id string) map[string]any {
		t.Helper()
		code, out := doJSON(t, http.MethodGet, f.url("/admin/emails/"+id), superTk, nil)
		if code != http.StatusOK {
			t.Fatalf("detail %s: %d %v", id, code, out)
		}
		return out
	}
	d := detail(bookingID)
	if d["email"].(map[string]any)["html"] != "<p>Your table is booked</p>" || d["bodyHidden"] != false {
		t.Fatalf("booking email detail: %v", d)
	}
	d = detail(resetID)
	if d["email"].(map[string]any)["html"] != nil || d["bodyHidden"] != true || d["resendBlocked"] == nil {
		t.Fatalf("a security email's body must be hidden and not resendable: %v", d)
	}

	// Still queued: no resend yet.
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/emails/"+bookingID+"/resend"), superTk, nil); code != http.StatusConflict {
		t.Fatalf("resend while queued: want 409, got %d", code)
	}
	must(t, f.store.MarkEmailSent(f.ctx, bookingID, "fake", ""))
	must(t, f.store.MarkEmailSent(f.ctx, resetID, "fake", ""))
	var resetHTML string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT html FROM email_messages WHERE id = $1`, resetID).Scan(&resetHTML))
	if strings.Contains(resetHTML, "SECRET") {
		t.Fatal("a sent security email's body must be dropped from the log")
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/emails/"+resetID+"/resend"), superTk, nil); code != http.StatusConflict {
		t.Fatalf("resend a security email: want 409, got %d", code)
	}
	code, out := doJSON(t, http.MethodPost, f.url("/admin/emails/"+bookingID+"/resend"), superTk, nil)
	newID, _ := out["id"].(string)
	if code != http.StatusAccepted || newID == "" || newID == bookingID {
		t.Fatalf("resend: %d %v", code, out)
	}
	if n := len(items(list("to=" + url.QueryEscape(to)))); n != 3 {
		t.Fatalf("resend should log a new email: %d", n)
	}

	// Suppression list.
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/email-suppressions"), superTk, map[string]any{"address": "not an address"}); code != http.StatusBadRequest {
		t.Fatalf("bad address: want 400, got %d", code)
	}
	code, out = doJSON(t, http.MethodPost, f.url("/admin/email-suppressions"), superTk, map[string]any{"address": " Guest@" + strings.ToUpper(dom) + " ", "note": "asked us to stop"})
	if code != http.StatusOK || out["address"] != to || out["reason"] != postgres.SuppressManual || out["createdByEmail"] == "" {
		t.Fatalf("suppress: %d %v", code, out)
	}
	code, rows := doJSONArray(t, http.MethodGet, f.url("/admin/email-suppressions?q="+url.QueryEscape(dom)), superTk)
	if code != http.StatusOK || len(rows) != 1 || rows[0]["address"] != to {
		t.Fatalf("suppression list: %d %v", code, rows)
	}
	must(t, f.store.MarkEmailSent(f.ctx, newID, "fake", ""))
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/emails/"+bookingID+"/resend"), superTk, nil); code != http.StatusConflict {
		t.Fatalf("resend to a suppressed address: want 409, got %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/email-suppressions/remove"), superTk, map[string]any{"address": to}); code != http.StatusBadRequest {
		t.Fatalf("remove without a reason: want 400, got %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/email-suppressions/remove"), superTk, map[string]any{"address": to, "reason": "fixed their mailbox"}); code != http.StatusOK {
		t.Fatalf("remove: want 200, got %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, f.url("/admin/email-suppressions/remove"), superTk, map[string]any{"address": to, "reason": "again"}); code != http.StatusNotFound {
		t.Fatalf("remove twice: want 404, got %d", code)
	}

	// Export: metadata only, formula-safe.
	req, _ := http.NewRequest(http.MethodGet, f.url("/admin/emails/export.csv?to="+url.QueryEscape(to)), nil)
	req.Header.Set("Authorization", "Bearer "+superTk)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	csvText := string(body)
	if res.StatusCode != http.StatusOK || strings.Count(csvText, "\n") != 4 || !strings.Contains(csvText, to) {
		t.Fatalf("export: %d\n%s", res.StatusCode, csvText)
	}
	if strings.Contains(csvText, "table is booked") || strings.Contains(csvText, ",=HYPERLINK") || strings.Contains(csvText, `"=HYPERLINK`) {
		t.Fatalf("export must hold no bodies and no live formulas:\n%s", csvText)
	}

	// Opening an email, resending, and the suppression changes are audited.
	var audited int
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT count(DISTINCT action) FROM admin_audit_log
		WHERE action IN ('email.view','email.resend','email.suppress','email.unsuppress','email.export')
		AND (target_id IN ($1, $2) OR target_id = '' AND action = 'email.export')`, bookingID, to).Scan(&audited))
	if audited != 5 {
		t.Errorf("want 5 audited email actions, got %d", audited)
	}
}
