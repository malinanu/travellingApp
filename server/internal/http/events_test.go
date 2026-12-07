package httpapi

import "testing"

func TestParseEventTimes(t *testing.T) {
	start, end, msg := parseEventTimes("2026-12-20T18:00:00Z", "2026-12-20T21:00:00Z")
	if msg != "" {
		t.Fatalf("unexpected error: %s", msg)
	}
	if start.IsZero() || end == nil || !end.After(start) {
		t.Fatalf("invalid parsed times: start=%v end=%v", start, end)
	}

	_, _, msg = parseEventTimes("not-a-time", "")
	if msg == "" {
		t.Fatal("expected error for invalid startsAt")
	}

	_, _, msg = parseEventTimes("2026-12-20T18:00:00Z", "2026-12-20T17:00:00Z")
	if msg == "" {
		t.Fatal("expected error when endsAt is before startsAt")
	}
}
