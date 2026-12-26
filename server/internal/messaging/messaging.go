// Package messaging decides how Spotto reaches a phone: WhatsApp (Meta
// Cloud API) or SMS (text.lk for Sri Lankan numbers, Twilio for the rest).
//
// SMS is the default and the fallback. WhatsApp stays off until a
// super-admin switches it on in the admin dashboard AND the WHATSAPP_* keys
// are set; even then each kind of message is sent by WhatsApp only when the
// dashboard routes that kind there and names an approved template for it.
//
// The providers themselves live in internal/verifymsg. This package holds
// the admin settings, the catalogue of message kinds, the routing rules,
// a Notifier for business-initiated messages, and the parsing and
// signature check for Meta's webhooks.
package messaging

import (
	"fmt"
	"regexp"

	"github.com/spotto/server/internal/verifymsg"
)

// Channels, the same strings verifymsg uses.
const (
	ChannelWhatsApp = verifymsg.ChannelWhatsApp
	ChannelSMS      = verifymsg.ChannelSMS
)

// Route is how one kind of message goes out.
type Route string

const (
	// RouteSMS sends by SMS only.
	RouteSMS Route = "sms"
	// RouteWhatsApp tries WhatsApp first and falls back to SMS when
	// WhatsApp is off, has no keys or template, the person hasn't opted in
	// (where that is required), or Meta refuses the send.
	RouteWhatsApp Route = "whatsapp"
)

// Kind is one kind of message the platform sends to a phone.
type Kind struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// UserRequested kinds are sent because the person just asked for them
	// (a verification code). Meta treats the request itself as consent, so
	// they need no stored WhatsApp opt-in, and the person picks the channel.
	UserRequested bool `json:"userRequested"`
	// TemplateCategory is the Meta template category the kind's template
	// must be approved under: AUTHENTICATION, UTILITY or MARKETING.
	TemplateCategory string `json:"templateCategory"`
}

// Kind IDs.
const (
	KindPhoneVerification = "phone_verification"
)

// Kinds is every kind of phone message the platform sends today. To add
// one: append it here, send it through Notifier.Send with that ID, and it
// shows up on the admin dashboard with its own route and template.
var Kinds = []Kind{
	{
		ID:               KindPhoneVerification,
		Label:            "Phone verification codes",
		Description:      "6-digit codes business team members request on the vendor portal's Account page.",
		UserRequested:    true,
		TemplateCategory: "AUTHENTICATION",
	},
}

// KindByID returns the catalogue entry for id.
func KindByID(id string) (Kind, bool) {
	for _, k := range Kinds {
		if k.ID == id {
			return k, true
		}
	}
	return Kind{}, false
}

// KindSetting is the admin's choice for one kind.
type KindSetting struct {
	Route Route `json:"route"`
	// Template is the approved WhatsApp template name. Empty falls back to
	// WHATSAPP_OTP_TEMPLATE for phone verification, and to SMS otherwise.
	Template     string `json:"template"`
	TemplateLang string `json:"templateLang"`
}

// Settings are kept in platform_settings under the key "messaging".
type Settings struct {
	// WhatsAppEnabled is the master switch. Off: nothing goes by WhatsApp,
	// whatever the routes say.
	WhatsAppEnabled bool                   `json:"whatsappEnabled"`
	Kinds           map[string]KindSetting `json:"kinds"`
	// CodeDefaultChannel is the channel a verification code goes by when
	// the person doesn't pick one, and the one offered first: sms or
	// whatsapp. WhatsApp is used only while it is available for codes
	// (switched on, routed, keys and template set); otherwise SMS.
	CodeDefaultChannel string `json:"codeDefaultChannel"`
	// TextLKLowBalance is the text.lk balance below which admins are
	// alerted. Nil uses TEXTLK_LOW_BALANCE (default 1000); 0 turns the
	// alert off.
	TextLKLowBalance *float64 `json:"textlkLowBalance,omitempty"`
}

// MaxTextLKLowBalance bounds the low-balance threshold an admin may set.
const MaxTextLKLowBalance = 10_000_000

