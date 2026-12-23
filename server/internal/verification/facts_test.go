package verification

import (
	"encoding/json"
	"reflect"
	"testing"
)

func ids(fs []Fact) []string {
	out := []string{}
	for _, f := range fs {
		out = append(out, f.ID)
	}
	return out
}

func TestClaimedFacts(t *testing.T) {
	profile := json.RawMessage(`{
		"facts": ["feat_parking", "feat_byob", "not_a_feat", "feat_parking"],
		"wifi": {"enabled": true, "score": 4},
		"seaView": true,
		"amenities": ["Power outlets", " Live music ", ""],
		"factVerification": {"businessNameConfirmed": true, "hoursConfirmed": false, "verifiedBy": "x", "notes": "n"}
	}`)
	got := ClaimedFacts(profile)
	want := []string{
		"feat_byob", "feat_parking", "feat_sea_view", "feat_wifi",
		"amenity:power outlets", "amenity:live music",
		"businessNameConfirmed",
	}
	if !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("ids = %v, want %v", ids(got), want)
	}
	if got[0].Label != "BYOB allowed" || got[0].Group != GroupTaxonomy {
		t.Errorf("first fact = %+v", got[0])
	}
	if got[5].Label != "Live music" || got[5].Group != GroupAmenity {
		t.Errorf("amenity fact = %+v", got[5])
	}
	if got[6].Group != GroupChecklist {
		t.Errorf("checklist fact = %+v", got[6])
	}
}

func TestClaimedFactsEmptyOrBadProfile(t *testing.T) {
	for _, p := range []json.RawMessage{nil, json.RawMessage(`{}`), json.RawMessage(`not json`)} {
		if got := ClaimedFacts(p); len(got) != 0 {
			t.Errorf("ClaimedFacts(%q) = %v, want none", p, got)
		}
	}
}

func TestVerifiedClaimedDropsFactsNoLongerClaimed(t *testing.T) {
	claimed := ClaimedFacts(json.RawMessage(`{"amenities": ["Parking"], "seaView": true}`))
	// Staff verified Wi-Fi earlier, but the vendor has since turned it off.
	got := VerifiedClaimed(claimed, []string{"feat_wifi", "amenity:parking"})
	if !reflect.DeepEqual(got, []string{"amenity:parking"}) {
		t.Fatalf("VerifiedClaimed = %v", got)
	}
	if got := VerifiedClaimed(claimed, nil); len(got) != 0 {
		t.Fatalf("no verified facts: got %v", got)
	}
}

func TestAmenityFactID(t *testing.T) {
	if got := AmenityFactID("  Sea-view Deck "); got != "amenity:sea-view deck" {
		t.Fatalf("AmenityFactID = %q", got)
	}
}

func TestVerifiedTags(t *testing.T) {
	got := VerifiedTags([]string{"Power outlets", "Live music", "Parking"}, []string{"amenity:parking", "amenity:power outlets", "feat_wifi"})
	if !reflect.DeepEqual(got, []string{"Power outlets", "Parking"}) {
		t.Fatalf("VerifiedTags = %v", got)
	}
	if got := VerifiedTags(nil, []string{"amenity:parking"}); len(got) != 0 {
		t.Fatalf("no tags: %v", got)
	}
}
