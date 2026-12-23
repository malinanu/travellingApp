// Package observability wires crash and error reporting (Sentry) and the
// build information the admin System health page shows.
package observability

import (
	"log"
	"net/url"
	"runtime/debug"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"
)

// SentryConfig comes from SENTRY_* env vars. An empty DSN turns reporting off.
type SentryConfig struct {
	DSN              string
	Environment      string
	Release          string
	TracesSampleRate float64
}

var sentryEnabled bool

// SentryEnabled reports whether InitSentry connected a client.
func SentryEnabled() bool { return sentryEnabled }

// InitSentry starts the Sentry client. It returns a flush function to call on
// shutdown so queued events are sent; both are no-ops when the DSN is empty.
func InitSentry(cfg SentryConfig) (flush func()) {
	flush = func() {}
	if strings.TrimSpace(cfg.DSN) == "" {
		return flush
	}
	release := cfg.Release
	if release == "" {
		release = Build().Revision
	}
	err := sentry.Init(sentry.ClientOptions{
		Dsn:              cfg.DSN,
		Environment:      cfg.Environment,
		Release:          release,
		AttachStacktrace: true,
		SendDefaultPII:   false,
		EnableTracing:    cfg.TracesSampleRate > 0,
		TracesSampleRate: cfg.TracesSampleRate,
		BeforeSend:       scrubEvent,
	})
	if err != nil {
		log.Printf("sentry: disabled, init failed: %v", err)
		return flush
	}
	sentryEnabled = true
	log.Printf("sentry: error reporting on (environment %q, release %q)", cfg.Environment, release)
	return func() { sentry.Flush(5 * time.Second) }
}

// scrubEvent drops anything that could identify a user or carry a credential:
// auth headers, cookies, device ids, query strings (search text, tokens) and
// request bodies. Route, method and stack trace are what we need.
func scrubEvent(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
	if event.Request != nil {
		for k := range event.Request.Headers {
			switch strings.ToLower(k) {
			case "user-agent", "content-type", "accept", "x-spotto-client", "x-request-id":
			default:
				delete(event.Request.Headers, k)
			}
		}
		event.Request.Cookies = ""
		event.Request.QueryString = ""
		event.Request.Data = ""
		event.Request.Env = nil
		if u, err := url.Parse(event.Request.URL); err == nil {
			u.RawQuery, u.User = "", nil
			event.Request.URL = u.String()
		}
	}
	event.User = sentry.User{}
	event.ServerName = ""
	return event
}

// BuildInfo is what the binary knows about itself.
type BuildInfo struct {
	Revision  string `json:"revision"`
	Modified  bool   `json:"modified"`
	BuiltAt   string `json:"builtAt,omitempty"`
	GoVersion string `json:"goVersion"`
}

// revision is set at link time by the Dockerfile (-X ...observability.revision=<sha>),
// because the image builds from server/ without the .git folder.
var revision string

// Build reads the commit the binary was built from ("unknown" in tests).
func Build() BuildInfo {
	b := BuildInfo{Revision: "unknown"}
	info, ok := debug.ReadBuildInfo()
	if ok {
		b.GoVersion = info.GoVersion
	}
	if revision != "" && revision != "unknown" {
		b.Revision = revision
		if len(b.Revision) > 12 {
			b.Revision = b.Revision[:12]
		}
		return b
	}
	if !ok {
		return b
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			b.Revision = s.Value
			if len(b.Revision) > 12 {
				b.Revision = b.Revision[:12]
			}
		case "vcs.modified":
			b.Modified = s.Value == "true"
		case "vcs.time":
			b.BuiltAt = s.Value
		}
	}
	return b
}
