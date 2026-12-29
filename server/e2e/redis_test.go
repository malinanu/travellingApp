//go:build e2e

package e2e

import (
	"bufio"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// clearSpottoKeys deletes the spotto:* keys in the test Redis database, so a
// cached spot list or rate-limit count from an earlier run (whose database
// is gone) can't leak into this one. It uses SCAN and DEL, never KEYS or
// FLUSH, and refuses database 0, which is where a real server's keys live.
func clearSpottoKeys(redisURL string) (int, error) {
	u, err := url.Parse(redisURL)
	if err != nil {
		return 0, err
	}
	db := strings.TrimPrefix(u.Path, "/")
	if db == "" || db == "0" {
		return 0, fmt.Errorf("E2E_REDIS_URL must name a test-only database other than 0 (like redis://localhost:6379/9)")
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":6379"
	}
	conn, err := net.DialTimeout("tcp", host, 5*time.Second)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(conn)
	call := func(args ...string) (any, error) {
		var b strings.Builder
		fmt.Fprintf(&b, "*%d\r\n", len(args))
		for _, a := range args {
			fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
		}
		if _, err := conn.Write([]byte(b.String())); err != nil {
			return nil, err
		}
		return readRESP(r)
	}
	if pw, ok := u.User.Password(); ok {
		if _, err := call("AUTH", pw); err != nil {
			return 0, err
		}
	}
	if _, err := call("SELECT", db); err != nil {
		return 0, err
	}
	cursor, deleted := "0", 0
	for {
		v, err := call("SCAN", cursor, "MATCH", "spotto:*", "COUNT", "500")
		if err != nil {
			return deleted, err
		}
		arr, _ := v.([]any)
		if len(arr) != 2 {
			return deleted, fmt.Errorf("unexpected SCAN reply %v", v)
		}
		cursor, _ = arr[0].(string)
		keys, _ := arr[1].([]any)
		if len(keys) > 0 {
			args := []string{"DEL"}
			for _, k := range keys {
				args = append(args, k.(string))
			}
			if _, err := call(args...); err != nil {
				return deleted, err
			}
			deleted += len(keys)
		}
		if cursor == "0" {
			return deleted, nil
		}
	}
}

func readRESP(r *bufio.Reader) (any, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil, fmt.Errorf("empty RESP line")
	}
	switch line[0] {
	case '+':
		return line[1:], nil
	case '-':
		return nil, fmt.Errorf("redis: %s", line[1:])
	case ':':
		return strconv.ParseInt(line[1:], 10, 64)
	case '$':
		n, _ := strconv.Atoi(line[1:])
		if n < 0 {
			return nil, nil
		}
		buf := make([]byte, n+2)
		if _, err := ioReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf[:n]), nil
	case '*':
		n, _ := strconv.Atoi(line[1:])
		out := make([]any, 0, max(n, 0))
		for i := 0; i < n; i++ {
			v, err := readRESP(r)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown RESP reply %q", line)
}

func ioReadFull(r *bufio.Reader, buf []byte) (int, error) {
	n := 0
	for n < len(buf) {
		m, err := r.Read(buf[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
