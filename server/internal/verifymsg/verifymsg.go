// Package verifymsg delivers phone-verification codes: WhatsApp through the
// Meta WhatsApp Cloud API, SMS through text.lk for Sri Lankan numbers and
// Twilio for everything else. Like internal/mail, a channel without
// credentials logs the code instead of sending it (outside production), so
// local and staging setups work before any provider account exists.
package verifymsg

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/phone"
	"github.com/spotto/server/internal/upstream"
)

const (
	ChannelWhatsApp = "whatsapp"
	ChannelSMS      = "sms"
)

// ErrChannelUnavailable means the channel has no provider configured and
// this is a production server, where codes must never only be logged.
var ErrChannelUnavailable = errors.New("verification channel not configured")

// Sender delivers a verification code to a phone number.
type Sender interface {
	// Send delivers code over channel. opts may override the WhatsApp
	// template that the admin dashboard maps to phone verification.
	Send(ctx context.Context, channel, rawPhone, code string, opts Options) (Result, error)
	// Available reports whether Send on channel to rawPhone would be tried
	// rather than refused: a provider is configured, or this isn't a
	// production server (where an unset channel only logs the code).
	Available(channel, rawPhone string, opts Options) bool
}

// Options override the configured defaults for one send.
type Options struct {
	WhatsAppTemplate     string
	WhatsAppTemplateLang string
}

// Result describes a send that went out. MessageID is the provider's id
// (WhatsApp's wamid), which delivery-status webhooks refer back to; empty
// when the provider gives none or the code was only logged.
type Result struct {
	Provider  string
	MessageID string
}

// Provider names, as stored in message_sends.
const (
	ProviderMeta   = "meta"
	ProviderTextLK = "textlk"
	ProviderTwilio = "twilio"
	ProviderLog    = "log"
)

// WhatsAppTemplate is one business-initiated WhatsApp message: an approved
// template, its body parameters in order, and for authentication templates
// the code for the copy-code button.
type WhatsAppTemplate struct {
	Name       string
	Lang       string
	BodyParams []string
	CopyCode   string
}

type Config struct {
	Production bool

	TextLKAPIToken string
	TextLKSenderID string

	TwilioAccountSID string
	TwilioAuthToken  string
	TwilioFromNumber string

	WhatsAppPhoneNumberID string
	WhatsAppAccessToken   string
	WhatsAppTemplate      string // an approved copy-code authentication template
	WhatsAppTemplateLang  string
	WhatsAppAPIVersion    string
}

// DefaultWhatsAppAPIVersion is the Graph API version used when
// WHATSAPP_API_VERSION is unset. Meta keeps each version for about two
// years; v25.0 is supported until July 2028.
const DefaultWhatsAppAPIVersion = "v25.0"

type Providers struct {
	cfg    Config
	client *http.Client
	// Provider base URLs, swapped for an httptest server in tests.
	whatsAppBase, textLKURL, textLKBalanceURL, twilioBase string
}

func New(cfg Config) *Providers {
	if cfg.WhatsAppTemplateLang == "" {
		cfg.WhatsAppTemplateLang = "en_US"
	}
	if cfg.WhatsAppAPIVersion == "" {
		cfg.WhatsAppAPIVersion = DefaultWhatsAppAPIVersion
	}
	p := &Providers{
		cfg:          cfg,
		client:       &http.Client{Timeout: 15 * time.Second},
		whatsAppBase: "https://graph.facebook.com",
		textLKURL:    "https://app.text.lk/api/v3/sms/send",
		// text.lk's own PHP client reads the balance with GET /api/v3/balance.
		textLKBalanceURL: "https://app.text.lk/api/v3/balance",
		twilioBase:       "https://api.twilio.com",
	}
	fallback := "logged, not sent"
	if cfg.Production {
		fallback = "refused"
	}
	for name, ready := range map[string]bool{
		"WhatsApp (WHATSAPP_*)":                p.whatsAppReady(),
		"SMS to Sri Lankan numbers (TEXTLK_*)": p.textLKReady(),
		"SMS to other numbers (TWILIO_*)":      p.twilioReady(),
	} {
		if !ready {
			log.Printf("verifymsg: %s not configured — phone verification codes on it will be %s", name, fallback)
		}
	}
	return p
}

// maskedErr keeps the original error for errors.Is/As but prints a copy
// with the verification code masked out.
type maskedErr struct {
	err  error
	text string
}

func (e maskedErr) Error() string { return e.text }
func (e maskedErr) Unwrap() error { return e.err }

