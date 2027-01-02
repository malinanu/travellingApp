package httpapi_test

// Vendor "People passing by" (passers_by.go) against the real store (skips
// without a database, see mustConnect).

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestPassersBy(t *testing.T) {
	f := newAdsFixture(t)
	ctx, store := f.ctx, f.store
	typeA, typeB := "tt_pb_a_"+f.suffix, "tt_pb_b_"+f.suffix
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = 'passers_by'`)
		store.Pool.Exec(ctx, `DELETE FROM traveller_types WHERE id IN ($1, $2)`, typeA, typeB)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE id LIKE 'usr_adtrav_pb%' || $1`, f.suffix)
	})
	store.Pool.Exec(ctx, `DELETE FROM platform_settings WHERE key = 'passers_by'`)

	starter, starterTok := f.vendor("PB Starter", "cafe", 5.97, 80.43)
	growth, growthTok := f.vendor("PB Growth", "cafe", 5.97, 80.43)
	pro, proTok := f.vendor("PB Pro", "cafe", 5.97, 80.43)
	f.setTier(growth, "growth")
	f.setTier(pro, "pro")
	_ = starter

	must(t, execErr(store.Pool.Exec(ctx, `INSERT INTO traveller_types (id, label, top_tags) VALUES
		($1, 'Surf & coffee', '{surf,specialty-coffee}'), ($2, 'Night owls', '{nightlife}')`, typeA, typeB)))

	// Yesterday, inside the default 7-day window.
	at := time.Now().Add(-30 * time.Hour)
	placeOf := func(vendorID string) string {
		var id string
		must(t, store.Pool.QueryRow(ctx, `SELECT id FROM places WHERE vendor_id = $1`, vendorID).Scan(&id))
		return id
	}
	// stays adds n travellers who passed vendorID, the first stopped of them
	// staying 20 minutes, all in type typeID.
	seq := 0
	stays := func(vendorID string, n, stopped int, typeID string) {
		pl := placeOf(vendorID)
		for i := 0; i < n; i++ {
			seq++
			uid, _ := f.traveller(fmt.Sprintf("pb%d", seq))
			kind, data := "pass", `{}`
			if i < stopped {
				kind, data = "dwell", `{"minutes": 20}`
			}
			must(t, execErr(store.Pool.Exec(ctx, `INSERT INTO engine_events (user_id, kind, place_id, vendor_id, data, created_at)
				VALUES ($1, $2, $3, $4, $5, $6), ($1, 'pass', $3, $4, '{}', $6)`, uid, kind, pl, vendorID, data, at)))
			if typeID != "" {
				must(t, execErr(store.Pool.Exec(ctx, `INSERT INTO user_traveller_types (user_id, type_id) VALUES ($1, $2)`, uid, typeID)))
			}
		}
	}
	stays(pro, 12, 4, typeA) // 12 passed, 4 stopped (under the minimum of 10)
	stays(pro, 3, 0, typeB)  // 15 passed in all
	stays(growth, 11, 10, typeA)
	stays(starter, 20, 0, typeA)

	// Starter: not in the plan.
	if st, _ := call(t, f.srv, http.MethodGet, "/vendor/insights/passers-by", starterTok, nil); st != http.StatusPaymentRequired {
		t.Fatalf("starter: want 402, got %d", st)
	}
	// Growth: the counts, no offer.
	st, body := call(t, f.srv, http.MethodGet, "/vendor/insights/passers-by", growthTok, nil)
	if st != http.StatusOK || body["passedBy"] != float64(11) || body["stoppedIn"] != float64(10) {
		t.Fatalf("growth: %d %v", st, body)
	}
	if body["offer"] != nil || body["topType"] != nil || body["offerLocked"] != true {
		t.Fatalf("growth must not get offer ideas: %v", body)
	}
	// Pro: counts, the top type and an offer; stopped-in under 10 is hidden.
	st, body = call(t, f.srv, http.MethodGet, "/vendor/insights/passers-by", proTok, nil)
	if st != http.StatusOK || body["passedBy"] != float64(15) || body["stoppedIn"] != nil {
		t.Fatalf("pro: %d %v", st, body)
	}
	top, _ := body["topType"].(map[string]any)
	offer, _ := body["offer"].(map[string]any)
	if top == nil || top["label"] != "Surf & coffee" || top["sharePct"] != float64(80) || offer == nil || offer["text"] == "" {
		t.Fatalf("pro top type and offer: %v", body)
	}

	// Admin: every vendor over the minimum, with offers, never under it.
	st, body = call(t, f.srv, http.MethodGet, "/admin/passers-by", f.admin, nil)
	if st != http.StatusOK {
		t.Fatalf("admin list: %d %v", st, body)
	}
	seen := map[string]map[string]any{}
	rows, _ := body["vendors"].([]any)
	for _, r := range rows {
		m := r.(map[string]any)
		seen[m["vendorId"].(string)] = m
	}
	if seen[pro] == nil || seen[growth] == nil || seen[starter] == nil || seen[pro]["offer"] == nil {
		t.Fatalf("admin rows: %v", body)
	}

	// The admin raises the minimum and moves counts to Pro only.
	st, body = call(t, f.srv, http.MethodGet, "/admin/settings/passers-by", f.admin, nil)
	settings, _ := body["settings"].(map[string]any)
	if st != http.StatusOK || settings == nil {
		t.Fatalf("admin settings: %d %v", st, body)
	}
	settings["minPeople"] = float64(2)
	if st, _ := call(t, f.srv, http.MethodPut, "/admin/settings/passers-by", f.admin, settings); st != http.StatusBadRequest {
		t.Fatalf("a minimum under 5 must be refused, got %d", st)
	}
	settings["minPeople"] = float64(14)
	settings["countLevel"] = "full"
	if st, b := call(t, f.srv, http.MethodPut, "/admin/settings/passers-by", f.admin, settings); st != http.StatusOK {
		t.Fatalf("save settings: %d %v", st, b)
	}
	if st, _ := call(t, f.srv, http.MethodGet, "/vendor/insights/passers-by", growthTok, nil); st != http.StatusPaymentRequired {
		t.Fatalf("growth after the change: want 402, got %d", st)
	}
	st, body = call(t, f.srv, http.MethodGet, "/vendor/insights/passers-by", proTok, nil)
	if st != http.StatusOK || body["passedBy"] != float64(15) || body["topType"] != nil {
		t.Fatalf("pro with minimum 14 (top type has 12): %d %v", st, body)
	}

	// A vendor can't read the admin page.
	if st, _ := call(t, f.srv, http.MethodGet, "/admin/passers-by", proTok, nil); st != http.StatusForbidden && st != http.StatusUnauthorized {
		t.Fatalf("vendor on admin page: %d", st)
	}
}

