package httpapi

import (
	"html/template"
	"log"
	"net/http"

	"github.com/spotto/server/internal/brand"
)

// handleVerifyEmailPage serves the browser page the confirm-your-email
// link opens. GET only shows a button: mail scanners and link previews
// open links on their own, and a GET that confirmed the address would let
// them do it for the user. The button POSTs the token back here, which
// confirms it through the same checks as POST /auth/verify-email.
func (s *Server) handleVerifyEmailPage(w http.ResponseWriter, r *http.Request) {
	data := verifyPageData{Token: r.URL.Query().Get("token")}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			status, data.Error = http.StatusBadRequest, "Could not read the form. Please try again."
		} else {
			data.Token = r.PostForm.Get("token")
			if st, msg := s.verifyEmail(r.Context(), data.Token); st != http.StatusOK {
				status, data.Error = st, msg
			} else {
				data.Done = true
			}
		}
	} else if data.Token == "" {
		status, data.Error = http.StatusBadRequest, "This link is incomplete. Ask the app for a new one."
	}

	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline' https://fonts.googleapis.com; font-src https://fonts.gstatic.com; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer") // keep the token out of Referer headers
	w.WriteHeader(status)
	if err := verifyPageTmpl.Execute(w, data); err != nil {
		log.Printf("verify email page: render template (status=%d): %v", status, err)
	}
}

type verifyPageData struct {
	Token string
	Error string
	Done  bool
}

var verifyPageTmpl = template.Must(template.New("verify").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<meta name="color-scheme" content="light">
<title>Confirm your email · ` + brand.Name + `</title>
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
      <h1>Email confirmed</h1>
      <p class="lead">Thanks. Your email address is confirmed, and you can head back to the ` + brand.Name + ` app.</p>
    </div>
  {{else}}
    <h1>Confirm your email</h1>
    {{with .Error}}<p class="err" role="alert">{{.}}</p>{{else}}
    <p class="lead">Tap the button to confirm this is the email address for your ` + brand.Name + ` account.</p>
    <form method="post" action="/verify-email">
      <input type="hidden" name="token" value="{{.Token}}">
      <button type="submit">Confirm my email</button>
    </form>
    {{end}}
  {{end}}
  </div>
  <footer>` + brand.Name + ` · Sri Lanka travel, local spots</footer>
</main>
</body>
</html>
`))
