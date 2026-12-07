package config

import "testing"

func TestResolveRedisURL(t *testing.T) {
	if got := ResolveRedisURL("", "", "6379", "spotto", "", 1, "development"); got != "" {
		t.Fatalf("expected empty when neither host nor url set, got %q", got)
	}

	got := ResolveRedisURL("", "redis-central", "6379", "spotto", "s3cr3t", 1, "production")
	want := "redis://spotto:s3cr3t@redis-central:6379/1"
	if got != want {
		t.Fatalf("ResolveRedisURL = %q, want %q", got, want)
	}

	legacy := ResolveRedisURL("redis://spotto:pw@localhost:6379/1", "", "6379", "", "", 1, "development")
	if legacy != "redis://spotto:pw@localhost:6379/1" {
		t.Fatalf("expected legacy REDIS_URL fallback, got %q", legacy)
	}
}
