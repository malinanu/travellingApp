package httpapi

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/media"
	"github.com/spotto/server/internal/store/postgres"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestRetentionKeepDays(t *testing.T) {
	p := retentionPolicy{name: "place_events", defDays: 400, minDays: 190}
	cases := []struct {
		env              string
		days             int
		forever, fromEnv bool
	}{
		{"", 400, false, false},
		{"500", 500, false, true},
		{"30", 190, false, true}, // raised to the minimum
		{"off", 0, true, true},
		{"0", 0, true, true},
		{"soon", 400, false, false}, // ignored
	}
	for _, c := range cases {
		days, forever, fromEnv := p.keepDays(envOf(map[string]string{"RETENTION_PLACE_EVENTS_DAYS": c.env}))
		if days != c.days || forever != c.forever || fromEnv != c.fromEnv {
			t.Errorf("%q: got %d %v %v, want %d %v %v", c.env, days, forever, fromEnv, c.days, c.forever, c.fromEnv)
		}
	}
}

// Every policy can be pruned (or rolled up), and defaults respect their
// own minimums.
func TestRetentionPoliciesWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range retentionPolicies {
		if seen[p.name] {
			t.Errorf("policy %s repeated", p.name)
		}
		seen[p.name] = true
		if p.defDays < p.minDays || p.minDays < 1 {
			t.Errorf("%s: default %d, minimum %d", p.name, p.defDays, p.minDays)
		}
		switch p.rollup {
		case "place_event_daily", "ai_usage_daily":
		case "":
			if !postgres.RetentionPrunable(p.table) {
				t.Errorf("%s: no prune rule for table %s", p.name, p.table)
			}
		default:
			t.Errorf("%s: unknown rollup %s", p.name, p.rollup)
		}
	}
}

func TestRetentionTuning(t *testing.T) {
	if got := retentionTuningFromEnv(envOf(nil)); got.batch != 5000 || got.rollupDays != 31 {
		t.Fatalf("defaults %+v", got)
	}
	got := retentionTuningFromEnv(envOf(map[string]string{"RETENTION_BATCH": "200", "RETENTION_ROLLUP_MAX_DAYS": "0"}))
	if got.batch != 200 || got.rollupDays != 31 {
		t.Fatalf("env %+v", got)
	}
}

func TestRetentionSchedules(t *testing.T) {
	now := time.Date(2026, 12, 24, 23, 0, 0, 0, time.UTC) // Fri 04:30 in Sri Lanka
	next := dataRetentionSchedule{}.Next(now)
	if l := inSriLanka(next); l.Hour() != 3 || l.Minute() != 30 || !next.After(now) || next.Sub(now) > 24*time.Hour {
		t.Fatalf("data retention next = %v", l)
	}
	r2 := r2OrphanSchedule{}.Next(now)
	if l := inSriLanka(r2); l.Weekday() != time.Sunday || l.Hour() != 4 || l.Minute() != 30 || !r2.After(now) || r2.Sub(now) > 7*24*time.Hour {
		t.Fatalf("orphan report next = %v", l)
	}
	if again := (r2OrphanSchedule{}).Next(r2); again.Sub(r2) != 7*24*time.Hour {
		t.Fatalf("orphan report after %v = %v", r2, again)
	}
}

// Referenced objects and new ones don't count; orphans add up by folder
// and the sample keeps the largest.
func TestOrphanTally(t *testing.T) {
	now := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	old := now.Add(-30 * 24 * time.Hour)
	refs := map[string]struct{}{"vendor/v1/a.jpg": {}}
	tally := newOrphanTally(refs, now.Add(-7*24*time.Hour), 2)
	for _, o := range []media.StoredObject{
		{Key: "vendor/v1/a.jpg", Size: 100, Modified: old}, // referenced
		{Key: "vendor/v1/b.jpg", Size: 50, Modified: old},  // orphan
		{Key: "vendor/v2/c.jpg", Size: 500, Modified: old}, // orphan
		{Key: "user/u1/d.png", Size: 70, Modified: old},    // orphan
		{Key: "user/u1/new.png", Size: 999, Modified: now}, // too new
		{Key: "stray.txt", Size: 5, Modified: old},         // orphan, top level
	} {
		tally.add(o)
	}
	r := tally.result()
	if r.Objects != 6 || r.Bytes != 1724 || r.Referenced != 1 || r.TooNew != 1 || r.Orphans != 4 || r.OrphanBytes != 625 {
		t.Fatalf("totals %+v", r)
	}
	if len(r.ByPrefix) != 3 || r.ByPrefix[0] != (postgres.R2PrefixCount{Prefix: "vendor/", Count: 2, Bytes: 550}) ||
		r.ByPrefix[2].Prefix != "(top level)" {
		t.Fatalf("by prefix %+v", r.ByPrefix)
	}
	if len(r.Sample) != 2 || r.Sample[0].Key != "vendor/v2/c.jpg" || r.Sample[1].Key != "user/u1/d.png" {
		t.Fatalf("sample %+v", r.Sample)
	}
}

func TestR2OrphanConfig(t *testing.T) {
	if c := r2OrphanConfigFromEnv(envOf(nil)); c.graceDays != 7 || c.sample != 100 {
		t.Fatalf("defaults %+v", c)
	}
	if c := r2OrphanConfigFromEnv(envOf(map[string]string{"R2_ORPHAN_GRACE_DAYS": "14", "R2_ORPHAN_SAMPLE": "0"})); c.graceDays != 14 || c.sample != 100 {
		t.Fatalf("env %+v", c)
	}
}