// whatsAppReady is the phone-verification check: credentials plus the
// default code template. WhatsAppConfigured is the same without the
// template, for messages that name their own.
func (p *Providers) whatsAppReady() bool {
	return p.WhatsAppConfigured() && p.cfg.WhatsAppTemplate != ""
}

// WhatsAppConfigured reports whether the Meta Cloud API credentials are set.
func (p *Providers) WhatsAppConfigured() bool {
	return p.cfg.WhatsAppPhoneNumberID != "" && p.cfg.WhatsAppAccessToken != ""
}

// SMSConfigured reports whether an SMS provider is set for rawPhone:
// text.lk for Sri Lankan numbers, Twilio for the rest.
func (p *Providers) SMSConfigured(rawPhone string) bool {
	if phone.IsSriLankan(rawPhone) {
		return p.textLKReady()
	}
	return p.twilioReady()
}

// Status is which providers have credentials, for the admin dashboard.
type Status struct {
	WhatsApp bool `json:"whatsapp"`
	// WhatsAppDefaultTemplate is whether WHATSAPP_OTP_TEMPLATE is set.
	WhatsAppDefaultTemplate bool `json:"whatsappDefaultTemplate"`
	TextLK                  bool `json:"textlk"`
	Twilio                  bool `json:"twilio"`
}

func (p *Providers) Status() Status {
	return Status{WhatsApp: p.WhatsAppConfigured(), WhatsAppDefaultTemplate: p.cfg.WhatsAppTemplate != "",
		TextLK: p.textLKReady(), Twilio: p.twilioReady()}
}

func (p *Providers) Available(channel, rawPhone string, opts Options) bool {
	if !p.cfg.Production {
		return channel == ChannelWhatsApp || channel == ChannelSMS
	}
	switch channel {
	case ChannelWhatsApp:
		return p.WhatsAppConfigured() && (opts.WhatsAppTemplate != "" || p.cfg.WhatsAppTemplate != "")
	case ChannelSMS:
		return p.SMSConfigured(rawPhone)
	}
	return false
}
func (p *Providers) textLKReady() bool {
	return p.cfg.TextLKAPIToken != "" && p.cfg.TextLKSenderID != ""
}
func (p *Providers) twilioReady() bool {
	return p.cfg.TwilioAccountSID != "" && p.cfg.TwilioAuthToken != "" && p.cfg.TwilioFromNumber != ""
}

// Message is the SMS text; WhatsApp uses its approved template's own copy.
func Message(code string) string {
	return fmt.Sprintf("Your "+brand.Name+" verification code is %s. It expires in 10 minutes. Don't share it with anyone.", code)
}

func (p *Providers) Send(ctx context.Context, channel, rawPhone, code string, opts Options) (Result, error) {
	to := phone.E164(rawPhone)
	if to == "" {
		return Result{}, errors.New("verifymsg: send code: no usable phone number")
	}
	tplName, tplLang := p.cfg.WhatsAppTemplate, p.cfg.WhatsAppTemplateLang
	if opts.WhatsAppTemplate != "" {
		tplName = opts.WhatsAppTemplate
		if opts.WhatsAppTemplateLang != "" {
			tplLang = opts.WhatsAppTemplateLang
		}
	}
	var ready bool
	var provider string
	var send func() (string, error)
	switch {
	case channel == ChannelWhatsApp:
		provider = ProviderMeta
		ready = p.WhatsAppConfigured() && tplName != ""
		send = func() (string, error) {
			return p.sendTemplate(ctx, to, WhatsAppTemplate{Name: tplName, Lang: tplLang, BodyParams: []string{code}, CopyCode: code})
		}
	case channel == ChannelSMS && phone.IsSriLankan(rawPhone):
		provider = ProviderTextLK
		ready, send = p.textLKReady(), func() (string, error) { return "", p.sendTextLK(ctx, to, Message(code)) }
	case channel == ChannelSMS:
		provider = ProviderTwilio
		ready, send = p.twilioReady(), func() (string, error) { return "", p.sendTwilio(ctx, to, Message(code)) }
	default:
		return Result{}, fmt.Errorf("verifymsg: send code: unknown channel %q", channel)
	}
	if !ready {
		if p.cfg.Production {
			// Name the provider it would have used, so the send log shows
			// which one is missing its keys.
			return Result{Provider: provider}, ErrChannelUnavailable
		}
		log.Printf("verifymsg: (%s not configured) verification code for %s is %s", channel, phone.Masked(rawPhone), code)
		return Result{Provider: ProviderLog}, nil
	}
	id, err := send()
	if err != nil {
		// The provider's reply can quote the message text, so the code is
		// masked in the log and in the error handed back.
		text := err.Error()
		if code != "" {
			text = strings.ReplaceAll(text, code, "******")
		}
		masked := errors.New(text)
		log.Printf("verifymsg: send code by %s (%s) to %s failed: %v", channel, provider, phone.Masked(rawPhone), masked)
		return Result{Provider: provider}, fmt.Errorf("verifymsg: send code by %s (%s): %w", channel, provider, maskedErr{err: err, text: masked.Error()})
	}
	return Result{Provider: provider, MessageID: id}, nil
}

