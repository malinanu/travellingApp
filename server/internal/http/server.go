// Package httpapi wires the chi router, middleware and handlers.
package httpapi

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"log"
	"net/http"
	"net/http/pprof"
	"os"
	"sync"
	"time"

	firebase "firebase.google.com/go/v4"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"google.golang.org/api/option"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/cache"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/googleplaces"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/media"
	"github.com/spotto/server/internal/messaging"
	"github.com/spotto/server/internal/payhere"
	"github.com/spotto/server/internal/payments"
	"github.com/spotto/server/internal/placedetails"
	"github.com/spotto/server/internal/reelextract"
	"github.com/spotto/server/internal/store/postgres"
	"github.com/spotto/server/internal/verifymsg"
	"github.com/spotto/server/internal/weather"
	"github.com/spotto/server/internal/youtube"
)

type Server struct {
	Store                  *postgres.Store
	Tokens                 *auth.Tokens
	TOTPKey                []byte // AES-256 key for encrypting TOTP secrets at rest
	IsProduction           bool
	DefaultLocationMirissa bool
	// OutboxRelay is true when KAFKA_BROKERS is set, so the worker publishes
	// outbox events. Without it, pending events are pruned (outbox.go).
	OutboxRelay bool
	// jobsReady caches GET /readyz/jobs (job_health.go).
	jobsReady jobsReadyCache
	// jobSettings tracks admin job overrides in the worker (job_settings.go).
	jobSettings jobSettingsState
	// opsAttention caches the counts behind GET /admin/ops/attention and
	// the bell's ops buckets (ops_attention.go).
	opsAttention opsAttentionCache

	Mail Mailer
	// River queues background jobs (emails, pushes, gateway calls) in
	// Postgres. In the API it's insert-only; cmd/worker works the jobs.
	// Nil without a database (unit tests). See river_jobs.go.
	River        *river.Client[pgx.Tx]
	VendorAppURL string
	AdminAppURL  string
	PublicAPIURL string
	// SuperAdminEmails holds lowercased, trimmed emails from
	// config.Config.SuperAdminEmails for O(1) membership checks â€” see
	// isSuperAdmin in superadmin.go.
	SuperAdminEmails map[string]bool
	// OpsInbox (EMAIL_OPS_INBOX) gets new support tickets too.
	OpsInbox string
	// UnsubscribeMailto (EMAIL_UNSUBSCRIBE_MAILTO) adds a mailto: link to
	// List-Unsubscribe (email_unsubscribe.go).
	UnsubscribeMailto string
	// ResendWebhookSecret verifies POST /webhooks/resend; empty turns the
	// endpoint off.
	ResendWebhookSecret string
	// AdminRequire2FA: admins without TOTP get 403 admin_2fa_required on
	// every /admin route (see admin_security.go).
	AdminRequire2FA bool
	// GoogleCalendarAPIKey enables live public-holiday lookups (see
	// internal/holidays and holiday_scheduler.go) â€” empty means the
	// scheduler falls back to a bundled static list instead.
	GoogleCalendarAPIKey string
	// TomorrowIOAPIKey enables live weather (see internal/weather) â€” empty
	// means GET /weather reports itself unconfigured (501) instead.
	TomorrowIOAPIKey string
	// GeminiAPIKey enables BR-certificate OCR pre-fill (see
	// internal/gemini) â€” empty means the br-cert scheduler's OCR sweep is
	// a no-op. It also powers the Local Guide chat/embeddings; empty means
	// POST /guide/chat reports itself unconfigured (501).
	GeminiAPIKey string
	// SearchEmbed, when set, turns the app's search words into an
	// embedding in place of Gemini (tests set it; see search_ai.go).
	SearchEmbed func(ctx context.Context, q string) ([]float64, error)
	// Gemini is the configured Gemini client (key + model ids). Always
	// non-nil; callers still gate on GeminiAPIKey == "" for "unconfigured".
	// Call it through aiComplete/aiEmbed (ai_usage.go) so each call lands
	// in ai_usage_events for the admin dashboard.
	Gemini *gemini.Client
	// embedStatus is the embedding worker's last-run snapshot, surfaced on
	// the admin Local Guide dashboard.
	embedStatus embedWorkerStatus
	// WeatherCache holds recent Tomorrow.io responses keyed by a coarse
	// lat/lng cell (see internal/weather/cache.go) to stay within the free
	// tier's tight rate limit.
	WeatherCache *weather.Cache
	// MatchRain, when set, answers "raining near here?" for matching
	// instead of the weather cache (tests).
	MatchRain func(ctx context.Context, lat, lng float64) bool
	// MatchVerifiedFacts, when set, answers which feat_* the field team
	// verified per vendor for matching (tests). Unset, the store's
	// VerifiedFactIDsByVendor is used when it has one (field verification).
	MatchVerifiedFacts func(ctx context.Context, vendorIDs []string) (map[string][]string, error)
	// GooglePlacesAPIKey enables live Places Details enrichment (see
	// internal/placedetails) for GET /places/{id} â€” sourced from the same
	// shared Google Maps/Places-enabled key as GoogleCalendarAPIKey (see
	// its doc comment in config.Config), not a separate credential. Empty
	// means that enrichment is silently skipped.
	GooglePlacesAPIKey string
	// PlaceDetailsCache holds recent Places Details lookups keyed by Google
	// place ID (see internal/placedetails/cache.go) to keep paid API spend
	// down â€” these attributes rarely change, so the TTL is long.
	PlaceDetailsCache *placedetails.Cache
	Cache             cache.Store
	// Paging and map tiles for GET /places and GET /places/tile
	// (places_index.go). Zero page size returns every spot, zero max limit
	// means no cap, zero tile limit means no cap.
	PlacesPageSize int
	PlacesMaxLimit int
	MapTileLimit   int
	MapTileMinZoom int
	MapTileMaxZoom int
	// MatchMaxCandidates caps how many of the nearest spots matching scores
	// (MATCH_MAX_CANDIDATES); PlacesFilterCandidates caps how many of the
	// nearest spots a category, text or vibe-sorted /places request looks
	// through (PLACES_FILTER_CANDIDATES). Zero means no cap.
	MatchMaxCandidates     int
	PlacesFilterCandidates int
	// SearchCandidates caps how many matching spots GET /search ranks
	// (SEARCH_CANDIDATES). Zero means no cap.
	SearchCandidates int

	// Request metrics and configured integrations for the admin System
	// health page (system_health.go).
	httpMetrics  *httpMetrics
	metricsOnce  sync.Once
	integrations []integrationStatus
	// backups reads backup status from the heartbeat monitor (backup_health.go).
	backups *backupMonitor
	// Inspiration Board extraction (inspiration_worker.go). Places is nil
	// when no Places key is configured: places then stay unresolved.
	Places *googleplaces.Client
	// Reels reads saved video links (internal/reelextract). In-process
	// today; an HTTP client for a separate extraction service can replace it.
	Reels                 reelextract.Interface
	InspirationDailyLimit int
	// FlashSaleRadiusKm and FlashSaleCooldown come from config; zero (as in
	// tests that build a bare config) means the defaults in analytics.go.
	FlashSaleRadiusKm float64
	FlashSaleCooldown time.Duration
	// TranscribeModel writes audio guide transcripts (transcript_job.go);
	// transcripts are off without GeminiAPIKey.
	TranscribeModel string
	// audioTranscriber replaces Gemini in the transcript job's tests.
	audioTranscriber audioTranscriber
	// guideWebSearch caches the Local Guide web search setting and holds its
	// fallback daily counter; webSearcher replaces Gemini in its tests
	// (guide_web_search.go).
	guideWebSearch guideWebSearchState
	// GooglePhotoDailyCap and googlePhotos cap live Google photo lookups
	// per day (google_photos.go).
	GooglePhotoDailyCap int
	googlePhotos        googlePhotoState
	// GoogleContactDailyCap and googleContacts cap live Google phone and
	// website lookups per day (google_contact.go).
	GoogleContactDailyCap int
	googleContacts        googlePhotoState
	// PurgeSeedGooglePhotos: off | dry_run | delete (seed_photo_purge.go).
	PurgeSeedGooglePhotos string
	webSearcher    guideWebSearcher
	// chatCompleter replaces Gemini chat in the guide's tests (ai_usage.go).
	chatCompleter chatCompleter
	// GoogleOAuth is nil when GOOGLE_CLIENT_ID/SECRET aren't configured â€”
	// handleGoogleLogin/handleGoogleCallback report 501 in that case rather
	// than panicking on a nil config.
	GoogleOAuth *oauth2.Config
	// AppleAuth verifies Sign in with Apple identity tokens for /auth/apple.
	AppleAuth *auth.AppleVerifier
	// GoogleMobileAuth verifies Google ID tokens from the mobile app's
	// Google Sign-In for /auth/google/mobile. Nil when GOOGLE_CLIENT_ID is
	// unset (the endpoint then reports 501).
	GoogleMobileAuth *auth.OIDCVerifier
	// Media uploads to Cloudflare R2; nil when R2 isn't configured, in which
	// case the /media endpoints report 501 instead of failing startup.
	Media media.Uploader

	// PayHere signs checkouts and verifies payment callbacks; nil when
	// PAYHERE_MERCHANT_ID/SECRET aren't set (billing endpoints then 503).
	PayHere *payhere.Client
	// PayHereChargingEnabled lets travellers pay a booking with a saved
	// card (PAYHERE_CHARGING_ENABLED, off by default).
	PayHereChargingEnabled bool

	// FirebaseApp is used to dispatch push notifications to Flutter clients.
	// Nil if FIREBASE_SERVICE_ACCOUNT_JSON is not configured.
	FirebaseApp *firebase.App
	// PushSender overrides how push campaigns reach FCM (tests set a fake);
	// nil uses FirebaseApp. See push_campaigns.go.
	PushSender PushSender
	// pushSenderOverride replaces the FCM client in tests.
	pushSenderOverride pushSender

	loginLimit      *loginLimiter // guards /auth/login (key: ip+email)
	totpLimit       *loginLimiter // guards /auth/2fa/login-verify (key: ip+userID)
	resetLimit      *loginLimiter // guards /auth/forgot-password (key: ip+email)
	grantPinLimit   *loginLimiter // guards /vendor/profile-grants/{id}/redeem (key: ip+userID) â€” a 6-digit PIN only has 10^6 possibilities
	dealScanLimit   *loginLimiter // guards coupon scans at /vendor/validate (key: vendor+staff), codes that match no coupon
	phoneCheckLimit *loginLimiter // guards GET /me/phone/check (key: userID) — stops it being used to look up which numbers have accounts
	emailTestLimit  *rateLimiter  // template-manager test sends per admin (admin_email_templates.go)
	// Verify delivers phone-verification codes (WhatsApp, text.lk, Twilio)
	// — see internal/verifymsg; tests swap in a fake.
	Verify verifymsg.Sender
	// Messages sends business-initiated WhatsApp/SMS messages by the admin
	// dashboard's routing (internal/messaging); msgProviders is the real
	// provider set behind both, for the dashboard's status panel.
	Messages     *messaging.Notifier
	msgProviders *verifymsg.Providers
	// WhatsApp webhook secrets (see handleWhatsAppWebhook).
	whatsAppAppSecret   string
	whatsAppVerifyToken string
	analyticsLimit      *rateLimiter        // guards /analytics/events (key: userID)
	guideLimit          *dynamicRateLimiter // guards /guide/chat (key: userID or clientIP)
	voiceLimit          *rateLimiter        // guards /voice-search/turn (key: userID)
	globalLimit         *dynamicRateLimiter
	// webhookLimit replaces globalLimit on gateway and provider notification
	// routes (nil: no limit there). See GlobalRateLimitMiddleware.
	webhookLimit *rateLimiter
	oauthCodes   *authCodeStore
	GroupHub     *GroupHub

	// Payments holds the gateways bookings can be paid through; with none,
	// paid bookings are refused (production without a configured gateway).
	Payments *payments.Registry
	// FxMarginBps is added on top of the exchange rate when a gateway
	// charges another currency than the booking's.
	FxMarginBps int
	// FxSourceURL and FxAutoApply drive the worker's fx_refresh task.
	FxSourceURL string
	FxAutoApply bool
	// PayoutKey encrypts vendors' bank account numbers (nil: payout
	// accounts can't be saved).
	PayoutKey []byte
	// documentSettingsOverride replaces the env document settings in
	// tests (documents.go).
	documentSettingsOverride *documentSettings
}

