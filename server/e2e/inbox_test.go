//go:build e2e

package e2e

import (
	"bufio"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"
)

// inbox is a tiny SMTP server the API's mailer sends to (SMTP_HOST points
// here), so tests can open the emails people get: confirm-your-email links,
// password resets, receipts. Nothing leaves the machine.
type inbox struct {
	ln   net.Listener
	mu   sync.Mutex
	msgs []email
}

type email struct {
	To      string
	Subject string
	Body    string // the HTML part (or the text part when there is no HTML)
	At      time.Time
}

func startInbox() (*inbox, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	in := &inbox{ln: ln}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go in.serve(conn)
		}
	}()
	return in, nil
}

func (in *inbox) port() string {
	return strings.TrimPrefix(in.ln.Addr().String(), "127.0.0.1:")
}

func (in *inbox) close() { in.ln.Close() }

func (in *inbox) serve(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	r := bufio.NewReader(conn)
	say := func(s string) { _, _ = io.WriteString(conn, s+"\r\n") }
	say("220 e2e-inbox ESMTP")
	var rcpts []string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			say("250 e2e-inbox")
		case strings.HasPrefix(cmd, "MAIL FROM"):
			rcpts = nil
			say("250 OK")
		case strings.HasPrefix(cmd, "RCPT TO"):
			addr := strings.TrimSpace(line[strings.Index(line, ":")+1:])
			rcpts = append(rcpts, strings.Trim(addr, "<> \r\n"))
			say("250 OK")
		case cmd == "DATA":
			say("354 go ahead")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" || l == ".\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			in.store(rcpts, b.String())
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		case cmd == "RSET", cmd == "NOOP":
			say("250 OK")
		default:
			say("502 not implemented")
		}
	}
}

func (in *inbox) store(rcpts []string, raw string) {
	m, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	body := ""
	if _, params, err := mime.ParseMediaType(m.Header.Get("Content-Type")); err == nil && params["boundary"] != "" {
		mr := multipart.NewReader(m.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			var rd io.Reader = p
			if strings.EqualFold(p.Header.Get("Content-Transfer-Encoding"), "quoted-printable") {
				rd = quotedprintable.NewReader(p)
			}
			b, _ := io.ReadAll(rd)
			if strings.HasPrefix(p.Header.Get("Content-Type"), "text/html") || body == "" {
				body = string(b)
			}
		}
	} else {
		b, _ := io.ReadAll(m.Body)
		body = string(b)
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	for _, to := range rcpts {
		in.msgs = append(in.msgs, email{To: strings.ToLower(to), Subject: subject, Body: body, At: time.Now()})
	}
}

// latest is the newest email to an address whose body contains want.
func (in *inbox) latest(to, want string) (email, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for i := len(in.msgs) - 1; i >= 0; i-- {
		m := in.msgs[i]
		if m.To == strings.ToLower(to) && strings.Contains(m.Body, want) {
			return m, true
		}
	}
	return email{}, false
}

// all is every email an address got.
func (in *inbox) all(to string) []email {
	in.mu.Lock()
	defer in.mu.Unlock()
	var out []email
	for _, m := range in.msgs {
		if m.To == strings.ToLower(to) {
			out = append(out, m)
		}
	}
	return out
}

// latestEmail waits for an email to an address whose body contains want
// (a link path, say) and returns it. The worker sends mail a moment after
// the request that queued it.
func latestEmail(t *testing.T, to, want string) email {
	t.Helper()
	var got email
	eventually(t, 30*time.Second, "an email to "+to+" containing "+want, func() bool {
		var ok bool
		got, ok = mailbox.latest(to, want)
		return ok
	})
	return got
}
