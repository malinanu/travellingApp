package postgres

import (
	"testing"
	"time"

	"github.com/spotto/server/internal/domain"
)

func TestMarkCounted(t *testing.T) {
	base := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	keys := map[string]string{"u1": "a1", "u2": "a2"}
	ev := func(user, place, kind string, mins int) domain.PlaceEvent {
		return domain.PlaceEvent{PlaceID: place, Kind: kind, UserID: user, At: base.Add(time.Duration(mins) * time.Minute)}
	}
	window := 30 * time.Minute

	t.Run("three quick taps count once", func(t *testing.T) {
		got := markCounted([]domain.PlaceEvent{ev("u1", "p", "call", 0), ev("u1", "p", "call", 1), ev("u1", "p", "call", 2)}, keys, nil, window)
		want := []bool{true, false, false}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	})

	t.Run("window runs from the last counted tap", func(t *testing.T) {
		// 0 counts, 20 and 29 merge into it, 30 is a new window, 45 merges.
		got := markCounted([]domain.PlaceEvent{ev("u1", "p", "call", 0), ev("u1", "p", "call", 20),
			ev("u1", "p", "call", 29), ev("u1", "p", "call", 30), ev("u1", "p", "call", 45)}, keys, nil, window)
		want := []bool{true, false, false, true, false}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	})

	t.Run("other people, places and kinds count separately", func(t *testing.T) {
		got := markCounted([]domain.PlaceEvent{ev("u1", "p", "call", 0), ev("u2", "p", "call", 0),
			ev("u1", "q", "call", 0), ev("u1", "p", "website", 0)}, keys, nil, window)
		for i, c := range got {
			if !c {
				t.Fatalf("event %d should count: %v", i, got)
			}
		}
	})

	t.Run("anonymous events always count", func(t *testing.T) {
		got := markCounted([]domain.PlaceEvent{ev("", "p", "call", 0), ev("", "p", "call", 1)}, keys, nil, window)
		if !got[0] || !got[1] {
			t.Fatalf("got %v", got)
		}
	})

	t.Run("stored events merge, also a late batch from before them", func(t *testing.T) {
		prior := map[dedupeKey][]time.Time{{Actor: "a1", PlaceID: "p", Kind: "call"}: {base.Add(10 * time.Minute)}}
		got := markCounted([]domain.PlaceEvent{ev("u1", "p", "call", -5), ev("u1", "p", "call", 25), ev("u1", "p", "call", 41)}, keys, prior, window)
		want := []bool{false, false, true}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	})

	t.Run("out of order batch is judged in time order", func(t *testing.T) {
		got := markCounted([]domain.PlaceEvent{ev("u1", "p", "call", 5), ev("u1", "p", "call", 0)}, keys, nil, window)
		if got[0] || !got[1] {
			t.Fatalf("got %v, want [false true]", got)
		}
	})

	t.Run("window 0 turns merging off", func(t *testing.T) {
		got := markCounted([]domain.PlaceEvent{ev("u1", "p", "call", 0), ev("u1", "p", "call", 1)}, keys, nil, 0)
		if !got[0] || !got[1] {
			t.Fatalf("got %v", got)
		}
	})
}

func TestReportPeriod(t *testing.T) {
	now := time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC) // 01:30 on the 24th in Colombo
	p := NewReportPeriod(now, 7)
	if got := p.LastDay().Format("2006-01-02"); got != "2026-12-24" {
		t.Fatalf("last day %s, want 2026-12-24", got)
	}
	if got := p.From.Format("2006-01-02"); got != "2026-12-18" {
		t.Fatalf("from %s, want 2026-12-18", got)
	}
	prev := p.Previous()
	if !prev.To.Equal(p.From) || prev.From.Format("2006-01-02") != "2026-12-11" {
		t.Fatalf("previous %v..%v", prev.From, prev.To)
	}
}
