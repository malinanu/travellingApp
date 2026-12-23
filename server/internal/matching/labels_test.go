package matching

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestLabelFor(t *testing.T) {
	for pct, want := range map[int]string{
		100: LabelGreat, 85: LabelGreat, 84: LabelGood, 70: LabelGood,
		69: LabelWorth, 55: LabelWorth, 54: LabelClosest, 0: LabelClosest,
	} {
		if got := LabelFor(pct); got != want {
			t.Errorf("LabelFor(%d) = %q, want %q", pct, got, want)
		}
	}
	if LabelText[LabelGreat] != "Great match" || LabelText[LabelGood] != "Good match" ||
		LabelText[LabelWorth] != "Worth a look" || LabelText[LabelClosest] != "Closest option" {
		t.Errorf("label wording = %v", LabelText)
	}
}

// Spec worked example: "86 · Great match" and "64 · Worth a look", with
// up to 3 reason chips in priority order.
func TestWorkedExampleLabelsAndReasons(t *testing.T) {
	cfg := Defaults()
	cfg.MinCandidates = 2
	out := Run(workedCandidates(), workedInput(), workedProfile(), cfg)
	a, b := out.Results[0], out.Results[1]
	if a.Label != LabelGreat || a.LabelText != "Great match" || b.Label != LabelWorth || b.LabelText != "Worth a look" {
		t.Errorf("labels: A %q %q, B %q %q", a.Label, a.LabelText, b.Label, b.LabelText)
	}
	want := []string{"15% off till 7 pm", "Great for sunset spot", "Your vibe: easy buzz, mixed crowd"}
	if !slices.Equal(a.ReasonTexts, want) {
		t.Errorf("A reasons = %q, want %q", a.ReasonTexts, want)
	}
	// B: no deal, O 0.8, V 0.43: distance is its only reason.
	if !slices.Equal(b.ReasonTexts, []string{"3 min away"}) {
		t.Errorf("B reasons = %q", b.ReasonTexts)
	}
}

// A matched must-have is the first chip, worded with its taxonomy label.
func TestMustHaveReasonText(t *testing.T) {
	p := workedProfile()
	p.MustHaves = []string{"feat_live_music"}
	cands := workedCandidates()
	cands[0].VerifiedFacts = []string{"feat_live_music"}
	out := Run(cands, workedInput(), p, Defaults())
	if len(out.Results) != 1 || !slices.Equal(out.Results[0].ReasonTexts,
		[]string{"Live music", "15% off till 7 pm", "Great for sunset spot"}) {
		t.Errorf("results = %+v", out.Results)
	}
}

func res(id string, pct int) Result {
	return Result{PlaceID: id, MatchPercent: pct, Reasons: []Reason{{Kind: ReasonDistance, Minutes: 4}}}
}

func ids(rs []Result) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.PlaceID+":"+r.Label)
	}
	return out
}

// Under 55 is hidden, unless fewer than 3 results would show: then the
// best of them fill up to 3 as "Closest option".
func TestUnder55HiddenUnlessFewerThanThree(t *testing.T) {
	enough := applyLabels([]Result{res("a", 90), res("b", 72), res("c", 60), res("d", 54), res("e", 30)}, nil)
	if got := ids(enough); !slices.Equal(got, []string{"a:great_match", "b:good_match", "c:worth_a_look"}) {
		t.Errorf("enough = %v", got)
	}
	few := applyLabels([]Result{res("a", 88), res("d", 50), res("e", 41), res("f", 20)}, nil)
	if got := ids(few); !slices.Equal(got, []string{"a:great_match", "d:closest_option", "e:closest_option"}) {
		t.Errorf("few = %v", got)
	}
	none := applyLabels([]Result{res("d", 50)}, nil)
	if got := ids(none); !slices.Equal(got, []string{"d:closest_option"}) {
		t.Errorf("one poor = %v", got)
	}
	if none[0].LabelText != "Closest option" || !slices.Equal(none[0].ReasonTexts, []string{"4 min away"}) {
		t.Errorf("closest card = %+v", none[0])
	}
}

