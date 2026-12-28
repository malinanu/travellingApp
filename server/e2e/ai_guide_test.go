//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// TestLocalGuideChat walks the app's Local Guide screen over the API: a
// traveller asks the AI guide a question, gets an answer, and finds the
// conversation again when they come back. Gemini is the harness's
// stand-in, which answers with a fixed line.
func TestLocalGuideChat(t *testing.T) {
	tr := signUpTraveller(t)

	first := tr.mustPost("/guide/chat", map[string]any{
		"message": "Where can I get a good latte near Kandy lake?",
		"lat":     7.2906, "lng": 80.6337, "locationKnown": true,
	}, http.StatusOK).M(t)
	reply, convID := str(first, "reply"), str(first, "conversationId")
	if !strings.HasPrefix(reply, fakeGuideReply+" coffee") {
		t.Fatalf("guide reply = %q, want the stand-in's answer about coffee", reply)
	}
	if convID == "" {
		t.Fatalf("no conversationId in %v", first)
	}
	if !gemini.chatted("good latte near Kandy lake") {
		t.Fatal("the traveller's question never reached Gemini")
	}

	// A follow-up in the same conversation.
	second := tr.mustPost("/guide/chat", map[string]any{
		"conversationId": convID, "message": "And somewhere for yoga after?",
		"lat": 7.2906, "lng": 80.6337, "locationKnown": true,
	}, http.StatusOK).M(t)
	if got := str(second, "conversationId"); got != convID {
		t.Fatalf("follow-up started a new conversation %q, want %q", got, convID)
	}
	if !strings.HasPrefix(str(second, "reply"), fakeGuideReply+" yoga") {
		t.Fatalf("follow-up reply = %q", str(second, "reply"))
	}

	// Coming back to the screen shows the conversation.
	latest := tr.mustGet("/guide/conversations/latest")
	for _, want := range []string{"good latte near Kandy lake", "somewhere for yoga", fakeGuideReply + " yoga"} {
		if !strings.Contains(string(latest.Body), want) {
			t.Fatalf("latest conversation is missing %q: %s", want, truncate(latest.Body))
		}
	}

	t.Run("an empty message is refused", func(t *testing.T) {
		must(t, tr.post("/guide/chat", map[string]any{"message": "  "}), http.StatusBadRequest)
	})
	t.Run("clearing the conversation empties the screen", func(t *testing.T) {
		tr.mustPost("/guide/conversations/clear", map[string]any{}, http.StatusOK)
		r := tr.get("/guide/conversations/latest")
		if strings.Contains(string(r.Body), "good latte") {
			t.Fatalf("cleared conversation still shows: %d %s", r.Status, truncate(r.Body))
		}
	})
}
