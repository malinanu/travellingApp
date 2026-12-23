package httpapi

import (
	"encoding/json"
	"regexp"
	"strings"
)

// factVerificationChecks are the self-confirmed checklist items a vendor may
// tick in the onboarding wizard and on the profile page
// (VendorFactVerification in web/packages/shared/src/types.ts).
var factVerificationChecks = map[string]bool{
	"businessNameConfirmed": true,
	"locationPinConfirmed":  true,
	"hoursConfirmed":        true,
	"contactConfirmed":      true,
	"pricingAccurate":       true,
	"brCertSubmitted":       true,
	"wifiSpeedTested":       true,
	"safetyStandardsMet":    true,
}

// factVerificationAdminFields record who verified the vendor and when. Only
// Spotto staff may set them, so a vendor's own write keeps whatever is
// already stored instead of taking the submitted values.
var factVerificationAdminFields = []string{"verifiedBy", "verifiedAt"}

const maxFactVerificationNotes = 500

// sanitizeFactVerification keeps the known checklist booleans and a short
// notes string from a vendor-submitted fact verification, and carries over
// the admin-only fields from `stored` (nil at registration).
func sanitizeFactVerification(in map[string]any, stored map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range in {
		if factVerificationChecks[k] {
			if b, ok := v.(bool); ok {
				out[k] = b
			}
		}
	}
	if notes, ok := in["notes"].(string); ok {
		notes = strings.TrimSpace(notes)
		if r := []rune(notes); len(r) > maxFactVerificationNotes {
			notes = string(r[:maxFactVerificationNotes])
		}
		if notes != "" {
			out["notes"] = notes
		}
	}
	for _, k := range factVerificationAdminFields {
		if v, ok := stored[k]; ok {
			out[k] = v
		}
	}
	return out
}

var vendorModePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// sanitizeVendorModes lower-cases, de-duplicates and caps the operating
// modes a vendor picked (dine_in, experience, stay, …).
func sanitizeVendorModes(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, m := range in {
		m = strings.ToLower(strings.TrimSpace(m))
		if !vendorModePattern.MatchString(m) || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
		if len(out) == 10 {
			break
		}
	}
	return out
}

// sanitizeVendorProfileWrite applies the server-side rules to a vendor's own
// PUT /vendor/business body: the fact verification is reduced to the
// checklist (admin-only fields are kept from the stored profile), and modes
// are normalised. Everything else in the profile passes through unchanged.
func sanitizeVendorProfileWrite(raw json.RawMessage, stored json.RawMessage) (json.RawMessage, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		if err == nil {
			err = errNotObject
		}
		return nil, err
	}
	var old map[string]any
	_ = json.Unmarshal(orEmpty(stored), &old)
	oldFV, _ := old["factVerification"].(map[string]any)

	if fvRaw, present := doc["factVerification"]; present {
		fv, _ := fvRaw.(map[string]any)
		doc["factVerification"] = sanitizeFactVerification(fv, oldFV)
	} else if oldFV != nil {
		// A write that leaves the checklist out keeps the stored one.
		doc["factVerification"] = oldFV
	}
	// The place facts the modes flow saves (PUT /vendor/place-facts) are
	// not part of the Business Profile form: a profile save that leaves
	// them out keeps the stored ones.
	for _, k := range placeFactProfileKeys {
		if _, present := doc[k]; !present {
			if old != nil {
				if keep, ok := old[k]; ok {
					doc[k] = keep
				}
			}
		}
	}
	if modesRaw, present := doc["modes"]; present {
		var modes []string
		if list, ok := modesRaw.([]any); ok {
			for _, m := range list {
				if s, ok := m.(string); ok {
					modes = append(modes, s)
				}
			}
		}
		doc["modes"] = sanitizeVendorModes(modes)
	}
	return json.Marshal(doc)
}

type notObjectError struct{}

func (notObjectError) Error() string { return "profile is not a JSON object" }

var errNotObject error = notObjectError{}

// placeFactProfileKeys are the vendor profile keys domain.VendorPlaceFacts
// is stored under.
var placeFactProfileKeys = []string{"facts", "cuisines", "dietaryOptions", "values"}
