package observability

import (
	"testing"

	"github.com/getsentry/sentry-go"
)

func TestScrubEventDropsPersonalData(t *testing.T) {
	ev := &sentry.Event{
		ServerName: "api-1",
		User:       sentry.User{ID: "usr_1", Email: "a@b.c", IPAddress: "1.2.3.4"},
		Request: &sentry.Request{
			URL:         "https://api.example/t/search?q=my+hotel&token=abc",
			QueryString: "q=my+hotel&token=abc",
			Cookies:     "session=1",
			Data:        `{"password":"x"}`,
			Env:         map[string]string{"REMOTE_ADDR": "1.2.3.4"},
			Headers: map[string]string{
				"Authorization": "Bearer x", "Cookie": "s=1", "X-Spotto-Device": "dev",
				"X-Forwarded-For": "1.2.3.4", "User-Agent": "Spotto/1.0", "Content-Type": "application/json",
			},
		},
	}
	out := scrubEvent(ev, nil)
	r := out.Request
	if r.URL != "https://api.example/t/search" || r.QueryString != "" || r.Cookies != "" || r.Data != "" || r.Env != nil {
		t.Fatalf("request not scrubbed: %+v", r)
	}
	for _, h := range []string{"Authorization", "Cookie", "X-Spotto-Device", "X-Forwarded-For"} {
		if _, ok := r.Headers[h]; ok {
			t.Fatalf("header %s kept", h)
		}
	}
	if r.Headers["User-Agent"] == "" || r.Headers["Content-Type"] == "" {
		t.Fatalf("harmless headers dropped: %v", r.Headers)
	}
	if out.User.ID != "" || out.User.Email != "" || out.User.IPAddress != "" || out.ServerName != "" {
		t.Fatalf("user or server name kept: %+v %q", out.User, out.ServerName)
	}
}

func TestInitSentryOffWithoutDSN(t *testing.T) {
	flush := InitSentry(SentryConfig{})
	flush()
	if SentryEnabled() {
		t.Fatal("Sentry on without a DSN")
	}
	if Build().Revision == "" {
		t.Fatal("empty revision")
	}
}
