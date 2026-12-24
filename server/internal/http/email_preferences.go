package httpapi

// Email preferences (E10): which optional emails a traveller or vendor
// gets, built on the one-click unsubscribe in email_unsubscribe.go.
//
// Every optional email (category notification or marketing) belongs to
// exactly one topic, and one switch turns that topic off:
//
//   - A vendor email that has a toggle on the vendor portal's account
//     page (payouts, weekly report, growth tips; later redemptions and
//     reviews) is gated by that toggle (the users.notify_* column), so the
//     portal, the unsubscribe link and the preferences page all show and
//     change the same switch.
//   - Every other optional email is gated by its category's row in
//     email_unsubscribes ("notification" or "marketing").
//
// The topic is what the List-Unsubscribe token names, what the visible
// footer links in the email point at, and what the worker checks at send
// time. Security and transactional email has no topic and always goes.
//
// Travellers change theirs in the app (GET/PUT /me/email-prefs), vendors
// on the portal's account page, and anyone from the "Email preferences"
// link at the bottom of an optional email (GET/POST /email-preferences),
// which needs no sign-in, only the signed token from that email.

import (
	"context"
	"errors"
	"html"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/mail"
	"github.com/spotto/server/internal/store/postgres"
)

const emailPreferencesPath = "/email-preferences"

// Topics. The category topics are the email_unsubscribes categories; the
// others are the vendor toggles (postgres.IsNotifyPref).
const (
	topicNotification = postgres.EmailNotification
	topicMarketing    = postgres.EmailMarketing
	topicPayouts      = "payouts"
	topicWeeklyReport = "weekly_report"
	topicRedemptions  = "redemptions"
	topicReviews      = "reviews"
	topicGrowthTips   = "growth_tips"
)

// emailKindTopic gates catalogue emails by a vendor toggle. When the
// redemption and review emails are added, map them to topicRedemptions
// and topicReviews here and the toggles start applying to them.
var emailKindTopic = map[string]string{
	emailVendorPayoutPaid:   topicPayouts,
	emailVendorWeeklyReport: topicWeeklyReport,
}

// validEmailTopic reports whether a token or request may name topic.
func validEmailTopic(topic string) bool {
	return postgres.Unsubscribable(topic) || postgres.IsNotifyPref(topic)
}

// emailTopicFor returns the topic that turns this email off, or "" for
// mail that can't be turned off.
func emailTopicFor(key, category string) string {
	if !postgres.Unsubscribable(category) {
		return ""
	}
	if t, ok := emailKindTopic[key]; ok {
		return t
	}
	// Marketing to vendors is the account page's "Growth tips".
	if category == postgres.EmailMarketing && emailCatalogByKey[key].Audience == "vendor" {
		return topicGrowthTips
	}
	return category
}

// emailTopicInfo is one switch as the app, the portal and the web page
// show it.
type emailTopicInfo struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	About string `json:"about"`
	On    bool   `json:"on"`
}

// emailTopicsFor lists the switches a user has, in display order.
// Redemption and review toggles are left out until those emails exist;
// they live on the portal page, where they also gate push.
func emailTopicsFor(role domain.Role) []emailTopicInfo {
	if role == domain.RoleVendor {
		return []emailTopicInfo{
			{Key: topicNotification, Label: "Booking emails", About: "New and cancelled bookings"},
			{Key: topicPayouts, Label: "Payout emails", About: "When a payout is sent to your bank"},
			{Key: topicWeeklyReport, Label: "Weekly report", About: "Your numbers every Monday morning"},
			{Key: topicGrowthTips, Label: "Growth tips", About: "Occasional marketing ideas"},
		}
	}
	return []emailTopicInfo{
		{Key: topicNotification, Label: "Updates by email", About: "Optional emails about your trips and saved places"},
		{Key: topicMarketing, Label: "News and offers", About: "Occasional news, deals and new features from " + brand.Name},
	}
}

// emailTopicLabel says in plain words what the person stops getting.
func emailTopicLabel(topic string) string {
	switch topic {
	case topicMarketing:
		return "news and offers emails"
	case topicPayouts:
		return "payout emails"
	case topicWeeklyReport:
		return "weekly report emails"
	case topicGrowthTips:
		return "growth tips emails"
	case topicRedemptions:
		return "redemption alert emails"
	case topicReviews:
		return "new review emails"
	}
	return "notification emails (reports and booking and payout updates)"
}

// notifyPrefOn reads a vendor toggle from the user.
func notifyPrefOn(u domain.User, topic string) bool {
	switch topic {
	case topicPayouts:
		return u.NotifyPayouts
	case topicWeeklyReport:
		return u.NotifyWeeklyReport
	case topicRedemptions:
		return u.NotifyRedemptions
	case topicReviews:
		return u.NotifyReviews
	case topicGrowthTips:
		return u.NotifyGrowthTips
	}
	return true
}

