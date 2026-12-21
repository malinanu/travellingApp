package httpapi_test

// Hardening of the group live-location socket: many members sending at
// once must not trip gorilla's one-writer rule (run with -race), the
// sender's identity can't be spoofed, bad coordinates are dropped, a
// flooding client is rate limited, an oversized frame closes only that
// socket, and a closed socket leaves the hub.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	httpapi "github.com/spotto/server/internal/http"
)

func TestGroupWSFanOutAndLimits(t *testing.T) {
	store := mustConnect(t)
	t.Cleanup(store.Close)
	ctx := context.Background()

	tokens := auth.NewTokens("test-secret-" + t.Name())
	cfg := config.Config{CORSOrigins: []string{"http://localhost:3000"}, TOTPEncryptionKey: make([]byte, 32), VendorAppURL: "http://localhost:3000"}
	api := httpapi.New(store, tokens, cfg)
	srv := httptest.NewServer(api.Router(cfg))
	defer srv.Close()

	now := time.Now()
	pw, _ := auth.HashPassword("testpass123")
	ids := []string{"usr_wsl_owner", "usr_wsl_a", "usr_wsl_b", "usr_wsl_c", "usr_wsl_flood"}
	for _, id := range ids {
		must(t, store.CreateUser(ctx, domain.User{ID: id, Email: id + "@wsltest.dev", PasswordHash: pw, Role: domain.RoleTraveller, CreatedAt: now}))
	}
	t.Cleanup(func() {
		store.Pool.Exec(ctx, `DELETE FROM groups WHERE owner_id = 'usr_wsl_owner'`)
		store.Pool.Exec(ctx, `DELETE FROM users WHERE email LIKE '%@wsltest.dev'`)
	})
	must(t, store.UpsertGroup(ctx, domain.Group{OwnerID: "usr_wsl_owner", Name: "Trip", Code: "WSLTEST", MemberIDs: ids[1:]}))

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/group?groupId=WSLTEST"
	dial := func(id string) *websocket.Conn {
		h := http.Header{}
		h.Set("Authorization", "Bearer "+loginAs(t, srv, id+"@wsltest.dev", "testpass123"))
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, h)
		if err != nil {
			t.Fatalf("dial %s: %v", id, err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	waitClients := func(n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for api.GroupHub.Clients("WSLTEST") != n {
			if time.Now().After(deadline) {
				t.Fatalf("want %d sockets in the hub, have %d", n, api.GroupHub.Clients("WSLTEST"))
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	receiver := dial("usr_wsl_owner")
	senders := map[string]*websocket.Conn{}
	for _, id := range []string{"usr_wsl_a", "usr_wsl_b", "usr_wsl_c"} {
		senders[id] = dial(id)
	}
	waitClients(4)

	// Three members send five updates each at the same moment. Each also
	// tries to pass itself off as someone else and sends one bad point.
	var wg sync.WaitGroup
	for id, c := range senders {
		wg.Add(1)
		go func(id string, c *websocket.Conn) {
			defer wg.Done()
			_ = c.WriteJSON(map[string]any{"lat": 200, "lng": 0}) // dropped
			for i := 0; i < 4; i++ {
				if err := c.WriteJSON(map[string]any{"userId": "usr_spoofed", "lat": 6.9, "lng": 79.8}); err != nil {
					t.Errorf("%s write: %v", id, err)
				}
			}
		}(id, c)
	}
	wg.Wait()

	got := map[string]int{}
	_ = receiver.SetReadDeadline(time.Now().Add(5 * time.Second))
	for i := 0; i < 12; i++ {
		_, msg, err := receiver.ReadMessage()
		if err != nil {
			t.Fatalf("receiver read %d: %v", i, err)
		}
		var u httpapi.LocationUpdate
		if err := json.Unmarshal(msg, &u); err != nil {
			t.Fatalf("bad message %q", msg)
		}
		if u.Lat > 90 {
			t.Fatalf("out-of-range point was broadcast: %s", msg)
		}
		got[u.UserID]++
	}
	for id := range senders {
		if got[id] != 4 {
			t.Errorf("from %s: want 4 updates, got %d (all: %v)", id, got[id], got)
		}
	}
	if got["usr_spoofed"] != 0 {
		t.Errorf("a client set its own userId: %v", got)
	}

	// A client flooding updates gets only the burst through.
	flood := dial("usr_wsl_flood")
	waitClients(5)
	for i := 0; i < 40; i++ {
		_ = flood.WriteJSON(map[string]any{"lat": 1.0, "lng": 1.0})
	}
	floodCount := 0
	_ = receiver.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	for {
		_, msg, err := receiver.ReadMessage()
		if err != nil {
			break
		}
		if strings.Contains(string(msg), "usr_wsl_flood") {
			floodCount++
		}
	}
	if floodCount == 0 || floodCount > 10 {
		t.Errorf("flooding client: want a handful through (burst 5), got %d", floodCount)
	}

	// An oversized frame closes that socket only, and it leaves the hub.
	big := `{"lat":1,"lng":1,"pad":"` + strings.Repeat("x", 8000) + `"}`
	_ = senders["usr_wsl_a"].WriteMessage(websocket.TextMessage, []byte(big))
	_ = senders["usr_wsl_a"].SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		// a may still have other members' updates queued; read past them.
		_, _, err := senders["usr_wsl_a"].ReadMessage()
		if err == nil {
			continue
		}
		if !websocket.IsCloseError(err, websocket.CloseMessageTooBig) {
			t.Errorf("oversized frame: want close 1009, got %v", err)
		}
		break
	}
	waitClients(4)

	// The others still work. (The first receiver's read timed out above,
	// which leaves a gorilla conn unusable, so the owner opens a new one.)
	receiver2 := dial("usr_wsl_owner")
	waitClients(5)
	time.Sleep(600 * time.Millisecond) // let b's bucket refill a token
	if err := senders["usr_wsl_b"].WriteJSON(map[string]any{"lat": 7.0, "lng": 80.0}); err != nil {
		t.Fatalf("b write: %v", err)
	}
	_ = receiver2.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		_, msg, err := receiver2.ReadMessage()
		if err != nil {
			t.Fatalf("receiver after close: %v", err)
		}
		if strings.Contains(string(msg), "usr_wsl_b") && strings.Contains(string(msg), `"lat":7`) {
			break
		}
	}
}
