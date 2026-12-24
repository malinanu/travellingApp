package auth

import (
	"crypto/hmac"
	"crypto/sha256"
)

// DeriveKey returns a 32-byte key for one purpose, derived from the
// signing secret (JWT_SECRET). Each purpose gets its own key, so a value
// signed for one use (an unsubscribe link) can never pass as another (an
// access token). Nil when there is no secret.
func (t *Tokens) DeriveKey(purpose string) []byte {
	if t == nil || len(t.secret) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, t.secret)
	mac.Write([]byte("spotto/derive/" + purpose))
	return mac.Sum(nil)
}
