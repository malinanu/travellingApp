package observability

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	cases := []struct {
		in       string
		mustNot  []string
		mustKeep []string
	}{
		{"auth header Authorization: Bearer abcdefghijklmnop12345", []string{"abcdefghijklmnop12345"}, []string{"[REDACTED]"}},
		{"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0.abcdefSIGNATURE value", []string{"eyJhbGciOiJIUzI1NiJ9"}, []string{"value"}}, // gitleaks:allow (fake test value)
		{"GET /verify?token=s3cr3tvalue&lang=en", []string{"s3cr3tvalue"}, []string{"token=[REDACTED]", "lang=en"}},
		{"login failed password=hunter2 user=x", []string{"hunter2"}, []string{"password=[REDACTED]", "user=x"}},
		{`payload {"api_key":"AIzaSyD-1234567890","name":"Kandy"}`, []string{"AIzaSyD-1234567890"}, []string{`"api_key":"[REDACTED]"`, "Kandy"}}, // gitleaks:allow (fake test value)
		{"sms otp=839201 sent", []string{"839201"}, []string{"otp=[REDACTED]"}},
		{"resend status=422 code=404 code=not_found", nil, []string{"code=404", "code=not_found"}},
		{"verify code=839201", []string{"839201"}, nil},
		{"cache key=spotto:places:all miss", nil, []string{"key=spotto:places:all"}},
		{"maps key=AIzaSyABCDEF", []string{"AIzaSyABCDEF"}, nil},
		{"gemini tokens_in=1200 tokens_out=300", nil, []string{"tokens_in=1200", "tokens_out=300"}},
		{"card 4111 1111 1111 1111 declined", []string{"4111 1111 1111 1111"}, []string{"****1111"}},
		{"place id 1234567890123 ok", nil, []string{"1234567890123"}},
		{"mail to malin.j@gmail.com bounced", []string{"malin.j@gmail.com"}, []string{"m***@gmail.com"}},
		{"sms to +94771234567 failed", []string{"771234567"}, []string{"+94***67"}},
		{"sms to 0771234567 failed", []string{"0771234567"}, []string{"077***67"}},
		{"shipping_fee=250 design=blue", nil, []string{"shipping_fee=250", "design=blue"}},
		{"RESEND_API_KEY=set PAYHERE_SECRET=missing", nil, []string{"RESEND_API_KEY=set", "PAYHERE_SECRET=missing"}},
	}
	for _, c := range cases {
		got := Redact(c.in)
		for _, s := range c.mustNot {
			if strings.Contains(got, s) {
				t.Errorf("Redact(%q) = %q, still contains %q", c.in, got, s)
			}
		}
		for _, s := range c.mustKeep {
			if !strings.Contains(got, s) {
				t.Errorf("Redact(%q) = %q, want it to contain %q", c.in, got, s)
			}
		}
	}
}

func TestRedactingWriterWithLogger(t *testing.T) {
	var buf bytes.Buffer
	l := log.New(&RedactingWriter{Out: &buf}, "", 0)
	l.Printf("payhere notify failed md5sig=ABCDEF0123 order=%s", "ord_1")
	if strings.Contains(buf.String(), "ABCDEF0123") || !strings.Contains(buf.String(), "order=ord_1") {
		t.Fatalf("got %q", buf.String())
	}
}

func TestMaskHelpers(t *testing.T) {
	if got := MaskEmail("malin@example.com"); got != "m***@example.com" {
		t.Fatalf("MaskEmail = %q", got)
	}
	if got := MaskPhone("+94 77 123 4567"); got != "***67" {
		t.Fatalf("MaskPhone = %q", got)
	}
}