func TestPassEventsNeedTasteLearning(t *testing.T) {
	f := newAdsFixture(t)
	v, _ := f.vendor("PB Opt", "cafe", 5.97, 80.43)
	var place string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT id FROM places WHERE vendor_id = $1`, v).Scan(&place))
	uid, tok := f.traveller("pbopt")
	t.Cleanup(func() { f.store.Pool.Exec(f.ctx, `DELETE FROM users WHERE id = $1`, uid) })
	pass := map[string]any{"events": []map[string]any{{"kind": "pass", "placeId": place, "data": map[string]any{"lat": 6.9}}}}
	count := func() int {
		return countRows(t, f.store, `SELECT count(*) FROM engine_events WHERE user_id = $1 AND kind = 'pass'`, uid)
	}
	if st, b := call(t, f.srv, http.MethodPost, "/me/engine-events", tok, pass); st != http.StatusOK {
		t.Fatalf("POST pass: %d %v", st, b)
	}
	if n := count(); n != 0 {
		t.Fatalf("a pass with Learn my taste off must be dropped, got %d", n)
	}
	must(t, execErr(f.store.Pool.Exec(f.ctx, `UPDATE users SET taste_learning = true WHERE id = $1`, uid)))
	if st, b := call(t, f.srv, http.MethodPost, "/me/engine-events", tok, pass); st != http.StatusOK {
		t.Fatalf("POST pass: %d %v", st, b)
	}
	if n := count(); n != 1 {
		t.Fatalf("a pass with Learn my taste on must be kept, got %d", n)
	}
	var data string
	must(t, f.store.Pool.QueryRow(f.ctx, `SELECT data::text FROM engine_events WHERE user_id = $1 AND kind = 'pass'`, uid).Scan(&data))
	if data != "{}" {
		t.Fatalf("a pass keeps only the place, got data %s", data)
	}
	// Turning learning off (Reset) deletes passes too.
	if st, b := call(t, f.srv, http.MethodDelete, "/me/taste-profile", tok, nil); st != http.StatusOK && st != http.StatusNoContent {
		t.Fatalf("DELETE taste profile: %d %v", st, b)
	}
	if n := count(); n != 0 {
		t.Fatalf("reset must delete passes, got %d", n)
	}
}
