package httpapi

import (
	"testing"

	"github.com/spotto/server/internal/store/postgres"
)

func TestDeviceSummaryAndKey(t *testing.T) {
	chrome120 := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	chrome121 := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/121.0.6167.85 Safari/537.36"
	for label, want := range map[string]string{
		chrome120: "Chrome on Windows",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_2 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.2 Mobile/15E148 Safari/604.1": "Safari on iOS",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:121.0) Gecko/20100101 Firefox/121.0":                                                    "Firefox on macOS",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Edg/120.0.0.0":           "Edge on Windows",
		"Pixel 8": "Pixel 8",
		"":        "Unknown device",
	} {
		if got := deviceSummary(label); got != want {
			t.Errorf("deviceSummary(%q) = %q, want %q", label, got, want)
		}
	}
	if deviceKey(chrome120) != deviceKey(chrome121) {
		t.Error("a browser update should not look like a new device")
	}
	if deviceKey("Pixel 8") == deviceKey("Pixel 9") {
		t.Error("two app device names should differ")
	}
}

func TestIsNewSignInDevice(t *testing.T) {
	earlier := []postgres.SessionDevice{{Client: "app", DeviceLabel: "Pixel 8"}}
	if isNewSignInDevice(nil, "app", "Pixel 8") {
		t.Error("the first sign-in of an account is no alert")
	}
	if isNewSignInDevice(earlier, "app", "pixel 8 ") {
		t.Error("the same device again is no alert")
	}
	if !isNewSignInDevice(earlier, "app", "iPhone 15") {
		t.Error("another phone is a new device")
	}
	if !isNewSignInDevice(earlier, "vendor", "Pixel 8") {
		t.Error("another client on the same device counts as new")
	}
}

func TestNewSignInAlertsSwitch(t *testing.T) {
	t.Setenv("EMAIL_NEW_SIGNIN_ALERTS", "")
	if !newSignInAlertsOn() {
		t.Error("alerts are on by default")
	}
	t.Setenv("EMAIL_NEW_SIGNIN_ALERTS", "off")
	if newSignInAlertsOn() {
		t.Error("EMAIL_NEW_SIGNIN_ALERTS=off turns them off")
	}
}

// Every E12 email is in the catalogue with editable copy, and the timed
// ones have their timing on the automations page.
func TestLifecycleEmailsRegistered(t *testing.T) {
	for _, k := range lifecycleEmailCatalog {
		if _, ok := emailCatalogByKey[k.Key]; !ok {
			t.Errorf("%s not in the catalogue", k.Key)
		}
		if _, ok := emailTemplateByKey[k.Key]; !ok {
			t.Errorf("%s has no editable copy", k.Key)
		}
	}
	for key := range lifecycleEmailTimings {
		if len(emailTimingDefs[key]) == 0 {
			t.Errorf("%s has no timing", key)
		}
	}
	if emailCatalogByKey[emailNewSignIn].Category != postgres.EmailSecurity || emailCatalogByKey[emailAdminSecurityAlert].Category != postgres.EmailSecurity {
		t.Error("sign-in alerts are security emails")
	}
	if emailKindTopic[emailVendorNewReview] != topicReviews || emailKindTopic[emailVendorClaimsDigest] != topicRedemptions {
		t.Error("review and claims emails follow the portal's toggles")
	}
}
