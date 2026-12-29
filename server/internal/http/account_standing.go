package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
	"unicode"

	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
)

// accountBlockedError is returned by startSession for a suspended or banned
// account. The handler turns it into a 403 the app can show as is.
type accountBlockedError struct {
	standing domain.AccountStanding
}

func (e *accountBlockedError) Error() string { return "account " + string(e.standing.Status) }

// message is what the person trying to sign in reads.
func (e *accountBlockedError) message() string {
	if e.standing.Status == domain.AccountBanned {
		return "This account has been closed for breaking the " + brand.Name + " community rules. If you think this is a mistake, contact support."
	}
	if e.standing.SuspendedUntil != nil {
		return "This account is suspended until " + e.standing.SuspendedUntil.UTC().Format("2 Jan 2006 15:04 MST") + ". If you think this is a mistake, contact support."
	}
	return "This account is suspended. If you think this is a mistake, contact support."
}

// ensureAccountActive returns *accountBlockedError when userID may not sign
// in right now. A suspension whose date has passed is lifted on the way.
func (s *Server) ensureAccountActive(ctx context.Context, userID string) error {
	st, err := s.Store.UserAccountStanding(ctx, userID)
	if err != nil {
		return fmt.Errorf("load account standing user=%s: %w", userID, err)
	}
	if st.Blocked(time.Now()) {
		return &accountBlockedError{standing: st}
	}
	return nil
}

// writeSessionStartErr answers a failed startSession: 403 with the reason
// for a blocked account, otherwise a logged 500. fallback is shown when it
// is a proper sentence (starts with a capital letter); anything else, such
// as an old "token generation failed" fragment, gets the generic message.
func (s *Server) writeSessionStartErr(w http.ResponseWriter, err error, fallback string) {
	var blocked *accountBlockedError
	if errors.As(err, &blocked) {
		body := map[string]any{
			"error":         blocked.message(),
			"code":          "account_" + string(blocked.standing.Status),
			"accountStatus": blocked.standing.Status,
			"requestId":     w.Header().Get(requestIDHeader),
		}
		if blocked.standing.SuspendedUntil != nil {
			body["suspendedUntil"] = blocked.standing.SuspendedUntil
		}
		writeJSON(w, http.StatusForbidden, body)
		return
	}
	logAPIError(w, 2, http.StatusInternalServerError, "start session", err, "")
	msg := msgInternal
	if r := []rune(fallback); len(r) > 0 && unicode.IsUpper(r[0]) {
		msg = fallback
	}
	writeErrBody(w, http.StatusInternalServerError, "internal", msg)
}
