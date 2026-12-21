package mail

import (
	"html"
	"regexp"
	"strings"
)

var (
	reHidden   = regexp.MustCompile(`(?is)<(head|style|script|title)[^>]*>.*?</(head|style|script|title)>`)
	rePreheadr = regexp.MustCompile(`(?is)<div[^>]*display:\s*none[^>]*>.*?</div>`)
	reLink     = regexp.MustCompile(`(?is)<a\s[^>]*href="([^"]*)"[^>]*>(.*?)</a>`)
	reBreak    = regexp.MustCompile(`(?i)<br\s*/?>`)
	reBlockEnd = regexp.MustCompile(`(?i)</(p|h[1-6]|tr|div|li|table)>`)
	reCell     = regexp.MustCompile(`(?i)</td>`)
	reTag      = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpaces   = regexp.MustCompile(`[ \t\r\f\v]+`)
	reBlank    = regexp.MustCompile(`\n\s*\n\s*\n+`)
)

// HTMLToText turns an email's HTML into a readable plain-text part: links
// become "label (url)", paragraphs and rows become lines.
func HTMLToText(s string) string {
	if s == "" {
		return ""
	}
	s = reHidden.ReplaceAllString(s, "")
	s = rePreheadr.ReplaceAllString(s, "")
	s = reLink.ReplaceAllStringFunc(s, func(m string) string {
		parts := reLink.FindStringSubmatch(m)
		url := html.UnescapeString(parts[1])
		label := strings.TrimSpace(html.UnescapeString(reTag.ReplaceAllString(parts[2], "")))
		if label == "" || label == url {
			return url
		}
		return label + " (" + url + ")"
	})
	s = reBreak.ReplaceAllString(s, "\n")
	s = reBlockEnd.ReplaceAllString(s, "\n")
	s = reCell.ReplaceAllString(s, "  ")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(reSpaces.ReplaceAllString(l, " "))
	}
	s = strings.Join(lines, "\n")
	s = reBlank.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}
