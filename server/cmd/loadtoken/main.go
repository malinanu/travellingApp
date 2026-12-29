// Command loadtoken writes signed access tokens for the load-test accounts
// that scripts/loadtest/seed-scale.sql created, so k6 can act as thousands
// of signed-in travellers, vendors and admins without logging each one in
// (bcrypt sign-ins would turn the test into a password-hashing benchmark).
//
//	APP_ENV=development DATABASE_URL=... JWT_SECRET=... \
//	  go run ./cmd/loadtoken -travellers 5000 -out /tmp/spotto-tokens.json
//
// The tokens are signed with JWT_SECRET, so they only work against a server
// started with the same secret. It refuses to run with APP_ENV=production.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/store/postgres"
)

type account struct {
	ID       string  `json:"id"`
	VendorID string  `json:"vendorId,omitempty"`
	Lat      float64 `json:"lat,omitempty"`
	Lng      float64 `json:"lng,omitempty"`
	Token    string  `json:"token"`
}

func main() {
	travellers := flag.Int("travellers", 5000, "traveller tokens to write")
	vendors := flag.Int("vendors", 500, "vendor tokens to write")
	out := flag.String("out", "spotto-tokens.json", "output file")
	flag.Parse()

	cfg := config.Load()
	if cfg.IsProduction() {
		log.Fatal("refusing to mint tokens: APP_ENV=production")
	}
	ctx := context.Background()
	store, err := postgres.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer store.Close()
	tokens := auth.NewTokens(cfg.JWTSecret)

	pick := func(q string, n int) []account {
		rows, err := store.Pool.Query(ctx, q, n)
		if err != nil {
			log.Fatalf("query: %v", err)
		}
		defer rows.Close()
		var accts []account
		for rows.Next() {
			var u domain.User
			var vendorID *string
			var lat, lng *float64
			if err := rows.Scan(&u.ID, &u.Role, &u.TokenVersion, &vendorID, &u.VendorRole, &lat, &lng); err != nil {
				log.Fatalf("scan: %v", err)
			}
			u.VendorID = vendorID
			tok, err := tokens.IssueLegacy(u, "")
			if err != nil {
				log.Fatalf("sign: %v", err)
			}
			a := account{ID: u.ID, Token: tok}
			if vendorID != nil {
				a.VendorID = *vendorID
			}
			if lat != nil && lng != nil {
				a.Lat, a.Lng = *lat, *lng
			}
			accts = append(accts, a)
		}
		return accts
	}
	const cols = `SELECT id, role, token_version, vendor_id, vendor_role, lat, lng FROM users`
	result := map[string][]account{
		"travellers": pick(cols+` WHERE role='traveller' AND id LIKE 'lt\_u\_%' ORDER BY random() LIMIT $1`, *travellers),
		"vendors":    pick(cols+` WHERE role='vendor' AND id LIKE 'lt\_vu\_%' ORDER BY random() LIMIT $1`, *vendors),
		"admins":     pick(cols+` WHERE role='admin' LIMIT $1`, 5),
	}
	raw, _ := json.Marshal(result)
	if err := os.WriteFile(*out, raw, 0o600); err != nil {
		log.Fatalf("write: %v", err)
	}
	log.Printf("wrote %d traveller, %d vendor, %d admin tokens to %s",
		len(result["travellers"]), len(result["vendors"]), len(result["admins"]), *out)
}
