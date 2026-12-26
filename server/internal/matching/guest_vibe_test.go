package matching

import (
	"encoding/json"
	"math"
	"testing"
)

// Spec section 10 "Correcting vendor vibe": the vendor's value under 10
// answers, 50/50 from 10, 30/70 from 30.
func TestGuestVibeEnergy(t *testing.T) {
	g := DefaultGuestVibe()
	cases := []struct {
		vendor, avg float64
		answers     int
		want        float64
	}{
		{3, 1, 9, 3},        // too few answers
		{3, 1, 10, 3.5},     // 0.5×3 + 0.5×4
		{3, 1, 30, 3.7},     // 0.3×3 + 0.7×4
		{3, -0.5, 30, 2.65}, // 0.3×3 + 0.7×2.5
		{4.5, 1, 30, 4.85},  // guest value clamped to 5
	}
	for _, c := range cases {
		if got := g.Energy(c.vendor, c.avg, c.answers); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("Energy(%v, %v, %d) = %v, want %v", c.vendor, c.avg, c.answers, got, c.want)
		}
	}
	// Admin-set thresholds and shares.
	custom := GuestVibe{MinAnswers: 5, StrongAnswers: 20, GuestShare: 0.4, StrongGuestShare: 0.8}
	if got := custom.Energy(3, 1, 5); math.Abs(got-3.4) > 1e-9 {
		t.Errorf("custom at 5 answers = %v, want 3.4", got)
	}
	if got := custom.Energy(3, 1, 20); math.Abs(got-3.8) > 1e-9 {
		t.Errorf("custom at 20 answers = %v, want 3.8", got)
	}
}

// A stored or posted config without guestVibe (an older admin panel) keeps
// working with the defaults; nonsense values are refused.
func TestGuestVibeConfig(t *testing.T) {
	var cfg Config
	raw, _ := json.Marshal(Defaults())
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	delete(m, "guestVibe")
	raw, _ = json.Marshal(m)
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config without guestVibe: %v", err)
	}
	if got := cfg.Normalize().GuestVibe; got != DefaultGuestVibe() {
		t.Errorf("normalized guestVibe = %+v, want defaults", got)
	}
	for _, g := range []GuestVibe{
		{MinAnswers: 20, StrongAnswers: 10},
		{GuestShare: 1.5},
		{GuestShare: 0.8, StrongGuestShare: 0.6},
		{MinAnswers: -1},
	} {
		c := Defaults()
		c.GuestVibe = g
		if c.Validate() == nil {
			t.Errorf("guestVibe %+v accepted", g)
		}
	}
}

// Matching scores a mode on its guest-corrected energy when there is one.
func TestCandidateGuestEnergy(t *testing.T) {
	cands := workedCandidates()
	b := &cands[1]
	m := ResolveMoment(workedInput(), workedProfile(), Defaults())
	before, ok := activeMode(b, m.TargetTime, m.TargetTime)
	if !ok || before.Energy != 4 {
		t.Fatalf("before: %+v %v", before, ok)
	}
	b.GuestEnergy = map[string]float64{b.Modes[0].ID: 3.2}
	after, _ := activeMode(b, m.TargetTime, m.TargetTime)
	if after.Energy != 3.2 {
		t.Errorf("active mode energy = %v, want the corrected 3.2", after.Energy)
	}
	if r := rankMode(b, m.TargetTime); r.Energy != 3.2 {
		t.Errorf("rank mode energy = %v, want 3.2", r.Energy)
	}
}