// Fewer than 3 places at 20 km: the budget filter is relaxed by one tier,
// and what only got in that way is a Closest option.
func TestBudgetRelaxedAsClosestOptions(t *testing.T) {
	cands := spread(3, 1, 1)
	cands[0].Modes = []domain.VendorMode{vmode("m", []string{"occ_sunset"}, 3, 2, 2, 2000)}  // tier 2
	cands[1].Modes = []domain.VendorMode{vmode("m", []string{"occ_sunset"}, 3, 2, 2, 5000)}  // tier 3
	cands[2].Modes = []domain.VendorMode{vmode("m", []string{"occ_sunset"}, 3, 2, 2, 12000)} // tier 4
	p := workedProfile()
	p.BudgetTier = 1 // tier 3 and up are 2+ above: only the tier-2 place passes
	out := Run(cands, workedInput(), p, Defaults())
	if !out.BudgetRelaxed || out.RadiusKm != 20 {
		t.Fatalf("relaxed %v at %v km", out.BudgetRelaxed, out.RadiusKm)
	}
	byID := map[string]string{}
	for _, r := range out.Results {
		byID[r.PlaceID] = r.Label
	}
	if len(byID) != 2 || byID["b"] != LabelClosest || byID["a"] == "" || byID["a"] == LabelClosest {
		t.Errorf("results = %v (tier 3 relaxed in as closest, tier 4 still out)", byID)
	}

	// Three places pass: nothing is relaxed.
	p.BudgetTier = 3
	if out := Run(cands, workedInput(), p, Defaults()); out.BudgetRelaxed || len(out.Results) != 3 {
		t.Errorf("tier 2: relaxed %v, %d results", out.BudgetRelaxed, len(out.Results))
	}

	// Dietary is never relaxed.
	p.BudgetTier = 1
	p.Dietary = []string{"diet_vegan"}
	if out := Run(cands, workedInput(), p, Defaults()); len(out.Results) != 0 {
		t.Errorf("vegan: %d results, want none", len(out.Results))
	}
}

// At most 10 cards, every one with a match %, a label and a reason chip
// (spec acceptance).
func TestTenCardsWithLabelAndReason(t *testing.T) {
	cands := spread(15, 0.5, 0.2)
	out := Run(cands, workedInput(), workedProfile(), Defaults())
	if len(out.Results) != 10 || out.Considered != 15 {
		t.Fatalf("%d cards of %d considered", len(out.Results), out.Considered)
	}
	for _, r := range out.Results {
		if r.MatchPercent < 1 || r.Label == "" || r.LabelText == "" || len(r.ReasonTexts) == 0 || len(r.ReasonTexts) > 3 {
			t.Errorf("card %s: %d%% %q %q", r.PlaceID, r.MatchPercent, r.LabelText, r.ReasonTexts)
		}
	}
}

func TestReasonWording(t *testing.T) {
	at := friday1830
	end := func(h, m int) *time.Time {
		return tp(time.Date(at.Year(), at.Month(), at.Day(), h, m, 0, 0, at.Location()))
	}
	for _, c := range []struct {
		d    Deal
		want string
	}{
		{Deal{Percent: 15, EndsAt: end(19, 0)}, "15% off till 7 pm"},
		{Deal{Percent: 12.5, EndsAt: end(21, 30)}, "12.5% off till 9:30 pm"},
		{Deal{Amount: 1000, EndsAt: tp(at.AddDate(0, 0, 3))}, "Rs 1,000 off"},
		{Deal{Type: "Freebie", Title: " Free dessert "}, "Free dessert"},
		{Deal{Percent: 20, EndsAt: end(23, 59)}, "20% off till 11:59 pm"},
	} {
		if got := dealText(c.d, at); got != c.want {
			t.Errorf("dealText(%+v) = %q, want %q", c.d, got, c.want)
		}
	}
	for _, c := range []struct {
		e, cr float64
		want  string
	}{{1, 1, "calm, local crowd"}, {3, 3, "easy buzz, mixed crowd"}, {4.5, 5, "lively, international crowd"}} {
		r := Result{Mode: Mode{Energy: c.e, Crowd: c.cr}}
		if got := reasonText(r, Reason{Kind: ReasonVibe}); got != "Your vibe: "+c.want {
			t.Errorf("vibe %v/%v = %q", c.e, c.cr, got)
		}
	}
	if got := reasonText(Result{}, Reason{Kind: ReasonDistance, Minutes: 8}); got != "8 min away" {
		t.Errorf("distance = %q", got)
	}
	if got := reasonText(Result{}, Reason{Kind: ReasonMustHave, Tag: "feat_byob"}); got != "BYOB allowed" {
		t.Errorf("must-have = %q", got)
	}
	if got := fmt.Sprint(clock12(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))); got != "12 am" {
		t.Errorf("midnight = %q", got)
	}
}
