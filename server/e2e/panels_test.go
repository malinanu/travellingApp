//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestPanelScreens drives the real admin and vendor panels in a browser
// against this run's API (web/e2e/panel-flows.mjs): the admin signs in with
// 2FA, opens every admin page and approves a pending business on the
// Vendors screen; a vendor signs in and opens every vendor page.
//
// It needs the two panels built with NEXT_PUBLIC_API_URL pointing at this
// API and running, so it runs only when E2E_ADMIN_URL and E2E_VENDOR_URL
// say where (see README.md and the panels job in e2e.yml).
func TestPanelScreens(t *testing.T) {
	adminURL, vendorURL := os.Getenv("E2E_ADMIN_URL"), os.Getenv("E2E_VENDOR_URL")
	if adminURL == "" || vendorURL == "" {
		t.Skip("set E2E_ADMIN_URL and E2E_VENDOR_URL to the running panels (see README.md)")
	}
	a := admin(t) // also turns on the admin's 2FA, so the panel asks for a code
	// The browser opens 68 pages in about a minute, each with several API
	// calls, all from one address. That is far past the 200 a minute that
	// one address gets by default, so lift the limit on this test copy
	// through the admin setting that controls it.
	a.mustPut("/admin/settings", map[string]any{"rateLimitRPM": 100000}, http.StatusOK)

	// A live business with a deal, so the vendor pages have something on them.
	v := liveVendor(t)
	v.mustPost("/vendor/offers", map[string]any{"title": "Free cake with any coffee", "type": "Freebie", "value": "Cake", "status": "live", "terms": "One per visit"}, http.StatusCreated)
	pending := signUpVendor(t, "coffee")

	script, _ := filepath.Abs(filepath.Join("..", "..", "web", "e2e", "panel-flows.mjs"))
	cmd := exec.CommandContext(t.Context(), "node", script)
	cmd.Dir = filepath.Dir(script)
	cmd.Env = append(os.Environ(),
		"ADMIN_URL="+adminURL, "VENDOR_URL="+vendorURL, "API_URL="+baseURL,
		"ADMIN_EMAIL="+adminEmail, "ADMIN_PASSWORD="+adminPassword, "ADMIN_TOTP_SECRET="+adminTOTPSecret,
		"VENDOR_EMAIL="+v.Email, "VENDOR_PASSWORD="+v.Password,
		"PENDING_BUSINESS="+pending.Business,
	)
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatalf("panel screens: %v", err)
	}

	// The Approve press on the Vendors screen really approved the business.
	eventually(t, 10*time.Second, "pending business approved from the panel", func() bool {
		return str(pending.in(t).mustGet("/me").M(t), "vendorStatus") == "approved"
	})
}
