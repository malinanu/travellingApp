package jobs

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestQueueShutdownDrainsAndDropsAfterClose(t *testing.T) {
	q := NewQueue(2, 16)
	var ran atomic.Int32
	for i := 0; i < 10; i++ {
		q.Enqueue(func() {
			time.Sleep(10 * time.Millisecond)
			ran.Add(1)
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := q.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if got := ran.Load(); got != 10 {
		t.Fatalf("ran = %d, want 10", got)
	}

	// Enqueue after Shutdown must not panic or block.
	q.Enqueue(func() { ran.Add(1) })
	if got := ran.Load(); got != 10 {
		t.Fatalf("ran after shutdown = %d, want 10", got)
	}
}

func TestQueueShutdownRespectsTimeout(t *testing.T) {
	q := NewQueue(1, 4)
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	q.Enqueue(func() {
		close(started)
		<-release
	})
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := q.Shutdown(ctx); err == nil {
		t.Fatal("expected context deadline error when task blocks past timeout")
	}
}
