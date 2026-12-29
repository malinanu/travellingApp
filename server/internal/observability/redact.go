package observability

import (
	"io"
	"log"
	"regexp"
	"strings"
	"sync"
)

// Log redaction.
//
// Every log line the API and worker write goes through RedactingWriter
// (installed by InstallLogRedaction), so a credential or a person's contact
// details that slip into a log message are masked before they reach stdout,
// Portainer or any log shipper. This is a safety net, not the main rule:
// code should still never log secrets on purpose.
//
// What is masked:
//   - Bearer / Basic authorization values and JWTs
//   - key=value and "key":"value" pairs whose key names a secret
//     (password, token, secret, api_key, otp, code, signature, ...)
//   - card-like numbers (13-19 digits)
//   - email addresses (kept as m***@domain so a developer can still tell
//     which mailbox domain failed)
//   - phone numbers (+94 77 *** **67 style: last two digits kept)

var (
	reBearer = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	reJWT    = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}`)
	// secretKeys matches the key part of key=value / "key": "value" pairs.
	secretKeys = `(?:[a-z0-9_-]*(?:password|passwd|secret|token|apikey|api_key|api-key|access_key|private_key|signature|md5sig|authorization|cookie|session_id|card_number)[a-z0-9_-]*|otp|pin|pwd|sig|cvv|cvc|code|key)`
	reKV       = regexp.MustCompile(`(?i)\b(` + secretKeys + `)(\s*[=:]\s*)([^\s&,;"'}\]]+)`)
	reJSONKV   = regexp.MustCompile(`(?i)"(` + secretKeys + `)"(\s*:\s*)"([^"]*)"`)
	reCard     = regexp.MustCompile(`\b(?:\d[ -]?){13,19}\b`)
	reEmail    = regexp.MustCompile(`\b([A-Za-z0-9._%+-])[A-Za-z0-9._%+-]*@([A-Za-z0-9.-]+\.[A-Za-z]{2,})\b`)
	// Sri Lankan and other international numbers written with a + prefix,
	// plus local 07X numbers. Kept narrow so ids and counts don't match.
	rePhone = regexp.MustCompile(`(\+\d{1,3}[\s-]?)\d[\d\s-]{6,12}(\d{2})\b|\b0(7\d)[\s-]?\d{3}[\s-]?\d{2}(\d{2})\b`)
)

const redacted = "[REDACTED]"

// Redact masks secrets and personal data in s. It is safe to call on any
// string and is cheap enough for every log line.
func Redact(s string) string {
	if s == "" {
		return s
	}
	s = reBearer.ReplaceAllString(s, "$1 "+redacted)
	s = reJWT.ReplaceAllString(s, redacted)
	s = reJSONKV.ReplaceAllStringFunc(s, func(m string) string {
		sub := reJSONKV.FindStringSubmatch(m)
		if keepValue(sub[1], sub[3]) {
			return m
		}
		return `"` + sub[1] + `"` + sub[2] + `"` + redacted + `"`
	})
	s = reKV.ReplaceAllStringFunc(s, func(m string) string {
		sub := reKV.FindStringSubmatch(m)
		if keepValue(sub[1], sub[3]) {
			return m
		}
		return sub[1] + sub[2] + redacted
	})
	s = reCard.ReplaceAllStringFunc(s, func(m string) string {
		digits := onlyDigits(m)
		if len(digits) < 13 || !luhn(digits) {
			return m
		}
		return "[CARD ****" + digits[len(digits)-4:] + "]"
	})
	s = reEmail.ReplaceAllString(s, "$1***@$2")
	s = rePhone.ReplaceAllStringFunc(s, func(m string) string {
		sub := rePhone.FindStringSubmatch(m)
		if sub[1] != "" {
			return sub[1] + "***" + sub[2]
		}
		return "0" + sub[3] + "***" + sub[4]
	})
	return s
}

// keepValue decides whether a matched key=value pair is actually harmless.
// "code" and "key" are ambiguous: status=... code=404 or cache key=spotto:x
// are useful, while ?code=839201 (an OTP) or key=AIza... are not.
func keepValue(key, val string) bool {
	k := strings.ToLower(key)
	if val == "" || val == redacted {
		return true
	}
	switch k {
	case "code":
		// HTTP / error codes: short numbers (<= 3 digits) or snake_case
		// words like code=not_found.
		if len(val) <= 3 && onlyDigits(val) == val {
			return true
		}
		if isWordCode(val) {
			return true
		}
		return false
	case "key":
		// Cache / storage keys we write ourselves start with our prefixes.
		return strings.HasPrefix(val, "spotto:") || strings.Contains(val, "/")
	}
	// Counters that happen to contain a secret word (tokens_in=120,
	// token_count=3) are numbers, not credentials.
	if onlyDigits(val) == val && (strings.Contains(k, "tokens") || strings.HasSuffix(k, "count") || strings.HasSuffix(k, "_ms")) {
		return true
	}
	// Booleans and "set"/"missing" flags say whether a secret exists,
	// never what it is.
	switch strings.ToLower(val) {
	case "true", "false", "set", "unset", "missing", "configured", "none", "yes", "no":
		return true
	}
	return false
}

func isWordCode(s string) bool {
	if len(s) == 0 || len(s) > 40 {
		return false
	}
	hasLetter := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			hasLetter = true
		case r == '_' || r == '.':
		default:
			return false
		}
	}
	return hasLetter
}

func onlyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func luhn(d string) bool {
	sum, alt := 0, false
	for i := len(d) - 1; i >= 0; i-- {
		n := int(d[i] - '0')
		if alt {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
		alt = !alt
	}
	return sum%10 == 0
}

// MaskEmail returns a log-safe form of an email address (m***@gmail.com).
func MaskEmail(email string) string {
	email = strings.TrimSpace(email)
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		if email == "" {
			return ""
		}
		return "***"
	}
	return email[:1] + "***" + email[at:]
}

// MaskPhone returns a log-safe form of a phone number (keeps the last 2 digits).
func MaskPhone(phone string) string {
	d := onlyDigits(phone)
	if len(d) <= 2 {
		return "***"
	}
	return "***" + d[len(d)-2:]
}

// RedactingWriter passes each write through Redact. log.Logger writes one
// whole line per Write call, so a line is never split across two redactions.
type RedactingWriter struct {
	mu  sync.Mutex
	Out io.Writer
}

func (w *RedactingWriter) Write(p []byte) (int, error) {
	clean := Redact(string(p))
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := io.WriteString(w.Out, clean); err != nil {
		return 0, err
	}
	// Report the original length so log.Logger doesn't treat a shorter
	// redacted line as a short write.
	return len(p), nil
}

// InstallLogRedaction routes the standard logger through RedactingWriter and
// adds UTC timestamps with microseconds, so lines from the API and the
// worker sort and line up with the access log and Sentry.
func InstallLogRedaction(out io.Writer) {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.LUTC)
	log.SetOutput(&RedactingWriter{Out: out})
}
