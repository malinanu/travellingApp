package overridememory

import (
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/matchprofile"
)

var t0 = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)

// sessions builds events for consecutive sessions, one hour apart; each
// entry lists the overrides used in that session (nil = opened, none used).
func sessions(perSession ...[]Override) []Event {
	var out []Event
	for i, os := range perSession {
		id := "sess_" + string(rune('a'+i)) + "_000000"
		at := t0.Add(time.Duration(i) * time.Hour)
		out = append(out, Event{SessionID: id, At: at})
		for j, o := range os {
			out = append(out, Event{SessionID: id, Key: o.Key, Value: o.Value, At: at.Add(time.Duration(j+1) * time.Minute)})
		}
	}
	return out
}

var premium = Override{Key: KeyBudgetTier, Value: "3"}

func TestSuggestThreeOfLastFive(t *testing.T) {
	p := matchprofile.Defaults() // budget tier 2
	now := t0.Add(24 * time.Hour)

	// Used in 2 of 5: nothing yet.
	ev := sessions([]Override{premium}, nil, []Override{premium}, nil, nil)
	if s := Suggest(ev, p, nil, now); s != nil {
		t.Fatalf("2 of 5 suggested %+v", s)
	}

	// Used in 3 of 5: ask.
	ev = sessions([]Override{premium}, nil, []Override{premium}, nil, []Override{premium})
	s := Suggest(ev, p, nil, now)
	if s == nil || s.Key != KeyBudgetTier || s.Value != "3" || s.Current != "2" || s.Sessions != 3 || s.Of != 5 {
		t.Fatalf("3 of 5: got %+v", s)
	}

	// Repeats inside one session count once.
	ev = sessions([]Override{premium, premium, premium}, nil, nil, nil, []Override{premium})
	if s := Suggest(ev, p, nil, now); s != nil {
		t.Fatalf("one session counted more than once: %+v", s)
	}

	// Only the last 5 sessions count: 3 uses, but the oldest is 6 sessions back.
	ev = sessions([]Override{premium}, nil, nil, nil, []Override{premium}, []Override{premium})
	if s := Suggest(ev, p, nil, now); s != nil {
		t.Fatalf("a use outside the last 5 sessions counted: %+v", s)
	}

	// Fewer than 5 sessions so far: 3 of 3 is enough.
	ev = sessions([]Override{premium}, []Override{premium}, []Override{premium})
	if s := Suggest(ev, p, nil, now); s == nil || s.Of != 3 {
		t.Fatalf("3 of 3: got %+v", s)
	}

	// Different values of the same field don't add up.
	luxury := Override{Key: KeyBudgetTier, Value: "4"}
	ev = sessions([]Override{premium}, []Override{luxury}, []Override{premium}, []Override{luxury}, nil)
	if s := Suggest(ev, p, nil, now); s != nil {
		t.Fatalf("mixed values suggested %+v", s)
	}
}

func TestSuggestSkipsWhatTheProfileHas(t *testing.T) {
	p := matchprofile.Defaults()
	p.BudgetTier = 3
	ev := sessions([]Override{premium}, []Override{premium}, []Override{premium})
	if s := Suggest(ev, p, nil, t0.Add(time.Hour*24)); s != nil {
		t.Fatalf("suggested the profile's own value: %+v", s)
	}
}

func TestDeclineSnoozesTheFieldFor30Days(t *testing.T) {
	p := matchprofile.Defaults()
	ev := sessions([]Override{premium}, []Override{premium}, []Override{premium})
	declinedAt := t0.Add(5 * time.Hour)
	snoozed := map[string]time.Time{KeyBudgetTier: declinedAt.Add(SnoozeFor)}

	if s := Suggest(ev, p, snoozed, declinedAt.Add(29*24*time.Hour)); s != nil {
		t.Fatalf("asked again 29 days after No thanks: %+v", s)
	}
	// The snooze is per field: another field is still asked about.
	partner := Override{Key: KeyCompany, Value: "comp_couple"}
	ev2 := append(slices.Clone(ev), sessions([]Override{partner}, []Override{partner}, []Override{partner})...)
	// Re-id the second batch so the sessions are distinct and newer.
	for i := len(ev); i < len(ev2); i++ {
		ev2[i].SessionID = "late_" + ev2[i].SessionID
		ev2[i].At = ev2[i].At.Add(3 * time.Hour)
	}
	if s := Suggest(ev2, p, snoozed, declinedAt.Add(time.Hour)); s == nil || s.Key != KeyCompany {
		t.Fatalf("a snooze on budget blocked company: %+v", s)
	}
	// After 30 days it can come back.
	if s := Suggest(ev, p, snoozed, declinedAt.Add(SnoozeFor+time.Minute)); s == nil || s.Key != KeyBudgetTier {
		t.Fatalf("not asked after the 30 days: %+v", s)
	}
}

