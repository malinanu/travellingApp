package mail

import (
	"strings"
	"testing"
)

func TestInsertFooterLinks(t *testing.T) {
	body, err := Render(Email{Title: "Weekly report", Footer: "You're receiving this because you own a business."})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, FooterLinksMarker) {
		t.Fatal("Render left no footer-links marker")
	}
	if got := InsertFooterLinks(body, nil); strings.Contains(got, FooterLinksMarker) || strings.Contains(got, "Unsubscribe") {
		t.Errorf("no links: marker or link left in")
	}

	links := []Button{
		{Label: "Unsubscribe from these emails", URL: "https://api.test/unsubscribe/one-click?token=a.b&x=1"},
		{Label: "Email preferences", URL: "https://api.test/email-preferences?token=a.b"},
	}
	got := InsertFooterLinks(body, links)
	if strings.Contains(got, FooterLinksMarker) {
		t.Error("marker left in")
	}
	if !strings.Contains(got, `href="https://api.test/unsubscribe/one-click?token=a.b&amp;x=1"`) || !strings.Contains(got, ">Email preferences</a>") {
		t.Errorf("links missing or unescaped: %s", got)
	}
	// The links sit after the footer text, inside the footer cell.
	if strings.Index(got, "own a business.") > strings.Index(got, "Unsubscribe from these emails") {
		t.Error("links come before the footer text")
	}
	text := HTMLToText(got)
	if !strings.Contains(text, "Unsubscribe from these emails (https://api.test/unsubscribe/one-click?token=a.b&x=1)") {
		t.Errorf("text part lacks the link: %s", text)
	}

	// Hand-built HTML without the marker still gets the links.
	if got := InsertFooterLinks("<html><body><p>Hi</p></body></html>", links); !strings.Contains(got, "Email preferences</a></p></body>") {
		t.Errorf("no-marker body = %s", got)
	}
	if got := InsertFooterLinks("<p>Hi</p>", links[:1]); !strings.HasPrefix(got, "<p>Hi</p><p") || !strings.Contains(got, "Unsubscribe") {
		t.Errorf("fragment = %s", got)
	}
	if got := InsertFooterLinks("<p>Hi</p>", []Button{{Label: "x"}}); got != "<p>Hi</p>" {
		t.Errorf("empty link added: %s", got)
	}
	if strings.Contains(InsertFooterLinks(body, []Button{{Label: `<b>`, URL: `https://x.test/"><script>`}}), "<script>") {
		t.Error("link not escaped")
	}
}
