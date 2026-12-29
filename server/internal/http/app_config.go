package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

// App config: force update, maintenance mode, feature flags and the support
// and legal links. Admins edit it at /admin/app-config; the traveller app
// reads it from GET /config. Feature flags are also enforced here, so an
// older app build that doesn't know a flag still can't use a switched-off
// feature.

// appConfigTTL bounds how long a saved change takes to reach every API
// instance (the saving instance clears its copy at once).
const appConfigTTL = 15 * time.Second

type appConfigCache struct {
	mu  sync.Mutex
	at  time.Time
	cfg *domain.AppConfig
}

var appConfigCaches sync.Map // *Server -> *appConfigCache

func (s *Server) appConfigCache() *appConfigCache {
	c, _ := appConfigCaches.LoadOrStore(s, &appConfigCache{})
	return c.(*appConfigCache)
}

// appConfig returns the current app config. On a database error it falls
// back to the last good copy, then to defaults, so /config and flag checks
// never fail closed because of a blip.
func (s *Server) appConfig(ctx context.Context) domain.AppConfig {
	if s.Store == nil {
		return postgres.DefaultAppConfig()
	}
	c := s.appConfigCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg != nil && time.Since(c.at) < appConfigTTL {
		return *c.cfg
	}
	cfg, err := s.Store.GetAppConfig(ctx)
	if err != nil {
		if c.cfg != nil {
			return *c.cfg
		}
		return postgres.DefaultAppConfig()
	}
	c.cfg, c.at = &cfg, time.Now()
	return cfg
}

func (s *Server) invalidateAppConfig() {
	c := s.appConfigCache()
	c.mu.Lock()
	c.cfg = nil
	c.mu.Unlock()
}

