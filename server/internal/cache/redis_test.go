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

func TestMemoryStoreCacheAndWindow(t *testing.T) {
	ctx := context.Background()
	st, err := cache.New("")
	if err != nil {
		t.Fatalf("cache.New empty: %v", err)
	}
	defer st.Close()
	if st.IsRedis() {
		t.Fatal("expected MemoryStore when redisURL is empty")
	}

	if err := st.Set(ctx, "k1", []byte("hello"), 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	v, ok, err := st.Get(ctx, "k1")
	if err != nil || !ok || string(v) != "hello" {
		t.Fatalf("Get k1: got (%q, %v, %v), want (hello, true, nil)", v, ok, err)
	}

	time.Sleep(70 * time.Millisecond)
	if _, ok, err := st.Get(ctx, "k1"); err != nil || ok {
		t.Fatalf("expected k1 expired, got ok=%v err=%v", ok, err)
	}

	for i := int64(1); i <= 3; i++ {
		n, err := st.IncrWithWindow(ctx, "rl:1", 2*time.Second)
		if err != nil || n != i {
			t.Fatalf("IncrWithWindow #%d: got (%d, %v)", i, n, err)
		}
	}
}

func TestRedisStoreRESP2Mock(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var mu sync.Mutex
	kv := map[string]string{}
	authed := false
	selectedDB := -1
	var seenCommands []string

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
					cmd := strings.ToUpper(args[0])
					mu.Lock()
					seenCommands = append(seenCommands, strings.Join(args, " "))
					switch cmd {
					case "PING":
						_, _ = io.WriteString(c, "+PONG\r\n")
					case "AUTH":
						if len(args) == 3 && args[1] == "spotto" && args[2] == "secret" {
							authed = true
							_, _ = io.WriteString(c, "+OK\r\n")
						} else {
							_, _ = io.WriteString(c, "-ERR wrongpass\r\n")
						}
					case "SELECT":
						selectedDB, _ = strconv.Atoi(args[1])
						_, _ = io.WriteString(c, "+OK\r\n")
					case "SET":
						kv[args[1]] = args[2]
						_, _ = io.WriteString(c, "+OK\r\n")
					case "GET":
						val, ok := kv[args[1]]
						if !ok {
							_, _ = io.WriteString(c, "$-1\r\n")
						} else {
							_, _ = fmt.Fprintf(c, "$%d\r\n%s\r\n", len(val), val)
						}
					case "DEL":
						for _, k := range args[1:] {
							delete(kv, k)
						}
						_, _ = io.WriteString(c, ":1\r\n")
					case "INCR":
						cur, _ := strconv.ParseInt(kv[args[1]], 10, 64)
						cur++
						kv[args[1]] = strconv.FormatInt(cur, 10)
						_, _ = fmt.Fprintf(c, ":%d\r\n", cur)
					case "EXPIRE":
						_, _ = io.WriteString(c, ":1\r\n")
					default:
						_, _ = io.WriteString(c, "-ERR unknown\r\n")
					}
					mu.Unlock()
				}
			}(conn)
		}
	}()

	ctx := context.Background()
	st, err := cache.New("redis://spotto:secret@" + ln.Addr().String() + "/2")
	if err != nil {
		t.Fatalf("cache.New redis: %v", err)
	}
	defer st.Close()
	if !st.IsRedis() {
		t.Fatal("expected RedisStore")
	}

	if err := st.Set(ctx, "places:all", []byte(`{"ok":true}`), 30*time.Second); err != nil {
		t.Fatal(err)
	}
	got, ok, err := st.Get(ctx, "places:all")
	if err != nil || !ok || string(got) != `{"ok":true}` {
		t.Fatalf("Get places:all: got (%q, %v, %v)", got, ok, err)
	}

	n1, err := st.IncrWithWindow(ctx, "rl:analytics:u1", time.Minute)
	if err != nil || n1 != 1 {
		t.Fatalf("IncrWithWindow #1: got (%d, %v)", n1, err)
	}
	n2, err := st.IncrWithWindow(ctx, "rl:analytics:u1", time.Minute)
	if err != nil || n2 != 2 {
		t.Fatalf("IncrWithWindow #2: got (%d, %v)", n2, err)
	}

	if err := st.Del(ctx, "places:all"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.Get(ctx, "places:all"); err != nil || ok {
		t.Fatalf("expected deleted key, got ok=%v err=%v", ok, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !authed || selectedDB != 2 {
		t.Fatalf("expected ACL auth and DB 2, got authed=%v db=%d", authed, selectedDB)
	}
	if _, exists := kv["spotto:rl:analytics:u1"]; !exists {
		t.Fatalf("expected spotto:-prefixed counter key, got keys=%v", kv)
	}
}

func TestEnforceKeyPrefixAndPositiveTTL(t *testing.T) {
	prev := cache.EnforceKeyPrefix
	cache.EnforceKeyPrefix = true
	defer func() { cache.EnforceKeyPrefix = prev }()

	st := cache.NewMemoryStore()
	ctx := context.Background()

	if err := st.Set(ctx, "raw_unprefixed", []byte("1"), time.Minute); err == nil {
		t.Fatal("expected error for unprefixed key when EnforceKeyPrefix is enabled")
	}
	if err := st.Set(ctx, "spotto:ok", []byte("1"), 0); err == nil {
		t.Fatal("expected error for zero TTL")
	}
	if err := st.Set(ctx, "spotto:ok", []byte("1"), time.Minute); err != nil {
		t.Fatalf("expected prefixed key with positive TTL to succeed: %v", err)
	}

	j := cache.TTLWithJitter(60*time.Second, 0.2)
	if j < 48*time.Second || j > 72*time.Second {
		t.Fatalf("jittered TTL out of expected bounds: %v", j)
	}
}

func readRESPArray(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(line, "*") {
		return nil, fmt.Errorf("expected array, got %q", line)
	}
	n, err := strconv.Atoi(strings.TrimSpace(line[1:]))
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, n)
	for i := 0; i < n; i++ {
		szLine, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		sz, err := strconv.Atoi(strings.TrimSpace(szLine[1:]))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:sz]))
	}
	return args, nil
}
