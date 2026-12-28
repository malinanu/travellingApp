//go:build e2e

// Package e2e runs Spotto's main flows from start to finish against the real
// API and worker binaries, the way the app and the web panels use them: a
// traveller signs up and signs in, a vendor signs up, is approved, pays for a
// package, posts a deal and scans a traveller's QR, an admin signs in with
// two-step sign-in and runs the Command Center, and so on.
//
// TestMain builds cmd/api and cmd/worker, makes a throwaway database, starts
// both binaries against it and a local Redis, and drops the database at the
// end. Payment providers are faked: PayHere's signed notifications are played
// by the tests with a made-up merchant secret, and PayPal is the paypaltest
// stand-in. Nothing reaches a real gateway, SMS or email provider.
//
//	cd server && go test -tags e2e -count=1 -v ./e2e/
//
// See README.md in this folder for the settings.
package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/spotto/server/internal/payments/paypal/paypaltest"
)

// Settings the tests and the binaries share.
const (
	payHereMerchantID     = "E2EMERCHANT1"
	payHereMerchantSecret = "e2e-made-up-payhere-secret"
	adminEmail            = "e2e-admin@spotto.test"
	adminPassword         = "E2e-Admin-Password-2026!"
	userPassword          = "Kandy-Lake-2026!"
)

var (
	baseURL string        // the API under test, e.g. http://127.0.0.1:18080
	db      *pgxpool.Pool // the throwaway database, for checks the API doesn't expose
	paypal  *paypaltest.Server
	gemini  *fakeGemini // Gemini stand-in (embeddings for AI search)
	mailbox *inbox
	ipSeq   atomic.Uint32
)

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	adminURL := env("E2E_PG_ADMIN_URL", "postgres://postgres:admin123@localhost:5432/postgres?sslmode=disable")
	redisURL := env("E2E_REDIS_URL", "redis://localhost:6379/9")

	if n, err := clearSpottoKeys(redisURL); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: clear test Redis (%s): %v\n", redact(redisURL), err)
		return 1
	} else if n > 0 {
		fmt.Fprintf(os.Stderr, "e2e: cleared %d keys left in test Redis by an earlier run\n", n)
	}

	// A database of its own, so a run never touches another one.
	dbName := fmt.Sprintf("spotto_e2e_%d", time.Now().UnixNano())
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "e2e: connect to Postgres (%s): %v\n", redact(adminURL), err)
		return 1
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+dbName); err != nil {
		fmt.Fprintf(os.Stderr, "e2e: create database: %v\n", err)
		return 1
	}
	defer func() {
		if os.Getenv("E2E_KEEP_DB") != "" {
			fmt.Fprintf(os.Stderr, "e2e: kept database %s\n", dbName)
		} else if _, err := admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+dbName+" WITH (FORCE)"); err != nil {
			fmt.Fprintf(os.Stderr, "e2e: drop database %s: %v\n", dbName, err)
		}
		admin.Close(context.Background())
	}()
	u, _ := url.Parse(adminURL)
	u.Path = "/" + dbName
	dbURL := u.String()

	paypal = paypaltest.New()
	defer paypal.Close()
	gemini = newFakeGemini()
	defer gemini.Close()
	if mailbox, err = startInbox(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: start inbox:", err)
		return 1
	}
	defer mailbox.close()

	bin, err := os.MkdirTemp("", "spotto-e2e-bin")
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e:", err)
		return 1
	}
	defer os.RemoveAll(bin)
	for _, cmd := range []string{"api", "worker"} {
		build := exec.Command("go", "build", "-o", filepath.Join(bin, cmd), "./cmd/"+cmd)
		build.Dir = ".."
		build.Stdout, build.Stderr = os.Stderr, os.Stderr
		if err := build.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "e2e: build %s: %v\n", cmd, err)
			return 1
		}
	}

	port := env("E2E_API_PORT", freePort())
	baseURL = "http://127.0.0.1:" + port
	logDir := env("E2E_LOG_DIR", bin)
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: log folder:", err)
		return 1
	}
	procEnv := apiEnv(dbURL, redisURL, port)

	api, err := start(filepath.Join(bin, "api"), procEnv, filepath.Join(logDir, "api.log"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: start api:", err)
		return 1
	}
	defer stop(api)
	if err := waitReady(baseURL+"/readyz", 90*time.Second); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: api never became ready:", err)
		dumpLog(filepath.Join(logDir, "api.log"))
		return 1
	}
	// The worker works the jobs the API queues (emails, pushes, sweeps). It
	// starts after the API, which runs the migrations.
	worker, err := start(filepath.Join(bin, "worker"), procEnv, filepath.Join(logDir, "worker.log"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e: start worker:", err)
		return 1
	}
	defer stop(worker)

	if db, err = pgxpool.New(ctx, dbURL); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: connect to test database:", err)
		return 1
	}
	defer db.Close()

	code := m.Run()
	if code != 0 && logDir == bin {
		fmt.Fprintln(os.Stderr, "e2e: last API log lines:")
		dumpLog(filepath.Join(logDir, "api.log"))
	}
	return code
}

