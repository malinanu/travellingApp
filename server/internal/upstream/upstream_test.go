package upstream

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMessage(t *testing.T) {
	cases := map[string]string{
		`{"error":{"message":"API key not valid","status":"INVALID_ARGUMENT"}}`:         "API key not valid",
		`{"error":"invalid_client","error_description":"Client Authentication failed"}`: "Client Authentication failed",
		`{"status":-1,"msg":"Unauthorized"}`:                                            "Unauthorized",
		`{"errors":[{"message":"rate limited"}]}`:                                       "rate limited",
		"  plain\n text  ": "plain text",
	}
	for body, want := range cases {
		if got := Message([]byte(body)); got != want {
			t.Errorf("Message(%q) = %q, want %q", body, got, want)
		}
	}
	if got := Message([]byte(strings.Repeat("x", 500))); len([]rune(got)) != maxMessage+1 {
		t.Errorf("long body not cut: %d runes", len([]rune(got)))
	}
	if got := Message([]byte(`{"message":"bad address someone@example.com"}`)); strings.Contains(got, "someone@") {
		t.Errorf("email not masked: %q", got)
	}
}

func TestScrubURL(t *testing.T) {
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://127.0.0.1:1/v1/media?key=SECRETKEY", nil)
	_, err := http.DefaultClient.Do(req)
	if err == nil {
		t.Skip("expected a connection error")
	}
	err = ScrubURL(err)
	if strings.Contains(err.Error(), "SECRETKEY") {
		t.Errorf("key still in error: %v", err)
	}
	var ue *url.Error
	if !errors.As(err, &ue) {
		t.Errorf("error lost its *url.Error: %T", err)
	}
	if ScrubURL(nil) != nil {
		t.Error("ScrubURL(nil) != nil")
	}
}
