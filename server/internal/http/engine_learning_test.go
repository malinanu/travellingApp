package httpapi_test

// Core engine 8/9 "LATER": learning from behaviour. Off by default (the
// job learns nothing and keeps its place, so switching on later learns
// from what was logged since); on, it applies affinity per action, slider
// drift and occasion picks once per event, and decays them weekly.

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/taxonomy"
)

func TestEngineLearning(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	api := httpapi.New(store, tokens, cfg)

	cleanup := func() {
		for _, q := range []string{
			`DELETE FROM engine_events WHERE user_id LIKE 'usr_lrn_%'`,
			`DELETE FROM vendor_modes WHERE vendor_id = 'ven_lrn_test'`,
			`DELETE FROM places WHERE id LIKE 'plc_lrn_%'`,
			`DELETE FROM users WHERE id LIKE 'usr_lrn_%'`,
			`DELETE FROM vendors WHERE id = 'ven_lrn_test'`,
		} {
			if _, err := store.Pool.Exec(ctx, q); err != nil {
				t.Logf("cleanup %q: %v", q, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)

	// The job's state and the matching settings are global: start from a
	// cursor past every existing event, and put both back afterwards.
	var savedCursor int64
	var savedDecay *time.Time
	_, _ = store.EngineLearningState(ctx)
	must(t, store.Pool.QueryRow(ctx, `SELECT last_event_id, last_decay_at FROM engine_learning_state WHERE id = 1`).Scan(&savedCursor, &savedDecay))
	_, err := store.Pool.Exec(ctx, `UPDATE engine_learning_state SET last_event_id = (SELECT COALESCE(max(id), 0) FROM engine_events), last_decay_at = NULL WHERE id = 1`)
	must(t, err)
	savedSettings, err := store.MatchSettings(ctx)
	must(t, err)
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `UPDATE engine_learning_state SET last_event_id = GREATEST(last_event_id, $1), last_decay_at = $2 WHERE id = 1`, savedCursor, savedDecay)
		_ = store.SetMatchSettings(ctx, savedSettings)
	})
	setLearning := func(on bool) {
		t.Helper()
		c, err := store.MatchSettings(ctx)
		must(t, err)
		c.Learning.Enabled = on
		must(t, store.SetMatchSettings(ctx, c))
	}
	setLearning(false)

	now := time.Now().Truncate(time.Second)
	vid := "ven_lrn_test"
	must(t, store.UpsertVendor(ctx, domain.Vendor{ID: vid, Name: "Learn Bar", Category: "gyms", Status: domain.VendorApproved,
		Tier: "pro", Flags: []string{}, SubmittedAt: now}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_lrn_bar", Name: "Learn Bar", VendorID: &vid, Data: []byte(`{}`)}))
	must(t, store.UpsertPlace(ctx, domain.Place{ID: "plc_lrn_cafe", Name: "Learn Cafe", Data: []byte(`{"tags":["occ_coffee","not_a_tag"]}`)}))
	_, err = store.Pool.Exec(ctx, `INSERT INTO vendor_modes (id, vendor_id, name, days, start_time, end_time, occasions, vibe_tags, company, energy, style, crowd, spend_per_person_lkr, budget_tier)
		VALUES ('vm_lrn_bar', $1, 'Nights', '{mon,tue,wed,thu,fri,sat,sun}', '04:00', '03:59', '{occ_drinks}', '{vibe_chill}', '{comp_friends}', 5, 3, 1, 2000, 2)`, vid)
	must(t, err)
	for _, id := range []string{"usr_lrn_a", "usr_lrn_b"} {
		must(t, store.CreateUser(ctx, domain.User{ID: id, Email: id + "@edgecase.test", Role: domain.RoleTraveller, CreatedAt: now}))
	}
	// Only usr_lrn_a has a match profile (usr_lrn_b never onboarded).
	_, err = store.Pool.Exec(ctx, `INSERT INTO user_match_profiles (user_id, home_area, energy, style, crowd) VALUES ('usr_lrn_a', 'area_colombo_7', 2, 3, 4)`)
	must(t, err)

	evening := time.Date(now.Year(), now.Month(), now.Day(), 19, 30, 0, 0, domain.ColomboTZ).Add(-24 * time.Hour)
	event := func(user, kind, place, mode, data string, created, received time.Time) {
		t.Helper()
		var m *string
		if mode != "" {
			m = &mode
		}
		_, err := store.Pool.Exec(ctx, `INSERT INTO engine_events (user_id, kind, place_id, mode_id, data, created_at, received_at)
			VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7)`, user, kind, place, m, data, created, received)
		must(t, err)
	}
	hourAgo := now.Add(-time.Hour)
	event("usr_lrn_a", "save", "plc_lrn_bar", "vm_lrn_bar", `{}`, hourAgo, hourAgo)
	event("usr_lrn_a", "qr_redeem", "plc_lrn_bar", "vm_lrn_bar", `{}`, hourAgo, hourAgo)
	event("usr_lrn_a", "chip_change", "", "", `{"from":"coffee_work","to":"drinks_friends"}`, evening, hourAgo)
	event("usr_lrn_a", "save", "plc_lrn_cafe", "", `{}`, hourAgo, hourAgo) // no mode: the place's known tags
	event("usr_lrn_a", "impression", "plc_lrn_bar", "vm_lrn_bar", `{}`, hourAgo, hourAgo)
	event("usr_lrn_b", "save", "plc_lrn_bar", "vm_lrn_bar", `{}`, hourAgo, hourAgo)

	cursor := func() int64 {
		t.Helper()
		st, err := store.EngineLearningState(ctx)
		must(t, err)
		return st.LastEventID
	}
	learned := func() (aff, sliders map[string]float64, picks map[string]map[string]float64) {
		t.Helper()
		row, err := store.MatchProfile(ctx, "usr_lrn_a")
		must(t, err)
		return row.Profile.LearnedAffinity, row.Profile.SliderDrift, row.Profile.OccasionPicks
	}
	approx := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

	// Off (the default): nothing is learned and the cursor stays put.
	start := cursor()
	if n, err := api.RunEngineLearning(ctx, now); err != nil || n != 0 {
		t.Fatalf("off: %d, %v", n, err)
	}
	if aff, _, _ := learned(); len(aff) != 0 || cursor() != start {
		t.Fatalf("off: learned %v, cursor %d -> %d", aff, start, cursor())
	}

	setLearning(true)
	n, err := api.RunEngineLearning(ctx, now)
	must(t, err)
	if n != 5 {
		t.Errorf("learned from %d events, want 5 (the impression isn't read)", n)
	}
	d := matching.DefaultLearning()
	aff, sliders, picks := learned()
	if !approx(aff["occ_drinks"], d.SaveStep+d.RedeemStep) || !approx(aff["vibe_chill"], d.SaveStep+d.RedeemStep) ||
		!approx(aff["occ_coffee"], d.SaveStep) || len(aff) != 3 {
		t.Errorf("affinity = %v", aff)
	}
	// Redeem is a liked visit: energy 2 -> mode 5, crowd 4 -> mode 1.
	if !approx(sliders["energy"], 3*d.SliderRate) || !approx(sliders["crowd"], -3*d.SliderRate) || sliders["style"] != 0 {
		t.Errorf("sliders = %v", sliders)
	}
	if got := picks[taxonomy.TimeBlockAt(evening)]["occ_drinks"]; got != 1 {
		t.Errorf("occasion picks = %v", picks)
	}
	st, err := store.EngineLearningState(ctx)
	must(t, err)
	if st.LastDecayAt == nil || st.LastEventID <= start {
		t.Errorf("state after the first pass = %+v", st)
	}

	// Each event counts once.
	if n, err := api.RunEngineLearning(ctx, now.Add(time.Minute)); err != nil || n != 0 {
		t.Errorf("second pass: %d, %v", n, err)
	}
	// An event stored in the last minute waits for the next pass.
	event("usr_lrn_a", "save", "plc_lrn_cafe", "", `{}`, now, now)
	if n, _ := api.RunEngineLearning(ctx, now); n != 0 {
		t.Errorf("unsettled event learned at once: %d", n)
	}
	if n, _ := api.RunEngineLearning(ctx, now.Add(2*time.Minute)); n != 1 {
		t.Errorf("settled event: %d, want 1", n)
	}
	aff, _, _ = learned()
	if !approx(aff["occ_coffee"], 2*d.SaveStep) {
		t.Errorf("coffee after two saves = %v", aff["occ_coffee"])
	}

	// Weekly decay: not before a week, then once.
	if _, err := api.RunEngineLearning(ctx, now.Add(6*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if a, _, _ := learned(); !approx(a["occ_coffee"], 2*d.SaveStep) {
		t.Errorf("decayed before a week: %v", a)
	}
	if _, err := api.RunEngineLearning(ctx, now.Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	a, s, _ := learned()
	if !approx(a["occ_coffee"], math.Round(2*d.SaveStep*(1-d.WeeklyDecay)*10000)/10000) ||
		!approx(s["energy"], math.Round(3*d.SliderRate*(1-d.WeeklyDecay)*10000)/10000) {
		t.Errorf("after decay: affinity %v sliders %v", a, s)
	}
	if _, err := api.RunEngineLearning(ctx, now.Add(8*24*time.Hour+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if a2, _, _ := learned(); !approx(a2["occ_coffee"], a["occ_coffee"]) {
		t.Errorf("decayed twice in a week: %v -> %v", a["occ_coffee"], a2["occ_coffee"])
	}

	// Switched off again: matching ignores what was learned (the unit tests
	// cover the scoring); the job stops.
	setLearning(false)
	event("usr_lrn_a", "save", "plc_lrn_cafe", "", `{}`, hourAgo, hourAgo)
	if n, _ := api.RunEngineLearning(ctx, now.Add(9*24*time.Hour)); n != 0 {
		t.Errorf("off again: learned %d", n)
	}
}
