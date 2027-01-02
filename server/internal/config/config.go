// Package config loads server settings from environment variables
// (optionally from a .env file next to the working directory).
package config

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"log"
	"math"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Port              string
	DatabaseURL       string
	JWTSecret         string
	CORSOrigins       []string
	TOTPEncryptionKey []byte // 32 raw bytes, decoded from TOTP_ENCRYPTION_KEY (base64)

	// Mail and Google OAuth are optional — unset means the mailer logs
	// instead of sending, and the Google endpoints report themselves as
	// unconfigured rather than failing startup. Neither requires a paid
	// account: any SMTP relay works for mail, and Google Cloud OAuth
	// clients are free.
	SMTPHost  string
	SMTPPort  string
	SMTPUser  string
	SMTPPass  string
	EmailFrom string
	// EmailProvider picks resend, smtp or log; empty chooses resend when
	// RESEND_API_KEY is set, else smtp when SMTP is set, else log.
	EmailProvider       string
	EmailReplyTo        string
	ResendAPIKey        string
	ResendWebhookSecret string
	// EmailOpsInbox gets new vendor support tickets, beside every
	// super-admin.
	EmailOpsInbox string
	// EmailCopyCacheTTL is how long a process keeps the edited email copy
	// before reading it again (EMAIL_COPY_CACHE_SECONDS, default 60).
	EmailCopyCacheTTL time.Duration
	// EmailTemplateTestSendsPerHour caps template-manager test emails per
	// admin (EMAIL_TEMPLATE_TEST_SENDS_PER_HOUR, default 10).
	EmailTemplateTestSendsPerHour int
	// EmailUnsubscribeMailto (EMAIL_UNSUBSCRIBE_MAILTO) is an optional
	// mailbox added to List-Unsubscribe as a mailto: link. Leave it empty
	// unless someone processes that inbox; the https one-click link
	// works on its own.
	EmailUnsubscribeMailto string
	GoogleClientID         string
	GoogleClientSecret     string
	GoogleRedirectURL      string
	// AppleBundleID is the iOS bundle id Sign in with Apple identity tokens
	// must be issued to (the token's audience). Defaults to the app's own id.
	AppleBundleID string
	// GoogleCalendarAPIKey enables live public-holiday lookups (see
	// internal/holidays) and, since the same Cloud project/key also has the
	// Maps JavaScript + Places APIs enabled (it's the same value as the
	// vendor portal's NEXT_PUBLIC_GOOGLE_MAPS_API_KEY and the Flutter app's
	// MAPS_API_KEY — one key, several config files), also powers live
	// Places Details lookups (see internal/placedetails) that backfill
	// phone/website/wheelchair-accessibility/price-level for imported
	// spots. Unset means the holiday scheduler falls back to a bundled
	// static list, and GET /places/{id} just skips the Places enrichment —
	// neither fails startup.
	GoogleCalendarAPIKey string
	// TomorrowIOAPIKey enables live weather (see internal/weather) for the
	// app's Weather screen. Unset means GET /weather reports itself
	// unconfigured (501) rather than failing startup — same convention as
	// GoogleCalendarAPIKey above.
	TomorrowIOAPIKey string
	// GeminiAPIKey enables BR-certificate OCR pre-fill (see
	// internal/gemini) and powers the Local Guide chat/embeddings
	// (see internal/http/guide.go, internal/recommend). Unset means
	// these features are unconfigured (no OCR, 501 for guide endpoints).
	GeminiAPIKey string
	// GeminiChatModel / GeminiEmbedModel override the default model ids in
	// internal/gemini — Google retires ids on its own schedule, so a
	// retirement is an env change rather than a code change.
	GeminiChatModel  string
	GeminiEmbedModel string
	// GeminiAPIBaseURL points every Gemini call at another address
	// (GEMINI_API_BASE_URL). Leave unset in production; tests point it at
	// a stand-in so no real call is made.
	GeminiAPIBaseURL string
	// Inspiration Board link extraction (see internal/http/inspiration_worker.go).
	// GeminiVideoModel watches reels (defaults to GeminiChatModel).
	// GooglePlacesAPIKey needs Places API (New); it falls back to
	// GoogleCalendarAPIKey, the shared Maps/Places key, when unset.
	// YoutubeAPIKey needs YouTube Data API v3 for reel metadata; it falls
	// back to GooglePlacesAPIKey.
	// YtdlpCookiesFile is an optional Netscape cookies file for yt-dlp when
	// Instagram refuses anonymous downloads. InspirationDailyLimit caps links
	// one traveller can add per 24 hours.
	GeminiVideoModel      string
	GooglePlacesAPIKey    string
	YoutubeAPIKey         string
	YtdlpCookiesFile      string
	InspirationDailyLimit int
	// GooglePhotoDailyCap caps live Google place photo lookups per UTC day
	// across every server (GOOGLE_PHOTO_DAILY_CAP, default 500; 0 turns
	// live Google photos off). Each lookup is one billed Place Photos call.
	// PurgeSeedGooglePhotos controls the one-off clean-up of the seeded
	// Google-derived spot photos kept in R2 (PURGE_SEED_GOOGLE_PHOTOS):
	// "off" (default) keeps them, "dry_run" only logs what would go, and
	// "delete" removes them for good on the worker.
	GooglePhotoDailyCap   int
	PurgeSeedGooglePhotos string
	// GoogleContactDailyCap caps live Google phone/website lookups per UTC
	// day across every server (GOOGLE_CONTACT_DAILY_CAP, default 500; 0
	// turns them off). Each lookup is one billed Place Details Enterprise
	// call, made only when a traveller taps Call or Website.
	GoogleContactDailyCap int
	// PlacesCacheTTL is no longer used: /places reads its page from the
	// database (PLACES_CACHE_SECONDS is ignored).
	PlacesCacheTTL time.Duration
	// PlacesPageSize is how many spots GET /places returns when the caller
	// sends no limit, and the page size the app asks for
	// (PLACES_PAGE_SIZE, default 30; 0 returns every spot). PlacesMaxLimit
	// caps any limit a caller sends (PLACES_MAX_LIMIT, default 200; 0 means
	// no cap).
	PlacesPageSize int
	PlacesMaxLimit int
	// Map tiles (GET /places/tile): at most MapTileLimit spots per tile
	// (MAP_TILE_LIMIT, default 40), and the app asks for tiles between
	// MapTileMinZoom and MapTileMaxZoom (MAP_TILE_MIN_ZOOM default 5,
	// MAP_TILE_MAX_ZOOM default 16).
	MapTileLimit   int
	MapTileMinZoom int
	MapTileMaxZoom int
	// MatchMaxCandidates caps how many of the nearest spots matching scores
	// (MATCH_MAX_CANDIDATES, default 500). PlacesFilterCandidates caps how
	// many of the nearest spots a category, text or vibe-sorted /places
	// request looks through (PLACES_FILTER_CANDIDATES, default 2000). Zero
	// means no cap.
	MatchMaxCandidates     int
	PlacesFilterCandidates int
	// WebhookRateLimitPerMin is how many calls a minute one address may make
	// to the payment and provider notification routes (/billing/payhere/notify,
	// /payments/{gateway}/notify, /purchases/{gateway}/notify, /webhooks/...).
	// They come from a few gateway servers, so the admin's per-address limit
	// for the app would turn real payments away at busy times
	// (WEBHOOK_RATE_LIMIT_PER_MIN, default 3000; 0 means no limit).
	WebhookRateLimitPerMin int
	// SearchCandidates caps how many matching spots GET /search ranks by
	// name before returning the best 20 (SEARCH_CANDIDATES, default 2000;
	// 0 means rank every match).
	SearchCandidates int
	// FlashSaleRadiusKm is how far a vendor's flash sale reaches
	// (FLASH_SALE_RADIUS_KM, default 2). FlashSaleCooldown is the minimum
	// gap between one vendor's flash sales (FLASH_SALE_COOLDOWN_MINUTES,
	// default 180). Both must be positive; a bad value falls back.
	FlashSaleRadiusKm float64
	FlashSaleCooldown time.Duration
	// GeminiTranscribeModel listens to audio guides and writes their
	// transcripts (a River job in the worker, internal/http/transcript_job.go).
	// Defaults to gemini.DefaultTranscribeModel. Transcripts are off without
	// GeminiAPIKey.
	GeminiTranscribeModel string
	// VendorAppURL is the base URL of the vendor Next.js app, used to build
	// links embedded in emails (invite accept, password reset). Set via
	// NEXT_PUBLIC_VENDOR_URL (preferred) or VENDOR_APP_URL.
	VendorAppURL string
	// AdminAppURL is the base URL of the admin Next.js app — used the same
	// way as VendorAppURL, but for admin-role accounts (e.g. the
	// forgot-password reset link must point at the admin app, not vendor's).
	AdminAppURL string
	// PublicAPIURL is this API's public base URL (e.g.
	// https://spottoapi.threelogiq.com). Traveller reset emails link to the
	// /reset-password page the API serves itself, since travellers have no
	// web app. Taken from config, never the request's Host header, so a
	// spoofed Host can't redirect reset links.
	PublicAPIURL string

	// Payments. PayHere is used when its merchant id and secret are set
	// (and PUBLIC_API_URL, for its notify URL). Outside production only,
	// setting FAKE_GATEWAY_SECRET turns on a fake gateway for trying paid
	// bookings end to end; it is off by default. Without a gateway, paid
	// bookings are refused.
	PayHereMerchantID     string
	PayHereMerchantSecret string
	PayHereSandbox        bool
	FakeGatewaySecret     string
	// PayPal runs alongside PayHere when its client id, secret and webhook
	// id are set. It can't charge LKR, so travellers pay in PayPalCurrency
	// at the exchange rate finance sets, plus PayPalFxMarginBps to cover
	// PayPal's fees and conversion spread.
	PayPalClientID     string
	PayPalClientSecret string
	PayPalWebhookID    string
	PayPalSandbox      bool
	PayPalCurrency     string
	PayPalFxMarginBps  int
	// FxSourceURL is where the worker fetches public exchange rates
	// (an open.er-api.com style JSON document with USD as the base).
	// FxAutoApply lets it refresh a rate finance set that is about to go
	// stale, when the public rate is within 10% of it.
	FxSourceURL string
	FxAutoApply bool
	// PayPalAPIBaseURL points the PayPal gateway at another API host
	// (tests); ignored in production.
	PayPalAPIBaseURL string
	// PayoutEncryptionKey (32 bytes, base64 in PAYOUT_ENCRYPTION_KEY)
	// encrypts vendors' bank account numbers. Without it payout accounts
	// can't be saved.
	PayoutEncryptionKey []byte
	// SuperAdminEmails lists admin accounts (by email, case-insensitive)
	// granted the "super-admin" tier — e.g. viewing the cross-admin audit
	// log. Deliberately env-var-driven rather than a DB role/invite system:
	// there's no need yet for admin accounts to be self-service provisioned.
	SuperAdminEmails []string
	// AdminRequire2FA makes every admin account turn on two-step sign-in
	// (TOTP) before it can use any /admin route. On unless
	// ADMIN_REQUIRE_2FA=false.
	AdminRequire2FA bool

	// PayHereAppMerchantSecret: the separate secret PayHere issues for the
	// mobile app's package name (used to verify saved-card callbacks).
	// AppID/AppSecret are a PayHere "Business App" for server-side calls
	// (cancelling a subscription).
	PayHereAppMerchantSecret string
	PayHereAppID             string
	PayHereAppSecret         string
	// PayHereChargingEnabled turns on charging a traveller's saved card for
	// a booking (PayHere's Charging API). Off by default until the flow has
	// been checked end to end in PayHere's sandbox. It also needs
	// PAYHERE_APP_ID/PAYHERE_APP_SECRET with the Charging API enabled.
	PayHereChargingEnabled bool

	// AppEnv is "production" on the live deployment and anything else
	// (default "development") on local and staging. In production the demo
	// seeders refuse to run and the API locks the public demo logins at
	// boot (see seed.LockDemoAccounts).
	AppEnv string

	// Backup monitor (healthchecks.io or a self-hosted Healthchecks) read by
	// the admin System health page. HealthchecksAPIKey should be a
	// READ-ONLY key. The two checks are the backup and restore-test heartbeat
	// checks from infra/pg-backup: their UUID or their ping URL. Empty key or
	// no checks = the Backups card says the monitor isn't connected.
	HealthchecksAPIURL     string
	HealthchecksAPIKey     string
	BackupHealthcheck      string
	RestoreTestHealthcheck string

	// Sentry error and crash reporting for the API. Empty DSN = off.
	SentryDSN              string
	SentryEnvironment      string
	SentryTracesSampleRate float64
	// MetricsToken turns on GET /metrics (Prometheus text) for callers that
	// send it as a bearer token. Empty = the endpoint answers 404.
	MetricsToken string
	// AdminEmail/AdminPassword define the deployment's admin account. The
	// API creates or updates it at every boot (seed.EnsureAdmin), so the env
	// stays the source of truth and rotating it means changing the env and
	// redeploying. AdminEmail is also a super-admin.
	AdminEmail    string
	AdminPassword string

	// FirebaseServiceAccount is the JSON string of a Firebase service account
	// key, used for sending FCM push notifications to the Flutter app.
	FirebaseServiceAccount string

	// R2 (Cloudflare) powers image/video uploads. All four are optional —
	// unset means the media endpoints report themselves unconfigured (501)
	// rather than failing startup, exactly like Google OAuth. The bucket is
	// kept private: reads are proxied through our own API (see
	// internal/http/media.go's handleMediaRaw), not served straight from a
	// public R2/custom domain.
	R2AccountID       string
	R2AccessKeyID     string
	R2SecretAccessKey string
	R2Bucket          string

	// Phone verification codes for vendor-portal team members (see
	// internal/verifymsg): WhatsApp via the Meta Cloud API, SMS via text.lk
	// for Sri Lankan numbers and Twilio for the rest. Each channel is
	// optional; an unset one logs codes outside production and is refused
	// in production.
	TextLKAPIToken        string
	TextLKSenderID        string
	TwilioAccountSID      string
	TwilioAuthToken       string
	TwilioFromNumber      string
	WhatsAppPhoneNumberID string
	WhatsAppAccessToken   string
	WhatsAppOTPTemplate   string
	WhatsAppTemplateLang  string
	WhatsAppAPIVersion    string
	// Meta webhooks (delivery statuses, STOP/START replies): the app secret
	// that signs each POST, and the verify token Meta echoes when the
	// callback URL is registered. Without both the webhook answers 503.
	WhatsAppAppSecret          string
	WhatsAppWebhookVerifyToken string

	// DefaultLocationMirissa switches the staging/fallback location to Mirissa
	// (Lat: 5.9483, Lng: 80.4552) for investor presentations and staging demos.
	// When true, requests without a device GPS fix (Discover feed, AI Guide,
	// and GET /config) center on Mirissa with street-level zoom (14.5).
	// Set via DEFAULT_LOCATION_MIRISSA=true (or 1 / yes).
	DefaultLocationMirissa bool

	// KafkaBrokers configures the Kafka/Redpanda broker addresses for the
	// transactional outbox relay (KAFKA_BROKERS, comma-separated). Empty
	// disables the relay so deployments without a broker run uninterrupted.
	KafkaBrokers  []string
	KafkaClientID string

	// Redis connects to the shared redis-central instance via REDIS_HOST/PORT/
	// USERNAME/PASSWORD/DB (preferred) or REDIS_URL (legacy fallback). Empty
	// falls back to in-memory.
	RedisHost     string
	RedisPort     string
	RedisUsername string
	RedisPassword string
	RedisDB       int
	RedisURL      string
}

