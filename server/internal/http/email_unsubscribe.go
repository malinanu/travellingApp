package httpapi

// One-click unsubscribe (RFC 8058) for notification and marketing email.
//
// Every email of those categories sent to a known user carries
//
//	List-Unsubscribe: <https://API/unsubscribe/one-click?token=...>
//	List-Unsubscribe-Post: List-Unsubscribe=One-Click
//
// The token is the user id and the category, signed with a key derived
// from JWT_SECRET, so it is checked without a database lookup and can't
// be forged or moved to another user or category. A mail client's
// one-click POST (or the button on the GET page) records the opt-out in
// email_unsubscribes, and the email worker then skips that category for
// that user. Security and transactional email never gets the headers and
// is never skipped. What the token names is the email's topic
// (email_preferences.go): its category, or the vendor toggle that gates
// it. The page that confirms an unsubscribe can undo it.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

const unsubscribePath = "/unsubscribe/one-click"

// unsubscribeTokenVersion lets the token format change later without old
// links breaking silently.
const unsubscribeTokenVersion = "1"

var errBadUnsubscribeToken = errors.New("unsubscribe: invalid token")

func (s *Server) registerUnsubscribeRoutes(r chi.Router) {
	r.Get(unsubscribePath, s.handleUnsubscribe)
	r.Post(unsubscribePath, s.handleUnsubscribe)
}

// unsubscribeKey is the HMAC key for unsubscribe tokens; nil without a
// signing secret (some unit tests), which turns the headers off.
func (s *Server) unsubscribeKey() []byte {
	return s.Tokens.DeriveKey("email-unsubscribe")
}

// signUnsubscribeToken encodes userID and topic (a category or a vendor
// toggle, see email_preferences.go) and signs them.
func signUnsubscribeToken(key []byte, userID, category string) string {
	payload := unsubscribeTokenVersion + "|" + userID + "|" + category
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(payload)) + "." + enc.EncodeToString(unsubscribeMAC(key, payload))
}

func unsubscribeMAC(key []byte, payload string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return m.Sum(nil)[:16] // 128 bits keeps the link short
}

// parseUnsubscribeToken checks a token's signature and returns what it
// was issued for.
func parseUnsubscribeToken(key []byte, token string) (userID, category string, err error) {
	if len(key) == 0 || len(token) > 512 {
		return "", "", errBadUnsubscribeToken
	}
	p, sig, ok := strings.Cut(strings.TrimSpace(token), ".")
	if !ok {
		return "", "", errBadUnsubscribeToken
	}
	enc := base64.RawURLEncoding
	raw, err1 := enc.DecodeString(p)
	mac, err2 := enc.DecodeString(sig)
	if err1 != nil || err2 != nil || !hmac.Equal(mac, unsubscribeMAC(key, string(raw))) {
		return "", "", errBadUnsubscribeToken
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 || parts[0] != unsubscribeTokenVersion || parts[1] == "" || !validEmailTopic(parts[2]) {
		return "", "", errBadUnsubscribeToken
	}
	return parts[1], parts[2], nil
}

// unsubscribeToken is the signed token for an email's topic, or "" when
// it gets no unsubscribe link: security or transactional mail, no known
// recipient user, or no public https API URL to link to (RFC 8058
// requires https for one-click).
func (s *Server) unsubscribeToken(userID, emailKey, category string) string {
	topic := emailTopicFor(emailKey, category)
	key := s.unsubscribeKey()
	if userID == "" || topic == "" || len(key) == 0 || !strings.HasPrefix(s.PublicAPIURL, "https://") {
		return ""
	}
	return signUnsubscribeToken(key, userID, topic)
}

// listUnsubscribeHeaders returns the RFC 8058 headers for an email, or
// nil when it shouldn't carry them (see unsubscribeToken).
func (s *Server) listUnsubscribeHeaders(userID, emailKey, category string) map[string]string {
	tok := s.unsubscribeToken(userID, emailKey, category)
	if tok == "" {
		return nil
	}
	link := strings.TrimRight(s.PublicAPIURL, "/") + unsubscribePath + "?token=" + url.QueryEscape(tok)
	value := "<" + link + ">"
	if to := strings.TrimSpace(s.UnsubscribeMailto); to != "" && strings.Contains(to, "@") && !strings.ContainsAny(to, "<>,\r\n ") {
		value += ", <mailto:" + to + "?subject=unsubscribe>"
	}
	return map[string]string{
		"List-Unsubscribe":      value,
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
	}
}

// outgoingEmail builds the provider message for a logged email, with the
// unsubscribe headers where they apply.
func (s *Server) outgoingEmail(id string, e postgres.NewEmail) mail.Message {
	msg := emailToMessage(id, e)
	if h := s.listUnsubscribeHeaders(e.ToUserID, e.Key, e.Category); h != nil {
		if msg.Headers == nil {
			msg.Headers = map[string]string{}
		}
		for k, v := range h {
			msg.Headers[k] = v
		}
	}
	s.applyBroadcastMessage(&msg, e) // marketing From, broadcast unsubscribe link (email_broadcasts.go)
	return msg
}

// emailOptedOut reports whether the recipient turned off this email's
// topic. Always false for security and transactional mail.
func (s *Server) emailOptedOut(ctx context.Context, userID, emailKey, category string) (bool, error) {
	topic := emailTopicFor(emailKey, category)
	if s.Store == nil || userID == "" || topic == "" {
		return false, nil
	}
	return s.emailTopicOff(ctx, userID, topic)
}

type unsubscribePageData struct {
	Token string
	What  string
	Error string
	Done  bool
	// Undone: the person pressed Undo, and the emails are back on.
	Undone bool
	Prefs  template.HTML
}

// handleUnsubscribe serves the List-Unsubscribe link. A POST is the
// one-click unsubscribe (RFC 8058) from a mail client, or the page's own
// button: it needs no sign-in, only a valid token. A GET only shows the
// button, because mail scanners and link previews open links by
// themselves and must not unsubscribe anyone. The confirmation has an
// Undo button, a POST with action=resubscribe, that turns the topic back
// on.
func (s *Server) handleUnsubscribe(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if token == "" {
			token = r.FormValue("token") // urlencoded or multipart
		}
	}
	data := unsubscribePageData{Token: token}
	status := http.StatusOK
	userID, topic, err := parseUnsubscribeToken(s.unsubscribeKey(), token)
	switch {
	case err != nil:
		status, data.Error = http.StatusBadRequest, "This unsubscribe link isn't valid. Open the newest email from "+brand.Name+" and use the link in it."
	case r.Method == http.MethodPost:
		data.What, data.Prefs = emailTopicLabel(topic), prefsLinkHTML(token)
		resubscribe := r.PostFormValue("action") == "resubscribe"
		if s.Store == nil {
			status, data.Error = http.StatusServiceUnavailable, "We couldn't save that just now. Please try again in a minute."
		} else if err := s.setEmailTopic(r.Context(), userID, topic, resubscribe, unsubscribeSource(r)); err != nil {
			log.Printf("unsubscribe: save choice user=%s topic=%s resubscribe=%v: %v", userID, topic, resubscribe, err)
			status, data.Error = http.StatusInternalServerError, "We couldn't save that just now. Please try again in a minute."
		} else if resubscribe {
			log.Printf("unsubscribe: user=%s turned %s email back on", userID, topic)
			data.Undone = true
		} else {
			log.Printf("unsubscribe: user=%s turned off %s email", userID, topic)
			data.Done = true
		}
	default:
		data.What, data.Prefs = emailTopicLabel(topic), prefsLinkHTML(token)
	}

	writeBrandPageHeaders(w) // no-referrer keeps the token out of Referer headers
	w.WriteHeader(status)
	if err := unsubscribePageTmpl.Execute(w, data); err != nil {
		log.Printf("unsubscribe: render page user=%s topic=%s: %v", orDash(userID), orDash(topic), err)
	}
}

