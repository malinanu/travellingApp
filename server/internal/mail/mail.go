// Package mail sends transactional email through Resend's HTTP API or any
// SMTP relay (SES SMTP, Mailgun, Mailtrap for local dev), with no provider
// SDK. It also verifies Resend's signed delivery webhooks.
package mail

import (
	"context"
	"errors"
	"log"
	netmail "net/mail"
	"strings"
	"time"

	"github.com/spotto/server/internal/observability"
)

type Config struct {
	Host string
	Port string
	User string
	Pass string
	From string
	// ReplyTo is the default Reply-To (EMAIL_REPLY_TO), so replies to a
	// no-reply sender reach a person.
	ReplyTo string
	// Provider is "resend", "smtp" or "log". Empty picks resend when an
	// API key is set, else smtp when SMTP is configured, else log.
	Provider      string
	ResendAPIKey  string
	ResendBaseURL string // tests only
}

// Mailer sends email through the configured provider. With no provider
// configured it logs what it would have sent instead of failing, so local
// dev without credentials still works, just without delivery.
type Mailer struct {
	cfg    Config
	sender Sender
}

func New(cfg Config) *Mailer {
	m := &Mailer{cfg: cfg}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	smtpReady := cfg.Host != "" && cfg.Port != ""
	if provider == "" {
		switch {
		case cfg.ResendAPIKey != "":
			provider = "resend"
		case smtpReady:
			provider = "smtp"
		default:
			provider = "log"
		}
	}
	switch {
	case cfg.From == "":
		log.Println("mail: EMAIL_FROM not set; outgoing email will be logged, not sent")
		m.sender = logSender{}
	case provider == "resend" && cfg.ResendAPIKey != "":
		m.sender = newResendSender(cfg.ResendAPIKey, cfg.ResendBaseURL)
	case provider == "smtp" && smtpReady:
		m.sender = &smtpSender{host: cfg.Host, port: cfg.Port, user: cfg.User, pass: cfg.Pass}
	default:
		if provider != "log" {
			log.Printf("mail: EMAIL_PROVIDER=%s is missing its settings; outgoing email will be logged, not sent", provider)
		} else {
			log.Println("mail: no email provider configured (RESEND_API_KEY or SMTP_HOST/SMTP_PORT); outgoing email will be logged, not sent")
		}
		m.sender = logSender{}
	}
	return m
}

// NewWithSender builds a Mailer around a custom Sender (tests).
func NewWithSender(cfg Config, s Sender) *Mailer {
	return &Mailer{cfg: cfg, sender: s}
}

// Enabled reports whether a provider is configured, i.e. whether email
// really goes out instead of only being logged.
func (m *Mailer) Enabled() bool { return m.sender.Name() != "log" }

// Provider names the provider in use: "resend", "smtp" or "log".
func (m *Mailer) Provider() string { return m.sender.Name() }

func sanitizeHeader(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", "")
	return strings.TrimSpace(v)
}

// Prepare fills in defaults (From, Reply-To, text part, Message-ID) and
// validates the message without sending it.
func (m *Mailer) Prepare(msg Message) (Message, error) {
	return prepare(msg, m.cfg.From, m.cfg.ReplyTo)
}

// SendMessage delivers one message and returns the provider's id for it.
// With no provider configured it returns ErrNotConfigured. Failures that
// retrying won't fix are wrapped as PermanentError.
func (m *Mailer) SendMessage(ctx context.Context, msg Message) (string, error) {
	if _, ok := m.sender.(logSender); ok {
		log.Printf("mail: (no provider) would send to=%s subject=%q", observability.MaskEmail(sanitizeHeader(msg.To)), sanitizeHeader(msg.Subject))
		return "", ErrNotConfigured
	}
	msg, err := m.Prepare(msg)
	if err != nil {
		return "", err
	}
	id, err := m.sender.Send(ctx, msg)
	if err != nil {
		log.Printf("mail: %s send failed (to=%s message_id=%s permanent=%t): %v",
			m.sender.Name(), observability.MaskEmail(msg.To), msg.MessageID, IsPermanent(err), err)
	}
	return id, err
}

// Send delivers an HTML email right away. When no provider is configured,
// it logs the send and returns nil rather than erroring: callers that
// email as a side effect of another action shouldn't fail the request
// just because email isn't set up yet.
func (m *Mailer) Send(to, subject, bodyHTML string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := m.SendMessage(ctx, Message{To: to, Subject: subject, HTML: bodyHTML})
	if errors.Is(err, ErrNotConfigured) {
		return nil
	}
	return err
}

// envelopeAddress returns the bare address for SMTP's MAIL FROM. EMAIL_FROM
// may carry a display name ("Spotto <no-reply@spotto.dev>") for the From
// header, but MAIL FROM only accepts the address itself — Gmail rejects the
// full form with "555 5.5.2 Syntax error".
func envelopeAddress(from string) string {
	if a, err := netmail.ParseAddress(strings.TrimSpace(from)); err == nil {
		return a.Address
	}
	return sanitizeHeader(from)
}