// emailTopicOff reports whether the user turned this topic off. A user
// that no longer exists counts as off: there is no one to email.
func (s *Server) emailTopicOff(ctx context.Context, userID, topic string) (bool, error) {
	if postgres.IsNotifyPref(topic) {
		u, err := s.Store.UserByID(ctx, userID)
		if errors.Is(err, postgres.ErrNotFound) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return !notifyPrefOn(u, topic), nil
	}
	return s.Store.EmailUnsubscribed(ctx, userID, topic)
}

// setEmailTopic turns a topic on or off for the user. source says where
// an opt-out came from (one_click, page, app, portal).
func (s *Server) setEmailTopic(ctx context.Context, userID, topic string, on bool, source string) error {
	if postgres.IsNotifyPref(topic) {
		return s.Store.SetNotificationPref(ctx, userID, topic, on)
	}
	if on {
		return s.Store.RemoveEmailUnsubscribe(ctx, userID, topic)
	}
	return s.Store.AddEmailUnsubscribe(ctx, userID, topic, source)
}

// emailTopicsState is the user's switches with their current values.
func (s *Server) emailTopicsState(ctx context.Context, u domain.User) ([]emailTopicInfo, error) {
	off, err := s.Store.EmailUnsubscribedCategories(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	topics := emailTopicsFor(u.Role)
	for i, t := range topics {
		if postgres.IsNotifyPref(t.Key) {
			topics[i].On = notifyPrefOn(u, t.Key)
		} else {
			topics[i].On = !off[t.Key]
		}
	}
	return topics, nil
}

// topicListed reports whether the user's switch list has topic.
func topicListed(topics []emailTopicInfo, topic string) bool {
	for _, t := range topics {
		if t.Key == topic {
			return true
		}
	}
	return false
}

// emailRecord is outEmail.record plus the visible unsubscribe and
// preferences links at the bottom of optional email.
func (s *Server) emailRecord(e outEmail) postgres.NewEmail {
	rec := e.record()
	links := s.emailFooterLinks(rec.ToUserID, rec.Key, rec.Category)
	rec.HTML = mail.InsertFooterLinks(rec.HTML, links)
	if links != nil {
		rec.Text = mail.HTMLToText(rec.HTML)
	}
	return rec
}

// emailFooterLinks returns the "Unsubscribe" and "Email preferences"
// links for an optional email, or nil when it has none (security or
// transactional mail, no known user, no https API URL to link to).
func (s *Server) emailFooterLinks(userID, key, category string) []mail.Button {
	tok := s.unsubscribeToken(userID, key, category)
	if tok == "" {
		return nil
	}
	base := strings.TrimRight(s.PublicAPIURL, "/")
	q := "?token=" + url.QueryEscape(tok)
	return []mail.Button{
		{Label: "Unsubscribe from these emails", URL: base + unsubscribePath + q},
		{Label: "Email preferences", URL: base + emailPreferencesPath + q},
	}
}

func (s *Server) registerEmailPreferenceRoutes(r chi.Router) {
	r.Get(emailPreferencesPath, s.handleEmailPreferencesPage)
	r.Post(emailPreferencesPath, s.handleEmailPreferencesPage)
}

// registerMyEmailPrefsRoutes adds the signed-in endpoints the app and the
// vendor portal use.
func (s *Server) registerMyEmailPrefsRoutes(r chi.Router) {
	r.Get("/me/email-prefs", s.handleGetMyEmailPrefs)
	r.Put("/me/email-prefs", s.handlePutMyEmailPrefs)
}

// handleGetMyEmailPrefs lists the signed-in user's email switches.
func (s *Server) handleGetMyEmailPrefs(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "An unexpected error occurred. Please try again later.")
		return
	}
	topics, err := s.emailTopicsState(r.Context(), u)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "An unexpected error occurred. Please try again later.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"topics": topics})
}