// apiEnv is the environment both binaries start with: development mode, the
// fake gateway, PayHere with a made-up secret, PayPal pointed at the
// stand-in, every outside provider left unset, and outbound HTTP sent to a
// closed port so nothing can leave the machine by accident.
func apiEnv(dbURL, redisURL, port string) []string {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	payoutKey := make([]byte, 32)
	_, _ = rand.Read(payoutKey)
	jwt := make([]byte, 32)
	_, _ = rand.Read(jwt)
	vars := map[string]string{
		"APP_ENV":                 "development",
		"PORT":                    port,
		"DATABASE_URL":            dbURL,
		"REDIS_URL":               redisURL,
		"JWT_SECRET":              hex.EncodeToString(jwt),
		"TOTP_ENCRYPTION_KEY":     base64.StdEncoding.EncodeToString(key),
		"PAYOUT_ENCRYPTION_KEY":   base64.StdEncoding.EncodeToString(payoutKey),
		"CORS_ORIGINS":            "http://localhost:3000,http://localhost:3001",
		"PUBLIC_API_URL":          "http://127.0.0.1:" + port,
		"ADMIN_EMAIL":             adminEmail,
		"ADMIN_PASSWORD":          adminPassword,
		"ADMIN_REQUIRE_2FA":       "true",
		"PAYHERE_MERCHANT_ID":     payHereMerchantID,
		"PAYHERE_MERCHANT_SECRET": payHereMerchantSecret,
		"PAYHERE_SANDBOX":         "true",
		// Same gateways as production: PayHere and PayPal, no test gateway.
		"SUPER_ADMIN_EMAILS":      adminEmail,
		"PAYPAL_CLIENT_ID":        "e2e-paypal-client",
		"PAYPAL_CLIENT_SECRET":    "e2e-paypal-secret",
		"PAYPAL_WEBHOOK_ID":       "e2e-paypal-webhook",
		"PAYPAL_SANDBOX":          "true",
		"PAYPAL_API_BASE_URL":     paypal.URL,
		"GEMINI_API_KEY":          fakeGeminiKey,
		"GEMINI_API_BASE_URL":     gemini.URL,
		"JOB_INTERVAL_EMBEDDINGS": "2s",
		// The map backfill checks every few seconds, not daily.
		"JOB_INTERVAL_VENDOR_PLACE_BACKFILL": "3s",
		"FX_AUTO_APPLY":                      "false",
		"FX_SOURCE_URL":                      "http://127.0.0.1:9/fx",
		"HEALTHCHECKS_API_URL":               "http://127.0.0.1:9",
		"WEBHOOK_RATE_LIMIT_PER_MIN":         "100000",
		// The spot list cache still runs, but for a second, so a new
		// business shows up without a 30 second wait.
		"PLACES_CACHE_SECONDS": "1",
		"EMAIL_PROVIDER":       "smtp",
		"SMTP_HOST":            "127.0.0.1",
		"SMTP_PORT":            mailbox.port(),
		"EMAIL_FROM":           "Spotto <hello@spotto.test>",
		// Outbound HTTP from the binaries (Gemini, Google, PayHere's API,
		// text.lk, Resend...) goes to a closed port. PayPal's stand-in and
		// the database are on loopback, which NO_PROXY keeps direct.
		"HTTP_PROXY":  "http://127.0.0.1:9",
		"HTTPS_PROXY": "http://127.0.0.1:9",
		"NO_PROXY":    "127.0.0.1,localhost",
	}
	for k, v := range extraEnv() {
		vars[k] = v
	}
	out := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "TZ=UTC"}
	for k, v := range vars {
		out = append(out, k+"="+v)
	}
	return out
}

// extraEnv adds E2E_ENV_<NAME>=value settings to both binaries as NAME=value,
// to try a flow with a different limit without editing the tests.
func extraEnv() map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "E2E_ENV_") {
			continue
		}
		k, v, _ := strings.Cut(strings.TrimPrefix(kv, "E2E_ENV_"), "=")
		out[k] = v
	}
	return out
}

func start(bin string, environ []string, logPath string) (*exec.Cmd, error) {
	f, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin)
	cmd.Env = environ
	cmd.Dir = ".." // the binaries read migrations and .env relative to server/
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func stop(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
	}
}

func waitReady(u string, max time.Duration) error {
	deadline := time.Now().Add(max)
	var last error
	for time.Now().Before(deadline) {
		res, err := http.Get(u)
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
			last = fmt.Errorf("status %d", res.StatusCode)
		} else {
			last = err
		}
		time.Sleep(500 * time.Millisecond)
	}
	return last
}

func freePort() string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "18080"
	}
	defer l.Close()
	return fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
}

func dumpLog(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if len(b) > 8000 {
		b = b[len(b)-8000:]
	}
	os.Stderr.Write(b)
}

func redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(unparseable URL)"
	}
	return u.Redacted()
}

// ---- HTTP client ----

