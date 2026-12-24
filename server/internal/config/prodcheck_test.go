package config

import (
	"slices"
	"strings"
	"testing"
)

// readyConfig is a production config that passes for both binaries with no
// warnings.
func readyConfig() Config {
	return Config{
		AppEnv:                   "production",
		PublicAPIURL:             "https://spottoapi.example.com",
		CORSOrigins:              []string{"https://admin.example.com", "https://vendor.example.com"},
		PayHereMerchantID:        "1211149",
		PayHereMerchantSecret:    "web-secret",
		PayHereAppMerchantSecret: "app-secret",
		PayHereAppID:             "app-id",
		PayHereAppSecret:         "app-secret-2",
		PayoutEncryptionKey:      make([]byte, 32),
		R2AccountID:              "0123456789abcdef0123456789abcdef",
		R2AccessKeyID:            "ak",
		R2SecretAccessKey:        "sk",
		R2Bucket:                 "spotto",
		FirebaseServiceAccount:   `{"type":"service_account"}`,
		TextLKAPIToken:           "tok",
		TextLKSenderID:           "Spotto",
		EmailFrom:                "Spotto <hello@example.com>",
		ResendAPIKey:             "re_123",
		SentryDSN:                "https://key@sentry.example.com/1",
		AdminRequire2FA:          true,
		RedisHost:                "redis-central",
		RedisUsername:            "spotto",
		RedisDB:                  1,
	}
}

func noEnv(string) string { return "" }

func TestCheckProductionReadyConfigPasses(t *testing.T) {
	for _, bin := range []Binary{BinaryAPI, BinaryWorker} {
		r := CheckProduction(readyConfig(), bin, noEnv)
		if !r.OK() || len(r.Warnings) > 0 {
			t.Fatalf("%s: want clean report, got %+v", bin, r)
		}
		if r.Err(bin) != nil {
			t.Fatalf("%s: Err should be nil when OK", bin)
		}
	}
}

func TestCheckProductionListsEveryMissingName(t *testing.T) {
	r := CheckProduction(Config{AppEnv: "production", AdminRequire2FA: true}, BinaryAPI, noEnv)
	want := []string{
		"PUBLIC_API_URL", "PAYHERE_MERCHANT_ID", "PAYHERE_MERCHANT_SECRET",
		"R2_ACCOUNT_ID", "R2_ACCESS_KEY_ID", "R2_SECRET_ACCESS_KEY", "R2_BUCKET",
		"FIREBASE_SERVICE_ACCOUNT_JSON", "TEXTLK_API_TOKEN", "TEXTLK_SENDER_ID",
		"EMAIL_FROM", "RESEND_API_KEY (or SMTP_HOST and SMTP_PORT)",
		"PAYHERE_APP_MERCHANT_SECRET", "PAYOUT_ENCRYPTION_KEY",
	}
	for _, w := range want {
		if !slices.Contains(r.Missing, w) {
			t.Errorf("missing list lacks %s: %v", w, r.Missing)
		}
	}
	if len(r.Missing) != len(want) {
		t.Errorf("got %d missing, want %d: %v", len(r.Missing), len(want), r.Missing)
	}
	msg := r.Err(BinaryAPI).Error()
	for _, w := range want {
		if !strings.Contains(msg, w) {
			t.Errorf("error message lacks %s:\n%s", w, msg)
		}
	}
}

func TestCheckProductionWorkerNeeds(t *testing.T) {
	c := readyConfig()
	c.PayoutEncryptionKey = nil
	c.PayHereAppMerchantSecret = ""
	c.CORSOrigins = []string{"*"}
	if r := CheckProduction(c, BinaryWorker, func(k string) string {
		if k == "ENABLE_PPROF" {
			return "true"
		}
		return ""
	}); !r.OK() || len(r.Warnings) > 0 {
		t.Fatalf("worker doesn't need API-only settings, got %+v", r)
	}

	c = readyConfig()
	c.R2Bucket = ""
	c.FirebaseServiceAccount = ""
	r := CheckProduction(c, BinaryWorker, noEnv)
	if !slices.Equal(r.Missing, []string{"R2_BUCKET", "FIREBASE_SERVICE_ACCOUNT_JSON"}) {
		t.Fatalf("worker missing = %v", r.Missing)
	}

	c = readyConfig()
	c.PayHereAppID = ""
	r = CheckProduction(c, BinaryWorker, noEnv)
	if !r.OK() || len(r.Warnings) != 1 {
		t.Fatalf("missing PayHere app id should only warn the worker, got %+v", r)
	}
}