// unsubscribeSource records how the opt-out came in: a mail client's
// one-click POST carries List-Unsubscribe=One-Click in its body.
func unsubscribeSource(r *http.Request) string {
	if r.PostFormValue("List-Unsubscribe") == "One-Click" {
		return "one_click"
	}
	return "page"
}

var unsubscribePageTmpl = template.Must(template.New("unsubscribe").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<meta name="color-scheme" content="light">
<title>Unsubscribe · ` + brand.Name + `</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Fredoka:wght@500;600;700&family=Nunito:wght@400;600;700;800&display=swap">
` + brandPageStyle + `
</head>
<body>
<main>
  <header><p class="brand">` + brand.Name + `<span>.</span></p></header>
  <div class="body">
  {{if .Done}}
    <div class="done">
      <div class="badge" aria-hidden="true">&#10003;</div>
      <h1>You're unsubscribed</h1>
      <p class="lead">We won't send you any more {{.What}}. Emails about your account's security, bookings and payments still come, because you need those.</p>
    </div>
    <form method="post" action="` + unsubscribePath + `">
      <input type="hidden" name="token" value="{{.Token}}">
      <input type="hidden" name="action" value="resubscribe">
      <button type="submit">Undo</button>
    </form>
    {{.Prefs}}
  {{else if .Undone}}
    <div class="done">
      <div class="badge" aria-hidden="true">&#10003;</div>
      <h1>You're subscribed again</h1>
      <p class="lead">We'll keep sending you {{.What}}.</p>
    </div>
    {{.Prefs}}
  {{else}}
    <h1>Unsubscribe</h1>
    {{with .Error}}<p class="err" role="alert">{{.}}</p>{{else}}
    <p class="lead">Stop getting {{.What}} from ` + brand.Name + `? Emails about your account's security, bookings and payments still come.</p>
    <form method="post" action="` + unsubscribePath + `">
      <input type="hidden" name="token" value="{{.Token}}">
      <button type="submit">Unsubscribe</button>
    </form>
    {{.Prefs}}
    {{end}}
  {{end}}
  </div>
  <footer>` + brand.Name + ` · Sri Lanka travel, local spots</footer>
</main>
</body>
</html>
`))

// unsubscribedDetail is the email log's note for a skipped send.
func unsubscribedDetail(category string) string {
	return "recipient unsubscribed from " + category + " email"
}
