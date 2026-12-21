package mail

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPrepareDefaultsAndValidation(t *testing.T) {
	m := New(Config{From: "Spotto <no-reply@mail.spotto.app>", ReplyTo: "support@spotto.app"})
	got, err := m.Prepare(Message{To: " a@b.co ", Subject: "Hi\r\nBcc: x@y.z", HTML: "<p>Hello <a href=\"https://x.y/z\">there</a></p>",
		Headers: map[string]string{"X-Ok": "1", "Bad: Header": "2"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.To != "a@b.co" || got.ReplyTo != "support@spotto.app" || !strings.Contains(got.From, "no-reply@mail.spotto.app") {
		t.Errorf("defaults: %+v", got)
	}
	if strings.ContainsAny(got.Subject, "\r\n") {
		t.Errorf("subject kept CRLF: %q", got.Subject)
	}
	if !strings.HasSuffix(got.MessageID, "@mail.spotto.app") {
		t.Errorf("message id %q", got.MessageID)
	}
	if got.Text != "Hello there (https://x.y/z)" {
		t.Errorf("text part %q", got.Text)
	}
	if _, ok := got.Headers["Bad: Header"]; ok || got.Headers["X-Ok"] != "1" {
		t.Errorf("headers %v", got.Headers)
	}
	if _, err := m.Prepare(Message{To: "not an address"}); !IsPermanent(err) {
		t.Errorf("bad address should be permanent, got %v", err)
	}
}

func TestLogProviderSendIsNoop(t *testing.T) {
	m := New(Config{})
	if m.Enabled() || m.Provider() != "log" {
		t.Fatalf("provider %s", m.Provider())
	}
	if err := m.Send("a@b.co", "s", "<p>x</p>"); err != nil {
		t.Fatalf("Send without provider should be nil, got %v", err)
	}
	if _, err := m.SendMessage(context.Background(), Message{To: "a@b.co"}); err != ErrNotConfigured {
		t.Fatalf("SendMessage without provider: %v", err)
	}
}

func TestResendSender(t *testing.T) {
	var gotReq map[string]any
	var gotKey, gotIdem string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("Authorization")
		gotIdem = r.Header.Get("Idempotency-Key")
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotReq)
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"id":"re_123"}`))
		} else {
			_, _ = w.Write([]byte(`{"name":"validation_error","message":"bad to"}`))
		}
	}))
	defer srv.Close()
	m := New(Config{From: "Spotto <no-reply@mail.spotto.app>", ResendAPIKey: "rk_test", ResendBaseURL: srv.URL})
	if m.Provider() != "resend" {
		t.Fatalf("provider %s", m.Provider())
	}
	id, err := m.SendMessage(context.Background(), Message{To: "a@b.co", Subject: "S", HTML: "<p>x</p>",
		IdempotencyKey: "eml_1", Tags: map[string]string{"email": "auth.password_reset"}})
	if err != nil || id != "re_123" {
		t.Fatalf("send: %q %v", id, err)
	}
	if gotKey != "Bearer rk_test" || gotIdem != "eml_1" {
		t.Errorf("headers: %q %q", gotKey, gotIdem)
	}
	tags := gotReq["tags"].([]any)[0].(map[string]any)
	if tags["value"] != "auth_password_reset" {
		t.Errorf("tag not cleaned: %v", tags)
	}
	if gotReq["text"] != "x" {
		t.Errorf("text part %v", gotReq["text"])
	}
	status = http.StatusUnprocessableEntity
	if _, err := m.SendMessage(context.Background(), Message{To: "a@b.co", HTML: "x"}); !IsPermanent(err) {
		t.Errorf("422 should be permanent: %v", err)
	}
	status = http.StatusTooManyRequests
	if _, err := m.SendMessage(context.Background(), Message{To: "a@b.co", HTML: "x"}); err == nil || IsPermanent(err) {
		t.Errorf("429 should be retryable: %v", err)
	}
}

// fakeSMTP is a tiny SMTP server that records one message.
func fakeSMTP(t *testing.T, rcptCode string) (addr string, got chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	got = make(chan string, 1)
	go func() {
		defer ln.Close()
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		say("220 fake")
		var data strings.Builder
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					got <- data.String()
					say("250 ok")
					continue
				}
				data.WriteString(line)
				continue
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				say("250 fake")
			case strings.HasPrefix(cmd, "RCPT"):
				say(rcptCode)
			case cmd == "DATA":
				inData = true
				say("354 go")
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestSMTPSender(t *testing.T) {
	addr, got := fakeSMTP(t, "250 ok")
	host, port, _ := net.SplitHostPort(addr)
	m := New(Config{Host: host, Port: port, From: "Spotto <no-reply@mail.spotto.app>", ReplyTo: "support@spotto.app"})
	if m.Provider() != "smtp" {
		t.Fatalf("provider %s", m.Provider())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id, err := m.SendMessage(ctx, Message{To: "a@b.co", Subject: "Héllo", HTML: "<p>Hi</p>"})
	if err != nil {
		t.Fatal(err)
	}
	raw := <-got
	for _, want := range []string{"Message-ID: <" + id + ">", "Reply-To: support@spotto.app", "Date: ", "multipart/alternative", "text/plain", "text/html", "Subject: =?utf-8?q?H=C3=A9llo?="} {
		if !strings.Contains(raw, want) {
			t.Errorf("message missing %q:\n%s", want, raw)
		}
	}

	addr2, _ := fakeSMTP(t, "550 no such user")
	host2, port2, _ := net.SplitHostPort(addr2)
	m2 := New(Config{Host: host2, Port: port2, From: "no-reply@mail.spotto.app"})
	if _, err := m2.SendMessage(ctx, Message{To: "a@b.co", HTML: "x"}); !IsPermanent(err) {
		t.Errorf("550 should be permanent: %v", err)
	}
}

func TestVerifyWebhook(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("test-secret-key"))
	body := []byte(`{"type":"email.bounced","data":{"email_id":"re_1","bounce":{"type":"Permanent","subType":"General","message":"no mailbox"}}}`)
	now := time.Unix(1_800_000_000, 0)
	h := http.Header{}
	h.Set("svix-id", "msg_1")
	h.Set("svix-timestamp", "1800000000")
	h.Set("svix-signature", "v1,AAAA "+SignWebhook(secret, "msg_1", 1_800_000_000, body))
	if err := VerifyWebhook(secret, h, body, now); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := VerifyWebhook(secret, h, append([]byte(" "), body...), now); err != ErrWebhookSignature {
		t.Errorf("tampered body: %v", err)
	}
	if err := VerifyWebhook(secret, h, body, now.Add(10*time.Minute)); err != ErrWebhookStale {
		t.Errorf("stale: %v", err)
	}
	h.Del("svix-signature")
	if err := VerifyWebhook(secret, h, body, now); err != ErrWebhookHeaders {
		t.Errorf("missing header: %v", err)
	}
	ev, err := ParseWebhookEvent(body)
	if err != nil || !ev.PermanentBounce() || ev.Data.EmailID != "re_1" || !strings.Contains(ev.Detail(), "no mailbox") {
		t.Errorf("event %+v %v", ev, err)
	}
}

func TestHTMLToText(t *testing.T) {
	html, err := Render(Email{Preheader: "hidden preheader", Title: "Reset your password", Intro: []string{"Tap below."},
		Button: Button{Label: "Reset", URL: "https://spotto.app/r?t=1"}})
	if err != nil {
		t.Fatal(err)
	}
	txt := HTMLToText(html)
	for _, want := range []string{"Reset your password", "Tap below.", "https://spotto.app/r?t=1"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text missing %q:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, "<") || strings.Contains(txt, "hidden preheader") {
		t.Errorf("text kept markup or preheader:\n%s", txt)
	}
}