// DefaultSettings is WhatsApp off and every kind on SMS.
func DefaultSettings() Settings {
	s := Settings{Kinds: map[string]KindSetting{}, CodeDefaultChannel: ChannelSMS}
	for _, k := range Kinds {
		s.Kinds[k.ID] = KindSetting{Route: RouteSMS}
	}
	return s
}

// Normalize fills in missing kinds with SMS and drops unknown ones.
func (s Settings) Normalize() Settings {
	out := Settings{WhatsAppEnabled: s.WhatsAppEnabled, Kinds: map[string]KindSetting{},
		CodeDefaultChannel: s.CodeDefaultChannel, TextLKLowBalance: s.TextLKLowBalance}
	if out.CodeDefaultChannel != ChannelWhatsApp {
		out.CodeDefaultChannel = ChannelSMS
	}
	for _, k := range Kinds {
		ks, ok := s.Kinds[k.ID]
		if !ok || (ks.Route != RouteSMS && ks.Route != RouteWhatsApp) {
			ks.Route = RouteSMS
		}
		out.Kinds[k.ID] = ks
	}
	return out
}

// For returns the setting for one kind (SMS when unset).
func (s Settings) For(kind string) KindSetting {
	if ks, ok := s.Kinds[kind]; ok && (ks.Route == RouteSMS || ks.Route == RouteWhatsApp) {
		return ks
	}
	return KindSetting{Route: RouteSMS}
}

// WantsWhatsApp reports whether the admin settings send kind by WhatsApp:
// the master switch is on and the kind is routed there.
func (s Settings) WantsWhatsApp(kind string) bool {
	return s.WhatsAppEnabled && s.For(kind).Route == RouteWhatsApp
}

// Meta's rules: template names are lower case letters, digits and
// underscores (up to 512); language codes look like en, en_US or si.
var (
	templateNameRe = regexp.MustCompile(`^[a-z0-9_]{1,512}$`)
	templateLangRe = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?$`)
)

// CodeChannel is the channel a verification code goes by when none is
// picked: the admin's default when it can be used, else SMS.
// whatsAppUsable says whether WhatsApp can send codes right now.
func (s Settings) CodeChannel(whatsAppUsable bool) string {
	if s.CodeDefaultChannel == ChannelWhatsApp && whatsAppUsable && s.WantsWhatsApp(KindPhoneVerification) {
		return ChannelWhatsApp
	}
	return ChannelSMS
}

// Validate checks settings an admin submitted.
func (s Settings) Validate() error {
	if c := s.CodeDefaultChannel; c != "" && c != ChannelSMS && c != ChannelWhatsApp {
		return fmt.Errorf("default channel for codes must be sms or whatsapp")
	}
	if t := s.TextLKLowBalance; t != nil && (*t < 0 || *t > MaxTextLKLowBalance || *t != *t) {
		return fmt.Errorf("the text.lk low-balance alert must be between 0 and %d", MaxTextLKLowBalance)
	}
	for id, ks := range s.Kinds {
		k, ok := KindByID(id)
		if !ok {
			return fmt.Errorf("unknown message kind %q", id)
		}
		if ks.Route != RouteSMS && ks.Route != RouteWhatsApp {
			return fmt.Errorf("%s: route must be sms or whatsapp", k.Label)
		}
		if ks.Template != "" && !templateNameRe.MatchString(ks.Template) {
			return fmt.Errorf("%s: a template name uses only lower-case letters, digits and underscores", k.Label)
		}
		if ks.TemplateLang != "" && !templateLangRe.MatchString(ks.TemplateLang) {
			return fmt.Errorf("%s: language must be a code like en or en_US", k.Label)
		}
		if ks.TemplateLang != "" && ks.Template == "" {
			return fmt.Errorf("%s: set the template name along with its language", k.Label)
		}
	}
	return nil
}

// TemplateOptions turns a kind's setting into verifymsg send options.
func (ks KindSetting) TemplateOptions() verifymsg.Options {
	return verifymsg.Options{WhatsAppTemplate: ks.Template, WhatsAppTemplateLang: ks.TemplateLang}
}
