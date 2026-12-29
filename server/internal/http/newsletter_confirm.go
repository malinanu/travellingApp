package httpapi

// Website emails (email plan E12, W1 and W2): the contact form's
// auto-reply and the newsletter's double opt-in, with the page its
// confirm link opens.

import (
	"context"
	"errors"
	"html/template"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/store/postgres"
)

// newsletterConfirmTTL is how long a newsletter confirm link works.
const newsletterConfirmTTL = 7 * 24 * time.Hour

// emailContactAutoReply tells someone who used the website contact form
// that the message arrived. At most one a day per address, so the form
// can't be used to flood someone's inbox, and the message itself is not
// repeated back.
func (s *Server) emailContactAutoReply(ctx context.Context, name, email string) {
	if noRealInbox(email) {
		return
	}
	addr := strings.ToLower(strings.TrimSpace(email))
	_ = s.queueEmail(ctx, outEmail{Key: emailWebContactAutoReply, To: email,
		Subject:        lifecycleSubject(emailWebContactAutoReply, "subject", nil),
		HTML:           renderEmail(contactAutoReplyMail(liveEmailCopy, firstNameOr(name, "there"))),
		IdempotencyKey: emailWebContactAutoReply + ":" + addr + ":" + colomboToday(time.Now()).Format("2006-01-02")})
}

// subscribeNewsletter stores a newsletter sign-up and emails its confirm
// link. An address that already confirmed gets nothing new; the answer is
// the same either way, so the form doesn't tell who is subscribed.
func (s *Server) subscribeNewsletter(w http.ResponseWriter, r *http.Request, email, source string) {
	ctx := r.Context()
	confirmed, err := s.Store.NewsletterConfirmed(ctx, email)
	if err != nil {
		storeErr(w, err)
		return
	}
	if !confirmed {
		token := newResetToken()
		if err := s.Store.CreateNewsletterLead(ctx, newID("lead_"), email, source, hashResetToken(token), time.Now().Add(newsletterConfirmTTL)); err != nil {
			storeErr(w, err)
			return
		}
		link := strings.TrimRight(s.PublicAPIURL, "/") + "/newsletter/confirm?token=" + token
		addr := strings.ToLower(email)
		_ = s.queueEmail(ctx, outEmail{Key: emailWebNewsletterConfirm, To: email,
			Subject:        lifecycleSubject(emailWebNewsletterConfirm, "subject", nil),
			HTML:           renderEmail(newsletterConfirmMail(liveEmailCopy, link)),
			IdempotencyKey: emailWebNewsletterConfirm + ":" + addr + ":" + colomboToday(time.Now()).Format("2006-01-02")})
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": "check_inbox"})
}

// registerNewsletterRoutes adds the page the confirm link opens.
func (s *Server) registerNewsletterRoutes(r chi.Router) {
	r.Get("/newsletter/confirm", s.handleNewsletterConfirmPage)
	r.Post("/newsletter/confirm", s.handleNewsletterConfirmPage)
}

// handleNewsletterConfirmPage: GET only shows a button (mail scanners open
// links by themselves), the button POSTs the token back to confirm.
func (s *Server) handleNewsletterConfirmPage(w http.ResponseWriter, r *http.Request) {
	data := verifyPageData{Token: r.URL.Query().Get("token")}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			status, data.Error = http.StatusBadRequest, "Could not read the form. Please try again."
		} else {
			data.Token = r.PostForm.Get("token")
			status, data.Error = s.confirmNewsletter(r.Context(), data.Token)
			data.Done = status == http.StatusOK
		}
	} else if data.Token == "" {
		status, data.Error = http.StatusBadRequest, "This link is incomplete. Please sign up again on our website."
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	if err := newsletterPageTmpl.Execute(w, data); err != nil {
		log.Printf("newsletter confirm: render page: %v", err)
	}
}

func (s *Server) confirmNewsletter(ctx context.Context, token string) (int, string) {
	if token == "" || len(token) > 200 {
		return http.StatusBadRequest, "This link is incomplete. Please sign up again on our website."
	}
	_, err := s.Store.ConfirmNewsletter(ctx, hashResetToken(token), time.Now())
	switch {
	case err == nil:
		return http.StatusOK, ""
	case errors.Is(err, postgres.ErrNotFound):
		return http.StatusNotFound, "We couldn't find this sign-up. Please sign up again on our website."
	case errors.Is(err, postgres.ErrNewsletterTokenExpired):
		return http.StatusGone, "This link has expired. Please sign up again on our website."
	}
	log.Printf("newsletter confirm: apply confirm link: %v", err)
	return http.StatusInternalServerError, "Something went wrong. Please try again in a minute."
}

var newsletterPageTmpl = template.Must(template.New("newsletter").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<meta name="color-scheme" content="light">
<title>Confirm your newsletter sign-up · ` + brand.Name + `</title>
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
      <h1>You're on the list</h1>
      <p class="lead">Thanks for confirming. The ` + brand.Name + ` newsletter will reach you about once a month.</p>
    </div>
  {{else}}
    <h1>Confirm your sign-up</h1>
    {{with .Error}}<p class="err" role="alert">{{.}}</p>{{else}}
    <p class="lead">Tap the button to start getting the ` + brand.Name + ` newsletter at this address.</p>
    <form method="post" action="/newsletter/confirm">
      <input type="hidden" name="token" value="{{.Token}}">
      <button type="submit">Confirm sign-up</button>
    </form>
    {{end}}
  {{end}}
  </div>
  <footer>` + brand.Name + ` · Sri Lanka travel, local spots</footer>
</main>
</body>
</html>
`))
