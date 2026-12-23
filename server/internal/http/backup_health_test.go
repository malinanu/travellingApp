package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testBackupID  = "5e1c0a3e-0000-4000-8000-000000000001"
	testRestoreID = "5e1c0a3e-0000-4000-8000-000000000002"
)

func TestCheckID(t *testing.T) {
	for in, want := range map[string]string{
		testBackupID:                                    testBackupID,
		"https://hc-ping.com/" + testBackupID:           testBackupID,
		"https://hc-ping.com/" + testBackupID + "/fail": testBackupID,
		"https://example.com/nothing-here":              "",
		"":                                              "",
	} {
		if got := checkID(in); got != want {
			t.Errorf("checkID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBackupMonitorStatus(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("X-Api-Key") != "ro-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, testBackupID):
			w.Write([]byte(`{"status":"up","last_ping":"2026-12-22T20:31:00+00:00","next_ping":"2026-12-23T20:31:00+00:00","started":false}`))
		case strings.HasSuffix(r.URL.Path, testRestoreID):
			w.Write([]byte(`{"status":"down","last_ping":"2026-12-12T22:05:00+00:00","next_ping":null}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	m := newBackupMonitor(srv.URL, "ro-key", "https://hc-ping.com/"+testBackupID, testRestoreID)
	h := m.status(context.Background())
	if !h.Connected || len(h.Checks) != 2 {
		t.Fatalf("got %+v", h)
	}
	if h.Checks[0].Status != "ok" || h.Checks[0].LastPing == nil {
		t.Errorf("backup check = %+v", h.Checks[0])
	}
	if h.Checks[1].Status != "down" {
		t.Errorf("restore check = %+v", h.Checks[1])
	}
	if c := backupHealthCheck(h); c.Status != "down" || !strings.HasPrefix(c.Detail, "Weekly restore test") {
		t.Errorf("folded check = %+v", c)
	}
	// Cached: a second call doesn't reach the monitor.
	m.status(context.Background())
	if calls != 2 {
		t.Errorf("monitor called %d times, want 2", calls)
	}

	bad := newBackupMonitor(srv.URL, "wrong", testBackupID, "")
	h = bad.status(context.Background())
	if h.Connected || h.Checks[0].Status != "degraded" || !strings.Contains(h.Checks[0].Detail, "refused") {
		t.Errorf("bad key = %+v", h)
	}
	if h.Checks[1].Status != "off" {
		t.Errorf("unset restore check = %+v", h.Checks[1])
	}

	var none *backupMonitor
	if h := none.status(context.Background()); h.Connected || backupHealthCheck(h).Status != "off" {
		t.Errorf("not configured = %+v", h)
	}
}