// requireAppFlag blocks a route while its feature flag is off.
func (s *Server) requireAppFlag(flag string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !s.appConfig(r.Context()).FlagOn(flag) {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{
					"error":     "This feature is switched off for now. Please try again later.",
					"code":      "feature_off",
					"requestId": w.Header().Get(requestIDHeader),
					"flag":      flag,
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// publicAppConfig is the part of the config the app needs. Who saved it
// and when stays in the admin view.
func publicAppConfig(cfg domain.AppConfig) map[string]any {
	return map[string]any{
		"android":       cfg.Android,
		"ios":           cfg.IOS,
		"updateMessage": cfg.UpdateMessage,
		"maintenance":   cfg.Maintenance,
		"flags":         cfg.Flags,
		"links":         cfg.Links,
		"voiceSearch":   domain.AppVoiceSearch{MaxQuestions: cfg.VoiceMaxQuestions()},

		"guideProximity": cfg.GuideProximitySettings(),
		"askAgain":       cfg.AskAgainLimits(),
	}
}

func (s *Server) handleAdminGetAppConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.Store.GetAppConfig(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "flagCatalog": domain.AppFeatureFlags})
}

type appConfigRequest struct {
	domain.AppConfig
	Reason string `json:"reason"`
}

func (s *Server) handleAdminPutAppConfig(w http.ResponseWriter, r *http.Request) {
	var req appConfigRequest
	if !readJSON(w, r, &req) {
		return
	}
	cfg := req.AppConfig
	if msg := normalizeAppConfig(&cfg); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	before, err := s.Store.GetAppConfig(r.Context())
	if err != nil {
		storeErr(w, err)
		return
	}
	now := time.Now().UTC()
	cfg.UpdatedAt = &now
	if c := auth.FromContext(r.Context()); c != nil {
		if u, err := s.Store.UserByID(r.Context(), c.Subject); err == nil {
			cfg.UpdatedBy = u.Email
		}
	}
	if err := s.Store.SaveAppConfig(r.Context(), cfg); err != nil {
		storeErr(w, err)
		return
	}
	s.invalidateAppConfig()
	s.logAdminAction(r.Context(), "app_config.update", "app_config", "app_config", map[string]any{
		"changed": appConfigChanges(before, cfg),
		"reason":  strings.TrimSpace(req.Reason),
	})
	writeJSON(w, http.StatusOK, map[string]any{"config": cfg, "flagCatalog": domain.AppFeatureFlags})
}

var (
	versionRe  = regexp.MustCompile(`^\d{1,4}(\.\d{1,4}){0,2}$`)
	whatsappRe = regexp.MustCompile(`^\+\d{8,15}$`)
)

// compareVersions compares dotted versions ("1.4" == "1.4.0"); both must
// match versionRe.
func compareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func httpsURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// normalizeAppConfig trims and checks a config from the admin panel. It
// returns a message for the admin, or "" when the config is fine.
func normalizeAppConfig(cfg *domain.AppConfig) string {
	for _, p := range []struct {
		name string
		c    *domain.AppPlatformConfig
	}{{"Android", &cfg.Android}, {"iOS", &cfg.IOS}} {
		p.c.MinVersion = strings.TrimSpace(p.c.MinVersion)
		p.c.LatestVersion = strings.TrimSpace(p.c.LatestVersion)
		p.c.StoreURL = strings.TrimSpace(p.c.StoreURL)
		for _, v := range []string{p.c.MinVersion, p.c.LatestVersion} {
			if v != "" && !versionRe.MatchString(v) {
				return p.name + " versions must look like 1.4.2"
			}
		}
		if p.c.MinVersion != "" && p.c.LatestVersion != "" && compareVersions(p.c.MinVersion, p.c.LatestVersion) > 0 {
			return p.name + " minimum version can't be newer than the latest version"
		}
		if p.c.StoreURL != "" && !httpsURL(p.c.StoreURL) {
			return p.name + " store link must start with https://"
		}
		if (p.c.MinVersion != "" || p.c.LatestVersion != "") && p.c.StoreURL == "" {
			return "Add the " + p.name + " store link so travellers can update"
		}
	}
	cfg.UpdateMessage = strings.TrimSpace(cfg.UpdateMessage)
	if len([]rune(cfg.UpdateMessage)) > 300 {
		return "Keep the update message under 300 characters"
	}
	cfg.Maintenance.Message = strings.TrimSpace(cfg.Maintenance.Message)
	if len([]rune(cfg.Maintenance.Message)) > 300 {
		return "Keep the maintenance message under 300 characters"
	}
	if cfg.Maintenance.Enabled && cfg.Maintenance.Message == "" {
		return "Add a maintenance message so travellers know what's happening"
	}
	if cfg.Maintenance.EndsAt != nil && !cfg.Maintenance.Enabled {
		cfg.Maintenance.EndsAt = nil
	}
	known := map[string]bool{}
	for _, f := range domain.AppFeatureFlags {
		known[f.Key] = true
	}
	flags := map[string]bool{}
	for _, f := range domain.AppFeatureFlags {
		flags[f.Key] = f.Default
	}
	for k, v := range cfg.Flags {
		if !known[k] {
			return "Unknown feature flag: " + k
		}
		flags[k] = v
	}
	cfg.Flags = flags

	l := &cfg.Links
	l.SupportEmail = strings.TrimSpace(l.SupportEmail)
	l.SupportWhatsApp = strings.Join(strings.Fields(l.SupportWhatsApp), "")
	l.SupportURL = strings.TrimSpace(l.SupportURL)
	l.PrivacyURL = strings.TrimSpace(l.PrivacyURL)
	l.TermsURL = strings.TrimSpace(l.TermsURL)
	if l.SupportEmail == "" {
		return "Add a support email"
	}
	if a, err := mail.ParseAddress(l.SupportEmail); err != nil || a.Address != l.SupportEmail {
		return "The support email doesn't look right"
	}
	if l.SupportWhatsApp != "" && !whatsappRe.MatchString(l.SupportWhatsApp) {
		return "Write the support WhatsApp number with the country code, like +94771234567"
	}
	if l.PrivacyURL == "" || l.TermsURL == "" {
		return "The privacy policy and terms links are required for the app stores"
	}
	for _, u := range []string{l.SupportURL, l.PrivacyURL, l.TermsURL} {
		if u != "" && !httpsURL(u) {
			return "Links must start with https://"
		}
	}
	if cfg.VoiceSearch.MaxQuestions == 0 {
		// Saved from a panel that doesn't know the setting yet.
		cfg.VoiceSearch.MaxQuestions = domain.VoiceMaxQuestionsDefault
	}
	if n := cfg.VoiceSearch.MaxQuestions; n < domain.VoiceMaxQuestionsMin || n > domain.VoiceMaxQuestionsMax {
		return fmt.Sprintf("Voice search can ask %d to %d questions", domain.VoiceMaxQuestionsMin, domain.VoiceMaxQuestionsMax)
	}
	if msg := domain.ValidateGuideProximity(&cfg.GuideProximity); msg != "" {
		return msg
	}
	if msg := normalizeAskAgain(&cfg.AskAgain); msg != "" {
		return msg
	}
	cfg.UpdatedAt, cfg.UpdatedBy = nil, ""
	return ""
}

// appConfigChanges lists which parts changed, for the audit log.
func appConfigChanges(a, b domain.AppConfig) map[string]any {
	out := map[string]any{}
	if a.Android != b.Android {
		out["android"] = map[string]any{"from": a.Android, "to": b.Android}
	}
	if a.IOS != b.IOS {
		out["ios"] = map[string]any{"from": a.IOS, "to": b.IOS}
	}
	if a.UpdateMessage != b.UpdateMessage {
		out["updateMessage"] = b.UpdateMessage
	}
	if a.Maintenance.Enabled != b.Maintenance.Enabled || a.Maintenance.Message != b.Maintenance.Message ||
		!sameTime(a.Maintenance.EndsAt, b.Maintenance.EndsAt) {
		out["maintenance"] = map[string]any{"from": a.Maintenance, "to": b.Maintenance}
	}
	flags := map[string]bool{}
	for k, v := range b.Flags {
		if a.FlagOn(k) != v {
			flags[k] = v
		}
	}
	if len(flags) > 0 {
		out["flags"] = flags
	}
	if a.Links != b.Links {
		out["links"] = map[string]any{"from": a.Links, "to": b.Links}
	}
	if a.VoiceMaxQuestions() != b.VoiceMaxQuestions() {
		out["voiceSearch"] = map[string]any{"from": a.VoiceMaxQuestions(), "to": b.VoiceMaxQuestions()}
	}
	if ga, gb := a.GuideProximitySettings(), b.GuideProximitySettings(); ga != gb {
		out["guideProximity"] = map[string]any{"from": ga, "to": gb}
	}
	if a.AskAgainLimits() != b.AskAgainLimits() {
		out["askAgain"] = map[string]any{"from": a.AskAgainLimits(), "to": b.AskAgainLimits()}
	}
	return out
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}
