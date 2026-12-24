package matching

import (
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/holidays"
	"github.com/spotto/server/internal/taxonomy"
)

func at(y int, mo time.Month, d, h, mi int) time.Time {
	return time.Date(y, mo, d, h, mi, 0, 0, taxonomy.Colombo())
}

func TestDayType(t *testing.T) {
	cases := []struct {
		t    time.Time
		want string
	}{
		{at(2027, 1, 7, 20, 0), DayWeekday},  // Thursday evening
		{at(2027, 1, 8, 16, 59), DayWeekday}, // Friday before 17:00
		{at(2027, 1, 8, 17, 0), DayWeekend},  // Friday from 17:00
		{at(2027, 1, 9, 9, 0), DayWeekend},   // Saturday
		{at(2027, 1, 10, 16, 59), DayWeekend},
		{at(2027, 1, 10, 17, 0), DayWeekday}, // Sunday from 17:00
		{at(2027, 1, 22, 10, 0), DayWeekend}, // Duruthu Poya, a Friday morning
		{at(2027, 2, 4, 10, 0), DayWeekend},  // Independence Day, a Thursday
	}
	for _, c := range cases {
		if got := DayType(c.t); got != c.want {
			t.Errorf("DayType(%s) = %s, want %s", c.t.Format("Mon 2006-01-02 15:04"), got, c.want)
		}
	}
}

func chips(t time.Time, p Profile, company string, rain bool) []string {
	m := ResolveMoment(MomentInput{TargetTime: t, Company: company, Rain: rain}, p, Defaults())
	return m.Predicted
}

// Acceptance: weekday 08:30, comp_solo, affinity 0.8 on occ_work_cafe →
// Work café, Coffee, Breakfast, Brunch, with Work café selected.
func TestPredictSoloWorkCafe(t *testing.T) {
	p := Profile{Affinity: map[string]float64{"occ_work_cafe": 0.8}, Alcohol: "sometimes"}
	tm := at(2027, 1, 6, 8, 30) // Wednesday
	m := ResolveMoment(MomentInput{TargetTime: tm, Company: "comp_solo"}, p, Defaults())
	want := []string{"occ_work_cafe", "occ_coffee", "occ_breakfast", "occ_brunch"}
	if !slices.Equal(m.Predicted, want) || m.Selected != "occ_work_cafe" {
		t.Errorf("predicted %v selected %s, want %v", m.Predicted, m.Selected, want)
	}
}

// Acceptance: Saturday 18:00 with comp_couple shows Date night as chip 1.
func TestPredictCoupleSaturday(t *testing.T) {
	got := chips(at(2027, 1, 9, 18, 0), Profile{}, "comp_couple", false)
	if len(got) != 4 || got[0] != "occ_date_night" {
		t.Errorf("chips = %v, want date night first", got)
	}
}

// Acceptance: on a Poya day Drinks, After-work drinks and Party never
// appear as chips.
func TestPredictPoya(t *testing.T) {
	poya := []time.Time{at(2026, 12, 23, 18, 0), at(2026, 12, 23, 23, 0), at(2027, 1, 22, 18, 0), at(2027, 1, 22, 23, 30)}
	for _, tm := range poya {
		if !holidays.IsPoyaDay(tm) {
			t.Fatalf("%s should be a Poya day", tm)
		}
		for _, comp := range []string{"comp_friends", "comp_colleagues", "comp_couple", "comp_solo"} {
			got := chips(tm, Profile{}, comp, false)
			for _, o := range alcoholOccasions {
				if slices.Contains(got, o) {
					t.Errorf("%s %s: %v has %s", tm.Format("2006-01-02 15:04"), comp, got, o)
				}
			}
			// Late night has only three non-alcohol occasions in its row.
			if len(got) < 3 {
				t.Errorf("%s %s: only %d chips: %v", tm.Format("2006-01-02 15:04"), comp, len(got), got)
			}
		}
	}
	// The night before is not Poya: Saturday late night shows party first.
	if got := chips(at(2027, 1, 23, 23, 30), Profile{}, "comp_friends", false); got[0] != "occ_party" {
		t.Errorf("Saturday late: %v", got)
	}
}

