package config

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
)

// Binary names the process that is booting. The API and the worker share
// one Config but need different settings to do their job.
type Binary string

const (
	BinaryAPI    Binary = "api"
	BinaryWorker Binary = "worker"
)

// ProductionReport is what CheckProduction found. Missing holds env names
// only, never values, so it is safe to log.
type ProductionReport struct {
	// Missing lists settings that must be set in production.
	Missing []string
	// Forbidden lists settings that are set but must not be in production.
	Forbidden []string
	// Warnings are worth fixing but don't stop the boot.
	Warnings []string
}

// OK reports whether the process may boot.
func (r ProductionReport) OK() bool { return len(r.Missing) == 0 && len(r.Forbidden) == 0 }

// Err returns nil when OK, else one error naming every problem at once, so
// a deploy is fixed in one pass rather than one restart per setting.
func (r ProductionReport) Err(bin Binary) error {
	if r.OK() {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "APP_ENV=production: the %s refuses to start", bin)
	if len(r.Missing) > 0 {
		fmt.Fprintf(&b, "\n  missing (set these in the Portainer stack env):")
		for _, m := range r.Missing {
			fmt.Fprintf(&b, "\n    - %s", m)
		}
	}
	if len(r.Forbidden) > 0 {
		fmt.Fprintf(&b, "\n  not allowed in production:")
		for _, f := range r.Forbidden {
			fmt.Fprintf(&b, "\n    - %s", f)
		}
	}
	return errors.New(b.String())
}

// CheckProduction lists what a production deployment of bin is missing.
// lookup reads raw env vars for settings Config doesn't keep (ENABLE_PPROF);
// pass os.Getenv. JWT_SECRET, TOTP_ENCRYPTION_KEY, DATABASE_URL and
// CORS_ORIGINS are not listed: Load already refuses to start without them,
// in every environment.
func CheckProduction(c Config, bin Binary, lookup func(string) string) ProductionReport {
	var r ProductionReport
	need := func(name, value string) {
		if strings.TrimSpace(value) == "" {
			r.Missing = append(r.Missing, name)
		}
	}

	// Both binaries: links in emails and pushes, media jobs, payments jobs,
	// SMS notifications and push notifications all run in either process.
	need("PUBLIC_API_URL", c.PublicAPIURL)
	if c.PublicAPIURL != "" && !strings.HasPrefix(strings.ToLower(c.PublicAPIURL), "https://") {
		r.Forbidden = append(r.Forbidden, fmt.Sprintf("PUBLIC_API_URL must start with https:// (got %q)", c.PublicAPIURL))
	}
	need("PAYHERE_MERCHANT_ID", c.PayHereMerchantID)
	need("PAYHERE_MERCHANT_SECRET", c.PayHereMerchantSecret)
	need("R2_ACCOUNT_ID", c.R2AccountID)
	need("R2_ACCESS_KEY_ID", c.R2AccessKeyID)
	need("R2_SECRET_ACCESS_KEY", c.R2SecretAccessKey)
	need("R2_BUCKET", c.R2Bucket)
	need("FIREBASE_SERVICE_ACCOUNT_JSON", c.FirebaseServiceAccount)
	need("TEXTLK_API_TOKEN", c.TextLKAPIToken)
	need("TEXTLK_SENDER_ID", c.TextLKSenderID)
	missing, forbidden := mailProblems(c)
	r.Missing = append(r.Missing, missing...)
	r.Forbidden = append(r.Forbidden, forbidden...)
	if c.FakeGatewaySecret != "" {
		r.Forbidden = append(r.Forbidden, "FAKE_GATEWAY_SECRET is set (fake payment gateway); remove it")
	}

	switch bin {
	case BinaryAPI:
		// PayHere signs payments started in the mobile app with the app's
		// own secret, so without it app payments are never confirmed.
		need("PAYHERE_APP_MERCHANT_SECRET", c.PayHereAppMerchantSecret)
		// Vendors can't save payout bank accounts without it.
		need("PAYOUT_ENCRYPTION_KEY", string(c.PayoutEncryptionKey))
		if truthy(lookup("ENABLE_PPROF")) {
			r.Forbidden = append(r.Forbidden, "ENABLE_PPROF is on (profiling endpoints); set it to false or remove it")
		}
		for _, o := range c.CORSOrigins {
			lo := strings.ToLower(o)
			if o == "*" || strings.Contains(lo, "localhost") || strings.Contains(lo, "127.0.0.1") || strings.HasPrefix(lo, "http://") {
				r.Warnings = append(r.Warnings, fmt.Sprintf("CORS_ORIGINS has %q; production should list only the https admin and vendor sites", o))
			}
		}
		if !c.AdminRequire2FA {
			r.Warnings = append(r.Warnings, "ADMIN_REQUIRE_2FA=false: admins can use /admin without two-step sign-in")
		}
	case BinaryWorker:
		if c.PayHereAppID == "" || c.PayHereAppSecret == "" {
			r.Warnings = append(r.Warnings, "PAYHERE_APP_ID/PAYHERE_APP_SECRET not set: PayHere subscription cancels will fail")
		}
	}

	if c.SentryDSN == "" {
		r.Warnings = append(r.Warnings, "SENTRY_DSN is empty: errors are not reported to Sentry")
	}
	if c.PayHereSandbox {
		r.Warnings = append(r.Warnings, "PAYHERE_SANDBOX is not false: PayHere takes test payments only")
	}
	if c.PayPalClientID != "" && c.PayPalSandbox {
		r.Warnings = append(r.Warnings, "PAYPAL_SANDBOX is not false: PayPal takes test payments only")
	}
	if c.RedisHost == "" && c.RedisURL == "" {
		r.Warnings = append(r.Warnings, "REDIS_HOST is not set: cache and rate limits are per instance, in memory")
	} else if c.RedisHost != "" {
		if c.RedisDB != 1 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("REDIS_DB=%d: the app's database on redis-central is 1", c.RedisDB))
		}
		if c.RedisUsername != "spotto" {
			r.Warnings = append(r.Warnings, fmt.Sprintf("REDIS_USERNAME=%q: the app's ACL user on redis-central is spotto", c.RedisUsername))
		}
	}
	return r
}

