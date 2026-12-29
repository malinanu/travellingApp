package httpapi

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/spotto/server/internal/store/postgres"
)

// authCodeTTL is how long a login exchange code stays redeemable.
const authCodeTTL = 2 * time.Minute

// authCodeDB is the shared backend for exchange codes (*postgres.Store).
type authCodeDB interface {
	PutAuthExchangeCode(ctx context.Context, codeHash string, sealed []byte, expiresAt time.Time) error
	TakeAuthExchangeCode(ctx context.Context, codeHash string) ([]byte, bool, error)
}

// authCodeStore holds short-lived, single-use exchange codes used to hand
// a login result (session token, or a 2FA-pending token) to the frontend
// after an OAuth redirect, without putting the token itself in a URL, where
// it would sit in browser history and server access logs. The stored
// payload is the exact JSON body /auth/login would have returned, so the
// frontend's post-login handling doesn't need to know whether the session
// came from a password or a Google sign-in.
//
// With a database the codes live in Postgres, so the Google callback and
// the exchange can land on different API instances and a restart in
// between doesn't lose the login. The row holds the payload sealed with a
// key derived from the code, which only the browser has. Without a
// database (unit tests) the codes stay in memory.
type authCodeStore struct {
	db authCodeDB

	mu    sync.Mutex
	codes map[string]authCodeEntry
}

type authCodeEntry struct {
	payload   []byte
	expiresAt time.Time
}

func newAuthCodeStore(db authCodeDB) *authCodeStore {
	s := &authCodeStore{db: db, codes: make(map[string]authCodeEntry)}
	if db == nil {
		go s.cleanupLoop()
	}
	return s
}

// newAuthCode returns a fresh exchange code with 256 bits of randomness.
func newAuthCode() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "oac_" + base64.RawURLEncoding.EncodeToString(b)
}

func authCodeHash(code string) string {
	h := sha256.Sum256([]byte("spotto-oac-id\x00" + code))
	return hex.EncodeToString(h[:])
}

func authCodeAEAD(code string) (cipher.AEAD, error) {
	key := sha256.Sum256([]byte("spotto-oac-key\x00" + code))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func sealAuthPayload(code string, payload []byte) ([]byte, error) {
	aead, err := authCodeAEAD(code)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, payload, nil), nil
}

func openAuthPayload(code string, sealed []byte) ([]byte, error) {
	aead, err := authCodeAEAD(code)
	if err != nil {
		return nil, err
	}
	if len(sealed) < aead.NonceSize() {
		return nil, errors.New("authcode: sealed payload too short")
	}
	nonce, ct := sealed[:aead.NonceSize()], sealed[aead.NonceSize():]
	return aead.Open(nil, nonce, ct, nil)
}

// put stores payload under code. It returns an error only when the shared
// store fails; the caller should then not hand the code out.
func (s *authCodeStore) put(ctx context.Context, code string, payload []byte) error {
	expiresAt := time.Now().Add(authCodeTTL)
	if s.db != nil {
		sealed, err := sealAuthPayload(code, payload)
		if err != nil {
			return err
		}
		return s.db.PutAuthExchangeCode(ctx, authCodeHash(code), sealed, expiresAt)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.codes[code] = authCodeEntry{payload: payload, expiresAt: expiresAt}
	return nil
}

// take returns the payload for code and deletes it: a code can be
// exchanged exactly once.
func (s *authCodeStore) take(ctx context.Context, code string) ([]byte, bool) {
	if code == "" {
		return nil, false
	}
	if s.db != nil {
		sealed, ok, err := s.db.TakeAuthExchangeCode(ctx, authCodeHash(code))
		if err != nil {
			log.Printf("authcode: take exchange code from the store: %v", err)
			return nil, false
		}
		if !ok {
			return nil, false
		}
		payload, err := openAuthPayload(code, sealed)
		if err != nil {
			log.Printf("authcode: open sealed payload (code not usable): %v", err)
			return nil, false
		}
		return payload, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.codes[code]
	delete(s.codes, code)
	if !ok || time.Now().After(e.expiresAt) {
		return nil, false
	}
	return e.payload, true
}

func (s *authCodeStore) cleanupLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		s.mu.Lock()
		now := time.Now()
		for k, e := range s.codes {
			if now.After(e.expiresAt) {
				delete(s.codes, k)
			}
		}
		s.mu.Unlock()
	}
}

// authCodeBackend returns store as the shared exchange-code backend, or nil
// (in-memory) when there is no database connection, as in unit tests.
func authCodeBackend(store *postgres.Store) authCodeDB {
	if store == nil || store.Pool == nil {
		return nil
	}
	return store
}
