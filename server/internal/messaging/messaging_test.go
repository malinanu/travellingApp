package messaging

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/spotto/server/internal/verifymsg"
)

func TestDefaultsKeepWhatsAppOff(t *testing.T) {
	s := DefaultSettings()
	if s.WhatsAppEnabled || s.WantsWhatsApp(KindPhoneVerification) {
		t.Fatal("WhatsApp must be off by default")
	}
	s.Kinds[KindPhoneVerification] = KindSetting{Route: RouteWhatsApp}
	if s.WantsWhatsApp(KindPhoneVerification) {
		t.Fatal("a route alone must not turn WhatsApp on without the master switch")
	}
	s.WhatsAppEnabled = true
	if !s.WantsWhatsApp(KindPhoneVerification) {
		t.Fatal("switch on + route whatsapp should want WhatsApp")
	}
	if got := (Settings{Kinds: map[string]KindSetting{"x": {Route: "carrier-pigeon"}}}).Normalize(); len(got.Kinds) != len(Kinds) || got.For(KindPhoneVerification).Route != RouteSMS {
		t.Fatalf("normalize = %+v", got)
	}
}

func TestValidate(t *testing.T) {
	ok := Settings{Kinds: map[string]KindSetting{KindPhoneVerification: {Route: RouteWhatsApp, Template: "spotto_otp", TemplateLang: "en_US"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []Settings{
		{Kinds: map[string]KindSetting{"nope": {Route: RouteSMS}}},
		{Kinds: map[string]KindSetting{KindPhoneVerification: {Route: "fax"}}},
		{Kinds: map[string]KindSetting{KindPhoneVerification: {Route: RouteSMS, Template: "Spotto OTP"}}},
		{Kinds: map[string]KindSetting{KindPhoneVerification: {Route: RouteSMS, Template: "otp", TemplateLang: "english"}}},
		{Kinds: map[string]KindSetting{KindPhoneVerification: {Route: RouteSMS, TemplateLang: "en"}}},
	}
	for i, s := range bad {
		if s.Validate() == nil {
			t.Errorf("case %d should fail", i)
		}
	}
}

// A test kind that isn't user-requested, so opt-in applies.
func withNotificationKind(t *testing.T) string {
	t.Helper()
	old := Kinds
	Kinds = append(append([]Kind{}, old...), Kind{ID: "test_notice", Label: "Test notice", TemplateCategory: "UTILITY"})
	t.Cleanup(func() { Kinds = old })
	return "test_notice"
}

type fakeProviders struct {
	waConfigured bool
	waErr        error
	smsErr       error
	waSent       []verifymsg.WhatsAppTemplate
	smsSent      []string
}

func (f *fakeProviders) WhatsAppConfigured() bool { return f.waConfigured }
func (f *fakeProviders) SendWhatsAppTemplate(_ context.Context, _ string, t verifymsg.WhatsAppTemplate) (string, error) {
	f.waSent = append(f.waSent, t)
	if f.waErr != nil {
		return "", f.waErr
	}
	return "wamid.X", nil
}
func (f *fakeProviders) SendSMS(_ context.Context, _ string, text string) (verifymsg.Result, error) {
	f.smsSent = append(f.smsSent, text)
	return verifymsg.Result{Provider: verifymsg.ProviderTextLK}, f.smsErr
}

type fakeStore struct {
	settings Settings
	optedIn  bool
	logged   []SendRecord
}

func (f *fakeStore) MessagingSettings(context.Context) (Settings, error) { return f.settings, nil }
func (f *fakeStore) WhatsAppOptedIn(context.Context, string) (bool, error) {
	return f.optedIn, nil
}
func (f *fakeStore) LogMessageSend(_ context.Context, r SendRecord) error {
	f.logged = append(f.logged, r)
	return nil
}

func TestNotifierRouting(t *testing.T) {
	kind := withNotificationKind(t)
	on := Settings{WhatsAppEnabled: true, Kinds: map[string]KindSetting{kind: {Route: RouteWhatsApp, Template: "test_notice", TemplateLang: "en"}}}
	msg := Message{Kind: kind, Phone: "0761234567", SMSText: "Hello", TemplateParams: []string{"A"}}

	cases := []struct {
		name     string
		settings Settings
		wa       bool
		optedIn  bool
		waErr    error
		want     string
		fellBack bool
	}{
		{"default settings use SMS", DefaultSettings(), true, true, nil, ChannelSMS, false},
		{"no keys falls back", on, false, true, nil, ChannelSMS, true},
		{"no opt-in falls back", on, true, false, nil, ChannelSMS, true},
		{"Meta error falls back", on, true, true, errors.New("HTTP 400"), ChannelSMS, true},
		{"all set sends WhatsApp", on, true, true, nil, ChannelWhatsApp, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prov := &fakeProviders{waConfigured: c.wa, waErr: c.waErr}
			st := &fakeStore{settings: c.settings, optedIn: c.optedIn}
			n := &Notifier{Providers: prov, Store: st}
			out, err := n.Send(context.Background(), msg)
			if err != nil {
				t.Fatal(err)
			}
			if out.Channel != c.want || out.FellBack != c.fellBack {
				t.Fatalf("outcome %+v", out)
			}
			if len(st.logged) == 0 || st.logged[len(st.logged)-1].Channel != c.want {
				t.Fatalf("logged %+v", st.logged)
			}
		})
	}
}

func TestNotifierUserRequestedKindNeedsNoOptIn(t *testing.T) {
	prov := &fakeProviders{waConfigured: true}
	st := &fakeStore{settings: Settings{WhatsAppEnabled: true, Kinds: map[string]KindSetting{
		KindPhoneVerification: {Route: RouteWhatsApp, Template: "spotto_otp"}}}}
	out, err := (&Notifier{Providers: prov, Store: st}).Send(context.Background(), Message{Kind: KindPhoneVerification, Phone: "0761234567", SMSText: "x"})
	if err != nil || out.Channel != ChannelWhatsApp {
		t.Fatalf("out %+v err %v", out, err)
	}
}

func TestNotifierNoChannel(t *testing.T) {
	kind := withNotificationKind(t)
	prov := &fakeProviders{smsErr: verifymsg.ErrChannelUnavailable}
	n := &Notifier{Providers: prov, Store: &fakeStore{settings: DefaultSettings()}}
	if _, err := n.Send(context.Background(), Message{Kind: kind, Phone: "0761234567", SMSText: "x"}); !errors.Is(err, ErrNoChannel) {
		t.Fatalf("err = %v", err)
	}
}

func TestVerifySignature(t *testing.T) {
	body := []byte(`{"object":"whatsapp_business_account"}`)
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(body)
	header := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !VerifySignature("s3cret", body, header) {
		t.Fatal("valid signature rejected")
	}
	if VerifySignature("other", body, header) || VerifySignature("", body, header) || VerifySignature("s3cret", append(body, ' '), header) || VerifySignature("s3cret", body, "sha1=abc") {
		t.Fatal("bad signature accepted")
	}
}

func TestParseWebhook(t *testing.T) {
	body := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"WABA","changes":[{"field":"messages","value":{
		"messaging_product":"whatsapp","metadata":{"phone_number_id":"1098"},
		"statuses":[{"id":"wamid.1","status":"delivered","recipient_id":"94761234567"},
		            {"id":"wamid.2","status":"failed","recipient_id":"94761234567","errors":[{"code":131026,"title":"Message undeliverable","message":"Receiver is incapable"}]}],
		"messages":[{"from":"94761234567","id":"wamid.in","type":"text","text":{"body":" stop "}},
		            {"from":"94761234568","id":"wamid.in2","type":"button","button":{"text":"START"}}]}}]}]}`)
	ev, err := ParseWebhook(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev.Statuses) != 2 || ev.Statuses[0].Status != "delivered" || ev.Statuses[1].Error != "Message undeliverable: Receiver is incapable" {
		t.Fatalf("statuses %+v", ev.Statuses)
	}
	if len(ev.Messages) != 2 || ev.Messages[1].Text != "START" {
		t.Fatalf("messages %+v", ev.Messages)
	}
	if in, ok := ConsentChange(ev.Messages[0].Text); !ok || in {
		t.Fatal("STOP should opt out")
	}
	if in, ok := ConsentChange(ev.Messages[1].Text); !ok || !in {
		t.Fatal("START should opt in")
	}
	if _, ok := ConsentChange("please stop by at 5"); ok {
		t.Fatal("ordinary text is not a keyword")
	}
	if ev, _ := ParseWebhook([]byte(`{"object":"page"}`)); len(ev.Statuses)+len(ev.Messages) != 0 {
		t.Fatal("other objects ignored")
	}
}

func TestCodeDefaultChannel(t *testing.T) {
	s := DefaultSettings()
	if s.CodeDefaultChannel != ChannelSMS || s.CodeChannel(true) != ChannelSMS {
		t.Fatalf("default should be SMS: %+v", s)
	}
	s.CodeDefaultChannel = ChannelWhatsApp
	if s.CodeChannel(true) != ChannelSMS {
		t.Fatal("WhatsApp off for codes: default must stay SMS")
	}
	s.WhatsAppEnabled = true
	s.Kinds[KindPhoneVerification] = KindSetting{Route: RouteWhatsApp}
	if s.CodeChannel(true) != ChannelWhatsApp {
		t.Fatal("WhatsApp usable: default should be WhatsApp")
	}
	if s.CodeChannel(false) != ChannelSMS {
		t.Fatal("WhatsApp not usable (no keys): fall back to SMS")
	}
	if got := (Settings{CodeDefaultChannel: "fax"}).Normalize().CodeDefaultChannel; got != ChannelSMS {
		t.Fatalf("normalize: %q", got)
	}
}

func TestValidateDefaultChannelAndBalance(t *testing.T) {
	bad := []Settings{
		{CodeDefaultChannel: "fax"},
		{TextLKLowBalance: ptrF(-1)},
		{TextLKLowBalance: ptrF(MaxTextLKLowBalance + 1)},
	}
	for _, s := range bad {
		if s.Validate() == nil {
			t.Fatalf("want error for %+v", s)
		}
	}
	for _, s := range []Settings{{CodeDefaultChannel: ChannelWhatsApp, TextLKLowBalance: ptrF(0)}, {TextLKLowBalance: ptrF(2500)}} {
		if err := s.Validate(); err != nil {
			t.Fatal(err)
		}
	}
}

func ptrF(f float64) *float64 { return &f }