// R2Configured reports whether all R2 settings needed to sign uploads and
// proxy reads are present.
func (c Config) R2Configured() bool {
	return c.R2AccountID != "" && c.R2AccessKeyID != "" && c.R2SecretAccessKey != "" && c.R2Bucket != ""
}

// IsProduction reports whether APP_ENV is "production".
func (c Config) IsProduction() bool { return c.AppEnv == "production" }

// minAdminPasswordLen is longer than the user-facing minimum because this
// account can see everything, and nobody types it often.
const minAdminPasswordLen = 12

// minSecretLen guards against trivially short/guessable secrets — anyone
// setting JWT_SECRET to "abc" defeats the point of requiring it at all.
const minSecretLen = 16

func Load() Config {
	loadDotEnv(".env")

	jwtSecret := mustGetenv("JWT_SECRET")
	if len(jwtSecret) < minSecretLen {
		log.Fatalf("JWT_SECRET must be at least %d characters — refusing to start with a weak secret", minSecretLen)
	}

	adminEmail := strings.ToLower(strings.TrimSpace(getenv("ADMIN_EMAIL", "")))
	adminPassword := getenv("ADMIN_PASSWORD", "")
	if (adminEmail == "") != (adminPassword == "") {
		log.Fatalf("ADMIN_EMAIL and ADMIN_PASSWORD must be set together")
	}
	if adminPassword != "" && len(adminPassword) < minAdminPasswordLen {
		log.Fatalf("ADMIN_PASSWORD must be at least %d characters — refusing to start with a weak admin password", minAdminPasswordLen)
	}
	superAdmins := splitNonEmpty(getenv("SUPER_ADMIN_EMAILS", ""))
	if adminEmail != "" {
		superAdmins = append(superAdmins, adminEmail)
	}

	totpKey, err := decodeTOTPKey(mustGetenv("TOTP_ENCRYPTION_KEY"))
	if err != nil {
		log.Fatalf("TOTP_ENCRYPTION_KEY: %v", err)
	}
	var payoutKey []byte
	if raw := strings.TrimSpace(getenv("PAYOUT_ENCRYPTION_KEY", "")); raw != "" {
		if payoutKey, err = decodeTOTPKey(raw); err != nil {
			log.Fatalf("PAYOUT_ENCRYPTION_KEY: %v", err)
		}
	}

	vendorAppURL := ResolveVendorAppURL(getenv("NEXT_PUBLIC_VENDOR_URL", ""), getenv("VENDOR_APP_URL", ""))
	adminAppURL := strings.TrimRight(strings.TrimSpace(getenv("ADMIN_APP_URL", "http://localhost:3001")), "/")

	return Config{
		Port:              getenv("PORT", "8080"),
		DatabaseURL:       mustGetenv("DATABASE_URL"),
		JWTSecret:         jwtSecret,
		CORSOrigins:       splitNonEmpty(mustGetenv("CORS_ORIGINS")),
		TOTPEncryptionKey: totpKey,

		SMTPHost:                      getenv("SMTP_HOST", ""),
		SMTPPort:                      getenv("SMTP_PORT", ""),
		SMTPUser:                      getenv("SMTP_USER", ""),
		SMTPPass:                      getenv("SMTP_PASS", ""),
		EmailFrom:                     getenv("EMAIL_FROM", ""),
		EmailProvider:                 getenv("EMAIL_PROVIDER", ""),
		EmailReplyTo:                  getenv("EMAIL_REPLY_TO", ""),
		ResendAPIKey:                  getenv("RESEND_API_KEY", ""),
		ResendWebhookSecret:           getenv("RESEND_WEBHOOK_SECRET", ""),
		EmailOpsInbox:                 getenv("EMAIL_OPS_INBOX", ""),
		EmailCopyCacheTTL:             time.Duration(getenvInt("EMAIL_COPY_CACHE_SECONDS", 60)) * time.Second,
		EmailTemplateTestSendsPerHour: getenvInt("EMAIL_TEMPLATE_TEST_SENDS_PER_HOUR", 10),
		EmailUnsubscribeMailto:        strings.TrimSpace(getenv("EMAIL_UNSUBSCRIBE_MAILTO", "")),
		GoogleClientID:                getenv("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret:            getenv("GOOGLE_CLIENT_SECRET", ""),
		GoogleRedirectURL:             getenv("GOOGLE_REDIRECT_URL", ""),
		AppleBundleID:                 getenv("APPLE_BUNDLE_ID", "com.spotto.spotto"),
		GoogleCalendarAPIKey:          getenv("GOOGLE_CALENDAR_API_KEY", ""),
		TomorrowIOAPIKey:              getenv("TOMORROW_IO_API_KEY", ""),
		GeminiAPIKey:                  getenv("GEMINI_API_KEY", ""),
		GeminiChatModel:               getenv("GEMINI_CHAT_MODEL", ""),
		GeminiEmbedModel:              getenv("GEMINI_EMBED_MODEL", ""),
		GeminiAPIBaseURL:              getenv("GEMINI_API_BASE_URL", ""),
		VendorAppURL:                  vendorAppURL,
		AdminAppURL:                   adminAppURL,
		PublicAPIURL:                  strings.TrimRight(getenv("PUBLIC_API_URL", ""), "/"),
		PayHereMerchantID:             strings.TrimSpace(getenv("PAYHERE_MERCHANT_ID", "")),
		PayHereMerchantSecret:         strings.TrimSpace(getenv("PAYHERE_MERCHANT_SECRET", "")),
		PayHereSandbox:                getenv("PAYHERE_SANDBOX", "true") != "false",
		FakeGatewaySecret:             strings.TrimSpace(getenv("FAKE_GATEWAY_SECRET", "")),
		PayPalClientID:                strings.TrimSpace(getenv("PAYPAL_CLIENT_ID", "")),
		PayPalClientSecret:            strings.TrimSpace(getenv("PAYPAL_CLIENT_SECRET", "")),
		PayPalWebhookID:               strings.TrimSpace(getenv("PAYPAL_WEBHOOK_ID", "")),
		PayPalSandbox:                 getenv("PAYPAL_SANDBOX", "true") != "false",
		PayPalCurrency:                strings.ToUpper(strings.TrimSpace(getenv("PAYPAL_CURRENCY", "USD"))),
		PayPalFxMarginBps:             getenvBps("PAYPAL_FX_MARGIN_BPS", 300),
		FxSourceURL:                   strings.TrimSpace(getenv("FX_SOURCE_URL", "https://open.er-api.com/v6/latest/USD")),
		FxAutoApply:                   getenvBool("FX_AUTO_APPLY", true),
		PayPalAPIBaseURL:              strings.TrimSpace(getenv("PAYPAL_API_BASE_URL", "")),
		PayoutEncryptionKey:           payoutKey,
		GeminiVideoModel:              getenv("GEMINI_VIDEO_MODEL", ""),
		GooglePlacesAPIKey:            getenv("GOOGLE_PLACES_API_KEY", getenv("GOOGLE_CALENDAR_API_KEY", "")),
		YoutubeAPIKey:                 getenv("YOUTUBE_API_KEY", getenv("GOOGLE_PLACES_API_KEY", getenv("GOOGLE_CALENDAR_API_KEY", ""))),
		YtdlpCookiesFile:              getenv("YTDLP_COOKIES_FILE", ""),
		InspirationDailyLimit:         getenvInt("INSPIRATION_DAILY_LIMIT", 20),
		GooglePhotoDailyCap:           getenvNonNegInt("GOOGLE_PHOTO_DAILY_CAP", 500),
		GoogleContactDailyCap:         getenvNonNegInt("GOOGLE_CONTACT_DAILY_CAP", 500),
		PurgeSeedGooglePhotos:         strings.ToLower(strings.TrimSpace(getenv("PURGE_SEED_GOOGLE_PHOTOS", "off"))),
		PlacesCacheTTL:                time.Duration(getenvNonNegInt("PLACES_CACHE_SECONDS", 30)) * time.Second,
		PlacesPageSize:                getenvNonNegInt("PLACES_PAGE_SIZE", 30),
		PlacesMaxLimit:                getenvNonNegInt("PLACES_MAX_LIMIT", 200),
		MapTileLimit:                  getenvNonNegInt("MAP_TILE_LIMIT", 40),
		MapTileMinZoom:                getenvNonNegInt("MAP_TILE_MIN_ZOOM", 5),
		MapTileMaxZoom:                getenvNonNegInt("MAP_TILE_MAX_ZOOM", 16),
		MatchMaxCandidates:            getenvNonNegInt("MATCH_MAX_CANDIDATES", 500),
		PlacesFilterCandidates:        getenvNonNegInt("PLACES_FILTER_CANDIDATES", 2000),
		WebhookRateLimitPerMin:        getenvNonNegInt("WEBHOOK_RATE_LIMIT_PER_MIN", 3000),
		SearchCandidates:              getenvNonNegInt("SEARCH_CANDIDATES", 2000),
		FlashSaleRadiusKm:             getenvPositiveFloat("FLASH_SALE_RADIUS_KM", 2),
		FlashSaleCooldown:             time.Duration(getenvInt("FLASH_SALE_COOLDOWN_MINUTES", 180)) * time.Minute,
		GeminiTranscribeModel:         strings.TrimSpace(getenv("GEMINI_TRANSCRIBE_MODEL", "")),
		PayHereAppMerchantSecret:      strings.TrimSpace(getenv("PAYHERE_APP_MERCHANT_SECRET", "")),
		PayHereAppID:                  strings.TrimSpace(getenv("PAYHERE_APP_ID", "")),
		PayHereAppSecret:              strings.TrimSpace(getenv("PAYHERE_APP_SECRET", "")),
		PayHereChargingEnabled:        getenvBool("PAYHERE_CHARGING_ENABLED", false),
		SuperAdminEmails:              superAdmins,
		AdminRequire2FA:               getenvBool("ADMIN_REQUIRE_2FA", true),
		AppEnv:                        getenv("APP_ENV", "development"),
		HealthchecksAPIURL:            strings.TrimRight(getenv("HEALTHCHECKS_API_URL", "https://healthchecks.io"), "/"),
		HealthchecksAPIKey:            strings.TrimSpace(getenv("HEALTHCHECKS_API_KEY", "")),
		BackupHealthcheck:             strings.TrimSpace(getenv("BACKUP_HEALTHCHECK", "")),
		RestoreTestHealthcheck:        strings.TrimSpace(getenv("RESTORE_TEST_HEALTHCHECK", "")),
		SentryDSN:                     getenv("SENTRY_DSN", ""),
		SentryEnvironment:             getenv("SENTRY_ENVIRONMENT", getenv("APP_ENV", "development")),
		SentryTracesSampleRate:        getenvRate("SENTRY_TRACES_SAMPLE_RATE", 0),
		MetricsToken:                  strings.TrimSpace(getenv("METRICS_TOKEN", "")),
		AdminEmail:                    adminEmail,
		AdminPassword:                 adminPassword,
		FirebaseServiceAccount:        getenv("FIREBASE_SERVICE_ACCOUNT_JSON", ""),

		R2AccountID:       sanitizedR2AccountID(getenv("R2_ACCOUNT_ID", "")),
		R2AccessKeyID:     getenv("R2_ACCESS_KEY_ID", ""),
		R2SecretAccessKey: getenv("R2_SECRET_ACCESS_KEY", ""),
		R2Bucket:          getenv("R2_BUCKET", ""),

		TextLKAPIToken:             getenv("TEXTLK_API_TOKEN", ""),
		TextLKSenderID:             getenv("TEXTLK_SENDER_ID", ""),
		TwilioAccountSID:           getenv("TWILIO_ACCOUNT_SID", ""),
		TwilioAuthToken:            getenv("TWILIO_AUTH_TOKEN", ""),
		TwilioFromNumber:           getenv("TWILIO_FROM_NUMBER", ""),
		WhatsAppPhoneNumberID:      getenv("WHATSAPP_PHONE_NUMBER_ID", ""),
		WhatsAppAccessToken:        getenv("WHATSAPP_ACCESS_TOKEN", ""),
		WhatsAppOTPTemplate:        getenv("WHATSAPP_OTP_TEMPLATE", ""),
		WhatsAppTemplateLang:       getenv("WHATSAPP_OTP_TEMPLATE_LANG", ""),
		WhatsAppAPIVersion:         getenv("WHATSAPP_API_VERSION", ""),
		WhatsAppAppSecret:          getenv("WHATSAPP_APP_SECRET", ""),
		WhatsAppWebhookVerifyToken: getenv("WHATSAPP_WEBHOOK_VERIFY_TOKEN", ""),
		DefaultLocationMirissa:     getenvBool("DEFAULT_LOCATION_MIRISSA", false),
		KafkaBrokers:               splitNonEmpty(getenv("KAFKA_BROKERS", "")),
		KafkaClientID:              getenv("KAFKA_CLIENT_ID", "spotto-api"),
		RedisHost:                  strings.TrimSpace(getenv("REDIS_HOST", "")),
		RedisPort:                  strings.TrimSpace(getenv("REDIS_PORT", "6379")),
		RedisUsername:              strings.TrimSpace(getenv("REDIS_USERNAME", "spotto")),
		RedisPassword:              strings.TrimSpace(getenv("REDIS_PASSWORD", "")),
		RedisDB:                    getenvInt("REDIS_DB", 1),
		RedisURL:                   ResolveRedisURL(getenv("REDIS_URL", ""), getenv("REDIS_HOST", ""), getenv("REDIS_PORT", "6379"), getenv("REDIS_USERNAME", "spotto"), getenv("REDIS_PASSWORD", ""), getenvInt("REDIS_DB", 1), getenv("APP_ENV", "development")),
	}
}

// ResolveRedisURL builds the effective Redis connection URL from REDIS_HOST +
// ACL credentials (preferred) or falls back to legacy REDIS_URL. In production,
// configuring Redis without both username and password fails fast at startup.
func ResolveRedisURL(redisURL, host, port, username, password string, db int, appEnv string) string {
	host = strings.TrimSpace(host)
	port = strings.TrimSpace(port)
	if port == "" {
		port = "6379"
	}
	username = strings.TrimSpace(username)
	password = strings.TrimSpace(password)
	redisURL = strings.TrimSpace(redisURL)

	if host == "" && redisURL == "" {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(appEnv), "production") {
		if host != "" && (username == "" || password == "") {
			log.Fatalf("REDIS_USERNAME and REDIS_PASSWORD must both be set when REDIS_HOST is configured in production")
		}
		if host == "" && redisURL != "" {
			if p, err := url.Parse(redisURL); err == nil {
				u := ""
				pw := ""
				if p.User != nil {
					u = p.User.Username()
					pw, _ = p.User.Password()
				}
				if u == "" || pw == "" {
					log.Fatalf("REDIS_URL must include both username and password in production")
				}
			}
		}
	}
	if host != "" {
		u := url.URL{
			Scheme: "redis",
			Host:   net.JoinHostPort(host, port),
			Path:   fmt.Sprintf("/%d", db),
		}
		if username != "" || password != "" {
			u.User = url.UserPassword(username, password)
		}
		return u.String()
	}
	return redisURL
}

// ResolveVendorAppURL determines the vendor app base URL, giving precedence to
// NEXT_PUBLIC_VENDOR_URL, then VENDOR_APP_URL, defaulting to http://localhost:3000,
// and stripping any trailing slashes.
func ResolveVendorAppURL(nextPublicVendorURL, vendorAppURL string) string {
	if u := strings.TrimRight(strings.TrimSpace(nextPublicVendorURL), "/"); u != "" {
		return u
	}
	if u := strings.TrimRight(strings.TrimSpace(vendorAppURL), "/"); u != "" {
		return u
	}
	return "http://localhost:3000"
}

// sanitizedR2AccountID guards against the R2 endpoint silently becoming
// unreachable. A Cloudflare R2 account ID is always a bare 32-character hex
// string; the most common way to break it is pasting in the dashboard's
// example endpoint ("<ACCOUNT_ID>.r2.cloudflarestorage.com") instead of just
// the ID, which — once media.NewR2 appends ".r2.cloudflarestorage.com" of
// its own — builds a doubled, non-existent host and every upload fails with
// an opaque "tls: handshake failure" instead of a message that says what's
// actually wrong. Treating a malformed value as unset (rather than passing
// it through) keeps R2 in its existing "unconfigured" path.
func sanitizedR2AccountID(id string) string {
	if id == "" || !strings.ContainsAny(id, "./:") {
		return id
	}
	log.Printf("R2_ACCOUNT_ID looks malformed (%q) — it should be just the 32-character hex account ID, not the full endpoint hostname or URL; treating R2 as unconfigured", id)
	return ""
}

// splitNonEmpty splits a comma-separated env value, trimming whitespace and
// quotes, and dropping empty segments — so a trailing comma, extra spaces,
// or spurious quotation marks don't silently produce malformed entries.
func splitNonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	// Many users deploy via Docker Compose / Portainer where they might
	// inadvertently wrap the whole list in quotes. Strip them from the
	// entire string before splitting.
	s = strings.Trim(strings.TrimSpace(s), "\"'")

	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(strings.Trim(strings.TrimSpace(p), "\"'")); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func decodeTOTPKey(b64 string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("must be valid base64 (generate one with: openssl rand -base64 32): %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("must decode to exactly 32 bytes for AES-256 (got %d) — generate one with: openssl rand -base64 32", len(key))
	}
	return key, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// getenvInt reads a positive integer, logging and falling back on a bad value.
func getenvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		log.Printf("config: %s=%q is not a positive integer, using %d", key, v, fallback)
		return fallback
	}
	return n
}

