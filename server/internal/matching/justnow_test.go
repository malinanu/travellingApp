package matching

import (
	"slices"
	"testing"
)

// A Just-now dietary need adds to the profile's and drops places that can't
// serve it; it never removes one the profile already has.
func TestJustNowDietary(t *testing.T) {
	cfg := Defaults()
	p := workedProfile()
	p.Dietary = []string{"diet_halal"}
	in := workedInput()
	in.Dietary = []string{"diet_vegan", "feat_wifi"} // non-diet IDs are ignored

	m := ResolveMoment(in, p, cfg.Normalize())
	if !slices.Equal(m.Dietary, []string{"diet_halal", "diet_vegan"}) {
		t.Fatalf("dietary = %v, want the profile's plus the Just-now one", m.Dietary)
	}

	// Without the override, A and B both pass; with "vegan" only a place
	// that says it always serves vegan survives.
	cfg.MinCandidates = 1
	p.Dietary = nil
	cands := workedCandidates()
	cands[1].Dietary = []string{"diet_vegan"}
	out := Run(cands, in, p, cfg)
	if len(out.Results) != 1 || out.Results[0].PlaceID != "B" {
		t.Fatalf("results = %+v, want only B", out.Results)
	}
}

// "Somewhere quiet" / "somewhere lively" stand in for the profile's energy
// for this request, so the vibe score moves toward the matching places.
func TestJustNowEnergy(t *testing.T) {
	cfg := Defaults()
	cfg.MinCandidates = 2
	p := workedProfile() // energy 3
	quiet := Candidate{PlaceID: "Q", Live: true}
	quiet.Lat, quiet.Lng = north(1 / 1.3)
	quiet.Modes = workedCandidates()[0].Modes
	quiet.Modes[0].Energy = 1
	loud := quiet
	loud.PlaceID = "L"
	loud.Modes = append(loud.Modes[:0:0], quiet.Modes...)
	loud.Modes[0].Energy = 5

	pct := func(out Output, id string) int {
		for _, r := range out.Results {
			if r.PlaceID == id {
				return r.MatchPercent
			}
		}
		t.Fatalf("%s missing from %+v", id, out.Results)
		return 0
	}
	in := workedInput()
	base := Run([]Candidate{quiet, loud}, in, p, cfg)

	in.Energy = EnergyQuiet
	q := Run([]Candidate{quiet, loud}, in, p, cfg)
	if pct(q, "Q") <= pct(base, "Q") || pct(q, "L") >= pct(base, "L") {
		t.Errorf("quiet: Q %d->%d, L %d->%d; want Q up and L down", pct(base, "Q"), pct(q, "Q"), pct(base, "L"), pct(q, "L"))
	}

	in.Energy = EnergyLively
	l := Run([]Candidate{quiet, loud}, in, p, cfg)
	if pct(l, "L") <= pct(base, "L") || pct(l, "Q") >= pct(base, "Q") {
		t.Errorf("lively: L %d->%d, Q %d->%d; want L up and Q down", pct(base, "L"), pct(l, "L"), pct(base, "Q"), pct(l, "Q"))
	}

	if got := withJustNowEnergy(p, "").Energy; got != p.Energy {
		t.Errorf("no override changed energy to %v", got)
	}
}