// handlePutMyEmailPrefs turns one switch on or off: {"key": "marketing",
// "on": false}. It answers with the whole list, as GET does.
func (s *Server) handlePutMyEmailPrefs(w http.ResponseWriter, r *http.Request) {
	c := auth.FromContext(r.Context())
	var req struct {
		Key string `json:"key"`
		On  *bool  `json:"on"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	u, err := s.Store.UserByID(r.Context(), c.Subject)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "An unexpected error occurred. Please try again later.")
		return
	}
	if req.On == nil || !topicListed(emailTopicsFor(u.Role), req.Key) {
		writeErr(w, http.StatusBadRequest, "Unknown email setting.")
		return
	}
	source := "app"
	if u.Role == domain.RoleVendor {
		source = "portal"
	}
	if err := s.setEmailTopic(r.Context(), u.ID, req.Key, *req.On, source); err != nil {
		log.Printf("email prefs user=%s %s=%v: %v", u.ID, req.Key, *req.On, err)
		writeErr(w, http.StatusInternalServerError, "An unexpected error occurred. Please try again later.")
		return
	}
	s.handleGetMyEmailPrefs(w, r)
}

type emailPrefsPageData struct {
	Token  string
	Topics []emailTopicInfo
	Error  string
	Saved  bool
}

// handleEmailPreferencesPage is the page the footer's "Email preferences"
// link opens. GET shows the user's switches; POST (the page's own Save
// button) saves them. The token from any optional email sent to the user
// opens it, so no sign-in is needed. Link scanners only GET, which
// changes nothing.
func (s *Server) handleEmailPreferencesPage(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if token == "" {
			token = r.FormValue("token")
		}
	}
	data := emailPrefsPageData{Token: token}
	status := http.StatusOK
	const tryAgain = "We couldn't save that just now. Please try again in a minute."
	userID, _, err := parseUnsubscribeToken(s.unsubscribeKey(), token)
	var u domain.User
	if err == nil {
		if s.Store == nil {
			err = errors.New("no store")
		} else {
			u, err = s.Store.UserByID(r.Context(), userID)
		}
	}
	switch {
	case err != nil:
		status, data.Error = http.StatusBadRequest, "This link isn't valid. Open the newest email from "+brand.Name+" and use the link in it."
		if !errors.Is(err, errBadUnsubscribeToken) && !errors.Is(err, postgres.ErrNotFound) {
			log.Printf("email preferences page: %v", err)
			status, data.Error = http.StatusServiceUnavailable, tryAgain
		}
	case r.Method == http.MethodPost:
		for _, t := range emailTopicsFor(u.Role) {
			on := r.PostFormValue("on_"+t.Key) != ""
			if err := s.setEmailTopic(r.Context(), u.ID, t.Key, on, "page"); err != nil {
				log.Printf("email preferences page user=%s %s=%v: %v", u.ID, t.Key, on, err)
				status, data.Error = http.StatusInternalServerError, tryAgain
				break
			}
		}
		if data.Error == "" {
			data.Saved = true
			log.Printf("email preferences: user=%s saved from the web page", u.ID)
		}
	}
	if u.ID != "" {
		if topics, err := s.emailTopicsState(r.Context(), u); err != nil {
			log.Printf("email preferences page user=%s: %v", u.ID, err)
			data.Saved = false
			if data.Error == "" {
				status, data.Error = http.StatusServiceUnavailable, tryAgain
			}
		} else {
			data.Topics = topics
		}
	}
	writeBrandPageHeaders(w)
	w.WriteHeader(status)
	if err := emailPrefsPageTmpl.Execute(w, data); err != nil {
		log.Printf("email preferences page render: %v", err)
	}
}

// writeBrandPageHeaders sets the headers of the token pages: no caching,
// no Referer (the token is in the URL), not indexed.
func writeBrandPageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex")
}

// prefsLinkHTML is the "Manage all email preferences" link for a token,
// for the unsubscribe page.
func prefsLinkHTML(token string) template.HTML {
	if token == "" {
		return ""
	}
	return template.HTML(`<p class="lead"><a href="` + html.EscapeString(emailPreferencesPath+"?token="+url.QueryEscape(token)) + `">Manage all email preferences</a></p>`)
}

var emailPrefsPageTmpl = template.Must(template.New("email-prefs").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<meta name="color-scheme" content="light">
<title>Email preferences · ` + brand.Name + `</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Fredoka:wght@500;600;700&family=Nunito:wght@400;600;700;800&display=swap">
` + brandPageStyle + `
<style>
.pref{display:flex;align-items:flex-start;gap:12px;padding:12px 0;border-top:1px solid #E7E1D4;cursor:pointer}
.pref:first-of-type{border-top:0}
.pref input{width:20px;height:20px;margin-top:2px;accent-color:#0B6F86;flex-shrink:0}
.pref b{display:block}
.pref small{color:#6C8582}
</style>
</head>
<body>
<main>
  <header><p class="brand">` + brand.Name + `<span>.</span></p></header>
  <div class="body">
    <h1>Email preferences</h1>
    {{with .Error}}<p class="err" role="alert">{{.}}</p>{{end}}
    {{if .Topics}}
    {{if .Saved}}<p class="lead" role="status">Saved. Your choices apply to the next emails we send.</p>{{end}}
    <form method="post" action="` + emailPreferencesPath + `">
      <input type="hidden" name="token" value="{{.Token}}">
      {{range .Topics}}
      <label class="pref"><input type="checkbox" name="on_{{.Key}}" value="1"{{if .On}} checked{{end}}><span><b>{{.Label}}</b><small>{{.About}}</small></span></label>
      {{end}}
      <button type="submit">Save</button>
    </form>
    <p class="lead">Emails about your account's security, bookings and payments always come, because you need those.</p>
    {{end}}
  </div>
  <footer>` + brand.Name + ` · Sri Lanka travel, local spots</footer>
</main>
</body>
</html>
`))
