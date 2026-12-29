package httpapi

// Backup status for the admin System health page. The pg-backup container
// (infra/pg-backup) pings two heartbeat checks at a Healthchecks monitor:
// one per nightly backup and one per weekly restore test. Its database role
// is read-only, so it can't write its results anywhere the API reads; the
// monitor already knows them, so the API asks it with a read-only key.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// backupHealthTTL keeps the page from calling the monitor on every refresh
// (the page refetches every 30 seconds per open tab).
const backupHealthTTL = 5 * time.Minute

// backupCheck is one heartbeat check as the page shows it.
type backupCheck struct {
	Name string `json:"name"`
	// Status: ok (on time), degraded (late, running, or never pinged),
	// down (missed or failed), off (paused or not set up).
	Status   string     `json:"status"`
	Detail   string     `json:"detail"`
	LastPing *time.Time `json:"lastPing,omitempty"`
	NextPing *time.Time `json:"nextPing,omitempty"`
}

type backupHealth struct {
	Connected   bool          `json:"connected"`
	Checks      []backupCheck `json:"checks"`
	CheckedAt   time.Time     `json:"checkedAt"`
	MonitorNote string        `json:"monitorNote,omitempty"`
}

type backupMonitor struct {
	apiURL, apiKey  string
	backup, restore string
	client          *http.Client

	mu   sync.Mutex
	at   time.Time
	last backupHealth
}

func newBackupMonitor(apiURL, apiKey, backup, restore string) *backupMonitor {
	return &backupMonitor{
		apiURL: strings.TrimRight(apiURL, "/"), apiKey: apiKey,
		backup: checkID(backup), restore: checkID(restore),
		client: &http.Client{Timeout: 2 * time.Second},
	}
}

// checkID accepts a check's UUID or its ping URL (https://hc-ping.com/<uuid>,
// optionally with /start or /fail) and returns the UUID part.
func checkID(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if u, err := url.Parse(v); err == nil && u.Host != "" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		for _, p := range parts {
			if len(p) == 36 && strings.Count(p, "-") == 4 {
				return p
			}
		}
		return ""
	}
	return v
}

func (m *backupMonitor) configured() bool {
	return m != nil && m.apiKey != "" && (m.backup != "" || m.restore != "")
}

// status returns the cached answer, asking the monitor again when it's
// older than backupHealthTTL.
func (m *backupMonitor) status(ctx context.Context) backupHealth {
	if !m.configured() {
		return backupHealth{Checks: []backupCheck{}, CheckedAt: time.Now().UTC(),
			MonitorNote: "The backup monitor isn't connected. Set HEALTHCHECKS_API_KEY (read-only) and BACKUP_HEALTHCHECK / RESTORE_TEST_HEALTHCHECK on the API."}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.at.IsZero() && time.Since(m.at) < backupHealthTTL {
		return m.last
	}
	h := backupHealth{Connected: true, Checks: []backupCheck{}, CheckedAt: time.Now().UTC()}
	for _, c := range []struct{ name, id string }{{"Nightly backup", m.backup}, {"Weekly restore test", m.restore}} {
		if c.id == "" {
			h.Checks = append(h.Checks, backupCheck{Name: c.name, Status: "off", Detail: "No check is set for this."})
			continue
		}
		bc, err := m.fetch(ctx, c.id)
		if err != nil {
			log.Printf("backup health: ask monitor about %q: %v", c.name, err)
			h.Connected = false
			h.Checks = append(h.Checks, backupCheck{Name: c.name, Status: "degraded", Detail: "Couldn't ask the backup monitor: " + err.Error()})
			continue
		}
		bc.Name = c.name
		h.Checks = append(h.Checks, bc)
	}
	m.at, m.last = time.Now(), h
	return h
}

// hcCheck is the part of a Healthchecks v3 check object the page needs.
type hcCheck struct {
	Status   string     `json:"status"`
	LastPing *time.Time `json:"last_ping"`
	NextPing *time.Time `json:"next_ping"`
	Started  bool       `json:"started"`
}

func (m *backupMonitor) fetch(ctx context.Context, id string) (backupCheck, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.apiURL+"/api/v3/checks/"+url.PathEscape(id), nil)
	if err != nil {
		return backupCheck{}, err
	}
	req.Header.Set("X-Api-Key", m.apiKey)
	res, err := m.client.Do(req)
	if err != nil {
		// The page shows "no answer"; the log gets why.
		log.Printf("backup health: call monitor check=%s: %v", id, err)
		return backupCheck{}, fmt.Errorf("no answer")
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return backupCheck{}, fmt.Errorf("the API key was refused")
	case res.StatusCode == http.StatusNotFound:
		return backupCheck{}, fmt.Errorf("no check with that id")
	case res.StatusCode != http.StatusOK:
		return backupCheck{}, fmt.Errorf("it answered %d", res.StatusCode)
	}
	var c hcCheck
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&c); err != nil {
		log.Printf("backup health: read monitor answer check=%s: %v", id, err)
		return backupCheck{}, fmt.Errorf("unreadable answer")
	}
	return backupCheckFrom(c), nil
}

// backupCheckFrom maps a Healthchecks status to the page's ok/degraded/down/off.
func backupCheckFrom(c hcCheck) backupCheck {
	b := backupCheck{LastPing: c.LastPing, NextPing: c.NextPing}
	switch c.Status {
	case "up":
		b.Status, b.Detail = "ok", "On schedule."
	case "grace":
		b.Status, b.Detail = "degraded", "Late: the last run hasn't reported yet."
	case "down":
		b.Status, b.Detail = "down", "Missed or failed. The monitor has alerted; check the pg-backup container log."
	case "new":
		b.Status, b.Detail = "degraded", "Never reported. Run it once by hand to prove it works."
	case "paused":
		b.Status, b.Detail = "off", "Paused in the monitor."
	default:
		b.Status, b.Detail = "degraded", "Unknown status from the monitor."
	}
	if c.Started && b.Status == "ok" {
		b.Detail = "Running now."
	}
	return b
}

// backupHealthCheck folds the two checks into one System health check.
func backupHealthCheck(h backupHealth) healthCheck {
	c := healthCheck{Name: "Backups", Status: "ok", Detail: "Backups and restore tests are on schedule"}
	if len(h.Checks) == 0 {
		c.Status, c.Detail = "off", "backup monitor not connected"
		return c
	}
	rank := map[string]int{"ok": 0, "off": 1, "degraded": 2, "down": 3}
	for _, bc := range h.Checks {
		if rank[bc.Status] > rank[c.Status] {
			c.Status, c.Detail = bc.Status, bc.Name+": "+strings.TrimSuffix(bc.Detail, ".")
		}
	}
	return c
}