// SendWhatsAppTemplate sends any approved template (utility notifications
// as well as codes) and returns Meta's message id. Unlike Send it never
// falls back to logging: callers check WhatsAppConfigured first.
func (p *Providers) SendWhatsAppTemplate(ctx context.Context, rawPhone string, t WhatsAppTemplate) (string, error) {
	to := phone.E164(rawPhone)
	if to == "" {
		return "", errors.New("verifymsg: WhatsApp template: no usable phone number")
	}
	if !p.WhatsAppConfigured() || t.Name == "" {
		return "", ErrChannelUnavailable
	}
	return p.sendTemplate(ctx, to, t)
}

// SendSMS sends free text by text.lk (Sri Lankan numbers) or Twilio.
func (p *Providers) SendSMS(ctx context.Context, rawPhone, text string) (Result, error) {
	to := phone.E164(rawPhone)
	if to == "" {
		return Result{}, errors.New("verifymsg: SMS: no usable phone number")
	}
	if phone.IsSriLankan(rawPhone) {
		if !p.textLKReady() {
			return Result{Provider: ProviderTextLK}, ErrChannelUnavailable
		}
		return Result{Provider: ProviderTextLK}, p.sendTextLK(ctx, to, text)
	}
	if !p.twilioReady() {
		return Result{Provider: ProviderTwilio}, ErrChannelUnavailable
	}
	return Result{Provider: ProviderTwilio}, p.sendTwilio(ctx, to, text)
}

// sendTemplate posts a template message. An authentication template's
// code goes in the body and again as the copy-code button's parameter.
func (p *Providers) sendTemplate(ctx context.Context, to string, t WhatsAppTemplate) (string, error) {
	lang := t.Lang
	if lang == "" {
		lang = "en_US"
	}
	components := []map[string]any{}
	if len(t.BodyParams) > 0 {
		params := make([]map[string]string, 0, len(t.BodyParams))
		for _, v := range t.BodyParams {
			params = append(params, map[string]string{"type": "text", "text": v})
		}
		components = append(components, map[string]any{"type": "body", "parameters": params})
	}
	if t.CopyCode != "" {
		components = append(components, map[string]any{
			"type": "button", "sub_type": "url", "index": "0",
			"parameters": []map[string]string{{"type": "text", "text": t.CopyCode}},
		})
	}
	tpl := map[string]any{"name": t.Name, "language": map[string]string{"code": lang}}
	if len(components) > 0 {
		tpl["components"] = components
	}
	body := map[string]any{
		"messaging_product": "whatsapp",
		"to":                strings.TrimPrefix(to, "+"),
		"type":              "template",
		"template":          tpl,
	}
	endpoint := fmt.Sprintf("%s/%s/%s/messages", p.whatsAppBase, p.cfg.WhatsAppAPIVersion, url.PathEscape(p.cfg.WhatsAppPhoneNumberID))
	raw, err := p.postJSON(ctx, endpoint, p.cfg.WhatsAppAccessToken, body)
	if err != nil {
		return "", fmt.Errorf("whatsapp: send template %q: %w", t.Name, err)
	}
	var reply struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if json.Unmarshal(raw, &reply) == nil && len(reply.Messages) > 0 {
		return reply.Messages[0].ID, nil
	}
	return "", nil
}

// sendTextLK uses text.lk's v3 API, which takes the number as 94XXXXXXXXX.
func (p *Providers) sendTextLK(ctx context.Context, to, text string) error {
	body := map[string]string{
		"recipient": strings.TrimPrefix(to, "+"),
		"sender_id": p.cfg.TextLKSenderID,
		"type":      "plain",
		"message":   text,
	}
	if _, err := p.postJSON(ctx, p.textLKURL, p.cfg.TextLKAPIToken, body); err != nil {
		return fmt.Errorf("text.lk: send SMS: %w", err)
	}
	return nil
}