// client is one person on one device: their own IP (the API trusts
// X-Forwarded-For from loopback, so per-IP limits apply per person, as in
// production) and, once signed in, their token.
// client is one person's device: its own IP and sign-in. The session is
// shared by every view of the client, so a token refreshed in a subtest
// carries on in the parent test.
type client struct {
	t *testing.T
	*session
}

type session struct {
	ip      string
	token   string
	refresh string
}

func newClient(t *testing.T) *client {
	n := ipSeq.Add(1)
	return &client{t: t, session: &session{ip: fmt.Sprintf("10.77.%d.%d", (n/250)%250, n%250+1)}}
}

// in is the same device, reporting failures to t (a subtest).
func (c *client) in(t *testing.T) *client { return &client{t: t, session: c.session} }

type resp struct {
	Status int
	Body   []byte
	Header http.Header
}

// JSON decodes the body into v, failing the test if it isn't JSON.
func (r resp) JSON(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("decode %s: %v", truncate(r.Body), err)
	}
}

// M is the body as a generic JSON object.
// JSONList reads a JSON array body, or the items of a paged {"items": [...]} body.
func (r resp) JSONList(t *testing.T) []map[string]any {
	t.Helper()
	var list []map[string]any
	if json.Unmarshal(r.Body, &list) == nil {
		return list
	}
	var paged struct {
		Items []map[string]any `json:"items"`
	}
	r.JSON(t, &paged)
	return paged.Items
}

func (r resp) M(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	r.JSON(t, &m)
	return m
}

func truncate(b []byte) string {
	if len(b) > 600 {
		return string(b[:600]) + "..."
	}
	return string(b)
}

func (c *client) do(method, path string, body any, header http.Header) resp {
	c.t.Helper()
	var rd io.Reader
	ctype := ""
	switch b := body.(type) {
	case nil:
	case url.Values:
		rd, ctype = strings.NewReader(b.Encode()), "application/x-www-form-urlencoded"
	case []byte:
		rd, ctype = bytes.NewReader(b), "application/json"
	default:
		buf, err := json.Marshal(b)
		if err != nil {
			c.t.Fatalf("encode body: %v", err)
		}
		rd, ctype = bytes.NewReader(buf), "application/json"
	}
	req, err := http.NewRequest(method, baseURL+path, rd)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.Header.Set("X-Forwarded-For", c.ip)
	req.Header.Set("X-Spotto-Client", "e2e")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Set(k, v)
		}
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return resp{Status: res.StatusCode, Body: b, Header: res.Header}
}

var noRedirect = &http.Client{
	Timeout:       60 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c *client) get(path string) resp          { c.t.Helper(); return c.do("GET", path, nil, nil) }
func (c *client) post(path string, b any) resp  { c.t.Helper(); return c.do("POST", path, b, nil) }
func (c *client) put(path string, b any) resp   { c.t.Helper(); return c.do("PUT", path, b, nil) }
func (c *client) patch(path string, b any) resp { c.t.Helper(); return c.do("PATCH", path, b, nil) }
func (c *client) delete(path string) resp       { c.t.Helper(); return c.do("DELETE", path, nil, nil) }

// must fails the test unless the response has one of the given statuses.
func must(t *testing.T, r resp, want ...int) resp {
	t.Helper()
	for _, w := range want {
		if r.Status == w {
			return r
		}
	}
	t.Fatalf("got status %d, want %v: %s", r.Status, want, truncate(r.Body))
	return r
}

func (c *client) mustGet(path string, want ...int) resp {
	c.t.Helper()
	return must(c.t, c.get(path), orOK(want)...)
}

func (c *client) mustPost(path string, b any, want ...int) resp {
	c.t.Helper()
	return must(c.t, c.post(path, b), orOK(want)...)
}

func (c *client) mustPut(path string, b any, want ...int) resp {
	c.t.Helper()
	return must(c.t, c.put(path, b), orOK(want)...)
}

func orOK(want []int) []int {
	if len(want) == 0 {
		return []int{http.StatusOK}
	}
	return want
}

// uniq makes a name no other test or run uses.
func uniq(prefix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixNano()%1e9, hex.EncodeToString(b))
}

// eventually retries check until it passes or the wait runs out, for things
// the worker does a moment later.
func eventually(t *testing.T, max time.Duration, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(max)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", max, what)
}

// str reads a string field from a decoded JSON object by dotted path.
func str(m map[string]any, path string) string {
	v := dig(m, path)
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func num(m map[string]any, path string) float64 {
	if f, ok := dig(m, path).(float64); ok {
		return f
	}
	return 0
}

func dig(m map[string]any, path string) any {
	var cur any = m
	for _, part := range strings.Split(path, ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = obj[part]
	}
	return cur
}

var tokenInLink = regexp.MustCompile(`(?:token|resetToken)=([A-Za-z0-9_\-]+)`)

// linkToken pulls the token out of the link in an email.
func linkToken(t *testing.T, e email) string {
	t.Helper()
	m := tokenInLink.FindStringSubmatch(e.Body)
	if m == nil {
		t.Fatalf("no token link in email %q: %s", e.Subject, truncate([]byte(e.Body)))
	}
	return m[1]
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