func TestSuggestPicksMostUsedThenNewest(t *testing.T) {
	p := matchprofile.Defaults()
	vegan := Override{Key: KeyDietary, Value: "diet_vegan"}
	ev := sessions(
		[]Override{premium, vegan},
		[]Override{premium, vegan},
		[]Override{premium, vegan},
		[]Override{vegan},
	)
	if s := Suggest(ev, p, nil, t0.Add(24*time.Hour)); s == nil || s.Key != KeyDietary || s.Sessions != 4 {
		t.Fatalf("want vegan (4 sessions), got %+v", s)
	}
}

func TestValidate(t *testing.T) {
	good := []Override{
		{Key: KeyBudgetTier, Value: " 4 "},
		{Key: KeyCompany, Value: "comp_couple"},
		{Key: KeyDietary, Value: "diet_halal"},
		{Key: KeyEnergy, Value: EnergyLively},
	}
	for _, o := range good {
		if _, err := Validate(o); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
	bad := []Override{
		{Key: KeyBudgetTier, Value: "5"},
		{Key: KeyCompany, Value: "diet_vegan"},
		{Key: KeyCompany, Value: "comp_martians"},
		{Key: KeyDietary, Value: "diet_carnivore"},
		{Key: KeyEnergy, Value: "medium"},
		{Key: "alcohol", Value: "no"},
	}
	for _, o := range bad {
		if _, err := Validate(o); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	if !ValidSessionID("a1b2c3d4e5f6") || ValidSessionID("short") || ValidSessionID("has space 123") {
		t.Error("session id check")
	}
}

// accept runs AcceptUpdate through matchprofile.Apply, as the handler does.
func accept(t *testing.T, prev *matchprofile.Profile, o Override) matchprofile.Profile {
	t.Helper()
	u, err := AcceptUpdate(prev, o)
	if err != nil {
		t.Fatal(err)
	}
	p, err := matchprofile.Apply(prev, u)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAcceptWritesToTheProfile(t *testing.T) {
	two := 2
	company := []string{"comp_friends", "comp_colleagues"}
	diet := []string{"diet_halal"}
	area := "area_colombo_07"
	prev, err := matchprofile.Apply(nil, matchprofile.Update{Answers: matchprofile.Answers{
		HomeArea: &area, BudgetTier: &two, Company: &company, Dietary: &diet,
	}})
	if err != nil {
		t.Skipf("fixture area not in taxonomy: %v", err)
	}

	p := accept(t, &prev, premium)
	if p.BudgetTier != 3 {
		t.Errorf("budget tier %d, want 3", p.BudgetTier)
	}
	if p.HomeArea != area || p.DefaultCompany != "comp_friends" || !slices.Equal(p.Dietary, diet) {
		t.Errorf("accepting budget changed other answers: %+v", p)
	}
	if InProfile(p, premium) != true {
		t.Error("accepted value not seen as in profile (would be asked again)")
	}

	p = accept(t, &p, Override{Key: KeyCompany, Value: "comp_couple"})
	if p.DefaultCompany != "comp_couple" || !slices.Equal(p.UsualCompany, []string{"comp_couple", "comp_friends", "comp_colleagues"}) {
		t.Errorf("company: default %q usual %v", p.DefaultCompany, p.UsualCompany)
	}
	p = accept(t, &p, Override{Key: KeyCompany, Value: "comp_solo"})
	if !slices.Equal(p.UsualCompany, []string{"comp_solo", "comp_couple", "comp_friends"}) {
		t.Errorf("company capped at 3: %v", p.UsualCompany)
	}

	p = accept(t, &p, Override{Key: KeyDietary, Value: "diet_vegan"})
	if !slices.Contains(p.Dietary, "diet_vegan") || !slices.Contains(p.Dietary, "diet_halal") {
		t.Errorf("dietary %v", p.Dietary)
	}

	p = accept(t, &p, Override{Key: KeyEnergy, Value: EnergyQuiet})
	if p.Energy != 1.0 || !InProfile(p, Override{Key: KeyEnergy, Value: EnergyQuiet}) {
		t.Errorf("energy %.1f after quiet", p.Energy)
	}
	if p.BudgetTier != 3 || p.DefaultCompany != "comp_solo" {
		t.Errorf("later accepts undid earlier ones: %+v", p)
	}

	// A user with no profile yet gets the defaults plus the accepted value.
	fresh := accept(t, nil, premium)
	if fresh.BudgetTier != 3 || fresh.HomeArea == "" {
		t.Errorf("fresh profile %+v", fresh)
	}

	if _, err := AcceptUpdate(&p, Override{Key: KeyBudgetTier, Value: "9"}); err == nil {
		t.Error("bad value accepted")
	}
}
