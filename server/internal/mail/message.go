package mail

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	netmail "net/mail"
	"strings"
)

// Message is one email ready to hand to a provider.
type Message struct {
	From    string
	To      string
	ReplyTo string
	Subject string
	HTML    string
	// Text is the plain-text part. Left empty, it is made from HTML.
	Text string
	// MessageID is the RFC 5322 Message-ID (without angle brackets). Left
	// empty, one is generated.
	MessageID string
	// IdempotencyKey makes a provider that supports it (Resend) accept
	// the same message only once, so a retry after a crash between "sent"
	// and "recorded as sent" doesn't email the person twice.
	IdempotencyKey string
	// Tags label the message in the provider's dashboard and webhooks.
	// Keys and values may only use ASCII letters, digits, _ and -.
	Tags map[string]string
	// Headers are extra headers, such as List-Unsubscribe.
	Headers map[string]string
}

// Sender delivers a Message and returns the provider's id for it.
type Sender interface {
	Send(ctx context.Context, m Message) (providerID string, err error)
	Name() string
}

// PermanentError marks a failure that retrying won't fix: a malformed
// address, or a provider that rejected the message itself.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

// Permanent wraps err as a PermanentError.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &PermanentError{Err: err}
}

// IsPermanent reports whether err (or anything it wraps) is permanent.
func IsPermanent(err error) bool {
	var p *PermanentError
	return errors.As(err, &p)
}

// prepare validates and fills in a message. Headers are stripped of CR/LF
// so user text can't inject headers.
func prepare(m Message, defaultFrom, defaultReplyTo string) (Message, error) {
	if m.From == "" {
		m.From = defaultFrom
	}
	if m.ReplyTo == "" {
		m.ReplyTo = defaultReplyTo
	}
	to, err := netmail.ParseAddress(strings.TrimSpace(m.To))
	if err != nil {
		return m, Permanent(fmt.Errorf("mail: invalid to address: %w", err))
	}
	m.To = to.Address
	from, err := netmail.ParseAddress(strings.TrimSpace(m.From))
	if err != nil {
		return m, Permanent(fmt.Errorf("mail: invalid from address: %w", err))
	}
	m.From = sanitizeHeader(from.String())
	if from.Name == "" {
		m.From = from.Address
	}
	if m.ReplyTo != "" {
		if rt, err := netmail.ParseAddress(strings.TrimSpace(m.ReplyTo)); err == nil {
			m.ReplyTo = rt.Address
		} else {
			m.ReplyTo = ""
		}
	}
	m.Subject = sanitizeHeader(m.Subject)
	if m.Text == "" {
		m.Text = HTMLToText(m.HTML)
	}
	if m.MessageID == "" {
		m.MessageID = NewMessageID(from.Address)
	}
	m.MessageID = strings.Trim(sanitizeHeader(m.MessageID), "<>")
	clean := make(map[string]string, len(m.Headers))
	for k, v := range m.Headers {
		k = sanitizeHeader(k)
		if k == "" || strings.ContainsAny(k, ": ") {
			continue
		}
		clean[k] = sanitizeHeader(v)
	}
	m.Headers = clean
	return m, nil
}

// NewMessageID returns a random Message-ID on the sender's domain.
func NewMessageID(fromAddress string) string {
	domain := "localhost"
	if i := strings.LastIndex(fromAddress, "@"); i >= 0 && i < len(fromAddress)-1 {
		domain = fromAddress[i+1:]
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:]) + "@" + domain
}

// logSender only logs: used when no provider is configured (local dev).
type logSender struct{}

func (logSender) Name() string { return "log" }

func (logSender) Send(_ context.Context, m Message) (string, error) {
	return "", ErrNotConfigured
}

// ErrNotConfigured is returned when no email provider is set up. The
// message was not sent.
var ErrNotConfigured = errors.New("mail: no email provider configured")
