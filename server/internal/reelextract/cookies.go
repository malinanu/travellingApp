package reelextract

// Instagram cookie health. Instagram refuses anonymous yt-dlp requests from
// server IPs, so extraction runs with a logged-in session from a cookies
// file (YTDLP_COOKIES_FILE). When that session expires or Instagram logs it
// out, every Instagram link fails. These helpers let the API's scheduled
// check notice: read the file's session cookie, recognise yt-dlp's "log in"
// errors, and optionally try one known public reel.

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Cookie file states.
const (
	CookieOK            = "ok"
	CookieExpiring      = "expiring"
	CookieDead          = "dead"
	CookieNotConfigured = "not_configured"
)

// CookieStatus is what the cookies file says about the Instagram session.
type CookieStatus struct {
	State  string
	Detail string
	// SessionExpiresAt is the sessionid cookie's expiry; nil for a session
	// cookie without one, or when there is no sessionid.
	SessionExpiresAt *time.Time
	FileModifiedAt   *time.Time
}

// instagramSessionCookie is the cookie that carries an Instagram login.
const instagramSessionCookie = "sessionid"

// CheckCookiesFile reads a Netscape cookies.txt and reports whether it holds
// an Instagram session that is still valid at now, and whether it expires
// within warnWithin. An empty path is CookieNotConfigured.
func CheckCookiesFile(path string, now time.Time, warnWithin time.Duration) CookieStatus {
	if strings.TrimSpace(path) == "" {
		return CookieStatus{State: CookieNotConfigured, Detail: "No cookies file is set (YTDLP_COOKIES_FILE), so Instagram links are read without a login."}
	}
	st, err := os.Stat(path)
	if err != nil {
		return CookieStatus{State: CookieDead, Detail: fmt.Sprintf("The cookies file %s can't be read: %v", path, err)}
	}
	mod := st.ModTime().UTC()
	out := CookieStatus{FileModifiedAt: &mod}
	f, err := os.Open(path)
	if err != nil {
		out.State, out.Detail = CookieDead, fmt.Sprintf("The cookies file %s can't be opened: %v", path, err)
		return out
	}
	defer f.Close()

	found := false
	var expiry int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		// curl/yt-dlp write HttpOnly cookies as "#HttpOnly_<domain>".
		line = strings.TrimPrefix(line, "#HttpOnly_")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 7 {
			continue
		}
		domain := strings.ToLower(strings.TrimPrefix(fields[0], "."))
		if domain != "instagram.com" && !strings.HasSuffix(domain, ".instagram.com") {
			continue
		}
		if fields[5] != instagramSessionCookie || strings.TrimSpace(fields[6]) == "" {
			continue
		}
		exp, _ := strconv.ParseInt(strings.TrimSpace(fields[4]), 10, 64)
		// Keep the latest expiry if the file holds the cookie twice.
		if !found || exp == 0 || (expiry != 0 && exp > expiry) {
			expiry = exp
		}
		found = true
	}
	if err := sc.Err(); err != nil {
		out.State, out.Detail = CookieDead, fmt.Sprintf("The cookies file can't be read: %v", err)
		return out
	}
	if !found {
		out.State, out.Detail = CookieDead, "The cookies file has no Instagram sessionid cookie, so it isn't logged in. Export it again from a logged-in browser."
		return out
	}
	if expiry == 0 {
		out.State, out.Detail = CookieOK, "The Instagram session cookie has no expiry date; it lasts until Instagram logs it out."
		return out
	}
	exp := time.Unix(expiry, 0).UTC()
	out.SessionExpiresAt = &exp
	switch left := exp.Sub(now); {
	case left <= 0:
		out.State, out.Detail = CookieDead, fmt.Sprintf("The Instagram session cookie expired on %s. Export a fresh cookies file.", exp.Format("2 Jan 2006"))
	case left <= warnWithin:
		out.State, out.Detail = CookieExpiring, fmt.Sprintf("The Instagram session cookie expires on %s. Export a fresh cookies file before then.", exp.Format("2 Jan 2006 15:04 MST"))
	default:
		out.State, out.Detail = CookieOK, fmt.Sprintf("The Instagram session cookie is valid until %s.", exp.Format("2 Jan 2006"))
	}
	return out
}

// loginErrorMarkers are lower-case fragments of yt-dlp's Instagram errors
// that mean "Instagram wants a login": the session is missing, expired or
// was logged out, or the IP is rate-limited without one.
var loginErrorMarkers = []string{
	"login required",
	"login_required",
	"rate-limit reached",
	"rate limit reached",
	"locked behind the login page",
	"--cookies",
	"not logged in",
	"checkpoint_required",
	"challenge_required",
	"http error 401",
}

// IsLoginError reports whether an extraction error's text means Instagram
// refused the request for want of a valid login.
func IsLoginError(detail string) bool {
	d := strings.ToLower(detail)
	for _, m := range loginErrorMarkers {
		if strings.Contains(d, m) {
			return true
		}
	}
	return false
}

// CookieProber is implemented by an extractor that can try a link with the
// cookies, without downloading or analysing anything.
type CookieProber interface {
	ProbeCookies(ctx context.Context, link string) error
}

// ProbeCookies reads one public link's details with yt-dlp and the cookies
// file. A nil error means Instagram answered.
func (x *Extractor) ProbeCookies(ctx context.Context, link string) error {
	_, err := x.metadata(ctx, link)
	return err
}
