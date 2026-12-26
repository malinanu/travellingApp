package httpapi

import (
	"fmt"

	"github.com/spotto/server/internal/domain"
)

// normalizeAskAgain fills unset ask-again settings with their defaults (a
// panel that doesn't know them yet saves zeros) and checks the ranges.
// Returns a message for the admin, or "".
func normalizeAskAgain(a *domain.AppAskAgain) string {
	if a.NotNowSnoozeDays == 0 {
		a.NotNowSnoozeDays = domain.AskAgainSnoozeDaysDefault
	}
	if a.MaxNotNow == 0 {
		a.MaxNotNow = domain.AskAgainMaxNotNowDefault
	}
	if n := a.NotNowSnoozeDays; n < domain.AskAgainSnoozeDaysMin || n > domain.AskAgainSnoozeDaysMax {
		return fmt.Sprintf("\"Not now\" can hide a prompt for %d to %d days", domain.AskAgainSnoozeDaysMin, domain.AskAgainSnoozeDaysMax)
	}
	if n := a.MaxNotNow; n < domain.AskAgainMaxNotNowMin || n > domain.AskAgainMaxNotNowMax {
		return fmt.Sprintf("A prompt can stop after %d to %d \"Not now\" taps", domain.AskAgainMaxNotNowMin, domain.AskAgainMaxNotNowMax)
	}
	return ""
}