// Mailer sends HTML email. *mail.Mailer is the real one; tests swap in a
// recorder to check what would have been sent.
type Mailer interface {
	Send(to, subject, bodyHTML string) error
	SendMessage(ctx context.Context, m mail.Message) (providerID string, err error)
	Enabled() bool
	Provider() string
}

func New(store *postgres.Store, tokens *auth.Tokens, cfg config.Config) *Server {
	msgProviders := verifymsg.New(verifymsg.Config{
		Production:     cfg.AppEnv == "production",
		TextLKAPIToken: cfg.TextLKAPIToken, TextLKSenderID: cfg.TextLKSenderID,
		TwilioAccountSID: cfg.TwilioAccountSID, TwilioAuthToken: cfg.TwilioAuthToken, TwilioFromNumber: cfg.TwilioFromNumber,
		WhatsAppPhoneNumberID: cfg.WhatsAppPhoneNumberID, WhatsAppAccessToken: cfg.WhatsAppAccessToken,
		WhatsAppTemplate: cfg.WhatsAppOTPTemplate, WhatsAppTemplateLang: cfg.WhatsAppTemplateLang, WhatsAppAPIVersion: cfg.WhatsAppAPIVersion,
	})
	initialLimit, err := store.GetRateLimitRPM(context.Background())
	if err != nil {
		initialLimit = 60
	}

	initialGuideLimit, err := store.GetGuideRateLimitRPM(context.Background())
	if err != nil {
		initialGuideLimit = 15
	}

	sharedCache, cacheErr := cache.New(cfg.RedisURL)
	if cacheErr != nil {
		log.Printf("cache: Redis unavailable (%v); falling back to in-memory", cacheErr)
		sharedCache = cache.NewMemoryStore()
	} else if sharedCache.IsRedis() {
		log.Printf("cache: connected to shared Redis (prefix %q)", cache.KeyPrefix)
	}

	s := &Server{
		Store:        store,
		Tokens:       tokens,
		TOTPKey:      cfg.TOTPEncryptionKey,
		Payments:     buildGateways(cfg),
		FxMarginBps:  cfg.PayPalFxMarginBps,
		FxSourceURL:  cfg.FxSourceURL,
		FxAutoApply:  cfg.FxAutoApply,
		PayoutKey:    cfg.PayoutEncryptionKey,
		IsProduction: cfg.IsProduction(),
		OutboxRelay:  len(cfg.KafkaBrokers) > 0,
		Mail: mail.New(mail.Config{
			Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Pass: cfg.SMTPPass, From: cfg.EmailFrom,
			ReplyTo: cfg.EmailReplyTo, Provider: cfg.EmailProvider, ResendAPIKey: cfg.ResendAPIKey,
		}),
		OpsInbox:               cfg.EmailOpsInbox,
		UnsubscribeMailto:      cfg.EmailUnsubscribeMailto,
		ResendWebhookSecret:    cfg.ResendWebhookSecret,
		River:                  newInsertOnlyClient(store),
		VendorAppURL:           cfg.VendorAppURL,
		AdminAppURL:            cfg.AdminAppURL,
		PublicAPIURL:           cfg.PublicAPIURL,
		DefaultLocationMirissa: cfg.DefaultLocationMirissa,
		SuperAdminEmails:       superAdminSet(cfg.SuperAdminEmails),
		AdminRequire2FA:        cfg.AdminRequire2FA,
		GoogleCalendarAPIKey:   cfg.GoogleCalendarAPIKey,
		TomorrowIOAPIKey:       cfg.TomorrowIOAPIKey,
		GeminiAPIKey:           cfg.GeminiAPIKey,
		Gemini:                 newGeminiClient(cfg),
		WeatherCache:           weather.NewCache(),
		// config.Load() falls back to GoogleCalendarAPIKey when GOOGLE_PLACES_API_KEY
		// is unset, so Places and Calendar keys can be independently restricted in GCP.
		GooglePlacesAPIKey:     cfg.GooglePlacesAPIKey,
		PlaceDetailsCache:      placedetails.NewCache(),
		PlacesPageSize:         cfg.PlacesPageSize,
		PlacesMaxLimit:         cfg.PlacesMaxLimit,
		MapTileLimit:           cfg.MapTileLimit,
		MapTileMinZoom:         cfg.MapTileMinZoom,
		MapTileMaxZoom:         cfg.MapTileMaxZoom,
		MatchMaxCandidates:     cfg.MatchMaxCandidates,
		SearchCandidates:       cfg.SearchCandidates,
		PlacesFilterCandidates: cfg.PlacesFilterCandidates,
		Cache:                  sharedCache,
		InspirationDailyLimit:  cfg.InspirationDailyLimit,
		GooglePhotoDailyCap:    cfg.GooglePhotoDailyCap,
		GoogleContactDailyCap:  cfg.GoogleContactDailyCap,
		PurgeSeedGooglePhotos:  cfg.PurgeSeedGooglePhotos,
		FlashSaleRadiusKm:      cfg.FlashSaleRadiusKm,
		FlashSaleCooldown:      cfg.FlashSaleCooldown,
		TranscribeModel:        cfg.GeminiTranscribeModel,
		PayHere: payhere.New(payhere.Config{
			MerchantID: cfg.PayHereMerchantID, MerchantSecret: cfg.PayHereMerchantSecret,
			AppMerchantSecret: cfg.PayHereAppMerchantSecret, Sandbox: cfg.PayHereSandbox,
			AppID: cfg.PayHereAppID, AppSecret: cfg.PayHereAppSecret,
		}),
		PayHereChargingEnabled: cfg.PayHereChargingEnabled,
		loginLimit:             newLoginLimiter(5, 15*time.Minute).shared("login", sharedCache, limiterDB(store)),
		totpLimit:              newLoginLimiter(5, 15*time.Minute).shared("totp", sharedCache, limiterDB(store)),
		resetLimit:             newLoginLimiter(5, 15*time.Minute).shared("reset", sharedCache, limiterDB(store)),
		grantPinLimit:          newLoginLimiter(5, 15*time.Minute).shared("grantpin", sharedCache, limiterDB(store)),
		phoneCheckLimit:        newLoginLimiter(30, time.Hour).shared("phonecheck", sharedCache, limiterDB(store)),
		dealScanLimit:          newDealScanLimiter().shared("dealscan", sharedCache, limiterDB(store)),
		// The app flushes about every 30s; 20/min allows bursts on resume.
		analyticsLimit:      newRateLimiterWithCache(20, time.Minute, "analytics", sharedCache),
		msgProviders:        msgProviders,
		Verify:              msgProviders,
		whatsAppAppSecret:   cfg.WhatsAppAppSecret,
		whatsAppVerifyToken: cfg.WhatsAppWebhookVerifyToken,
		guideLimit:          newDynamicRateLimiter(initialGuideLimit, 1*time.Minute).shared("guide", sharedCache),
		voiceLimit:          newRateLimiterWithCache(voiceRateLimit, time.Minute, "voice", sharedCache),
		globalLimit:         newDynamicRateLimiter(initialLimit, 1*time.Minute).shared("global", sharedCache),
		webhookLimit:        newWebhookLimiter(cfg.WebhookRateLimitPerMin, sharedCache),
		oauthCodes:          newAuthCodeStore(authCodeBackend(store)),
		GroupHub:            NewGroupHub(),
	}
	appleAudience := cfg.AppleBundleID
	if appleAudience == "" {
		appleAudience = "com.spotto.spotto"
	}
	s.AppleAuth = auth.NewAppleVerifier(appleAudience)
	if cfg.GoogleClientID != "" {
		s.GoogleMobileAuth = auth.NewGoogleVerifier(cfg.GoogleClientID)
	}
	if cfg.GoogleClientID != "" && cfg.GoogleClientSecret != "" {
		s.GoogleOAuth = &oauth2.Config{
			ClientID:     cfg.GoogleClientID,
			ClientSecret: cfg.GoogleClientSecret,
			RedirectURL:  cfg.GoogleRedirectURL,
			Scopes: []string{
				"https://www.googleapis.com/auth/userinfo.email",
				"https://www.googleapis.com/auth/userinfo.profile",
			},
			Endpoint: google.Endpoint,
		}
	}
	s.Reels = &reelextract.Extractor{
		Gemini:      s.Gemini,
		VideoModel:  cfg.GeminiVideoModel,
		CookiesFile: cfg.YtdlpCookiesFile,
		YouTube:     youtubeClient(cfg.YoutubeAPIKey),
		OnAICall: func(ctx context.Context, kind, model string, usage *gemini.Usage, start time.Time, err error) {
			s.recordAIUsage(ctx, aiFeatureInspiration, kind, model, 1, usage, start, err)
		},
	}
	if cfg.GooglePlacesAPIKey != "" {
		s.Places = googleplaces.New(cfg.GooglePlacesAPIKey)
	}
	if cfg.R2Configured() {
		s.Media = media.NewR2(cfg.R2AccountID, cfg.R2AccessKeyID, cfg.R2SecretAccessKey, cfg.R2Bucket)
	}
	if cfg.FirebaseServiceAccount != "" {
		opt := option.WithCredentialsJSON([]byte(cfg.FirebaseServiceAccount))
		app, err := firebase.NewApp(context.Background(), nil, opt)
		if err == nil {
			s.FirebaseApp = app
		}
	}
	s.integrations = integrationStatuses(cfg)
	s.backups = newBackupMonitor(cfg.HealthchecksAPIURL, cfg.HealthchecksAPIKey, cfg.BackupHealthcheck, cfg.RestoreTestHealthcheck)
	s.Messages = &messaging.Notifier{Providers: msgProviders, Store: store, Queue: s}
	s.setupEmailTemplates(cfg, store, sharedCache)
	return s
}

