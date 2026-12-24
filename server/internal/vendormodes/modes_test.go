package vendormodes

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/taxonomy"
)

func colombo(y int, mo time.Month, d, h, mi int) time.Time {
	return time.Date(y, mo, d, h, mi, 0, 0, taxonomy.Colombo())
}

func mode(name string, days []string, start, end string) domain.VendorMode {
	return domain.VendorMode{Name: name, Days: days, Start: start, End: end,
		Occasions: []string{"occ_drinks"}, Company: []string{"comp_friends"}, SpendPerPersonLKR: 2000}
}

func TestModeActiveAtMidnightCrossing(t *testing.T) {
	// 2026-12-21 is a Monday.
	m := mode("Bar", []string{"mon"}, "20:00", "02:00")
	cases := []struct {
		at   time.Time
		want bool
	}{
		{colombo(2026, 12, 21, 23, 30), true},  // Mon 23:30
		{colombo(2026, 12, 22, 1, 0), true},    // Tue 01:00, from Monday's window
		{colombo(2026, 12, 22, 3, 0), false},   // Tue 03:00, closed
		{colombo(2026, 12, 21, 1, 0), false},   // Mon 01:00 needs a Sunday window
		{colombo(2026, 12, 21, 19, 59), false}, // before start
		{colombo(2026, 12, 21, 20, 0), true},   // start is inclusive
		{colombo(2026, 12, 22, 2, 0), false},   // end is exclusive
		{colombo(2026, 12, 22, 21, 0), false},  // Tuesday is not a mode day
	}
	for _, c := range cases {
		if got := ModeActiveAt(m, c.at); got != c.want {
			t.Errorf("ModeActiveAt(%s) = %v, want %v", c.at.Format("Mon 15:04"), got, c.want)
		}
	}
	// The same instant given in UTC is read in Sri Lanka time.
	if !ModeActiveAt(m, colombo(2026, 12, 22, 1, 0).UTC()) {
		t.Error("UTC instant for Tue 01:00 Colombo should be active")
	}
	if d, ok := StartDay(m, colombo(2026, 12, 22, 1, 0)); !ok || d != "mon" {
		t.Errorf("StartDay at Tue 01:00 = %q, %v; want mon", d, ok)
	}
}

func TestModeActiveAtSameDay(t *testing.T) {
	m := mode("Café", []string{"mon", "tue", "wed", "thu", "fri"}, "08:00", "17:00")
	if !ModeActiveAt(m, colombo(2026, 12, 25, 9, 0)) { // Fri
		t.Error("Fri 09:00 should be active")
	}
	if ModeActiveAt(m, colombo(2026, 12, 26, 9, 0)) { // Sat
		t.Error("Sat 09:00 should not be active")
	}
	if ModeActiveAt(m, colombo(2026, 12, 25, 17, 0)) {
		t.Error("17:00 end is exclusive")
	}
}

func TestSundayNightIntoMonday(t *testing.T) {
	m := mode("Club", []string{"sun"}, "22:00", "03:00")
	if !ModeActiveAt(m, colombo(2026, 12, 21, 2, 0)) { // Mon 02:00 from Sunday
		t.Error("Mon 02:00 should be active from the Sunday window")
	}
}

func TestActiveModeSkipsIncomplete(t *testing.T) {
	half := domain.VendorMode{Name: "Bar", Days: []string{"mon"}, Start: "20:00", End: "02:00"}
	full := mode("Café", []string{"mon"}, "08:00", "17:00")
	at := colombo(2026, 12, 21, 21, 0)
	if _, ok := ActiveMode([]domain.VendorMode{half, full}, at); ok {
		t.Error("a mode with no occasions, company or spend must not be matched")
	}
	got, ok := ActiveMode([]domain.VendorMode{half, full}, colombo(2026, 12, 21, 9, 0))
	if !ok || got.Name != "Café" {
		t.Errorf("ActiveMode at 09:00 = %v, %v", got.Name, ok)
	}
}