func TestCheckProductionForbidden(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Config)
		env    map[string]string
		bin    Binary
		want   string
	}{
		{"fake gateway api", func(c *Config) { c.FakeGatewaySecret = "x" }, nil, BinaryAPI, "FAKE_GATEWAY_SECRET"},
		{"fake gateway worker", func(c *Config) { c.FakeGatewaySecret = "x" }, nil, BinaryWorker, "FAKE_GATEWAY_SECRET"},
		{"pprof true", nil, map[string]string{"ENABLE_PPROF": "true"}, BinaryAPI, "ENABLE_PPROF"},
		{"pprof 1", nil, map[string]string{"ENABLE_PPROF": "1"}, BinaryAPI, "ENABLE_PPROF"},
		{"pprof ON", nil, map[string]string{"ENABLE_PPROF": " ON "}, BinaryAPI, "ENABLE_PPROF"},
		{"http public url", func(c *Config) { c.PublicAPIURL = "http://spottoapi.example.com" }, nil, BinaryAPI, "https://"},
		{"log mailer", func(c *Config) { c.EmailProvider = "log" }, nil, BinaryWorker, "EMAIL_PROVIDER=log"},
		{"unknown mailer", func(c *Config) { c.EmailProvider = "sendgrid" }, nil, BinaryAPI, "sendgrid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := readyConfig()
			if tc.mutate != nil {
				tc.mutate(&c)
			}
			r := CheckProduction(c, tc.bin, func(k string) string { return tc.env[k] })
			if r.OK() {
				t.Fatalf("want refusal, got %+v", r)
			}
			if !strings.Contains(r.Err(tc.bin).Error(), tc.want) {
				t.Fatalf("error lacks %q: %v", tc.want, r.Err(tc.bin))
			}
		})
	}

	// pprof explicitly off is fine.
	if r := CheckProduction(readyConfig(), BinaryAPI, func(string) string { return "false" }); !r.OK() {
		t.Fatalf("ENABLE_PPROF=false should pass, got %+v", r)
	}
}

func TestCheckProductionMailProviders(t *testing.T) {
	smtp := readyConfig()
	smtp.ResendAPIKey = ""
	smtp.SMTPHost, smtp.SMTPPort = "smtp.example.com", "587"
	if r := CheckProduction(smtp, BinaryAPI, noEnv); !r.OK() {
		t.Fatalf("SMTP without EMAIL_PROVIDER should pass, got %+v", r)
	}

	resend := readyConfig()
	resend.EmailProvider = "resend"
	resend.ResendAPIKey = ""
	resend.SMTPHost, resend.SMTPPort = "smtp.example.com", "587"
	if r := CheckProduction(resend, BinaryAPI, noEnv); !slices.Equal(r.Missing, []string{"RESEND_API_KEY"}) {
		t.Fatalf("EMAIL_PROVIDER=resend needs its key, got %v", r.Missing)
	}

	smtpOnly := readyConfig()
	smtpOnly.EmailProvider = "SMTP"
	smtpOnly.SMTPPort = "587"
	if r := CheckProduction(smtpOnly, BinaryAPI, noEnv); !slices.Equal(r.Missing, []string{"SMTP_HOST"}) {
		t.Fatalf("EMAIL_PROVIDER=smtp needs SMTP_HOST, got %v", r.Missing)
	}
}

func TestCheckProductionWarnings(t *testing.T) {
	c := readyConfig()
	c.SentryDSN = ""
	c.PayHereSandbox = true
	c.CORSOrigins = []string{"https://admin.example.com", "http://localhost:3000"}
	c.AdminRequire2FA = false
	c.RedisDB = 0
	c.RedisUsername = "default"
	r := CheckProduction(c, BinaryAPI, noEnv)
	if !r.OK() {
		t.Fatalf("warnings must not refuse the boot, got %+v", r)
	}
	for _, w := range []string{"SENTRY_DSN", "PAYHERE_SANDBOX", "localhost:3000", "ADMIN_REQUIRE_2FA", "REDIS_DB=0", "REDIS_USERNAME"} {
		if !slices.ContainsFunc(r.Warnings, func(s string) bool { return strings.Contains(s, w) }) {
			t.Errorf("warnings lack %s: %v", w, r.Warnings)
		}
	}

	noRedis := readyConfig()
	noRedis.RedisHost = ""
	if r := CheckProduction(noRedis, BinaryWorker, noEnv); len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "REDIS_HOST") {
		t.Fatalf("want one Redis warning, got %v", r.Warnings)
	}
}

func TestMustPassProductionCheckSkipsOutsideProduction(t *testing.T) {
	// Would log.Fatal if it ran the check on this empty config.
	MustPassProductionCheck(Config{AppEnv: "development"}, BinaryAPI)
	MustPassProductionCheck(Config{AppEnv: "staging"}, BinaryWorker)
}
