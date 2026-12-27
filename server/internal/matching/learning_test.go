package matching

import (
	"encoding/json"
	"math"
	"slices"
	"testing"

	"github.com/spotto/server/internal/taxonomy"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// Learning ships off; a stored config without it (older admin panel) gets
// the off defaults, and silly rates are refused.
func TestLearningConfig(t *testing.T) {
	d := Defaults()
	if d.Learning.Enabled {
		t.Fatal("learning must be off by default")
	}
	raw, _ := json.Marshal(d)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	delete(m, "learning")
	raw, _ = json.Marshal(m)
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config without learning: %v", err)
	}
	if got := cfg.Normalize().Learning; got != DefaultLearning() || got.Enabled {
		t.Errorf("normalized learning = %+v, want off defaults", got)
	}
	for _, l := range []Learning{
		{SaveStep: 0.3},
		{NotForMeStep: -0.1},
		{MaxLearned: 1.5},
		{SliderRate: 0.9},
		{MaxSliderDrift: 3},
		{WeeklyDecay: 1.2},
		{OccasionMinPicks: 500},
		{SaveStep: math.NaN()},
	} {
		c := Defaults()
		c.Learning = l
		if c.Validate() == nil {
			t.Errorf("learning %+v accepted", l)
		}
	}
}

// Affinity per action: each action adds its step to the place's tags, a
// "wouldn't go back" takes off, all clamped to ±MaxLearned.
func TestLearningAffinity(t *testing.T) {
	l := DefaultLearning()
	p := &LearnedProfile{Energy: 3, Style: 3, Crowd: 3}
	tags := []string{"occ_drinks", "vibe_lively"}
	l.Learn(p, LearnEvent{Kind: ActionSave, Tags: tags})
	l.Learn(p, LearnEvent{Kind: ActionDirections, Tags: tags})
	l.Learn(p, LearnEvent{Kind: ActionReservation, Tags: tags[:1]})
	if !approx(p.Affinity["occ_drinks"], 0.10) || !approx(p.Affinity["vibe_lively"], 0.05) {
		t.Errorf("affinity after save+directions+reservation = %v", p.Affinity)
	}
	l.Learn(p, LearnEvent{Kind: "feedback_submitted", Tags: []string{"vibe_lively"}, Data: map[string]any{"wouldReturn": false, "rating": float64(2)}})
	if !approx(p.Affinity["vibe_lively"], -0.03) {
		t.Errorf("not-for-me = %v, want -0.03", p.Affinity["vibe_lively"])
	}
	if got := l.FeedbackStep(true, 5); !approx(got, l.LovedStep) {
		t.Errorf("loved step = %v", got)
	}
	if got := l.FeedbackStep(true, 3); !approx(got, l.LikedStep) {
		t.Errorf("liked step = %v", got)
	}
	// Kinds that teach nothing change nothing.
	before := len(p.Affinity)
	l.Learn(p, LearnEvent{Kind: "impression", Tags: []string{"occ_coffee"}})
	if len(p.Affinity) != before {
		t.Errorf("impression changed affinity: %v", p.Affinity)
	}
	// The cap.
	for range 100 {
		l.Learn(p, LearnEvent{Kind: ActionRedeem, Tags: []string{"occ_drinks"}})
	}
	if !approx(p.Affinity["occ_drinks"], l.MaxLearned) {
		t.Errorf("capped affinity = %v, want %v", p.Affinity["occ_drinks"], l.MaxLearned)
	}
}

// Slider drift: only liked visits (redeem, "would go back") move the
// sliders, SliderRate of the way to the mode, capped at ±MaxSliderDrift.
func TestLearningSliderDrift(t *testing.T) {
	l := DefaultLearning()
	p := &LearnedProfile{Energy: 2, Style: 3, Crowd: 4}
	mode := map[string]float64{"energy": 5, "style": 3, "crowd": 1}
	l.Learn(p, LearnEvent{Kind: ActionSave, ModeSliders: mode})
	l.Learn(p, LearnEvent{Kind: "feedback_submitted", ModeSliders: mode, Data: map[string]any{"wouldReturn": false}})
	if len(p.Sliders) != 0 {
		t.Fatalf("save / not-for-me drifted sliders: %v", p.Sliders)
	}
	l.Learn(p, LearnEvent{Kind: ActionRedeem, ModeSliders: mode})
	if !approx(p.Sliders["energy"], 0.15) || !approx(p.Sliders["crowd"], -0.15) || !approx(p.Sliders["style"], 0) {
		t.Errorf("after one redeem = %v, want energy .15 crowd -.15", p.Sliders)
	}
	for range 200 {
		l.Learn(p, LearnEvent{Kind: "feedback_submitted", ModeSliders: mode, Data: map[string]any{"wouldReturn": true, "rating": float64(5)}})
	}
	if !approx(p.Sliders["energy"], l.MaxSliderDrift) || !approx(p.Sliders["crowd"], -l.MaxSliderDrift) {
		t.Errorf("drift not capped: %v", p.Sliders)
	}
	// Out-of-range mode values are ignored.
	q := &LearnedProfile{Energy: 3}
	l.Learn(q, LearnEvent{Kind: ActionRedeem, ModeSliders: map[string]float64{"energy": 0}})
	if len(q.Sliders) != 0 {
		t.Errorf("energy 0 drifted: %v", q.Sliders)
	}
}

