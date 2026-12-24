package mail

import (
	"html"
	"strings"
)

// FooterLinksMarker is where Render leaves room for links that are only
// known when the email is queued, such as a recipient's own unsubscribe
// and email-preferences links. InsertFooterLinks fills it in. It is an
// empty element rather than a comment because html/template drops
// comments, and left in place it shows nothing.
const FooterLinksMarker = `<span data-footer-links=""></span>`

// InsertFooterLinks puts links (label and URL) into the email's footer, at
// FooterLinksMarker, separated by dots. With no links it just removes the
// marker. HTML without the marker (an email built by hand) gets the links
// as a small paragraph before </body>, or at the end.
func InsertFooterLinks(body string, links []Button) string {
	if len(links) == 0 {
		return strings.Replace(body, FooterLinksMarker, "", 1)
	}
	parts := make([]string, 0, len(links))
	for _, l := range links {
		if l.URL == "" || l.Label == "" {
			continue
		}
		parts = append(parts, `<a href="`+html.EscapeString(l.URL)+`" style="color:#0B6F86;text-decoration:underline;">`+html.EscapeString(l.Label)+`</a>`)
	}
	if len(parts) == 0 {
		return strings.Replace(body, FooterLinksMarker, "", 1)
	}
	joined := strings.Join(parts, " &middot; ")
	if strings.Contains(body, FooterLinksMarker) {
		return strings.Replace(body, FooterLinksMarker, "<br>"+joined, 1)
	}
	p := `<p style="font-size:12px;color:#6C8582;">` + joined + `</p>`
	if i := strings.LastIndex(strings.ToLower(body), "</body>"); i >= 0 {
		return body[:i] + p + body[i:]
	}
	return body + p
}