// mailProblems mirrors mail.New's provider choice: anything that would end
// up on the "log" sender means password resets and receipts never leave.
func mailProblems(c Config) (missing, forbidden []string) {
	if strings.TrimSpace(c.EmailFrom) == "" {
		missing = append(missing, "EMAIL_FROM")
	}
	smtpMissing := func() {
		if c.SMTPHost == "" {
			missing = append(missing, "SMTP_HOST")
		}
		if c.SMTPPort == "" {
			missing = append(missing, "SMTP_PORT")
		}
	}
	switch p := strings.ToLower(strings.TrimSpace(c.EmailProvider)); p {
	case "":
		if c.ResendAPIKey == "" && (c.SMTPHost == "" || c.SMTPPort == "") {
			missing = append(missing, "RESEND_API_KEY (or SMTP_HOST and SMTP_PORT)")
		}
	case "resend":
		if c.ResendAPIKey == "" {
			missing = append(missing, "RESEND_API_KEY")
		}
	case "smtp":
		smtpMissing()
	case "log":
		forbidden = append(forbidden, "EMAIL_PROVIDER=log (emails would only be logged); use resend or smtp")
	default:
		forbidden = append(forbidden, fmt.Sprintf("EMAIL_PROVIDER=%q is not resend or smtp", p))
	}
	return missing, forbidden
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
}

// MustPassProductionCheck stops the process when APP_ENV is production and
// CheckProduction finds a problem; elsewhere it does nothing. Warnings are
// logged and the boot goes on.
func MustPassProductionCheck(c Config, bin Binary) {
	if !c.IsProduction() {
		// "Production" or " production" would skip every production
		// guard (fake gateway, demo logins) without anyone noticing.
		if strings.EqualFold(strings.TrimSpace(c.AppEnv), "production") {
			log.Fatalf("APP_ENV=%q: write it as production (lower case, no spaces) — refusing to start", c.AppEnv)
		}
		return
	}
	r := CheckProduction(c, bin, os.Getenv)
	for _, w := range r.Warnings {
		log.Printf("production check (%s): warning: %s", bin, w)
	}
	if err := r.Err(bin); err != nil {
		log.Fatal(err)
	}
	log.Printf("production check (%s): passed", bin)
}
