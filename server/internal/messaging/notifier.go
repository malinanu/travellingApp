package messaging

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/spotto/server/internal/phone"
	"github.com/spotto/server/internal/verifymsg"
)

// Providers is the part of verifymsg.Providers the Notifier uses.
type Providers interface {
	WhatsAppConfigured() bool
	SendWhatsAppTemplate(ctx context.Context, rawPhone string, t verifymsg.WhatsAppTemplate) (string, error)
	SendSMS(ctx context.Context, rawPhone, text string) (verifymsg.Result, error)
}

// Store is what the Notifier reads and writes in Postgres.
type Store interface {
	MessagingSettings(ctx context.Context) (Settings, error)
	// WhatsAppOptedIn reports whether the person with this number has
	// agreed to business-initiated WhatsApp messages and not opted out.
	WhatsAppOptedIn(ctx context.Context, phoneKey string) (bool, error)
	LogMessageSend(ctx context.Context, rec SendRecord) error
}

// SendRecord is one row of message_sends.
type SendRecord struct {
	Kind              string
	Channel           string
	Provider          string
	PhoneKey          string
	ProviderMessageID string
	Status            string // sent or failed; webhooks move it on
	Error             string
}

// Message is one business-initiated message.
type Message struct {
	Kind  string
	Phone string
	// SMSText is the full SMS body.
	SMSText string
	// TemplateParams fill the WhatsApp template's {{1}}, {{2}}... in order.
	TemplateParams []string
}

// Outcome says which channel delivered a message.
type Outcome struct {
	Channel   string
	MessageID string
	// FellBack is set when WhatsApp was wanted but SMS went instead.
	FellBack bool
}

// Enqueuer queues a send for later, off the request path. The server
// implements it with a River job (bgjobs.Message) that the worker binary
// runs by calling Notifier.Send with the same Message, so a queued message
// survives a restart and is retried when the provider fails.
type Enqueuer interface {
	EnqueueMessage(ctx context.Context, m Message)
}

// Notifier sends business-initiated messages by WhatsApp or SMS according
// to the admin settings. Phone verification codes don't use it: the person
// picks the channel there (see httpapi's phone_verify.go).
type Notifier struct {
	Providers Providers
	Store     Store
	Queue     Enqueuer
}

// ErrNoChannel means neither WhatsApp nor SMS could be used.
var ErrNoChannel = errors.New("messaging: no channel available for this message")

// Send delivers m now: by WhatsApp when the settings route its kind there,
// WhatsApp is configured, a template is set and the person has opted in;
// otherwise, or if Meta refuses it, by SMS.
func (n *Notifier) Send(ctx context.Context, m Message) (Outcome, error) {
	if _, ok := KindByID(m.Kind); !ok {
		return Outcome{}, fmt.Errorf("messaging: unknown kind %q", m.Kind)
	}
	key := phone.Key(m.Phone)
	if key == "" {
		return Outcome{}, errors.New("messaging: no phone number")
	}
	settings, err := n.Store.MessagingSettings(ctx)
	if err != nil {
		log.Printf("messaging: load settings failed, sending %s by SMS with default settings: %v", m.Kind, err)
		settings = DefaultSettings()
	}
	ks := settings.For(m.Kind)
	triedWhatsApp := false
	if settings.WantsWhatsApp(m.Kind) && ks.Template != "" && n.Providers.WhatsAppConfigured() && n.optedIn(ctx, m.Kind, key) {
		triedWhatsApp = true
		id, err := n.Providers.SendWhatsAppTemplate(ctx, m.Phone, verifymsg.WhatsAppTemplate{
			Name: ks.Template, Lang: ks.TemplateLang, BodyParams: m.TemplateParams,
		})
		rec := SendRecord{Kind: m.Kind, Channel: ChannelWhatsApp, Provider: verifymsg.ProviderMeta, PhoneKey: key, ProviderMessageID: id, Status: "sent"}
		if err != nil {
			rec.Status, rec.Error = "failed", err.Error()
		}
		n.log(ctx, rec)
		if err == nil {
			return Outcome{Channel: ChannelWhatsApp, MessageID: id}, nil
		}
		log.Printf("messaging: %s by WhatsApp to %s failed, falling back to SMS: %v", m.Kind, phone.Masked(m.Phone), err)
	}
	if m.SMSText == "" {
		return Outcome{}, ErrNoChannel
	}
	res, err := n.Providers.SendSMS(ctx, m.Phone, m.SMSText)
	rec := SendRecord{Kind: m.Kind, Channel: ChannelSMS, Provider: res.Provider, PhoneKey: key, Status: "sent"}
	if err != nil {
		rec.Status, rec.Error = "failed", err.Error()
	}
	n.log(ctx, rec)
	if err != nil {
		if errors.Is(err, verifymsg.ErrChannelUnavailable) {
			return Outcome{}, ErrNoChannel
		}
		return Outcome{}, fmt.Errorf("messaging: send %s by SMS to %s: %w", m.Kind, phone.Masked(m.Phone), err)
	}
	return Outcome{Channel: ChannelSMS, FellBack: triedWhatsApp || settings.WantsWhatsApp(m.Kind)}, nil
}

// SendAsync queues m on the Enqueuer; queueing failures are logged by it.
func (n *Notifier) SendAsync(ctx context.Context, m Message) {
	if n.Queue == nil {
		log.Printf("messaging: no queue configured, dropping %s to %s", m.Kind, phone.Masked(m.Phone))
		return
	}
	n.Queue.EnqueueMessage(ctx, m)
}

// optedIn applies Meta's opt-in rule: business-initiated messages need
// the person's prior agreement; ones they just asked for don't.
func (n *Notifier) optedIn(ctx context.Context, kind, key string) bool {
	if k, _ := KindByID(kind); k.UserRequested {
		return true
	}
	ok, err := n.Store.WhatsAppOptedIn(ctx, key)
	if err != nil {
		log.Printf("messaging: WhatsApp opt-in lookup for %s failed, sending by SMS instead: %v", kind, err)
		return false
	}
	return ok
}

func (n *Notifier) log(ctx context.Context, rec SendRecord) {
	if err := n.Store.LogMessageSend(ctx, rec); err != nil {
		log.Printf("messaging: record %s send (channel=%s status=%s) failed: %v", rec.Kind, rec.Channel, rec.Status, err)
	}
}
