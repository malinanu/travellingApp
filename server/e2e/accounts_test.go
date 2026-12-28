//go:build e2e

package e2e

import (
	"net/http"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

type account struct {
	*client
	ID       string
	Email    string
	Password string
	VendorID string
	Business string // business name, for vendors
}

// in is the same account, reporting failures to t (a subtest).
func (a *account) in(t *testing.T) *account {
	cp := *a
	cp.client = a.client.in(t)
	return &cp
}

// signUpTraveller registers a new traveller through POST /auth/register, the
// app's sign-up screen.
func signUpTraveller(t *testing.T) *account {
	t.Helper()
	c := newClient(t)
	email := uniq("traveller") + "@spotto.test"
	r := c.mustPost("/auth/register", map[string]any{
		"email": email, "password": userPassword, "name": "Asha Perera",
		"country": "LK", "travelStyle": []string{}, "interests": []string{},
	}, http.StatusCreated)
	m := r.M(t)
	c.token, c.refresh = str(m, "token"), str(m, "refreshToken")
	if c.token == "" || c.refresh == "" {
		t.Fatalf("sign-up gave no token: %s", truncate(r.Body))
	}
	if got := str(m, "user.role"); got != "traveller" {
		t.Fatalf("new account role = %q, want traveller", got)
	}
	return &account{client: c, ID: str(m, "user.id"), Email: email, Password: userPassword}
}

// signUpVendor registers a business through the vendor portal's sign-up
// wizard. The business waits for an admin's approval.
func signUpVendor(t *testing.T, category string) *account {
	t.Helper()
	return signUpVendorAs(t, category, uniq("Lake View Cafe"), "Rice and curry by the lake.")
}

// signUpVendorAs signs up a business with its own name and description.
func signUpVendorAs(t *testing.T, category, business, description string) *account {
	t.Helper()
	c := newClient(t)
	email := uniq("vendor") + "@spotto.test"
	r := c.mustPost("/auth/register", map[string]any{
		"email": email, "password": userPassword, "name": "Nimal Silva", "role": "vendor",
		"businessName": business, "category": category, "town": "Kandy",
		"lat": 7.2936, "lng": 80.6413, "businessCountry": "LK",
		"description": description,
	}, http.StatusCreated)
	m := r.M(t)
	c.token, c.refresh = str(m, "token"), str(m, "refreshToken")
	a := &account{client: c, ID: str(m, "user.id"), Email: email, Password: userPassword, VendorID: str(m, "user.vendorId"), Business: business}
	if a.VendorID == "" {
		t.Fatalf("vendor sign-up made no business: %s", truncate(r.Body))
	}
	return a
}

// login signs in with email and password on a fresh device.
func login(t *testing.T, email, password string) *client {
	t.Helper()
	c := newClient(t)
	r := c.mustPost("/auth/login", map[string]string{"email": email, "password": password})
	m := r.M(t)
	c.token, c.refresh = str(m, "token"), str(m, "refreshToken")
	if c.token == "" {
		t.Fatalf("login gave no token: %s", truncate(r.Body))
	}
	return c
}

var adminTOTPSecret string

// signInAdmin signs in as the admin the API created from ADMIN_EMAIL, turning
// on two-step sign-in the first time (the Command Center refuses admins
// without it), then signing in with a code the way the admin panel does.
func signInAdmin(t *testing.T) *client {
	t.Helper()
	c := newClient(t)
	r := c.mustPost("/auth/login", map[string]string{"email": adminEmail, "password": adminPassword})
	m := r.M(t)
	if m["twoFactorRequired"] == true {
		code := totpCode(t, adminTOTPSecret)
		v := c.mustPost("/auth/2fa/login-verify", map[string]string{"twoFactorToken": str(m, "twoFactorToken"), "code": code})
		vm := v.M(t)
		c.token, c.refresh = str(vm, "token"), str(vm, "refreshToken")
		return c
	}
	c.token, c.refresh = str(m, "token"), str(m, "refreshToken")
	// First sign-in: the Command Center stays shut until 2FA is on.
	blocked := c.get("/admin/kpis")
	if blocked.Status != http.StatusForbidden || str(blocked.M(t), "code") != "admin_2fa_required" {
		t.Fatalf("admin without 2FA reached the Command Center: %d %s", blocked.Status, truncate(blocked.Body))
	}
	setup := c.mustPost("/auth/2fa/setup", map[string]any{}).M(t)
	secret := str(setup, "secret")
	if secret == "" {
		t.Fatalf("2FA setup gave no secret")
	}
	c.mustPost("/auth/2fa/enable", map[string]string{"code": totpCode(t, secret)})
	adminTOTPSecret = secret
	// Turning 2FA on signs other sessions out; sign in again with a code.
	return signInAdmin(t)
}

func totpCode(t *testing.T, secret string) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatalf("TOTP code: %v", err)
	}
	return code
}

// approveVendor is the admin approving a business from the review queue.
func approveVendor(t *testing.T, admin *client, vendorID string) {
	t.Helper()
	must(t, admin.post("/admin/vendors/"+vendorID+"/approve", map[string]any{}), http.StatusOK, http.StatusNoContent)
}