// Balance is an SMS provider's remaining credit as it reports it.
type Balance struct {
	// Amount is the number read from Text; Known is false when the reply
	// held no number.
	Amount float64
	Known  bool
	// Text is the value as the provider wrote it (e.g. "Rs 1,250.00").
	Text string
}

// TextLKConfigured reports whether text.lk's token and sender id are set.
func (p *Providers) TextLKConfigured() bool { return p.textLKReady() }

// TextLKBalance reads the account's remaining credit from text.lk. It
// accepts the shapes text.lk's platform answers with: a data object
// holding remaining_balance, remaining_unit, balance or sms_unit, or data
// as a bare value.
func (p *Providers) TextLKBalance(ctx context.Context) (Balance, error) {
	if !p.textLKReady() {
		return Balance{}, ErrChannelUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.textLKBalanceURL, nil)
	if err != nil {
		return Balance{}, fmt.Errorf("text.lk balance: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+p.cfg.TextLKAPIToken)
	req.Header.Set("Accept", "application/json")
	raw, err := p.do(req)
	if err != nil {
		return Balance{}, fmt.Errorf("text.lk balance: %w", err)
	}
	return parseTextLKBalance(raw)
}

func parseTextLKBalance(raw []byte) (Balance, error) {
	var reply struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil || len(reply.Data) == 0 {
		return Balance{}, fmt.Errorf("text.lk balance: unexpected reply: %s", upstream.Message(raw))
	}
	text := ""
	var obj map[string]json.RawMessage
	if json.Unmarshal(reply.Data, &obj) == nil {
		for _, k := range []string{"remaining_balance", "remaining_unit", "balance", "sms_unit", "remaining_units"} {
			if v, ok := obj[k]; ok {
				text = jsonScalar(v)
				break
			}
		}
	} else {
		text = jsonScalar(reply.Data)
	}
	if text == "" {
		return Balance{}, fmt.Errorf("text.lk balance: no balance in reply: %s", upstream.Message(raw))
	}
	b := Balance{Text: text}
	b.Amount, b.Known = ParseAmount(text)
	return b, nil
}

// jsonScalar renders a JSON string or number as plain text.
func jsonScalar(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(v, &n) == nil {
		return n.String()
	}
	return ""
}

// ParseAmount reads the first number in s, ignoring currency words and
// thousands separators: "Rs 1,250.50" is 1250.5, "$532" is 532.
func ParseAmount(s string) (float64, bool) {
	var b strings.Builder
	seenDot := false
scan:
	for i, r := range s {
		switch {
		case r >= '0' && r <= '9':
			if b.Len() == 0 && i > 0 && s[i-1] == '-' {
				b.WriteByte('-')
			}
			b.WriteRune(r)
		case b.Len() > 0 && r == ',':
			// thousands separator
		case b.Len() > 0 && r == '.' && !seenDot:
			seenDot = true
			b.WriteRune(r)
		case b.Len() > 0:
			break scan
		}
	}
	if b.Len() == 0 {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSuffix(b.String(), "."), 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

func (p *Providers) sendTwilio(ctx context.Context, to, text string) error {
	form := url.Values{"To": {to}, "From": {p.cfg.TwilioFromNumber}, "Body": {text}}
	endpoint := fmt.Sprintf("%s/2010-04-01/Accounts/%s/Messages.json", p.twilioBase, url.PathEscape(p.cfg.TwilioAccountSID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("twilio: send SMS: build request: %w", err)
	}
	req.SetBasicAuth(p.cfg.TwilioAccountSID, p.cfg.TwilioAuthToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err = p.do(req); err != nil {
		return fmt.Errorf("twilio: send SMS: %w", err)
	}
	return nil
}

func (p *Providers) postJSON(ctx context.Context, endpoint, bearer string, body any) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return p.do(req)
}

func (p *Providers) do(req *http.Request) ([]byte, error) {
	res, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", req.URL.Host, upstream.ScrubURL(err))
	}
	defer res.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	if res.StatusCode >= 300 {
		// Only the provider's short reason: a whole body can quote the
		// number and the message text (a code).
		return nil, fmt.Errorf("%s: HTTP %d: %s", req.URL.Host, res.StatusCode, upstream.Message(respBody))
	}
	// text.lk answers 200 even for some failures, with {"status":"error"}.
	var status struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if json.Unmarshal(respBody, &status) == nil && status.Status == "error" {
		return nil, fmt.Errorf("%s: provider reported an error: %s", req.URL.Host, upstream.Message([]byte(status.Message)))
	}
	return respBody, nil
}
