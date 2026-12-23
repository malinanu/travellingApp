// Package verification lists the facts a vendor claims about their business
// and works out which of them the Spotto field team has verified (spec
// section 6, V10). Only verified facts may be used as hard filters;
// unverified ones are still shown on the vendor page.
package verification

import (
	"encoding/json"
	"sort"
	"strings"
)

// Fact groups, in the order the admin screen shows them.
const (
	GroupTaxonomy  = "facts"     // feat_* IDs from the spec's taxonomy
	GroupAmenity   = "amenities" // free-text amenities the vendor listed
	GroupChecklist = "checklist" // the vendor's self-check list
)

// AmenityPrefix starts the fact ID of a free-text amenity.
const AmenityPrefix = "amenity:"

// Fact is one thing a vendor claims, with a stable ID.
type Fact struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group"`
}

// checklistLabels are the vendor self-check items
// (VENDOR_FACT_VERIFICATION_ITEMS in web/packages/shared/src/types.ts).
var checklistLabels = map[string]string{
	"businessNameConfirmed": "Business name & category match signage",
	"locationPinConfirmed":  "Map pin & address verified",
	"hoursConfirmed":        "Opening hours & holiday closures current",
	"contactConfirmed":      "Direct phone / booking contact active",
	"pricingAccurate":       "Menu, session & rate pricing accurate",
	"brCertSubmitted":       "Business registration / host ID on file",
	"wifiSpeedTested":       "Wi-Fi availability & speed checked",
	"safetyStandardsMet":    "Safety & equipment standards met",
}

var checklistOrder = []string{
	"businessNameConfirmed", "locationPinConfirmed", "hoursConfirmed", "contactConfirmed",
	"pricingAccurate", "brCertSubmitted", "wifiSpeedTested", "safetyStandardsMet",
}

// taxonomyLabels names the feat_* facts in the spec (section 3).
var taxonomyLabels = map[string]string{
	"feat_live_music": "Live music", "feat_dj": "DJ", "feat_sports_screening": "Sports screening",
	"feat_alcohol": "Serves alcohol", "feat_byob": "BYOB allowed", "feat_happy_hour": "Happy hour",
	"feat_wifi": "Free wifi", "feat_power": "Power sockets at tables", "feat_laptop_ok": "Laptop-friendly",
	"feat_ac": "Air-conditioned", "feat_outdoor": "Outdoor seating", "feat_sea_view": "Sea / lake view",
	"feat_rooftop": "Rooftop", "feat_garden": "Garden", "feat_kids_area": "Kids play area",
	"feat_adults_only": "Adults only (18+)", "feat_pet_friendly": "Pet-friendly", "feat_parking": "Parking",
	"feat_card_payment": "Card payment", "feat_reservations": "Takes reservations",
	"feat_private_room": "Private room / area", "feat_wheelchair": "Wheelchair accessible",
}

type profileDoc struct {
	Facts     []string `json:"facts"`
	Amenities []string `json:"amenities"`
	SeaView   bool     `json:"seaView"`
	Wifi      *struct {
		Enabled bool `json:"enabled"`
	} `json:"wifi"`
	FactVerification map[string]any `json:"factVerification"`
}

// AmenityFactID is the fact ID of a free-text amenity label.
func AmenityFactID(label string) string {
	return AmenityPrefix + strings.ToLower(strings.TrimSpace(label))
}

// ClaimedFacts lists the facts a vendor's profile JSON claims: feat_* IDs
// (profile.facts, plus Wi-Fi and sea view from their own fields), each
// amenity, and each self-check item the vendor ticked. IDs are unique.
func ClaimedFacts(profile json.RawMessage) []Fact {
	var p profileDoc
	if len(profile) > 0 {
		_ = json.Unmarshal(profile, &p)
	}
	seen := map[string]bool{}
	out := []Fact{}
	add := func(f Fact) {
		if f.ID == "" || seen[f.ID] {
			return
		}
		seen[f.ID] = true
		out = append(out, f)
	}

	var feats []string
	for _, id := range p.Facts {
		id = strings.TrimSpace(id)
		if strings.HasPrefix(id, "feat_") {
			feats = append(feats, id)
		}
	}
	if p.Wifi != nil && p.Wifi.Enabled {
		feats = append(feats, "feat_wifi")
	}
	if p.SeaView {
		feats = append(feats, "feat_sea_view")
	}
	sort.Strings(feats)
	for _, id := range feats {
		add(Fact{ID: id, Label: taxonomyLabel(id), Group: GroupTaxonomy})
	}
	for _, a := range p.Amenities {
		if label := strings.TrimSpace(a); label != "" {
			add(Fact{ID: AmenityFactID(label), Label: label, Group: GroupAmenity})
		}
	}
	for _, k := range checklistOrder {
		if b, _ := p.FactVerification[k].(bool); b {
			add(Fact{ID: k, Label: checklistLabels[k], Group: GroupChecklist})
		}
	}
	return out
}

func taxonomyLabel(id string) string {
	if l, ok := taxonomyLabels[id]; ok {
		return l
	}
	l := strings.ReplaceAll(strings.TrimPrefix(id, "feat_"), "_", " ")
	if l == "" {
		return id
	}
	return strings.ToUpper(l[:1]) + l[1:]
}

// VerifiedClaimed returns the IDs in verified that the vendor still claims,
// in claim order. A fact the vendor has since removed is not verified any
// more, even if staff once ticked it.
func VerifiedClaimed(claimed []Fact, verified []string) []string {
	ok := make(map[string]bool, len(verified))
	for _, id := range verified {
		ok[id] = true
	}
	out := []string{}
	for _, f := range claimed {
		if ok[f.ID] {
			out = append(out, f.ID)
		}
	}
	return out
}

// VerifiedTags returns the amenity labels in tags whose amenity fact is in
// verified, keeping the tags' own spelling and order. The app shows a tick
// next to these.
func VerifiedTags(tags []string, verified []string) []string {
	ok := make(map[string]bool, len(verified))
	for _, id := range verified {
		ok[id] = true
	}
	out := []string{}
	for _, t := range tags {
		if strings.TrimSpace(t) != "" && ok[AmenityFactID(t)] {
			out = append(out, t)
		}
	}
	return out
}