// Weekly decay shrinks everything learned and drops what's negligible.
func TestLearningDecay(t *testing.T) {
	l := DefaultLearning()
	p := &LearnedProfile{
		Affinity:      map[string]float64{"occ_drinks": 0.5, "vibe_quiet": -0.2, "occ_coffee": 0.01},
		Sliders:       map[string]float64{"energy": 0.3},
		OccasionPicks: map[string]map[string]float64{"tb_evening": {"occ_drinks": 4}, "tb_morning": {"occ_coffee": 0.011}},
	}
	l.DecayProfile(p)
	if !approx(p.Affinity["occ_drinks"], 0.45) || !approx(p.Affinity["vibe_quiet"], -0.18) {
		t.Errorf("decayed affinity = %v", p.Affinity)
	}
	if _, ok := p.Affinity["occ_coffee"]; ok {
		t.Errorf("negligible affinity kept: %v", p.Affinity)
	}
	if !approx(p.Sliders["energy"], 0.27) || !approx(p.OccasionPicks["tb_evening"]["occ_drinks"], 3.6) {
		t.Errorf("decayed sliders %v picks %v", p.Sliders, p.OccasionPicks)
	}
	if _, ok := p.OccasionPicks["tb_morning"]; ok {
		t.Errorf("empty block kept: %v", p.OccasionPicks)
	}
}

// Occasion chips picked are counted per time block, by engine id (the
// app's own chip ids are mapped).
func TestLearningOccasionPicks(t *testing.T) {
	l := DefaultLearning()
	p := &LearnedProfile{}
	ev := at(2027, 1, 6, 19, 30)
	block := taxonomy.TimeBlockAt(ev)
	l.Learn(p, LearnEvent{Kind: "chip_change", At: ev, Data: map[string]any{"from": "x", "to": "drinks_friends"}})
	l.Learn(p, LearnEvent{Kind: "chip_change", At: ev, Data: map[string]any{"to": "whatever", "occasion": "occ_drinks"}})
	l.Learn(p, LearnEvent{Kind: "chip_change", At: ev, Data: map[string]any{"to": "not_an_occasion"}})
	if got := p.OccasionPicks[block]["occ_drinks"]; got != 2 || len(p.OccasionPicks[block]) != 1 {
		t.Errorf("picks in %s = %v", block, p.OccasionPicks)
	}
}

// The personal order moves often-picked occasions first, and never adds.
func TestPersonalOccasionOrder(t *testing.T) {
	l := DefaultLearning()
	pred := []string{"occ_dinner", "occ_drinks", "occ_date_night", "occ_live_music"}
	got := l.PersonalOccasionOrder(pred, map[string]float64{"occ_live_music": 5, "occ_drinks": 3, "occ_date_night": 2.9, "occ_coffee": 9})
	want := []string{"occ_live_music", "occ_drinks", "occ_dinner", "occ_date_night"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if !slices.Equal(pred, []string{"occ_dinner", "occ_drinks", "occ_date_night", "occ_live_music"}) {
		t.Errorf("input changed: %v", pred)
	}
}

// With learning off, matching reads only the onboarding profile; with it
// on, learned affinity, slider drift and the personal order are used.
func TestWithLearningSwitch(t *testing.T) {
	tm := at(2027, 1, 6, 8, 30) // Wednesday morning
	block := taxonomy.TimeBlockAt(tm)
	p := Profile{
		Affinity: map[string]float64{"occ_work_cafe": 0.8}, Alcohol: "sometimes", Energy: 3, Style: 3, Crowd: 3,
		LearnedAffinity: map[string]float64{"occ_work_cafe": -0.5},
		SliderDrift:     map[string]float64{"energy": 0.4, "crowd": -9},
	}
	off := Defaults()
	baseline := ResolveMoment(MomentInput{TargetTime: tm, Company: "comp_solo"}, Profile{Affinity: p.Affinity, Alcohol: "sometimes"}, off)
	if len(baseline.Predicted) < 2 {
		t.Fatalf("baseline predicted %v", baseline.Predicted)
	}
	last := baseline.Predicted[len(baseline.Predicted)-1]
	p.OccasionPicks = map[string]map[string]float64{block: {last: 10}}

	gotOff := ResolveMoment(MomentInput{TargetTime: tm, Company: "comp_solo"}, p, off)
	if !slices.Equal(gotOff.Predicted, baseline.Predicted) || !approx(gotOff.affinity["occ_work_cafe"], 0.8) {
		t.Errorf("learning off: predicted %v affinity %v, want onboarding only", gotOff.Predicted, gotOff.affinity["occ_work_cafe"])
	}
	if lp := p.withLearning(off.Learning); lp.Energy != 3 || lp.LearnedAffinity != nil {
		t.Errorf("off profile = %+v", lp)
	}

	on := Defaults()
	on.Learning.Enabled = true
	gotOn := ResolveMoment(MomentInput{TargetTime: tm, Company: "comp_solo"}, p, on)
	if gotOn.Predicted[0] != last {
		t.Errorf("learning on: predicted %v, want %s first", gotOn.Predicted, last)
	}
	if !approx(gotOn.affinity["occ_work_cafe"], 0.3) {
		t.Errorf("learning on: affinity %v, want 0.3", gotOn.affinity["occ_work_cafe"])
	}
	lp := p.withLearning(on.Learning)
	if !approx(lp.Energy, 3.4) || !approx(lp.Crowd, 2.5) || !approx(lp.Style, 3) {
		t.Errorf("on sliders energy %v crowd %v style %v, want 3.4 / 2.5 (capped) / 3", lp.Energy, lp.Crowd, lp.Style)
	}
	// Applied once: a second call doesn't drift again.
	if again := lp.withLearning(on.Learning); !approx(again.Energy, 3.4) {
		t.Errorf("drift applied twice: %v", again.Energy)
	}
}