// getenvBps reads basis points between 0 and 5000 (50%), logging and
// falling back on a bad value.
func getenvBps(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 5000 {
		log.Printf("config: %s=%q is not between 0 and 5000, using %d", key, v, fallback)
		return fallback
	}
	return n
}

// mustGetenv fails startup rather than silently falling back to a hardcoded
// default — a missing secret should be a loud, immediate error, not a quiet
// downgrade to a value that (for a public repo like this one) is effectively
// public knowledge.
func mustGetenv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("%s must be set (see server/.env.example) — refusing to start without it", key)
	}
	return v
}

// loadDotEnv sets KEY=VALUE lines from the file if the keys are unset.
func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if os.Getenv(key) == "" {
			os.Setenv(key, strings.TrimSpace(value))
		}
	}
}

// getenvBool reads a boolean environment variable (true, 1, yes, on).
func getenvBool(key string, fallback bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "true" || v == "1" || v == "yes" || v == "on"
}

// getenvNonNegInt reads a whole number >= 0 (0 is meaningful, e.g. "off"),
// logging and falling back on a bad value.
func getenvNonNegInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		log.Printf("config: %s=%q is not a whole number >= 0; using %d", key, v, fallback)
		return fallback
	}
	return n
}

// getenvPositiveFloat reads a number > 0, logging and falling back on a
// bad value.
func getenvPositiveFloat(key string, fallback float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n <= 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		log.Printf("config: %s=%q is not a positive number, using %g", key, v, fallback)
		return fallback
	}
	return n
}

// getenvRate reads a 0..1 fraction; anything else falls back.
func getenvRate(key string, fallback float64) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(key)), 64)
	if err != nil || v < 0 || v > 1 {
		return fallback
	}
	return v
}