// Authenticated requires a valid Bearer session token AND that its embedded
// token_version still matches the user's current one in the database â€” a
// signature-valid token whose version has been bumped (e.g. by a 2FA
// disable) is rejected even though Tokens.Verify alone would accept it.
func (s *Server) Authenticated(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := s.Tokens.ParseBearer(r.Header.Get("Authorization"))
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "invalid token")
			return
		}
		// One query: the version check, plus the session the token was issued
		// for must not have been signed out or revoked.
		version, live, err := s.Store.TokenState(r.Context(), c.Subject, c.SessionID)
		if err != nil || version != c.TokenVersion || !live {
			writeErr(w, http.StatusUnauthorized, "invalid token")
			return
		}
		s.noteAppActivity(r, c) // investor_metrics.go: first app request of the day marks the traveller active
		next.ServeHTTP(w, r.WithContext(auth.WithClaims(r.Context(), c)))
	})
}

func slowRequestLogger(threshold time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			if dur := time.Since(start); dur >= threshold && ww.Status() != http.StatusSwitchingProtocols {
				log.Printf("slow_request method=%s path=%s status=%d duration_ms=%d req_id=%s",
					r.Method, r.URL.Path, ww.Status(), dur.Milliseconds(), middleware.GetReqID(r.Context()))
			}
		})
	}
}

