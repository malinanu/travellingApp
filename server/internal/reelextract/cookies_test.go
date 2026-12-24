package reelextract

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeCookies(t *testing.T, lines ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "cookies.txt")
	body := "# Netscape HTTP Cookie File\n" + strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func cookieLine(domain, name, value string, expires int64) string {
	return fmt.Sprintf("%s\tTRUE\t/\tTRUE\t%d\t%s\t%s", domain, expires, name, value)
}

func TestCheckCookiesFile(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	warn := 3 * 24 * time.Hour
	day := int64(24 * 3600)

	cases := []struct {
		name  string
		path  func(t *testing.T) string
		state string
		exp   bool
	}{
		{"not configured", func(*testing.T) string { return "" }, CookieNotConfigured, false},
		{"missing file", func(t *testing.T) string { return filepath.Join(t.TempDir(), "nope.txt") }, CookieDead, false},
		{"no session cookie", func(t *testing.T) string {
			return writeCookies(t, cookieLine(".instagram.com", "csrftoken", "abc", now.Unix()+30*day))
		}, CookieDead, false},
		{"session for another site", func(t *testing.T) string {
			return writeCookies(t, cookieLine(".example.com", "sessionid", "abc", now.Unix()+30*day))
		}, CookieDead, false},
		{"empty session value", func(t *testing.T) string {
			return writeCookies(t, cookieLine(".instagram.com", "sessionid", "", now.Unix()+30*day))
		}, CookieDead, false},
		{"expired", func(t *testing.T) string {
			return writeCookies(t, cookieLine(".instagram.com", "sessionid", "abc", now.Unix()-day))
		}, CookieDead, true},
		{"expiring soon (HttpOnly line)", func(t *testing.T) string {
			return writeCookies(t, "#HttpOnly_"+cookieLine(".instagram.com", "sessionid", "abc", now.Unix()+day))
		}, CookieExpiring, true},
		{"valid", func(t *testing.T) string {
			return writeCookies(t, cookieLine(".instagram.com", "sessionid", "abc", now.Unix()+90*day))
		}, CookieOK, true},
		{"session cookie without expiry", func(t *testing.T) string {
			return writeCookies(t, cookieLine("www.instagram.com", "sessionid", "abc", 0))
		}, CookieOK, false},
		{"latest of two copies wins", func(t *testing.T) string {
			return writeCookies(t,
				cookieLine(".instagram.com", "sessionid", "old", now.Unix()-day),
				cookieLine(".instagram.com", "sessionid", "new", now.Unix()+90*day))
		}, CookieOK, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CheckCookiesFile(c.path(t), now, warn)
			if got.State != c.state {
				t.Fatalf("state = %q (%s), want %q", got.State, got.Detail, c.state)
			}
			if got.Detail == "" {
				t.Error("no detail")
			}
			if (got.SessionExpiresAt != nil) != c.exp {
				t.Errorf("SessionExpiresAt set = %v, want %v", got.SessionExpiresAt != nil, c.exp)
			}
			if strings.Contains(got.Detail, "abc") || strings.Contains(got.Detail, "new") {
				t.Errorf("detail leaks the cookie value: %s", got.Detail)
			}
		})
	}
}

func TestIsLoginError(t *testing.T) {
	yes := []string{
		"yt-dlp metadata: exit status 1: ERROR: [Instagram] abc: Requested content is not available, rate-limit reached or login required. Use --cookies, --cookies-from-browser, --username and --password, --netrc-cmd, or --netrc (instagram) to provide account credentials",
		"ERROR: [Instagram] xyz: Main webpage is locked behind the login page. Unable to extract",
		"ERROR: [Instagram] xyz: HTTP Error 401: Unauthorized",
		"checkpoint_required",
	}
	no := []string{
		"",
		"yt-dlp download: exit status 1: ERROR: unable to download video data: HTTP Error 404: Not Found",
		"gemini: 503 overloaded",
	}
	for _, s := range yes {
		if !IsLoginError(s) {
			t.Errorf("IsLoginError(%q) = false, want true", s)
		}
	}
	for _, s := range no {
		if IsLoginError(s) {
			t.Errorf("IsLoginError(%q) = true, want false", s)
		}
	}
}
