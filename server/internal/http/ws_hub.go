package httpapi

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Group live-location socket limits. A location update is a few dozen
// bytes, so 4 KB is generous; anything bigger is a bad or hostile client.
const (
	wsWriteWait      = 10 * time.Second
	wsPongWait       = 70 * time.Second
	wsPingPeriod     = 30 * time.Second // must be shorter than wsPongWait
	wsMaxMessageSize = 4096
	wsSendBuffer     = 32
	// A phone sends one update every few seconds. Two a second, with a
	// small burst, covers any honest client; extra updates are dropped.
	wsMsgsPerSecond = 2
	wsMsgBurst      = 5
	// How often an open socket re-checks that its user is still in the
	// group, so someone removed from a group stops seeing positions.
	wsMembershipRecheck = 2 * time.Minute
)

// groupClient is one open socket. Only its writePump goroutine writes to
// conn: gorilla/websocket allows one concurrent writer, and two broadcasts
// writing to the same connection at once panic.
type groupClient struct {
	conn   *websocket.Conn
	userID string
	send   chan []byte

	closeOnce sync.Once
	done      chan struct{}
}

func newGroupClient(conn *websocket.Conn, userID string) *groupClient {
	return &groupClient{
		conn:   conn,
		userID: userID,
		send:   make(chan []byte, wsSendBuffer),
		done:   make(chan struct{}),
	}
}

// close stops the write pump. It is safe to call more than once and from
// any goroutine.
func (c *groupClient) close() {
	c.closeOnce.Do(func() { close(c.done) })
}

// enqueue hands a message to the write pump without blocking. A client
// whose buffer is full is too slow to keep up (or gone); its message is
// dropped rather than holding up everyone else in the room.
func (c *groupClient) enqueue(msg []byte) bool {
	select {
	case <-c.done:
		return false
	default:
	}
	select {
	case c.send <- msg:
		return true
	default:
		return false
	}
}

// writePump is the connection's only writer. It sends queued messages and
// a ping every wsPingPeriod, and closes the socket when it stops so the
// read loop returns too.
func (c *groupClient) writePump() {
	ticker := time.NewTicker(wsPingPeriod)
	defer func() {
		ticker.Stop()
		c.conn.Close()
	}()
	for {
		select {
		case <-c.done:
			_ = c.conn.SetWriteDeadline(time.Now().Add(time.Second))
			_ = c.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
			return
		case msg := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// GroupHub keeps the open live-location sockets of each group. It only
// hands messages to each client's queue, so no socket write ever happens
// under its lock. It lives in one API process: sockets on another
// instance don't see each other's updates.
type GroupHub struct {
	mu    sync.RWMutex
	rooms map[string]map[*groupClient]struct{}
}

// NewGroupHub creates a new Hub.
func NewGroupHub() *GroupHub {
	return &GroupHub{rooms: make(map[string]map[*groupClient]struct{})}
}

func (h *GroupHub) register(groupID string, c *groupClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms[groupID] == nil {
		h.rooms[groupID] = make(map[*groupClient]struct{})
	}
	h.rooms[groupID][c] = struct{}{}
}

func (h *GroupHub) unregister(groupID string, c *groupClient) {
	h.mu.Lock()
	if room, ok := h.rooms[groupID]; ok {
		delete(room, c)
		if len(room) == 0 {
			delete(h.rooms, groupID)
		}
	}
	h.mu.Unlock()
	c.close()
}

// broadcast queues message for every client in the group except sender.
func (h *GroupHub) broadcast(groupID string, sender *groupClient, message []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.rooms[groupID] {
		if c != sender {
			c.enqueue(message)
		}
	}
}

// Clients reports how many sockets are open for a group. Tests and the
// admin views use it.
func (h *GroupHub) Clients(groupID string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.rooms[groupID])
}

// tokenBucket is a small per-connection rate limiter. It is only used
// from the connection's read loop, so it needs no lock.
type tokenBucket struct {
	tokens float64
	last   time.Time
	rate   float64
	burst  float64
}

func newTokenBucket(rate, burst float64, now time.Time) *tokenBucket {
	return &tokenBucket{tokens: burst, last: now, rate: rate, burst: burst}
}

func (b *tokenBucket) allow(now time.Time) bool {
	b.tokens += now.Sub(b.last).Seconds() * b.rate
	if b.tokens > b.burst {
		b.tokens = b.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