func maxBytesMiddleware(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (s *Server) Router(cfg config.Config) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(requestIDResponseHeader) // X-Request-Id on every response (apierr.go)
	r.Use(realIP)
	// CORS runs before the rate limiter so a 429 still carries CORS headers
	// (otherwise the browser hides it as a bare "Failed to fetch") and
	// preflight OPTIONS requests don't use up the per-IP budget.
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   cfg.CORSOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-Spotto-Client", "X-Spotto-Device"},
		ExposedHeaders:   []string{requestIDHeader},
		AllowCredentials: false,
		MaxAge:           300,
	}))
	r.Use(s.GlobalRateLimitMiddleware)
	r.Use(accessLog) // one line per request, no query values (apierr.go)
	r.Use(slowRequestLogger(200 * time.Millisecond))
	r.Use(s.observeRequests)
	r.Use(recoverPanics) // logged 500 with request id (apierr.go)
	r.Use(sentryPanics)
	// Gzip JSON and HTML responses when the client accepts it (the app's
	// http client and every browser do). Media and other binary types are
	// left alone: they are already compressed.
	r.Use(middleware.Compress(5, "application/json", "text/html", "text/plain", "text/css", "application/javascript"))
	r.Use(maxBytesMiddleware(10 * 1024 * 1024))
	r.Use(s.taxonomyOverlayMiddleware) // admin edits to vibe tags / interest chips (taxonomy_lists.go)

	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("API-Version", "v1")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("X-XSS-Protection", "0")
			w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
			w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(self)")
			w.Header().Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains; preload")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			next.ServeHTTP(w, r)
		})
	})

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": "v1"})
	})

	if os.Getenv("ENABLE_PPROF") == "true" {
		r.Group(func(r chi.Router) {
			r.Use(s.Authenticated, auth.RequireRole(domain.RoleAdmin))
			r.Get("/debug/pprof", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "/debug/pprof/", http.StatusMovedPermanently)
			})
			r.HandleFunc("/debug/pprof/*", pprof.Index)
			r.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
			r.HandleFunc("/debug/pprof/profile", pprof.Profile)
			r.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
			r.HandleFunc("/debug/pprof/trace", pprof.Trace)
		})
	}

	// Proxies a private R2 object read â€” deliberately outside the
	// Authenticated group below: it's loaded via plain <img>/<video>/<a>
	// tags (app and web), which can't attach an Authorization header, so it
	// authorises via a signed token query param instead (see
	// handleMediaRaw). The trailing "*" is chi's wildcard match, needed
	// because object keys contain slashes (e.g. vendor/ven_x/m_y.jpg).
	r.Get("/media/raw/*", s.handleMediaRaw)

	// PayHere's server-to-server billing & card-preapproval callback. No session:
	// it's authenticated by the md5sig signed with our merchant secret.
	// Kept separate from /payments/{gateway}/notify (used by booking payments).
	r.With(s.webhookLog(webhookBilling, "payhere")).Post("/billing/payhere/notify", s.handlePayHereNotify)
	// Meta's WhatsApp Cloud API webhook: GET answers the subscription
	// check, POST carries delivery statuses and replies (STOP/START). No
	// session: POSTs are authenticated by their X-Hub-Signature-256.
	r.Get("/webhooks/whatsapp", s.handleWhatsAppWebhookVerify)
	r.Post("/webhooks/whatsapp", s.handleWhatsAppWebhook)
	// Resend delivery events (signed); 404 until RESEND_WEBHOOK_SECRET is set.
	r.Post("/webhooks/resend", s.handleResendWebhook)
	// Older app builds loaded Google photos here; it now answers 410 so no
	// Google photo is copied or cached (google_photos.go has the live one).
	r.Get("/geo-places/{id}/photo", s.handleGeoPlacePhoto)

	// Live travel content, readable without signing in (the website's blog
	// uses it) — see content.go.
	r.With(publicCORS).Get("/content", s.handleContentList)
	r.With(publicCORS).Get("/events", s.handlePublicEvents)
	r.With(publicCORS).Post("/public/contact", s.handlePublicContact)
	r.With(publicCORS).Post("/public/newsletter", s.handlePublicNewsletter)
	r.With(publicCORS).Get("/content/{key}", s.handleContentDetail)
	r.Post("/content/{id}/play", s.handleContentPlay)
	r.With(publicCORS).Get("/content/{id}/preview", s.handleContentPreview)

	// Vendor subscription packages — public endpoint for the marketing website pricing page.
	r.With(publicCORS).Get("/packages", s.handlePublicPackages)
	r.With(publicCORS).Get("/api/v1/packages", s.handlePublicPackages)

	// The shared tag list (taxonomy.go): every tag, occasion, time block,
	// budget tier and area ID. Public: onboarding reads it before sign-in.
	r.With(publicCORS).Get("/api/v1/taxonomy", s.handleTaxonomy)
	s.registerDiscoveryRoutes(r)     // discovery.go: Today's plan options, quick searches, guide prompts
	s.registerCoreTagPublicRoutes(r) // core_tags.go: Core Engine tags and synonyms

	// The locals matching engine (match.go): the top places for the moment
	// with a match %. Signed-in users are matched on their match profile,
	// signed-out ones on the defaults.
	r.With(s.optionalAuth).Post("/api/v1/match", s.handleMatch)
	s.registerTripPlanRoutes(r) // trip_plan.go: the tourist day planner

	// Public app configuration (staging defaults, feature switches).
	r.With(publicCORS).Get("/config", s.handleConfig)
	r.With(publicCORS).Get("/app-config", s.handleConfig)

	r.Get("/healthz", s.handleHealthz)
	r.Get("/categories", s.handleAdminCategories)
	s.registerCategoryMetaRoute(r) // segments + review questions (category_taxonomy.go)
	// Onboarding travel styles and interests (see signup_options.go).
	r.With(publicCORS).Get("/signup-options", s.handleSignupOptions)
	s.registerHelpLegalRoutes(r) // help_legal.go: public FAQ and legal documents
	// Trip destinations and trip ideas (see destinations.go).
	s.registerDestinationRoutes(r)
	r.Get("/readyz", s.handleReadyz)
	r.Get("/readyz/jobs", s.handleJobsReady)
	s.registerMetricsRoute(r, cfg.MetricsToken) // metrics_endpoint.go: off without METRICS_TOKEN
	r.Get("/claims/{code}/status", s.handleClaimStatus)

	r.Post("/auth/register", s.handleRegister)
	r.Post("/auth/register/check", s.handleRegisterCheck)
	r.Post("/auth/login", s.handleLogin)
	r.Post("/auth/2fa/login-verify", s.handleTwoFactorLoginVerify)
	r.Post("/auth/forgot-password", s.handleForgotPassword)
	r.Post("/auth/reset-password", s.handleResetPassword)
	r.Get("/auth/verify-reset-token", s.handleVerifyResetToken)
	// Confirm-your-email link (email_traveller.go): JSON for the apps,
	// and the browser page the emailed link opens (verify_email_page.go).
	r.Post("/auth/verify-email", s.handleVerifyEmail)
	r.Get("/verify-email", s.handleVerifyEmailPage)
	r.Post("/verify-email", s.handleVerifyEmailPage)
	s.registerUnsubscribeRoutes(r)        // email_unsubscribe.go: one-click List-Unsubscribe
	s.registerEmailPreferenceRoutes(r)    // email_preferences.go: footer "Email preferences" page
	s.registerVendorStatementLinkRoute(r) // vendor_statement.go: signed monthly statement PDF link
	s.registerNewsletterRoutes(r)         // newsletter_confirm.go: newsletter confirm link page
	s.registerBroadcastPublicRoutes(r)    // email_broadcasts.go: a broadcast's unsubscribe link
	// PDF receipts, invoices and statements, and their signed links (documents.go).
	s.registerDocumentRoutes(r)
	// Browser reset page for travellers (no web app) — see reset_page.go.
	// Payments: the gateway's signed notifications, the page that forwards
	// a traveller to the hosted checkout, and where they come back to.
	r.With(s.webhookLog(webhookBookings, "")).Post("/payments/{gateway}/notify", s.handlePaymentNotify)
	// One-off purchases (ad campaigns, paid content): their own hosted
	// checkout, return page and signed notification.
	r.Get("/purchases/checkout/{id}", s.handlePurchaseCheckoutPage)
	r.Get("/purchases/return", s.handlePurchaseReturn)
	r.With(s.webhookLog(webhookPurchases, "")).Post("/purchases/{gateway}/notify", s.handlePurchaseNotify)
	r.Get("/payments/checkout/{id}", s.handleCheckoutPage)
	r.Get("/payments/return", s.handlePaymentReturn)
	r.Get("/payments/options", s.handlePaymentOptions)
	r.Post("/payments/fake/pay", s.handleFakePay)
	r.Post("/payments/fake/complete", s.handleFakeComplete)
	r.Get("/reset-password", s.handleResetPasswordPage)
	r.Post("/reset-password", s.handleResetPasswordPage)
	r.Get("/auth/google/login", s.handleGoogleLogin)
	r.Get("/auth/google/callback", s.handleGoogleCallback)
	r.Post("/auth/apple", s.handleAppleAuth)
	r.Post("/auth/google/mobile", s.handleGoogleMobileAuth)
	r.Post("/auth/exchange", s.handleAuthExchange)
	r.Post("/auth/refresh", s.handleRefresh)
	r.Post("/auth/logout", s.handleLogout)

	// Authenticated (any role).
	r.Group(func(r chi.Router) {
		r.Use(s.Authenticated)
		r.Get("/ws/group", s.handleGroupWS)
		r.Get("/me", s.handleMe)
		s.registerMyLegalRoutes(r) // help_legal.go: accept a new Terms version
		r.Put("/me/demo-location", s.handleUpdateDemoLocation)
		r.Delete("/me", s.handleDeleteAccount)
		r.Get("/me/export", s.handleExportData)
		r.Put("/me", s.handleUpdateMe)
		r.Put("/me/privacy", s.handleUpdatePrivacy)
		// Locals onboarding answers and the matching profile (match_profile.go).
		r.Get("/me/match-profile", s.handleGetMatchProfile)
		r.Put("/me/match-profile", s.handlePutMatchProfile)
		// Just-now overrides and the "make it your usual?" banner (override_memory.go).
		r.Post("/me/override-events", s.handlePostOverrideEvents)
		r.Get("/me/override-suggestion", s.handleGetOverrideSuggestion)
		r.Post("/me/override-suggestion/accept", s.handleAcceptOverrideSuggestion)
		r.Post("/me/override-suggestion/decline", s.handleDeclineOverrideSuggestion)
		r.Get("/me/sessions", s.handleGetMySessions)
		r.Delete("/me/sessions/{id}", s.handleDeleteMySession)
		r.Put("/me/contact", s.handleUpdateMyContact)
		r.Put("/me/email", s.handleChangeMyEmail)
		s.registerMyEmailPrefsRoutes(r) // email_preferences.go: GET/PUT /me/email-prefs
		r.Post("/me/email/verification", s.handleResendEmailVerification)
		// Only the vendor portal verifies numbers; keeping travellers (open
		// sign-up) out also keeps them off a paid SMS endpoint.
		r.With(auth.RequireRole(domain.RoleVendor)).Get("/me/phone/check", s.handleMyPhoneCheck)
		r.With(auth.RequireRole(domain.RoleVendor)).Get("/me/phone/verify/channels", s.handlePhoneVerifyChannels)
		r.With(auth.RequireRole(domain.RoleVendor)).Post("/me/phone/verify", s.handlePhoneVerifyStart)
		// Standing WhatsApp opt-in for notifications (codes need none).
		r.Get("/me/whatsapp-consent", s.handleGetWhatsAppConsent)
		r.Put("/me/whatsapp-consent", s.handlePutWhatsAppConsent)
		r.With(auth.RequireRole(domain.RoleVendor)).Post("/me/phone/verify/confirm", s.handlePhoneVerifyConfirm)
		r.Put("/me/notification-prefs", s.handleUpdateNotificationPrefs)
		r.Post("/me/push-token", s.handleRegisterPushToken)
		r.Delete("/me/push-token", s.handleUnregisterPushToken)
		s.registerPushSettingsRoutes(r)     // /me/push-settings (push_delivery.go)
		s.registerTravellerSupportRoutes(r) // /me/support (support_inbox.go)
		r.Get("/me/payment-methods", s.handleListPaymentMethods)
		// Saved cards are tokenised by PayHere; card numbers never reach us.
		r.Post("/me/payment-methods/preapprove", s.handlePreapproveCard)
		r.Delete("/me/payment-methods/{id}", s.handleDeletePaymentMethod)
		r.Post("/me/payment-methods/{id}/default", s.handleSetDefaultPaymentMethod)
		r.Post("/reports", s.handleCreateReport)
		r.Put("/auth/password", s.handleChangePassword)
		r.Post("/auth/session/upgrade", s.handleSessionUpgrade)
		r.Post("/auth/2fa/setup", s.handleTwoFactorSetup)
		r.Post("/auth/2fa/enable", s.handleTwoFactorEnable)
		r.Post("/auth/2fa/disable", s.handleTwoFactorDisable)

		r.Get("/weather", s.handleWeather)
		r.Post("/weather/batch", s.handleWeatherBatch)
		r.Get("/trips", s.handleListTrips)
		r.Post("/trips", s.handleSaveTrip)
		r.Get("/places", s.handlePlaces)
		r.Get("/places/search", s.handleSearchPlaces)
		r.Get("/places/tile", s.handlePlacesTile)
		r.Get("/places/{id}", s.handlePlace)
		r.Get("/places/{id}/reviews", s.handlePlaceReviews)
		r.Get("/places/{id}/photos", s.handlePlacePhotos)
		r.Get("/places/{id}/google-photo", s.handlePlaceGooglePhoto) // live, uncached (google_photos.go)
		r.Get("/places/{id}/google-contact", s.handlePlaceGoogleContact) // live, uncached, on tap (google_contact.go)
		r.Get("/places/{id}/events", s.handlePlaceEvents)
		r.Get("/places/{id}/loyalty", s.handlePlaceLoyalty) // loyalty card (loyalty.go)
		s.registerEventSaveRoutes(r)                        // /events/{id}/save, /me/saved-events (admin_events.go)
		r.Get("/places/{id}/services", s.handlePlaceServices)
		r.Get("/places/{id}/services/{serviceId}/availability", s.handleServiceAvailability)
		r.Get("/experiences", s.handleExperiences)
		r.Post("/offers/{id}/view", s.handleOfferView)
		r.Post("/analytics/events", s.handleIngestPlaceEvents)
		r.Get("/me/purchases/{id}", s.handleMyPurchase)

		// Media uploads (R2) â€” any authenticated role; per-owner authorisation
		// is enforced inside the handlers (see canUploadFor).
		r.Post("/media/presign", s.handleMediaPresign)
		r.Post("/media/confirm", s.handleMediaConfirm)
		r.Delete("/media/{id}", s.handleMediaDelete)
	})

	// Traveller.
	r.Group(func(r chi.Router) {
		r.Use(s.Authenticated, auth.RequireRole(domain.RoleTraveller))
		r.Post("/places/{id}/vibe-checkin", s.handleVibeCheckin)
		r.Post("/places/{id}/reviews", s.handleCreateReview)
		r.Post("/checkins", s.handleCheckin)
		r.Get("/me/quest", s.handleGetQuest)
		r.Post("/claims", s.handleCreateClaim)
		r.Get("/me/claims", s.handleMyClaims)
		r.Get("/me/claims/{id}", s.handleMyClaim)
		r.Post("/me/loyalty/{placeId}/qr", s.handleLoyaltyQR) // personal loyalty QR (loyalty.go)
		r.With(s.requireAppFlag(domain.FlagBookings)).Post("/bookings", s.handleCreateBooking)
		r.Post("/bookings/{id}/cancel", s.handleCancelMyBooking)
		r.Get("/bookings/{id}/status", s.handleBookingStatus)
		r.With(s.requireAppFlag(domain.FlagBookings)).Post("/bookings/{id}/checkout", s.handleBookingCheckout)
		r.With(s.requireAppFlag(domain.FlagBookings)).Post("/bookings/{id}/charge", s.handleBookingCharge)
		r.Get("/bookings/{id}/cancel-preview", s.handleCancelPreview)
		r.Get("/me/bookings", s.handleMyBookings)
		r.Get("/me/trip", s.handleGetTrip)
		r.Put("/me/trip", s.handlePutTrip)
		s.registerTripRoutes(r) // /me/trips (trips.go)
		r.Get("/me/group", s.handleGetGroup)
		r.Put("/me/group", s.handlePutGroup)
		r.Put("/me/location", s.handleUpdateMyLocation)
		r.Get("/travellers/nearby", s.handleNearbyTravellers)
		r.With(s.requireAppFlag(domain.FlagLocalGuide)).Post("/guide/chat", s.handleGuideChat)
		r.With(s.requireAppFlag(domain.FlagVoiceSearch)).Post("/voice-search/turn", s.handleVoiceSearchTurn)
		r.Get("/guide/conversations/latest", s.handleGuideLatestConversation)
		r.Post("/guide/conversations/clear", s.handleGuideClearConversation)
		r.Post("/guide/conversations/summarize", s.handleGuideSummarizeConversation)
		r.Post("/trip/inspiration/extract-places", s.handleExtractPlacesFromLink)
		r.Get("/me/inspirations", s.handleListInspirations)
		r.With(s.requireAppFlag(domain.FlagInspirationBoard)).Post("/me/inspirations", s.handleAddInspiration)
		r.Get("/me/inspirations/{id}", s.handleGetInspiration)
		r.Delete("/me/inspirations/{id}", s.handleDeleteInspiration)
		r.With(s.requireAppFlag(domain.FlagInspirationBoard)).Post("/me/inspirations/{id}/retry", s.handleRetryInspiration)
		r.Get("/search", s.handleSearch)
		r.Post("/content/{id}/purchase", s.handleContentPurchase)
		r.Get("/me/library", s.handleMyLibrary)
		r.Get("/ads", s.handleServeAds)
		r.Post("/ads/events", s.handleAdEvents)
		r.Post("/ads/{id}/hide", s.handleHideAd)
		r.Put("/me/adult-confirmation", s.handleSetAdultConfirmed)
		r.Get("/me/saved-places", s.handleListSavedPlaces)
		r.Post("/me/saved-places", s.handleAddSavedPlace)
		r.Delete("/me/saved-places/{id}", s.handleDeleteSavedPlace)
		r.Get("/me/saved-guides", s.handleListSavedGuides)
		r.Put("/me/saved-guides/{id}", s.handleSaveGuide)
		r.Delete("/me/saved-guides/{id}", s.handleUnsaveGuide)
		// Post-visit feedback card (pending is empty while the flag is off).
		r.Get("/me/visit-feedback/pending", s.handlePendingVisitFeedback)
		r.With(s.requireAppFlag(domain.FlagPostVisitFeedback)).Post("/me/visit-feedback", s.handleAnswerVisitFeedback)
		r.Post("/me/visit-feedback/dismiss", s.handleDismissVisitFeedback)
		s.registerEngineEventRoutes(r) // engine_events.go: POST /me/engine-events
		s.registerTasteRoutes(r)       // taste.go: /me/taste-profile
		s.registerDealUsedRoutes(r)    // deal_used.go: "Did you use this deal?"
	})

	// Vendor (approved vendors only, checked in handlers where relevant).
	r.Group(func(r chi.Router) {
		r.Use(s.Authenticated, auth.RequireRole(domain.RoleVendor))
		// Business Profile writes are gated by requireBusinessProfileAccess
		// inside the handlers themselves (owner, or a manager with an active
		// temporary grant) rather than by role-tier middleware â€” see
		// vendor_grants.go.
		r.Get("/vendor/business", s.handleVendorBusiness)
		r.Get("/vendor/business/phone-check", s.handleVendorPhoneCheck)
		r.Put("/vendor/business", s.handleUpdateVendorBusiness)
		r.Patch("/vendor/business/category", s.handleUpdateVendorCategory)
		r.Patch("/vendor/business/identity", s.handleUpdateVendorIdentity)
		r.Patch("/vendor/business/br-cert-number", s.handleUpdateVendorBRCertNumber)
		r.Get("/vendor/sponsorships", s.handleListSponsorships)
		r.Post("/vendor/sponsorships", s.handleCreateSponsorship)
		r.Put("/vendor/sponsorships/{id}", s.handleUpdateSponsorship)
		r.Delete("/vendor/sponsorships/{id}", s.handleDeleteSponsorship)
		r.Get("/vendor/sponsorship", s.handleGetSponsorship)
		r.Get("/vendor/quest/schedules", s.handleVendorQuestSchedules)
		r.Get("/vendor/quest/completions", s.handleVendorQuestCompletions)
		r.Put("/vendor/sponsorship", s.handlePutSponsorship)
		r.Get("/vendor/menu", s.handleVendorMenu)
		r.Get("/vendor/offers", s.handleVendorOffers)
		r.Get("/vendor/deals-access", s.handleVendorDealsAccess) // free period for deals (deals_free_period.go)
		r.Get("/vendor/loyalty", s.handleVendorLoyalty)          // loyalty card (loyalty.go)
		r.Get("/vendor/events", s.handleVendorListEvents)
		r.Get("/vendor/entitlements", s.handleVendorEntitlements)
		r.Get("/vendor/offers/{id}/claims", s.handleOfferClaims)
		r.Get("/vendor/deal-numbers", s.handleVendorDealNumbers) // deal_numbers.go
		r.Post("/vendor/validate", s.handleValidate)
		r.Get("/vendor/services", s.handleVendorServices)
		r.Get("/vendor/services/{id}/occurrences", s.handleVendorOccurrences)
		r.Get("/vendor/bookings/{id}", s.handleVendorBooking)
		r.Get("/vendor/bookings", s.handleVendorBookings)
		r.Get("/vendor/dashboard", s.handleVendorDashboard)
		r.Get("/vendor/redemptions", s.handleVendorRedemptions)
		r.Get("/vendor/vibe-feedback", s.handleVendorVibeFeedback)
		r.Get("/vendor/notifications", s.handleVendorNotifications)
		r.Post("/vendor/notifications/read", s.handleVendorNotificationsRead)
		r.Get("/vendor/team", s.handleVendorTeam)
		r.Get("/vendor/media", s.handleVendorOwnMedia)
		r.Get("/vendor/profile-grants/mine", s.handleMyVendorProfileGrant)
		r.Post("/vendor/profile-grants/{id}/redeem", s.handleRedeemVendorProfileGrant)
		r.Get("/vendor/support", s.handleVendorSupportList)
		r.Get("/vendor/ads", s.handleVendorAdCampaigns)
		r.Get("/vendor/ads/featuring-me", s.handleVendorAdsFeaturingMe)
		r.Get("/vendor/ads-regions", s.handleAdRegions)
		r.Get("/vendor/ads/{id}", s.handleVendorAdCampaign)
		r.Post("/vendor/support", s.handleVendorSupportCreate)
		// Vendor modes and place facts (vendor_modes.go). Writes are gated
		// like Business Profile writes inside the handlers.
		r.Get("/vendor/modes", s.handleVendorModes)
		r.Post("/vendor/modes", s.handleCreateVendorMode)
		r.Put("/vendor/modes/order", s.handleReorderVendorModes)
		r.Post("/vendor/modes/submit", s.handleSubmitVendorModes)
		r.Put("/vendor/modes/{id}", s.handleUpdateVendorMode)
		r.Delete("/vendor/modes/{id}", s.handleDeleteVendorMode)
		r.Put("/vendor/place-facts", s.handlePutVendorPlaceFacts)

		// Offers/menu mutations, growth, and reports â€” staff has zero
		// access (scan/validate only per the account page's own copy).
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireVendorManagerOrAbove)
			r.Put("/vendor/menu", s.handleUpdateVendorMenu)
			r.Post("/vendor/offers", s.handleCreateOffer)
			r.Put("/vendor/offers/{id}", s.handleUpdateOffer)
			r.Patch("/vendor/offers/{id}/status", s.handleOfferStatus)
			r.Delete("/vendor/offers/{id}", s.handleDeleteOffer)
			r.Put("/vendor/loyalty", s.handlePutVendorLoyalty)
			r.Post("/vendor/events", s.handleVendorCreateEvent)
			r.Put("/vendor/events/{id}", s.handleVendorUpdateEvent)
			r.Delete("/vendor/events/{id}", s.handleVendorDeleteEvent)
			r.Post("/vendor/services", s.handleCreateService)
			r.Put("/vendor/services/{id}", s.handleUpdateService)
			r.Delete("/vendor/services/{id}", s.handleDeleteService)
			r.Post("/vendor/services/{id}/occurrences", s.handleCreateOccurrence)
			r.Put("/vendor/occurrences/{id}", s.handleUpdateOccurrence)
			r.Post("/vendor/occurrences/{id}/cancel", s.handleCancelOccurrence)
			r.Post("/vendor/bookings/{id}/cancel", s.handleVendorCancelBooking)
			r.Patch("/vendor/bookings/{id}/status", s.handleSetBookingStatus)
			r.Get("/vendor/earnings", s.handleVendorEarnings)
			r.Get("/vendor/statement", s.handleVendorStatement)
			r.Get("/vendor/monthly-statement", s.handleVendorMonthlyStatement) // vendor_statement.go
			r.Get("/vendor/payout-account", s.handleGetPayoutAccount)
			r.Get("/vendor/growth", s.handleVendorGrowth)
			r.Post("/vendor/growth/flash-sale", s.handleVendorFlashSale)
			r.Get("/vendor/reports", s.handleVendorReports)
			r.Get("/vendor/deal-report", s.handleVendorDealReport) // deal_report.go
			r.Get("/vendor/insights/search-trends", s.handleVendorSearchTrends)
			r.Get("/vendor/insights/passers-by", s.handleVendorPassersBy) // passers_by.go
			r.Get("/vendor/performance", s.handleVendorPerformance)
			r.Get("/vendor/promotions", s.handleVendorPromotions)
			r.Post("/vendor/ads", s.handleVendorCreateAdCampaign)
			r.Get("/vendor/ads-venues/search", s.handleVendorAdVenueSearch)
			r.Put("/vendor/ads/{id}", s.handleVendorUpdateAdCampaign)
			r.Delete("/vendor/ads/{id}", s.handleVendorDeleteAdCampaign)
			r.Post("/vendor/ads/{id}/creatives", s.handleVendorAddAdCreative)
			r.Delete("/vendor/ads/{id}/creatives/{creativeId}", s.handleVendorDeleteAdCreative)
			r.Put("/vendor/ads/{id}/venues", s.handleVendorSetAdVenues)
			r.Post("/vendor/ads/{id}/submit", s.handleVendorSubmitAdCampaign)
			r.Post("/vendor/ads/{id}/pause", s.handleVendorPauseAdCampaign)
			r.Post("/vendor/ads/{id}/opt-out", s.handleVendorAdOptOut)
			// Answering a holiday-closure prompt is a lighter action than a
			// full Business Profile edit, so it's gated here (owner+manager,
			// no PIN grant needed) rather than by requireBusinessProfileAccess.
			r.Get("/vendor/holidays/upcoming", s.handleUpcomingVendorHolidays)
			r.Post("/vendor/holidays/decision", s.handleVendorHolidayDecision)
		})

		// Team management â€” the account's own owner only, not invited staff
		// or managers.
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireVendorOwner)
			r.Get("/vendor/billing", s.handleVendorBilling)
			r.Post("/vendor/billing/checkout", s.handleVendorCheckout)
			r.Post("/vendor/billing/cancel", s.handleVendorCancel)
			r.Post("/vendor/ads/{id}/checkout", s.handleVendorAdCheckout)
			r.Post("/vendor/ads/{id}/use-credit", s.handleVendorAdUseCredit)
			r.Post("/vendor/promotions/boost", s.handleVendorBoost)
			r.Post("/vendor/team/invite", s.handleCreateVendorInvite)
			r.Put("/vendor/payout-account", s.handlePutPayoutAccount)
			r.Delete("/vendor/team/members/{userId}", s.handleRemoveVendorTeamMember)
			r.Delete("/vendor/team/invites/{id}", s.handleRevokeVendorInvite)
			r.Post("/vendor/profile-grants", s.handleCreateVendorProfileGrant)
			r.Get("/vendor/profile-grants", s.handleListVendorProfileGrants)
			r.Delete("/vendor/profile-grants/{id}", s.handleRevokeVendorProfileGrant)
		})
	})

	// Writing travel content in the Command Center: admins, and any account
	// an admin made a publisher. Publishers only reach their own posts.
	r.Group(func(r chi.Router) {
		r.Use(s.Authenticated, s.RequirePublisher)
		r.Get("/studio/content", s.handleStudioContentList)
		r.Post("/studio/content", s.handleStudioContentCreate)
		r.Get("/studio/content/{id}", s.handleStudioContentGet)
		r.Put("/studio/content/{id}", s.handleStudioContentUpdate)
		r.Delete("/studio/content/{id}", s.handleStudioContentDelete)
		r.Post("/studio/content/{id}/submit", s.handleStudioContentSubmit)
		r.Put("/studio/content/{id}/transcript", s.handleStudioTranscriptSave)
		r.Post("/studio/content/{id}/transcript/retry", s.handleStudioTranscriptRetry)
		r.Get("/studio/regions", s.handleStudioRegions)
		r.Get("/studio/places", s.handleStudioPlaces)
	})

	// Admin. Each route that reads or changes something sensitive names the
	// catalogue permission(s) it needs (see MasterCommandCenterFeatures); the
	// rest (dashboard, search, notifications, category list) are open to any
	// admin. TestAdminRoutesNamePermissions keeps new routes from slipping by.
	r.Group(func(r chi.Router) {
		r.Use(s.Authenticated, auth.RequireRole(domain.RoleAdmin), s.RequireAdminTwoFactor, s.auditAdminWrites)
		r.Get("/admin/kpis", s.handleAdminKPIs)
		r.Get("/admin/analytics", s.handleAdminAnalytics)
		s.registerAdminDestinationRoutes(r)
		r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings", s.handleAdminGetSettings)
		r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings/phone-codes", s.handleAdminPhoneCodeSettings)
		r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings/messaging", s.handleAdminMessagingSettings)
		r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings/matching", s.handleAdminMatchSettings)
		s.registerTasteAdminRoutes(r)     // taste.go: taste settings, traveller types and heat maps
		s.registerPassersByAdminRoutes(r) // passers_by.go: vendor passer-by counts and settings
		s.registerAdminTripRoutes(r)
		s.registerRankingAdminRoutes(r)       // unified ranking switch (ranking_unified.go)
		s.registerSponsoredSlotAdminRoutes(r) // sponsored slot size, position and floor (sponsored_slot.go)
		s.registerDealsSettingsRoutes(r)      // free period for deals (deals_free_period.go)
		s.registerServiceAdminRoutes(r)       // admin_services.go: experiences oversight and takedown
		s.registerTripPlanAdminRoutes(r)      // trip_plan.go: visitor matching settings
		r.With(s.RequireAdminPermission("settings.view")).Get("/admin/settings/analytics", s.handleAdminAnalyticsSettings)
		r.With(s.RequireAdminPermission("settings.manage_limits")).Put("/admin/settings", s.handleAdminPutSettings)
		r.With(s.RequireAdminPermission("settings.manage_limits")).Put("/admin/settings/analytics", s.handleAdminPutAnalyticsSettings)
		r.With(s.RequireAdminPermission("app_config.view")).Get("/admin/app-config", s.handleAdminGetAppConfig)
		r.With(s.RequireAdminPermission("app_config.manage")).Put("/admin/app-config", s.handleAdminPutAppConfig)
		r.With(s.RequireAdminPermission(PermJobsView)).Get("/admin/system/outbox", s.handleAdminOutbox)
		r.With(s.RequireAdminPermission(PermJobsManage)).Post("/admin/system/outbox/requeue", s.handleAdminOutboxRequeue)
		r.With(s.RequireAdminPermission(PermJobsView)).Get("/admin/system/jobs", s.handleAdminJobs)
		r.With(s.RequireAdminPermission(PermJobsManage)).Post("/admin/system/jobs/{id}/retry", s.handleAdminRetryJob)
		r.With(s.RequireAdminPermission(PermJobsManage)).Post("/admin/system/scheduled/{task}/run", s.handleAdminRunTask)
		s.registerJobSettingsAdminRoutes(r) // job_settings.go: pause/resume, interval
		s.registerProcessingQueueRoutes(r)  // processing_queues.go: thumbnails, BR cert, transcripts
		s.registerRetentionAdminRoutes(r)   // data_retention.go: keep periods, storage orphan report
		s.registerReelQueueAdminRoutes(r)   // reel_queue.go: reel extraction queue, cookie check, daily limit
		s.registerOpsAlertAdminRoutes(r)    // ops_alerts.go: internal alert switches, test alert
		s.registerSMSHealthAdminRoutes(r)   // sms_health.go: SMS/WhatsApp send log
		r.Get("/admin/search", s.handleAdminSearch)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors", s.handleAdminVendors)
		r.With(s.RequireAdminPermission("queue.approve")).Post("/admin/vendors/{id}/approve", s.vendorStatusHandler(domain.VendorApproved, "vendor.approve"))
		r.With(s.RequireAdminPermission("queue.reject")).Post("/admin/vendors/{id}/reject", s.vendorStatusHandler(domain.VendorRejected, "vendor.reject"))
		r.With(s.RequireAdminPermission("queue.request_edits")).Post("/admin/vendors/{id}/request-edits", s.vendorStatusHandler(domain.VendorEdits, "vendor.request_edits"))
		r.With(s.RequireAdminPermission("vendors.suspend")).Post("/admin/vendors/{id}/suspend", s.vendorStatusHandler(domain.VendorSuspended, "vendor.suspend"))
		r.With(s.RequireAdminPermission("vendors.suspend")).Post("/admin/vendors/{id}/reinstate", s.vendorStatusHandler(domain.VendorApproved, "vendor.reinstate"))
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/summary", s.handleAdminVendorSummary)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view", "geo.view_heat")).Get("/admin/vendors/map", s.handleAdminVendorsMap)
		r.With(s.RequireAdminPermission("vendors.view", "vendors.moderate_reviews")).Get("/admin/vendors/{id}/reviews", s.handleAdminVendorReviews)
		r.With(s.RequireAdminPermission("vendors.moderate_reviews")).Delete("/admin/reviews/{id}", s.handleAdminDeleteReview)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/stats", s.handleAdminVendorStats)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/offers", s.handleAdminVendorOffers)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/deals-access", s.handleAdminVendorDealsAccess)
		r.With(s.RequireAdminPermission("vendors.view")).Get("/admin/offers", s.handleAdminOffers)
		r.With(s.RequireAdminPermission("vendors.view")).Get("/admin/deal-numbers", s.handleAdminDealNumbers)
		r.With(s.RequireAdminPermission("vendors.takedown")).Post("/admin/offers/{id}/takedown", s.handleAdminOfferTakedown)
		r.With(s.RequireAdminPermission("vendors.view", "vendors.void_claims")).Get("/admin/vendors/{id}/redemptions", s.handleAdminVendorRedemptions)
		r.With(s.RequireAdminPermission("vendors.void_claims")).Post("/admin/claims/{id}/void", s.handleAdminVoidClaim)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view", "vendor_logins")).Get("/admin/vendors/{id}/team", s.handleAdminVendorTeam)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/audit", s.handleAdminVendorAudit)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/modes", s.handleAdminVendorModes)
		r.With(s.RequireAdminPermission("vendors.edit")).Put("/admin/vendors/{id}/modes", s.handleAdminPutVendorModes)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/vibe", s.handleAdminVendorVibe)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/feedback", s.handleAdminVendorFeedback)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/media", s.handleVendorMedia)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view", PermFieldVerify)).Get("/admin/vendors/{id}/field-verification", s.handleAdminFieldCheck)
		r.With(s.RequireAdminPermission(PermFieldVerify)).Patch("/admin/vendors/{id}/field-verification", s.handleAdminUpdateFieldCheck)
		r.With(s.RequireAdminPermission(PermFieldVerify)).Post("/admin/vendors/{id}/field-verification/complete", s.handleAdminCompleteFieldCheck)
		r.With(s.RequireAdminPermission(PermFieldVerify)).Post("/admin/vendors/{id}/field-verification/reopen", s.handleAdminReopenFieldCheck)
		r.With(s.RequireAdminPermission("vendors.edit")).Patch("/admin/vendors/{id}", s.handleAdminVendorEdit)
		// Vendor tiers (vendor_tiers.go): the tier sets price and limits.
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendor-tiers", s.handleAdminVendorTiers)
		r.With(s.RequireAdminPermission("vendors.view", "queue.view")).Get("/admin/vendors/{id}/tier-history", s.handleAdminVendorTierHistory)
		r.With(s.RequireAdminPermission("vendors.edit")).Put("/admin/vendors/{id}/tier", s.handleAdminSetVendorTier)
		r.With(s.RequireAdminPermission("vendors.edit")).Post("/admin/vendors/tier", s.handleAdminBulkVendorTier)
		r.With(s.RequireAdminPermission("vendors.takedown")).Post("/admin/vendors/{id}/takedown", s.handleAdminVendorTakedown)
		r.With(s.RequireAdminPermission("spots.view")).Get("/admin/places", s.handleAdminPlaces)
		r.With(s.RequireAdminPermission("spots.view")).Get("/admin/places/{id}", s.handleAdminPlace)
		r.With(s.RequireAdminPermission("spots.view")).Get("/admin/places/{id}/performance", s.handleAdminPlacePerformance)
		r.With(s.RequireAdminPermission("spots.edit")).Post("/admin/places", s.handleAdminCreatePlace)
		r.With(s.RequireAdminPermission("spots.edit")).Patch("/admin/places/{id}", s.handleAdminEditPlace)
		r.With(s.RequireAdminPermission("spots.hide")).Post("/admin/places/{id}/hide", s.handleAdminSetPlaceHidden(true))
		r.With(s.RequireAdminPermission("spots.hide")).Post("/admin/places/{id}/show", s.handleAdminSetPlaceHidden(false))
		r.With(s.RequireAdminPermission("spots.merge")).Post("/admin/places/{id}/merge", s.handleAdminMergePlace)
		s.registerAttractionImportRoutes(r)
		s.registerAdminHelpLegalRoutes(r) // help_legal.go: FAQ and legal editor
		r.With(s.RequireAdminPermission("geo.view_heat")).Get("/admin/geo/heat", s.handleAdminGeoHeat)
		r.With(s.RequireAdminPermission("geo.view_heat", "geo.filter")).Get("/admin/geo/filters", s.handleAdminGeoFilters)
		r.With(s.RequireAdminPermission("geo.view_heat", "geo.filter")).Get("/admin/geo/area", s.handleAdminGeoArea)
		r.With(s.RequireAdminPermission("subscriptions.view")).Get("/admin/subscriptions", s.handleAdminSubscriptions)
		r.With(s.RequireAdminPermission("subscriptions.upgrade")).Post("/admin/subscriptions/{id}/grant", s.handleAdminGrantPlan)
		r.With(s.RequireAdminPermission("packages.view")).Get("/admin/packages", s.handleAdminGetPackages)
		r.With(s.RequireAdminPermission("packages.manage")).Put("/admin/packages", s.handleAdminSavePackages)
		r.Get("/admin/content/review-count", s.handleAdminContentReviewCount)
		r.With(s.RequireAdminPermission("content.publish")).Post("/admin/content/{id}/publish", s.handleAdminContentPublish)
		r.With(s.RequireAdminPermission("content.publish")).Post("/admin/content/{id}/reject", s.handleAdminContentReject)
		r.With(s.RequireAdminPermission("content.unpublish")).Post("/admin/content/{id}/unpublish", s.handleAdminContentUnpublish)
		r.With(s.RequireAdminPermission("content.view")).Get("/admin/events", s.handleAdminListEvents)
		r.With(s.RequireAdminPermission("content.publish")).Post("/admin/events", s.handleAdminCreateEvent)
		r.With(s.RequireAdminPermission("content.publish")).Post("/admin/events/{id}/status", s.handleAdminSetEventStatus)
		s.registerAdminEventEditRoutes(r) // PUT/DELETE /admin/events/{id} (admin_events.go)
		r.With(s.RequireAdminPermission("content.publish")).Put("/admin/content/{id}/pricing", s.handleAdminContentPricing)
		r.With(s.RequireAdminPermission("content.view")).Get("/admin/content/{id}/variants", s.handleAdminContentVariants)
		r.With(s.RequireAdminPermission("content.manage_transcripts")).Put("/admin/content/{id}/variants", s.handleAdminUpsertAudioVariant)
		r.With(s.RequireAdminPermission("content.manage_transcripts")).Post("/admin/content/{id}/tts", s.handleAdminContentGenerateTTS)
		r.With(s.RequireAdminPermission("content.manage_transcripts")).Post("/admin/content/{id}/variants/{variantId}/review", s.handleAdminReviewAudioVariant)
		r.With(s.RequireAdminPermission("vendors.moderate_reviews", "content.unpublish")).Get("/admin/reports", s.handleAdminReports)
		r.With(s.RequireAdminPermission("vendors.moderate_reviews", "content.unpublish")).Post("/admin/reports/{id}/action", s.handleAdminReportAction)
		s.registerSupportInboxAdminRoutes(r) // shared Support inbox (support_inbox.go)
		r.Get("/admin/growth", s.handleAdminGrowth)
		s.registerInvestorMetricsRoutes(r) // investor_metrics.go: Metrics page (metrics.view)
		// Dashboard "Needs attention" tiles; filtered by the caller's permissions.
		r.Get("/admin/ops/attention", s.handleAdminOpsAttention)
		r.Get("/admin/notifications", s.handleAdminNotifications)
		r.Post("/admin/notifications/read", s.handleAdminNotificationsRead)
		// Push composer: write, test, send now or schedule (push_campaigns.go).
		r.With(s.RequireAdminPermission("push.view")).Get("/admin/push/campaigns", s.handleAdminPushCampaigns)
		r.With(s.RequireAdminPermission("push.view")).Post("/admin/push/audience", s.handleAdminPushAudience)
		r.With(s.RequireAdminPermission("push.send")).Post("/admin/push/campaigns", s.handleAdminCreatePushCampaign)
		r.With(s.RequireAdminPermission("push.send")).Put("/admin/push/campaigns/{id}", s.handleAdminUpdatePushCampaign)
		r.With(s.RequireAdminPermission("push.send")).Post("/admin/push/campaigns/{id}/test", s.handleAdminTestPushCampaign)
		r.With(s.RequireAdminPermission("push.send")).Post("/admin/push/campaigns/{id}/send", s.handleAdminSendPushCampaign)
		r.With(s.RequireAdminPermission("push.send")).Post("/admin/push/campaigns/{id}/schedule", s.handleAdminSchedulePushCampaign)
		r.With(s.RequireAdminPermission("push.send")).Post("/admin/push/campaigns/{id}/cancel", s.handleAdminCancelPushCampaign)
		s.registerPushLogAdminRoutes(r) // delivery log, devices, test push (admin_push_log.go)
		r.With(s.RequireAdminPermission("access_grants.view")).Get("/admin/vendor-grants", s.handleAdminVendorGrants)
		r.With(s.RequireAdminPermission("access_grants.manage")).Post("/admin/vendor-grants/{id}/extend", s.handleExtendVendorGrant)
		r.With(s.RequireAdminPermission("access_grants.manage")).Post("/admin/vendor-grants/{id}/revoke", s.handleRevokeVendorGrantAdmin)
		r.With(s.RequireAdminPermission("local_guide.view_chats")).Get("/admin/local-guide/stats", s.handleAdminGuideStats)
		r.With(s.RequireAdminPermission("local_guide.configure_limits")).Put("/admin/local-guide/rate-limit", s.handleAdminPutGuideRateLimit)
		r.With(s.RequireAdminPermission("local_guide.view_chats")).Get("/admin/local-guide/users", s.handleAdminGuideUsers)
		r.With(s.RequireAdminPermission("local_guide.view_chats")).Get("/admin/local-guide/users/{id}/messages", s.handleAdminGuideUserMessages)
		r.With(s.RequireAdminPermission("local_guide.system_health", "local_guide.view_chats")).Get("/admin/local-guide/errors", s.handleAdminGuideErrors)
		r.With(s.RequireAdminPermission("local_guide.configure_limits")).Put("/admin/local-guide/quota", s.handleAdminPutAIQuota)
		r.With(s.RequireAdminPermission("local_guide.configure_limits")).Put("/admin/local-guide/web-search", s.handleAdminPutGuideWebSearch)
		r.With(s.RequireAdminPermission("local_guide.system_health")).Post("/admin/local-guide/health", s.handleAdminGuideHealth)
		r.With(s.RequireAdminPermission("system.health")).Get("/admin/system/health", s.handleAdminSystemHealth)
		r.With(s.RequireAdminPermission("local_guide.system_health")).Post("/admin/local-guide/reembed", s.handleAdminGuideReembed)

		// Ads
		r.With(s.RequireAdminPermission(PermAdsView)).Get("/admin/ads", s.handleAdminAdCampaigns)
		r.With(s.RequireAdminPermission(PermAdsView)).Get("/admin/ads/pricing", s.handleAdminGetAdPricing)
		r.With(s.RequireAdminPermission(PermAdsManage)).Put("/admin/ads/pricing", s.handleAdminSaveAdPricing)
		r.With(s.RequireAdminPermission(PermAdsView)).Get("/admin/ads/{id}", s.handleAdminAdCampaign)
		r.With(s.RequireAdminPermission(PermAdsManage)).Post("/admin/ads", s.handleAdminCreateAdCampaign)
		r.With(s.RequireAdminPermission(PermAdsManage)).Put("/admin/ads/{id}", s.handleAdminUpdateAdCampaign)
		r.With(s.RequireAdminPermission(PermAdsManage)).Post("/admin/ads/{id}/creatives", s.handleAdminAddAdCreative)
		r.With(s.RequireAdminPermission(PermAdsManage)).Delete("/admin/ads/{id}/creatives/{creativeId}", s.handleAdminDeleteAdCreative)
		r.With(s.RequireAdminPermission(PermAdsManage)).Put("/admin/ads/{id}/venues", s.handleAdminSetAdVenues)
		r.With(s.RequireAdminPermission(PermAdsManage)).Get("/admin/ads-venues/search", s.handleVendorAdVenueSearch)
		r.With(s.RequireAdminPermission(PermAdsView)).Get("/admin/ads-regions", s.handleAdRegions)
		r.With(s.RequireAdminPermission(PermAdsReview)).Post("/admin/ads/{id}/approve", s.handleAdminApproveAdCampaign)
		r.With(s.RequireAdminPermission(PermAdsReview)).Post("/admin/ads/{id}/reject", s.handleAdminRejectAdCampaign)
		r.With(s.RequireAdminPermission(PermAdsManage)).Post("/admin/ads/{id}/pause", s.handleAdminPauseAdCampaign)
		r.With(s.RequireAdminPermission(PermAdsManage)).Post("/admin/ads/{id}/end", s.handleAdminEndAdCampaign)

		// Quests
		r.With(s.RequireAdminPermission("quests.view")).Get("/admin/quests/sponsorships", s.handleAdminListSponsorships)
		r.With(s.RequireAdminPermission("quests.view")).Get("/admin/quests/sponsorships/pending", s.handleAdminListPendingSponsorships)
		r.With(s.RequireAdminPermission("quests.view")).Get("/admin/quests/sponsorships/approved", s.handleAdminListApprovedSponsorships)
		r.With(s.RequireAdminPermission("quests.manage_sponsorships")).Post("/admin/quests/sponsorships/{vendor_id}/status", s.handleAdminUpdateSponsorshipStatus)
		r.With(s.RequireAdminPermission("quests.view")).Get("/admin/quests/schedules", s.handleAdminListQuestSchedules)
		r.With(s.RequireAdminPermission("quests.schedule")).Post("/admin/quests/schedules", s.handleAdminSetQuestSchedule)
		r.With(s.RequireAdminPermission("quests.schedule")).Delete("/admin/quests/schedules/{date}", s.handleAdminDeleteQuestSchedule)
		r.With(s.RequireAdminPermission("quests.view")).Get("/admin/quests/completions", s.handleAdminQuestCompletions)
		r.With(s.RequireAdminPermission("users.view")).Get("/admin/users", s.handleAdminUsers)
		r.With(s.RequireAdminPermission("users.view")).Get("/admin/users/{id}", s.handleAdminUserDetail)
		r.With(s.RequireAdminPermission("users.revoke_sessions")).Post("/admin/users/{id}/revoke-sessions", s.handleAdminRevokeUserSessions)
		r.With(s.RequireAdminPermission("users.suspend")).Post("/admin/users/{id}/suspend", s.handleAdminSuspendUser)
		r.With(s.RequireAdminPermission("users.suspend")).Post("/admin/users/{id}/ban", s.handleAdminBanUser)
		r.With(s.RequireAdminPermission("users.suspend")).Post("/admin/users/{id}/reinstate", s.handleAdminReinstateUser)
		r.With(s.RequireAdminPermission("users.suspend")).Post("/admin/users/{id}/content-visibility", s.handleAdminSetUserContentHidden)
		r.With(s.RequireAdminPermission("users.manage_publisher")).Put("/admin/users/{id}/publisher", s.handleAdminSetUserPublisher)
		r.With(s.RequireAdminPermission("users.demo_privilege")).Put("/admin/users/{id}/demo-privilege", s.handleAdminSetUserDemoPrivilege)

		// Categories
		// The category list also fills the pickers on the users, spots and geo
		// pages, so their permissions can read it too.
		r.With(s.RequireAdminPermission("categories.view", "categories.manage", "users", "spots", "geo")).Get("/admin/categories", s.handleAdminCategories)
		r.With(s.RequireAdminPermission("categories.manage")).Post("/admin/categories", s.handleAdminCreateCategory)
		r.With(s.RequireAdminPermission("categories.manage")).Put("/admin/categories/{id}", s.handleAdminUpdateCategory)
		r.With(s.RequireAdminPermission("categories.manage")).Delete("/admin/categories/{id}", s.handleAdminDeleteCategory)
		s.registerAdminCategorySegmentRoutes(r) // category segments (category_taxonomy.go)

		// Sign-up options: onboarding travel styles and interests.
		r.With(s.RequireAdminPermission(PermSignupOptionsView, PermSignupOptionsManage)).Get("/admin/signup-options", s.handleAdminSignupOptions)
		r.With(s.RequireAdminPermission(PermSignupOptionsManage)).Post("/admin/signup-options", s.handleAdminCreateSignupOption)
		r.With(s.RequireAdminPermission(PermSignupOptionsManage)).Put("/admin/signup-options/{kind}/order", s.handleAdminReorderSignupOptions)
		r.With(s.RequireAdminPermission(PermSignupOptionsManage)).Put("/admin/signup-options/{kind}/{slug}", s.handleAdminUpdateSignupOption)
		r.With(s.RequireAdminPermission(PermSignupOptionsManage)).Post("/admin/signup-options/{kind}/{slug}/archive", s.handleAdminArchiveSignupOption)
		r.With(s.RequireAdminPermission(PermSignupOptionsManage)).Post("/admin/signup-options/{kind}/{slug}/restore", s.handleAdminRestoreSignupOption)
		s.registerAdminTaxonomyListRoutes(r) // vibe tags and U7 interest chips (taxonomy_lists.go)
		s.registerAdminDiscoveryRoutes(r)    // discovery merchandising (discovery.go)
		s.registerAdminCoreTagRoutes(r)      // Core Engine tags: synonyms, merge, usage (core_tags.go)

		// Command Center User Access Controls
		r.Get("/admin/access-control/catalog", s.handleAdminAccessControlCatalog)
		r.With(s.RequireAdminPermission("access_control.view")).Get("/admin/access-control/admins", s.handleAdminAccessControlAdmins)
		r.With(s.RequireAdminPermission("access_control.view")).Get("/admin/access-control/groups", s.handleAdminAccessControlGroups)

		// Cross-admin history of destructive actions. Super-admins always pass;
		// before/after metadata needs audit_log.inspect (see handleAdminAuditLog).
		r.With(s.RequireAdminPermission(PermAuditLogView)).Get("/admin/audit-log", s.handleAdminAuditLog)

		// Account surgery: change traveller <-> vendor, or delete a user (see
		// admin_superadmin.go). Super-admins always pass; others need the grant.
		// The handlers refuse admin accounts as targets either way.
		r.With(s.RequireAdminPermission(PermUsersChangeRole)).Post("/admin/users/{id}/role", s.handleAdminChangeUserRole)
		r.With(s.RequireAdminPermission(PermUsersDelete)).Post("/admin/users/{id}/delete", s.handleAdminDeleteUser)

		r.Group(func(r chi.Router) {
			r.Use(s.RequireSuperAdmin)
			// Changing who can do what stays with super-admins: a delegate
			// could otherwise grant themselves everything.
			r.Put("/admin/users/{id}/permissions", s.handleAdminSetUserPermissions)
			r.Post("/admin/access-control/groups", s.handleAdminAccessControlCreateGroup)
			r.Put("/admin/access-control/groups/{id}", s.handleAdminAccessControlUpdateGroup)
			r.Delete("/admin/access-control/groups/{id}", s.handleAdminAccessControlDeleteGroup)
			r.Post("/admin/access-control/users", s.handleAdminAccessControlAddUser)
			r.Put("/admin/access-control/users/{id}/group", s.handleAdminAccessControlSetUserGroup)
			r.Put("/admin/access-control/users/{id}", s.handleAdminAccessControlUpdate)
			r.Post("/admin/access-control/users/{id}/reset-2fa", s.handleAdminResetTwoFactor)
			// Deleting a business outright (see admin_superadmin.go).
			r.Post("/admin/vendors/{id}/delete", s.handleAdminDeleteVendor)
			// Daily limits on paid phone-verification codes.
			r.Put("/admin/settings/phone-codes", s.handleAdminPutPhoneCodeLimits)
			// WhatsApp on/off, which messages go by WhatsApp, and templates.
			r.Put("/admin/settings/messaging", s.handleAdminPutMessagingSettings)
			// Matching weights, search radius and the other tuning numbers.
			r.Put("/admin/settings/matching", s.handleAdminPutMatchSettings)
		})

		// Bookings and money. Super-admins always pass; other admins need the
		// matching permission from a super-admin.
		r.Group(func(r chi.Router) {
			r.Use(s.RequireAdminPermission(PermBookingsView))
			r.Get("/admin/bookings", s.handleAdminBookings)
			r.Get("/admin/bookings/{id}", s.handleAdminBooking)
			r.Get("/admin/vendors/{id}/bookings", s.handleAdminBookings)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.RequireAdminPermission(PermBookingsManage))
			r.Post("/admin/bookings/{id}/cancel", s.handleAdminCancelBooking)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.RequireAdminPermission(PermFinanceView))
			r.Get("/admin/finance/summary", s.handleAdminFinanceSummary)
			r.Get("/admin/ledger", s.handleAdminLedger)
			r.Get("/admin/refunds", s.handleAdminRefunds)
			r.Get("/admin/payouts", s.handleAdminPayouts)
			r.Get("/admin/payout-runs", s.handleAdminPayoutRuns)
			r.Get("/admin/payouts/{id}", s.handleAdminPayout)
			r.Get("/admin/commission-rules", s.handleAdminCommissionRules)
			r.Get("/admin/finance/fx-rates", s.handleAdminFxRates)
			r.Get("/admin/finance/payment-issues", s.handleAdminPaymentIssues)
			r.Get("/admin/finance/reconciliation", s.handleAdminPaymentRecon)
			r.Get("/admin/finance/webhook-rejections", s.handleAdminWebhookRejections)
		})
		s.registerWebhookLogRoutes(r) // webhook_log.go: Finance > Webhook log and replay
		r.Group(func(r chi.Router) {
			r.Use(s.RequireAdminPermission(PermFinancePayouts))
			r.Post("/admin/payouts/run", s.handleAdminRunPayouts)
			r.Get("/admin/payouts-export.csv", s.handleAdminPayoutsExport)
			r.Post("/admin/payouts/{id}/{action}", s.handleAdminPayoutAction)
			r.Post("/admin/refunds/{id}/mark-done", s.handleAdminRefundDone)
			r.Post("/admin/refunds/{id}/retry", s.handleAdminRetryRefund)
			r.Post("/admin/finance/reconciliation/{id}/{action}", s.handleAdminPaymentReconAction)
			r.Post("/admin/ledger/adjustments", s.handleAdminLedgerAdjustment)
			r.Get("/admin/vendors/{id}/payout-account", s.handleAdminPayoutAccount)
			r.Post("/admin/vendors/{id}/payout-account/verify", s.handleAdminVerifyPayoutAccount)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.RequireAdminPermission(PermCommissionManage))
			r.Post("/admin/commission-rules", s.handleAdminCreateCommissionRule)
			r.Delete("/admin/commission-rules/{id}", s.handleAdminDeleteCommissionRule)
			r.Put("/admin/finance/fx-rates", s.handleAdminSetFxRate)
		})

		// Email log and suppression list (admin_email.go).
		r.Group(func(r chi.Router) {
			r.Use(s.RequireAdminPermission(PermEmailView, PermEmailManage))
			r.Get("/admin/emails", s.handleAdminEmails)
			r.Get("/admin/emails/catalog", s.handleAdminEmailCatalog)
			r.Get("/admin/emails/export.csv", s.handleAdminEmailExport)
			r.Get("/admin/emails/{id}", s.handleAdminEmail)
			r.Get("/admin/email-suppressions", s.handleAdminEmailSuppressions)
		})
		r.Group(func(r chi.Router) {
			r.Use(s.RequireAdminPermission(PermEmailManage))
			r.Post("/admin/emails/{id}/resend", s.handleAdminEmailResend)
			r.Post("/admin/email-suppressions", s.handleAdminAddEmailSuppression)
			r.Post("/admin/email-suppressions/remove", s.handleAdminRemoveEmailSuppression)
		})
		s.mountEmailTemplateRoutes(r) // admin_email_templates.go
		// Email automation switches and timings (email_automation.go).
		s.registerEmailAutomationRoutes(r)
		s.registerGrowthTipsRoutes(r)     // growth_tips_broadcast.go: growth tips emails to vendors
		s.registerLeadsAdminRoutes(r)     // admin_leads.go: website contact messages and newsletter subscribers
		s.registerEmailHealthRoutes(r)    // email_health.go: Emails > Health
		s.registerBroadcastAdminRoutes(r) // email_broadcasts.go: broadcast composer

		// Handing a business account over to its real owner. Super-admins
		// can always; other admins only once a super-admin grants it.
		r.Group(func(r chi.Router) {
			r.Use(s.RequireAdminPermission(PermVendorLogins))
			r.Post("/admin/vendors/{id}/members/{userId}/login", s.handleAdminVendorMemberLogin)
		})
	})

	return r
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.Pool.Ping(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "database connection failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// youtubeClient is nil without a key, so YouTube links skip the API.
func youtubeClient(key string) *youtube.Client {
	if key == "" {
		return nil
	}
	return youtube.New(key)
}

// newGeminiClient is the Gemini client for cfg, on GEMINI_API_BASE_URL when
// that is set (a stand-in in tests).
func newGeminiClient(cfg config.Config) *gemini.Client {
	c := gemini.NewClient(cfg.GeminiAPIKey, cfg.GeminiChatModel, cfg.GeminiEmbedModel)
	c.BaseURL = cfg.GeminiAPIBaseURL
	return c
}
