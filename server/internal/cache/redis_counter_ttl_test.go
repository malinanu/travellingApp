package cache_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spotto/server/internal/cache"
)

// fakeCounterRedis is a tiny RESP2 server for INCR/EXPIRE/TTL/DEL. When
// failExpire is set, the next EXPIRE drops the connection, as a network
// blip between INCR and EXPIRE would (the client retries once, so tests
// fail it twice).
type fakeCounterRedis struct {
	mu         sync.Mutex
	kv         map[string]int64
	ttl        map[string]bool
	failExpire int
}

func startFakeCounterRedis(t *testing.T) (*fakeCounterRedis, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	f := &fakeCounterRedis{kv: map[string]int64{}, ttl: map[string]bool{}}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					args, err := readRESPArray(r)
					if err != nil {
						return
					}
					f.mu.Lock()
					switch strings.ToUpper(args[0]) {
					case "PING", "AUTH", "SELECT":
						_, _ = io.WriteString(c, "+OK\r\n")
					case "INCR":
						f.kv[args[1]]++
						_, _ = fmt.Fprintf(c, ":%d\r\n", f.kv[args[1]])
					case "EXPIRE":
						if f.failExpire > 0 {
							f.failExpire--
							f.mu.Unlock()
							return // drop the connection
						}
						f.ttl[args[1]] = true
						_, _ = io.WriteString(c, ":1\r\n")
					case "TTL":
						n := int64(-2)
						if _, ok := f.kv[args[1]]; ok {
							n = -1
							if f.ttl[args[1]] {
								n = 60
							}
						}
						_, _ = io.WriteString(c, ":"+strconv.FormatInt(n, 10)+"\r\n")
					case "DEL":
						for _, k := range args[1:] {
							delete(f.kv, k)
							delete(f.ttl, k)
						}
						_, _ = io.WriteString(c, ":1\r\n")
					default:
						_, _ = io.WriteString(c, "-ERR unknown\r\n")
					}
					f.mu.Unlock()
				}
			}(conn)
		}
	}()
	return f, ln.Addr().String()
}

// A counter must never be left without an expiry: if it were, a rate
// limit on it would block that user for good.
func TestRedisCounterNeverLeftWithoutExpiry(t *testing.T) {
	f, addr := startFakeCounterRedis(t)
	st, err := cache.New("redis://" + addr + "/1")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	const key = "rl:login:1.2.3.4"
	pk := cache.PrefixKey(key)

	// EXPIRE fails after the first INCR: the counter is dropped, not kept.
	f.mu.Lock()
	f.failExpire = 2
	f.mu.Unlock()
	if _, err := st.IncrWithWindow(ctx, key, time.Minute); err == nil {
		t.Fatal("expected an error when EXPIRE fails")
	}
	f.mu.Lock()
	_, kept := f.kv[pk]
	f.mu.Unlock()
	if kept {
		t.Fatal("counter without an expiry was kept")
	}

	// The next call starts a fresh window with an expiry.
	n, err := st.IncrWithWindow(ctx, key, time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("fresh window: got (%d, %v)", n, err)
	}
	f.mu.Lock()
	hasTTL := f.ttl[pk]
	f.mu.Unlock()
	if !hasTTL {
		t.Fatal("fresh counter has no expiry")
	}

	// A counter that lost its expiry anyway is repaired within a few calls.
	f.mu.Lock()
	delete(f.ttl, pk)
	f.mu.Unlock()
	for i := 0; i < 20; i++ {
		if _, err := st.IncrWithWindow(ctx, key, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	f.mu.Lock()
	hasTTL = f.ttl[pk]
	f.mu.Unlock()
	if !hasTTL {
		t.Fatal("counter without an expiry was not repaired")
	}
}