func TestOverlap(t *testing.T) {
	cases := []struct {
		name string
		a, b domain.VendorMode
		want bool
	}{
		{"back to back", mode("Café", []string{"mon"}, "08:00", "17:00"), mode("Bar", []string{"mon"}, "17:00", "23:00"), false},
		{"same day overlap", mode("Café", []string{"mon"}, "08:00", "18:00"), mode("Bar", []string{"mon"}, "17:00", "23:00"), true},
		{"different days", mode("Café", []string{"mon"}, "08:00", "18:00"), mode("Bar", []string{"tue"}, "08:00", "18:00"), false},
		{"midnight spill into next day", mode("Bar", []string{"fri"}, "18:00", "02:00"), mode("Brunch", []string{"sat"}, "01:00", "10:00"), true},
		{"midnight spill ends in time", mode("Bar", []string{"fri"}, "18:00", "02:00"), mode("Brunch", []string{"sat"}, "02:00", "10:00"), false},
		{"both cross midnight same day", mode("A", []string{"sat"}, "22:00", "02:00"), mode("B", []string{"sat"}, "23:00", "04:00"), true},
		{"sunday night into monday", mode("Club", []string{"sun"}, "22:00", "03:00"), mode("Early", []string{"mon"}, "02:00", "06:00"), true},
		{"shared one of several days", mode("Café", []string{"mon", "wed"}, "08:00", "12:00"), mode("Brunch", []string{"wed", "sat"}, "11:00", "14:00"), true},
	}
	for _, c := range cases {
		if got := Overlap(c.a, c.b); got != c.want {
			t.Errorf("%s: Overlap = %v, want %v", c.name, got, c.want)
		}
		if got := Overlap(c.b, c.a); got != c.want {
			t.Errorf("%s (swapped): Overlap = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCheckSetOverlapMessageAndLimit(t *testing.T) {
	err := CheckSet([]domain.VendorMode{
		mode("Café", []string{"mon"}, "08:00", "18:00"),
		mode("Bar", []string{"mon"}, "17:00", "23:00"),
	})
	if err == nil || err.Error() != ErrOverlap {
		t.Fatalf("err = %v, want %q", err, ErrOverlap)
	}
	four := []domain.VendorMode{
		mode("A", []string{"mon"}, "06:00", "08:00"), mode("B", []string{"mon"}, "08:00", "10:00"),
		mode("C", []string{"mon"}, "10:00", "12:00"), mode("D", []string{"mon"}, "12:00", "14:00"),
	}
	if err := CheckSet(four); err == nil {
		t.Error("4 modes must be rejected")
	}
	if err := CheckSet(four[:3]); err != nil {
		t.Errorf("3 modes: %v", err)
	}
}

func TestCheckSubmit(t *testing.T) {
	if err := CheckSubmit(nil); err == nil {
		t.Error("0 modes must not be submittable")
	}
	half := domain.VendorMode{Name: "Bar", Days: []string{"mon"}, Start: "20:00", End: "02:00"}
	err := CheckSubmit([]domain.VendorMode{half})
	if err == nil || !strings.Contains(err.Error(), "Bar still needs what guests come for, who it's great for and a spend per person") {
		t.Errorf("err = %v", err)
	}
	if err := CheckSubmit([]domain.VendorMode{mode("Bar", []string{"mon"}, "20:00", "02:00")}); err != nil {
		t.Errorf("complete mode: %v", err)
	}
}

func validInput() Input {
	return Input{
		Name: "  Bar ", Days: []string{"sat", "fri", "thu"}, Start: "18:00", End: "02:00",
		Occasions: []string{"occ_drinks", "occ_live_music", "occ_party"},
		Company:   []string{"comp_friends", "comp_couple"},
		Energy:    4, Style: 3, Crowd: 2,
		VibeTags:          []string{"vibe_social"},
		ModeFacts:         []string{"feat_alcohol", "feat_live_music"},
		SpendPerPersonLKR: 4500,
	}
}

func TestNormalize(t *testing.T) {
	m, err := Normalize(validInput())
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "Bar" {
		t.Errorf("name %q", m.Name)
	}
	if !reflect.DeepEqual(m.Days, []string{"thu", "fri", "sat"}) {
		t.Errorf("days %v", m.Days)
	}
	if !reflect.DeepEqual(m.Occasions, []string{"occ_drinks", "occ_live_music", "occ_party"}) {
		t.Errorf("rank order must be kept: %v", m.Occasions)
	}
	if m.BudgetTier != 3 {
		t.Errorf("tier %d, want 3 for LKR 4,500", m.BudgetTier)
	}
}

func TestNormalizeDropsUnknownAndWrongKind(t *testing.T) {
	in := validInput()
	in.Occasions = []string{"occ_karaoke", "occ_drinks", "comp_friends", "occ_drinks"}
	in.VibeTags = []string{"vibe_chill", "vibe_made_up"}
	in.ModeFacts = []string{"feat_wifi", "feat_alcohol", "feat_happy_hour", "feat_nope"}
	m, err := Normalize(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Occasions, []string{"occ_drinks"}) {
		t.Errorf("occasions %v", m.Occasions)
	}
	if !reflect.DeepEqual(m.VibeTags, []string{"vibe_chill"}) {
		t.Errorf("vibe %v", m.VibeTags)
	}
	// feat_wifi is a place fact; feat_happy_hour is set by deals.
	if !reflect.DeepEqual(m.ModeFacts, []string{"feat_alcohol"}) {
		t.Errorf("mode facts %v", m.ModeFacts)
	}
}

func TestNormalizeLimits(t *testing.T) {
	cases := map[string]func(*Input){
		"4 occasions": func(in *Input) {
			in.Occasions = []string{"occ_drinks", "occ_live_music", "occ_party", "occ_late_bite"}
		},
		"4 company":   func(in *Input) { in.Company = []string{"comp_solo", "comp_couple", "comp_friends", "comp_colleagues"} },
		"4 vibe tags": func(in *Input) { in.VibeTags = []string{"vibe_chill", "vibe_romantic", "vibe_social", "vibe_trendy"} },
		"slider 6":    func(in *Input) { in.Energy = 6 },
		"no name":     func(in *Input) { in.Name = "  " },
		"long name":   func(in *Input) { in.Name = strings.Repeat("x", 41) },
		"no days":     func(in *Input) { in.Days = nil },
		"bad day":     func(in *Input) { in.Days = []string{"funday"} },
		"bad time":    func(in *Input) { in.Start = "25:00" },
		"zero length": func(in *Input) { in.End = in.Start },
		"neg spend":   func(in *Input) { in.SpendPerPersonLKR = -1 },
	}
	for name, mut := range cases {
		in := validInput()
		mut(&in)
		_, err := Normalize(in)
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s: err = %v, want a ValidationError", name, err)
		}
	}
	in := validInput()
	in.Name = strings.Repeat("é", 40)
	if _, err := Normalize(in); err != nil {
		t.Errorf("40-character name must pass: %v", err)
	}
}

func TestNormalizeAllowsHalfDoneMode(t *testing.T) {
	m, err := Normalize(Input{Name: "Café", Days: []string{"mon"}, Start: "08:00", End: "17:00"})
	if err != nil {
		t.Fatal(err)
	}
	if m.Energy != 3 || m.Style != 3 || m.Crowd != 3 {
		t.Errorf("sliders default to 3: %d/%d/%d", m.Energy, m.Style, m.Crowd)
	}
	if m.BudgetTier != 0 {
		t.Errorf("no spend → tier 0, got %d", m.BudgetTier)
	}
	if got := Missing(m); !reflect.DeepEqual(got, []string{"occasions", "company", "spendPerPersonLkr"}) {
		t.Errorf("missing %v", got)
	}
}

func TestOccasionsMustFitTimeBlocks(t *testing.T) {
	// A morning café (08:00–11:00 touches tb_morning only).
	in := Input{Name: "Café", Days: []string{"mon"}, Start: "08:00", End: "11:00",
		Occasions: []string{"occ_coffee", "occ_sunset"}}
	_, err := Normalize(in)
	if err == nil || !strings.Contains(err.Error(), "Sunset spot doesn't fit 08:00–11:00") {
		t.Fatalf("err = %v", err)
	}
	in.Occasions = []string{"occ_coffee", "occ_breakfast", "occ_brunch"}
	if _, err := Normalize(in); err != nil {
		t.Errorf("morning occasions: %v", err)
	}
	// A bar that runs past midnight touches tb_late, so party is fine.
	in = Input{Name: "Bar", Days: []string{"fri"}, Start: "20:00", End: "02:00", Occasions: []string{"occ_party"}}
	if _, err := Normalize(in); err != nil {
		t.Errorf("late party: %v", err)
	}
	// 03:00–05:00 is covered by tb_late's fallback.
	in = Input{Name: "After hours", Days: []string{"sat"}, Start: "03:00", End: "05:00", Occasions: []string{"occ_late_bite"}}
	if _, err := Normalize(in); err != nil {
		t.Errorf("fallback block: %v", err)
	}
	// Dinner is evening only.
	in = Input{Name: "Lunch", Days: []string{"mon"}, Start: "11:30", End: "14:30", Occasions: []string{"occ_dinner"}}
	if _, err := Normalize(in); err == nil {
		t.Error("dinner must not fit a midday-only mode")
	}
}

func TestTimeBlocksIn(t *testing.T) {
	got := TimeBlocksIn(17*60, 2*60)
	want := []string{"tb_sunset", "tb_evening", "tb_late"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("17:00–02:00 blocks %v, want %v", got, want)
	}
	got = TimeBlocksIn(8*60, 11*60+30)
	if !reflect.DeepEqual(got, []string{"tb_morning"}) {
		t.Errorf("08:00–11:30 blocks %v", got)
	}
	allowed := OccasionsAllowed(8*60, 11*60+30)
	for _, id := range allowed {
		if id == "occ_dinner" || id == "occ_sunset" {
			t.Errorf("%s must not be allowed in the morning", id)
		}
	}
	if len(allowed) == 0 || allowed[0] != "occ_coffee" {
		t.Errorf("allowed %v", allowed)
	}
}

func TestBudgetTierDerivation(t *testing.T) {
	for spend, tier := range map[int]int{1: 1, 1499: 1, 1500: 2, 3999: 2, 4000: 3, 8999: 3, 9000: 4, 50000: 4} {
		in := validInput()
		in.SpendPerPersonLKR = spend
		m, err := Normalize(in)
		if err != nil {
			t.Fatal(err)
		}
		if m.BudgetTier != tier {
			t.Errorf("spend %d → tier %d, want %d", spend, m.BudgetTier, tier)
		}
	}
}

func TestHoursWarnings(t *testing.T) {
	hours := map[string]DayHours{
		"fri": {Open: "17:00", Close: "02:00"},
		"sat": {Open: "17:00", Close: "00:00"},
		"sun": {Closed: true},
	}
	m := mode("Bar", []string{"thu", "fri", "sat", "sun"}, "18:00", "01:00")
	got := HoursWarnings(m, hours)
	if len(got) != 2 {
		t.Fatalf("warnings %v", got)
	}
	if !strings.Contains(got[0], "Sat") || !strings.Contains(got[1], "closed") {
		t.Errorf("warnings %v", got)
	}
}

func TestNormalizePlaceFacts(t *testing.T) {
	got, err := NormalizePlaceFacts(domain.VendorPlaceFacts{
		Facts:          []string{"feat_wifi", "feat_alcohol", "feat_card_payment", "feat_reservations", "feat_x"},
		Cuisines:       []string{"cui_sri_lankan", "cui_nope"},
		DietaryOptions: []string{"diet_vegan", "val_eco"},
		Values:         []string{"val_eco"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := domain.VendorPlaceFacts{
		Facts:          []string{"feat_wifi", "feat_card_payment", "feat_reservations"},
		Cuisines:       []string{"cui_sri_lankan"},
		DietaryOptions: []string{"diet_vegan"},
		Values:         []string{"val_eco"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if _, err := NormalizePlaceFacts(domain.VendorPlaceFacts{Cuisines: []string{"cui_indian", "cui_chinese", "cui_seafood", "cui_western"}}); err == nil {
		t.Error("4 cuisines must be rejected")
	}
}
