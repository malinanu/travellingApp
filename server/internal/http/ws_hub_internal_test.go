package httpapi

import (
	"testing"
	"time"
)

func TestTokenBucket(t *testing.T) {
	start := time.Unix(1_700_000_000, 0)
	b := newTokenBucket(2, 5, start)
	allowed := 0
	for i := 0; i < 20; i++ {
		if b.allow(start) {
			allowed++
		}
	}
	if allowed != 5 {
		t.Fatalf("burst: want 5, got %d", allowed)
	}
	if !b.allow(start.Add(500 * time.Millisecond)) {
		t.Fatal("one token should refill after 500ms at 2/s")
	}
	if b.allow(start.Add(500 * time.Millisecond)) {
		t.Fatal("bucket should be empty again")
	}
	// A long pause refills only up to the burst.
	later := start.Add(time.Hour)
	allowed = 0
	for i := 0; i < 20; i++ {
		if b.allow(later) {
			allowed++
		}
	}
	if allowed != 5 {
		t.Fatalf("after pause: want 5, got %d", allowed)
	}
}

func TestGroupClientEnqueueNeverBlocks(t *testing.T) {
	c := newGroupClient(nil, "u")
	for i := 0; i < wsSendBuffer; i++ {
		if !c.enqueue([]byte("x")) {
			t.Fatalf("enqueue %d refused before buffer was full", i)
		}
	}
	done := make(chan bool, 1)
	go func() { done <- c.enqueue([]byte("x")) }()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("full buffer should drop the message")
		}
	case <-time.After(time.Second):
		t.Fatal("enqueue blocked on a full buffer")
	}
	c.close()
	c.close() // safe twice
	if c.enqueue([]byte("x")) {
		t.Fatal("closed client accepted a message")
	}
}
