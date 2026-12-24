package httpapi

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/reelextract"
	"github.com/spotto/server/internal/store/postgres"
)

const loginErr = "yt-dlp metadata: exit status 1: ERROR: [Instagram] x: rate-limit reached or login required. Use --cookies"

func TestEvaluateReelCookies(t *testing.T) {
	cfg := reelCookieConfig{warnWithin: 72 * time.Hour, failWindow: 6 * time.Hour, failMin: 3}
	ok := reelextract.CookieStatus{State: reelextract.CookieOK, Detail: "valid until X."}
	expiring := reelextract.CookieStatus{State: reelextract.CookieExpiring, Detail: "expires soon."}
	deadFile := reelextract.CookieStatus{State: reelextract.CookieDead, Detail: "no sessionid."}
	none := reelextract.CookieStatus{State: reelextract.CookieNotConfigured, Detail: "no file."}

	fail := postgres.ExtractionOutcome{Status: domain.ExtractionFailed, ErrorDetail: loginErr}
	retrying := postgres.ExtractionOutcome{Status: domain.ExtractionPending, ErrorDetail: loginErr}
	other := postgres.ExtractionOutcome{Status: domain.ExtractionFailed, ErrorDetail: "HTTP Error 404: Not Found"}
	done := postgres.ExtractionOutcome{Status: domain.ExtractionDone}
	three := []postgres.ExtractionOutcome{fail, retrying, fail}

	cases := []struct {
		name     string
		file     reelextract.CookieStatus
		outcomes []postgres.ExtractionOutcome
		probe    *reelProbe
		want     string
	}{
		{"healthy", ok, []postgres.ExtractionOutcome{done, other}, nil, reelextract.CookieOK},
		{"login refusals mean dead", ok, three, nil, reelextract.CookieDead},
		{"too few refusals", ok, []postgres.ExtractionOutcome{fail, other, fail}, nil, reelextract.CookieOK},
		{"a success since resets the count", ok, []postgres.ExtractionOutcome{fail, done, fail, fail, fail}, nil, reelextract.CookieOK},
		{"probe working overrides old refusals", ok, three, &reelProbe{}, reelextract.CookieOK},
		{"probe refused means dead", ok, nil, &reelProbe{err: errors.New(loginErr)}, reelextract.CookieDead},
		{"probe other error is ignored", ok, nil, &reelProbe{err: errors.New("exec: yt-dlp not found")}, reelextract.CookieOK},
		{"expiring", expiring, nil, nil, reelextract.CookieExpiring},
		{"expiring but refused", expiring, three, nil, reelextract.CookieDead},
		{"dead file", deadFile, nil, nil, reelextract.CookieDead},
		{"not configured, fine", none, []postgres.ExtractionOutcome{other}, nil, reelextract.CookieNotConfigured},
		{"not configured, refused", none, three, nil, reelextract.CookieDead},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state, detail := evaluateReelCookies(c.file, c.outcomes, c.probe, cfg)
			if state != c.want {
				t.Fatalf("state = %q (%s), want %q", state, detail, c.want)
			}
			if detail == "" {
				t.Error("empty detail")
			}
		})
	}

	_, detail := evaluateReelCookies(ok, three, nil, cfg)
	if !strings.Contains(detail, "3 link(s) in the last 6h") {
		t.Errorf("detail should count refusals: %s", detail)
	}
}

func TestReelCookieConfigFromEnv(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	c := reelCookieConfigFromEnv(get)
	if c.warnWithin != 72*time.Hour || c.failWindow != 6*time.Hour || c.failMin != 3 || c.probeURL != "" {
		t.Fatalf("defaults: %+v", c)
	}
	env = map[string]string{"REEL_COOKIE_WARN_DAYS": "7", "REEL_COOKIE_FAIL_WINDOW": "2h",
		"REEL_COOKIE_FAIL_MIN": "5", "REEL_COOKIE_PROBE_URL": " https://www.instagram.com/reel/x/ "}
	c = reelCookieConfigFromEnv(get)
	if c.warnWithin != 7*24*time.Hour || c.failWindow != 2*time.Hour || c.failMin != 5 || c.probeURL != "https://www.instagram.com/reel/x/" {
		t.Fatalf("overrides: %+v", c)
	}
	env = map[string]string{"REEL_COOKIE_WARN_DAYS": "-1", "REEL_COOKIE_FAIL_WINDOW": "1s", "REEL_COOKIE_FAIL_MIN": "0"}
	c = reelCookieConfigFromEnv(get)
	if c.warnWithin != 72*time.Hour || c.failWindow != 6*time.Hour || c.failMin != 3 {
		t.Fatalf("bad values should keep defaults: %+v", c)
	}
}

func TestReelCookieProblems(t *testing.T) {
	s := &Server{}
	for state, code := range map[string]string{"dead": problemReelCookiesDead, "expiring": problemReelCookiesExpire, "ok": ""} {
		ex := postgres.ExtractionHealth{Cookies: &postgres.ReelCookieHealth{State: state, Detail: "d"}}
		got := s.evaluateJobHealth(time.Now(), postgres.JobQueueHealth{WorkerAlive: true}, nil, ex, nil)
		if code == "" {
			if len(got) != 0 {
				t.Errorf("%s: want no problems, got %+v", state, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Code != code {
			t.Errorf("%s: want %s, got %+v", state, code, got)
		}
	}
}

// The worker keeps the technical reason for the admin queue: the full error
// of a failed attempt, and the download error behind a caption-only result.
func TestProcessExtractionKeepsErrorDetail(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	run := func(reels reelextract.Interface) string {
		t.Helper()
		url := "https://www.instagram.com/reel/" + newID("rqd") + "/"
		if err := store.EnsureLinkExtraction(ctx, url, "instagram"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = store.Pool.Exec(context.Background(), `DELETE FROM link_extractions WHERE canonical_url=$1`, url)
		})
		job, _ := store.LinkExtraction(ctx, url)
		job.Attempts = 1
		(&Server{Store: store, Reels: reels}).processExtraction(ctx, job)
		var detail string
		if err := store.Pool.QueryRow(ctx, `SELECT error_detail FROM link_extractions WHERE canonical_url=$1`, url).Scan(&detail); err != nil {
			t.Fatal(err)
		}
		return detail
	}
	if d := run(fakeReels{err: &reelextract.Error{Message: reelextract.MsgCantOpen, Retryable: true, Err: errors.New(loginErr)}}); !strings.Contains(d, "login required") {
		t.Errorf("retryable failure detail = %q", d)
	}
	if d := run(fakeReels{err: &reelextract.Error{Message: reelextract.MsgNothingToRead, Err: errors.New("yt-dlp download: 403")}}); !strings.Contains(d, "403") {
		t.Errorf("final failure detail = %q", d)
	}
	partial := reelextract.Result{PartialReason: reelextract.MsgCaptionOnly, Detail: "yt-dlp download: over the size limit"}
	if d := run(fakeReels{res: partial}); d != partial.Detail {
		t.Errorf("partial detail = %q", d)
	}
	if d := run(fakeReels{res: reelextract.Result{}}); d != "" {
		t.Errorf("done detail = %q, want empty", d)
	}
}
