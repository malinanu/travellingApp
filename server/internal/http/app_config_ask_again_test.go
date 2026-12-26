package httpapi

import (
	"testing"

	"github.com/spotto/server/internal/domain"
)

func TestNormalizeAskAgain(t *testing.T) {
	a := domain.AppAskAgain{}
	if msg := normalizeAskAgain(&a); msg != "" {
		t.Fatalf("zeros should get defaults, got %q", msg)
	}
	if a.NotNowSnoozeDays != 14 || a.MaxNotNow != 3 {
		t.Fatalf("defaults = %+v", a)
	}
	for _, bad := range []domain.AppAskAgain{{NotNowSnoozeDays: 91, MaxNotNow: 3}, {NotNowSnoozeDays: -1, MaxNotNow: 3}, {NotNowSnoozeDays: 14, MaxNotNow: 11}} {
		b := bad
		if normalizeAskAgain(&b) == "" {
			t.Errorf("%+v should be refused", bad)
		}
	}
	ok := domain.AppAskAgain{NotNowSnoozeDays: 30, MaxNotNow: 5}
	if msg := normalizeAskAgain(&ok); msg != "" || ok.NotNowSnoozeDays != 30 || ok.MaxNotNow != 5 {
		t.Fatalf("valid settings changed: %+v %q", ok, msg)
	}
}

func TestAskAgainLimitsFallBack(t *testing.T) {
	if got := (domain.AppConfig{}).AskAgainLimits(); got.NotNowSnoozeDays != 14 || got.MaxNotNow != 3 {
		t.Fatalf("unset = %+v", got)
	}
	cfg := domain.AppConfig{AskAgain: domain.AppAskAgain{NotNowSnoozeDays: 500, MaxNotNow: 2}}
	if got := cfg.AskAgainLimits(); got.NotNowSnoozeDays != 14 || got.MaxNotNow != 2 {
		t.Fatalf("out of range = %+v", got)
	}
	pub := publicAppConfig(cfg)
	if got := pub["askAgain"].(domain.AppAskAgain); got.MaxNotNow != 2 {
		t.Fatalf("public config askAgain = %+v", got)
	}
	changes := appConfigChanges(domain.AppConfig{}, cfg)
	if _, ok := changes["askAgain"]; !ok {
		t.Fatalf("change not listed for the audit log: %v", changes)
	}
}
