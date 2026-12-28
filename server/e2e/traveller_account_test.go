//go:build e2e

package e2e

import (
	"net/http"
	"testing"
)

// A traveller's account from sign-up to deletion: sign up, sign in on a
// second phone, keep the session alive, edit the profile, confirm the email,
// change and reset the password, sign out, export their data and delete the
// account.
func TestTravellerAccountLifecycle(t *testing.T) {
	a := signUpTraveller(t)

	t.Run("profile is readable right after sign-up", func(t *testing.T) {
		me := a.mustGet("/me").M(t)
		if str(me, "email") != a.Email || str(me, "role") != "traveller" {
			t.Fatalf("/me = %v", me)
		}
	})

	t.Run("same email can't sign up twice", func(t *testing.T) {
		c := newClient(t)
		must(t, c.post("/auth/register", map[string]any{"email": a.Email, "password": userPassword, "name": "Copy"}),
			http.StatusConflict)
	})

	t.Run("sign-in rejects a wrong password and accepts the right one", func(t *testing.T) {
		c := newClient(t)
		must(t, c.post("/auth/login", map[string]string{"email": a.Email, "password": "not-the-password"}), http.StatusUnauthorized)
		login(t, a.Email, a.Password).mustGet("/me")
	})

	t.Run("no token, no profile", func(t *testing.T) {
		must(t, newClient(t).get("/me"), http.StatusUnauthorized)
	})

	t.Run("refresh token keeps the session and can only be used once", func(t *testing.T) {
		c := login(t, a.Email, a.Password)
		old := c.refresh
		r := c.mustPost("/auth/refresh", map[string]string{"refreshToken": old}).M(t)
		c.token, c.refresh = str(r, "token"), str(r, "refreshToken")
		if c.refresh == "" || c.refresh == old {
			t.Fatalf("refresh did not rotate the refresh token")
		}
		c.mustGet("/me")
		must(t, newClient(t).post("/auth/refresh", map[string]string{"refreshToken": old}), http.StatusUnauthorized)
	})

	t.Run("profile edits are saved", func(t *testing.T) {
		upd := a.mustPut("/me", map[string]any{"name": "Asha P.", "country": "AU", "interests": []string{"food"}}).M(t)
		if str(upd, "name") != "Asha P." || str(upd, "country") != "AU" {
			t.Fatalf("PUT /me = %v", upd)
		}
		if me := a.mustGet("/me").M(t); str(me, "name") != "Asha P." {
			t.Fatalf("name not saved: %v", me)
		}
	})

	t.Run("confirm-your-email link verifies the address", func(t *testing.T) {
		tok := linkToken(t, latestEmail(t, a.Email, "/verify-email?token="))
		a.mustPost("/auth/verify-email", map[string]string{"token": tok})
		if me := a.mustGet("/me").M(t); dig(me, "emailVerified") != true {
			t.Fatalf("email not verified: %v", me)
		}
	})

	t.Run("sessions list shows this phone", func(t *testing.T) {
		var sessions []map[string]any
		a.mustGet("/me/sessions").JSON(t, &sessions)
		current := 0
		for _, s := range sessions {
			if s["isCurrent"] == true {
				current++
			}
		}
		if len(sessions) < 2 || current != 1 {
			t.Fatalf("sessions = %v", sessions)
		}
	})

	t.Run("change password signs in with the new one only", func(t *testing.T) {
		must(t, a.put("/auth/password", map[string]string{"currentPassword": "wrong-one-entirely", "newPassword": "Galle-Fort-2027!"}), http.StatusUnauthorized)
		a.mustPut("/auth/password", map[string]string{"currentPassword": a.Password, "newPassword": "Galle-Fort-2027!"})
		a.Password = "Galle-Fort-2027!"
		must(t, newClient(t).post("/auth/login", map[string]string{"email": a.Email, "password": userPassword}), http.StatusUnauthorized)
		a.client = login(t, a.Email, a.Password)
	})

	t.Run("forgot password: emailed link resets it", func(t *testing.T) {
		c := newClient(t)
		c.mustPost("/auth/forgot-password", map[string]string{"email": a.Email})
		tok := linkToken(t, latestEmail(t, a.Email, "reset-password?token="))
		c.mustGet("/auth/verify-reset-token?token=" + tok)
		c.mustPost("/auth/reset-password", map[string]string{"token": tok, "newPassword": "Ella-Rock-2028!"})
		// The link works once.
		must(t, c.post("/auth/reset-password", map[string]string{"token": tok, "newPassword": "Ella-Rock-2029!"}), http.StatusBadRequest)
		// The reset signs out every device.
		must(t, a.get("/me"), http.StatusUnauthorized)
		a.Password = "Ella-Rock-2028!"
		a.client = login(t, a.Email, a.Password)
	})

	t.Run("forgot password for an unknown email says nothing", func(t *testing.T) {
		newClient(t).mustPost("/auth/forgot-password", map[string]string{"email": uniq("nobody") + "@spotto.test"})
	})

	t.Run("sign out ends the session", func(t *testing.T) {
		c := login(t, a.Email, a.Password)
		c.mustPost("/auth/logout", map[string]string{"refreshToken": c.refresh})
		must(t, newClient(t).post("/auth/refresh", map[string]string{"refreshToken": c.refresh}), http.StatusUnauthorized)
	})

	t.Run("data export holds the account", func(t *testing.T) {
		r := a.mustGet("/me/export")
		if !containsAll(string(r.Body), a.Email) {
			t.Fatalf("export has no email: %s", truncate(r.Body))
		}
	})

	t.Run("delete account: gone and can't sign in", func(t *testing.T) {
		if m := a.mustPost("/auth/login", map[string]string{"email": a.Email, "password": a.Password}).M(t); str(m, "token") == "" {
			t.Fatal("no token before delete")
		}
		r := a.delete("/me")
		must(t, r, http.StatusOK)
		must(t, a.get("/me"), http.StatusUnauthorized)
		must(t, newClient(t).post("/auth/login", map[string]string{"email": a.Email, "password": a.Password}), http.StatusUnauthorized)
	})
}

// Sign-up checks: what the app's form can send wrong.
func TestTravellerSignUpValidation(t *testing.T) {
	c := newClient(t)
	cases := []struct {
		name string
		body map[string]any
	}{
		{"bad email", map[string]any{"email": "not-an-email", "password": userPassword, "name": "X"}},
		{"short password", map[string]any{"email": uniq("short") + "@spotto.test", "password": "abc", "name": "X"}},
		{"vendor with unknown category", map[string]any{"email": uniq("v") + "@spotto.test", "password": userPassword, "name": "X", "role": "vendor", "category": "no-such-category"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := c.post("/auth/register", tc.body)
			if r.Status < 400 || r.Status >= 500 {
				t.Fatalf("status %d, want a 4xx: %s", r.Status, truncate(r.Body))
			}
		})
	}
	t.Run("register check says an address is free", func(t *testing.T) {
		c.mustPost("/auth/register/check", map[string]any{"email": uniq("free") + "@spotto.test", "password": userPassword})
	})
}