func TestPredictAdjustments(t *testing.T) {
	sunWeekday := at(2027, 1, 6, 17, 30)
	eveningWeekday := at(2027, 1, 6, 20, 0)

	// Colleagues at sunset: after-work drinks first.
	if got := chips(sunWeekday, Profile{}, "comp_colleagues", false); got[0] != "occ_after_work" {
		t.Errorf("colleagues sunset: %v", got)
	}
	// Family with kids, weekday evening: no drinks, family meal first.
	got := chips(eveningWeekday, Profile{}, "comp_family_kids", false)
	if got[0] != "occ_family_meal" || slices.Contains(got, "occ_drinks") || len(got) != 4 {
		t.Errorf("family evening: %v", got)
	}
	// Friends in the evening: group dinner second.
	if got := chips(eveningWeekday, Profile{}, "comp_friends", false); got[1] != "occ_group_dinner" {
		t.Errorf("friends evening: %v", got)
	}
	// Alcohol = no removes drinks and after-work.
	if got := chips(sunWeekday, Profile{Alcohol: "no"}, "comp_friends", false); slices.Contains(got, "occ_after_work") {
		t.Errorf("alcohol no: %v", got)
	}
	// Affinity ≥ 0.8 moves an occasion up one place.
	p := Profile{Affinity: map[string]float64{"occ_hangout": 0.9}}
	if got := chips(sunWeekday, p, "comp_friends", false); got[2] != "occ_hangout" {
		t.Errorf("affinity move up: %v", got)
	}
	// Rain moves sunset and hangout down to position 4.
	got = chips(sunWeekday, Profile{}, "comp_friends", true)
	if got[3] != "occ_hangout" && got[3] != "occ_sunset" || got[1] == "occ_sunset" {
		t.Errorf("rain: %v", got)
	}
}

// Every time block and company gives known occasion IDs and no repeats.
func TestPredictAlwaysValid(t *testing.T) {
	for _, tb := range taxonomy.Get().TimeBlocks {
		for _, dt := range []string{DayWeekday, DayWeekend} {
			for _, c := range taxonomy.Get().Company {
				for _, poya := range []bool{false, true} {
					got := Predict(PredictInput{TimeBlock: tb.ID, DayType: dt, Company: c.ID, Poya: poya, Rain: poya})
					if len(got) == 0 || len(got) > 4 {
						t.Errorf("%s %s %s: %v", tb.ID, dt, c.ID, got)
					}
					seen := map[string]bool{}
					for _, o := range got {
						if seen[o] || taxonomy.Kind(o) != taxonomy.KindOccasion || !taxonomy.Has(o) {
							t.Errorf("%s %s %s: bad list %v", tb.ID, dt, c.ID, got)
						}
						seen[o] = true
					}
				}
			}
		}
	}
}

func TestConfigValidate(t *testing.T) {
	if err := Defaults().Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	bad := Defaults()
	bad.Weights.Occasion = 0.5
	if bad.Validate() == nil {
		t.Errorf("weights adding to 115%% should fail")
	}
	bad = Defaults()
	bad.RadiusStepsKm = []float64{10, 5}
	if bad.Validate() == nil {
		t.Errorf("shrinking radius steps should fail")
	}
	if n := bad.Normalize(); n.RadiusStepsKm[0] != 5 {
		t.Errorf("Normalize should sort steps, got %v", n.RadiusStepsKm)
	}
	broken := Config{Weights: Weights{Occasion: 2}}
	if n := broken.Normalize(); n.Weights != Defaults().Weights {
		t.Errorf("broken config should fall back to defaults")
	}
}
