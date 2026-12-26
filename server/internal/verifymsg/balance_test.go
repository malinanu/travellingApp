package verifymsg

import (
	"context"
	"errors"
	"testing"
)

func TestTextLKBalanceReadsReply(t *testing.T) {
	cases := []struct {
		reply string
		want  float64
		text  string
	}{
		{`{"status":"success","data":{"remaining_balance":"Rs 1,250.50","expired_on":"2027-01-01"}}`, 1250.5, "Rs 1,250.50"},
		{`{"status":"success","data":{"remaining_unit":"9990"}}`, 9990, "9990"},
		{`{"status":"success","data":{"balance":532.25}}`, 532.25, "532.25"},
		{`{"status":"success","data":"$532"}`, 532, "$532"},
	}
	for _, c := range cases {
		p, got := newTestProviders(t, allConfigured, 200, c.reply)
		p.textLKBalanceURL = p.textLKURL[:len(p.textLKURL)-len("/sms/send")] + "/balance"
		b, err := p.TextLKBalance(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", c.reply, err)
		}
		if got.path != "/api/v3/balance" || got.auth != "Bearer tl-token" {
			t.Fatalf("path %q auth %q", got.path, got.auth)
		}
		if !b.Known || b.Amount != c.want || b.Text != c.text {
			t.Fatalf("%s: got %+v", c.reply, b)
		}
	}
}

func TestTextLKBalanceErrors(t *testing.T) {
	p, _ := newTestProviders(t, allConfigured, 200, `{"status":"error","message":"Unauthenticated"}`)
	p.textLKBalanceURL = p.textLKURL
	if _, err := p.TextLKBalance(context.Background()); err == nil {
		t.Fatal("want an error for status error")
	}
	p, _ = newTestProviders(t, allConfigured, 200, `{"status":"success","data":{}}`)
	p.textLKBalanceURL = p.textLKURL
	if _, err := p.TextLKBalance(context.Background()); err == nil {
		t.Fatal("want an error when no balance field")
	}
	p = New(Config{})
	if _, err := p.TextLKBalance(context.Background()); !errors.Is(err, ErrChannelUnavailable) {
		t.Fatalf("unconfigured: %v", err)
	}
}

func TestParseAmount(t *testing.T) {
	for in, want := range map[string]float64{"Rs 1,250.50": 1250.5, "$532": 532, "1000 units": 1000, "LKR 12.": 12, "-5": -5} {
		got, ok := ParseAmount(in)
		if !ok || got != want {
			t.Fatalf("%q: got %v %v", in, got, ok)
		}
	}
	if _, ok := ParseAmount("unlimited"); ok {
		t.Fatal("no number should be unknown")
	}
}

func TestRefusedSendNamesProvider(t *testing.T) {
	p := New(Config{Production: true})
	res, err := p.Send(context.Background(), ChannelSMS, "076 123 4567", "123456", Options{})
	if !errors.Is(err, ErrChannelUnavailable) || res.Provider != ProviderTextLK {
		t.Fatalf("got %+v %v", res, err)
	}
	res, err = p.SendSMS(context.Background(), "+44 7700 900123", "hi")
	if !errors.Is(err, ErrChannelUnavailable) || res.Provider != ProviderTwilio {
		t.Fatalf("got %+v %v", res, err)
	}
}
