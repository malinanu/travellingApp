package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/spotto/server/internal/config"
)

// fakeTripAnalytics fails the chosen stage with err (1 counts, 2
// destinations, 3 slot feedback) and otherwise returns fixed rows.
type fakeTripAnalytics struct {
	failAt int
	err    error
}

func (f fakeTripAnalytics) tripCounts(context.Context) (int, int, int, error) {
	if f.failAt == 1 {
		return 0, 0, 0, f.err
	}
	return 3, 9, 2, nil
}

func (f fakeTripAnalytics) topDestinations(_ context.Context, limit int) ([]tripDestinationCount, error) {
	if f.failAt == 2 {
		return nil, f.err
	}
	return []tripDestinationCount{{DestinationID: "kandy", Stops: 5}}, nil
}

func (f fakeTripAnalytics) slotFeedback(context.Context) ([]tripSlotFeedbackCounts, error) {
	if f.failAt == 3 {
		return nil, f.err
	}
	return []tripSlotFeedbackCounts{{Slot: "slot_morning", Picks: 4, Skips: 1}}, nil
}

func TestTripAnalyticsUnavailableWhenTablesMissing(t *testing.T) {
	missing := fmt.Errorf("query: %w", &pgconn.PgError{Code: "42P01", Message: `relation "user_trips" does not exist`})
	for stage := 1; stage <= 3; stage++ {
		got, err := buildTripAnalytics(context.Background(), fakeTripAnalytics{failAt: stage, err: missing})
		if err != nil {
			t.Fatalf("stage %d: want no error for a missing table, got %v", stage, err)
		}
		if got.Available || got.TripsCreated7d != 0 || got.TripsCreated30d != 0 || got.ActiveTripsToday != 0 {
			t.Fatalf("stage %d: want zeros and available=false, got %+v", stage, got)
		}
		raw, _ := json.Marshal(got)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if body["available"] != false {
			t.Fatalf("stage %d: JSON available = %v, want false", stage, body["available"])
		}
		// Empty lists, not null, so the admin page can map over them.
		if _, ok := body["topDestinations"].([]any); !ok {
			t.Fatalf("stage %d: topDestinations should be [], got %v", stage, body["topDestinations"])
		}
		if _, ok := body["slotFeedback"].([]any); !ok {
			t.Fatalf("stage %d: slotFeedback should be [], got %v", stage, body["slotFeedback"])
		}
	}
}

func TestTripAnalyticsOtherErrorsPropagate(t *testing.T) {
	boom := errors.New("connection reset")
	if _, err := buildTripAnalytics(context.Background(), fakeTripAnalytics{failAt: 2, err: boom}); !errors.Is(err, boom) {
		t.Fatalf("want the store error back, got %v", err)
	}
	other := &pgconn.PgError{Code: "42703"} // undefined column is a real bug, not "not yet"
	if _, err := buildTripAnalytics(context.Background(), fakeTripAnalytics{failAt: 1, err: other}); err == nil {
		t.Fatal("want an error for a non-42P01 Postgres error")
	}
}

func TestTripAnalyticsAvailable(t *testing.T) {
	got, err := buildTripAnalytics(context.Background(), fakeTripAnalytics{})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Available || got.TripsCreated7d != 3 || got.TripsCreated30d != 9 || got.ActiveTripsToday != 2 {
		t.Fatalf("unexpected counts: %+v", got)
	}
	if len(got.TopDestinations) != 1 || got.TopDestinations[0].DestinationID != "kandy" {
		t.Fatalf("unexpected destinations: %+v", got.TopDestinations)
	}
	if len(got.SlotFeedback) != 1 || got.SlotFeedback[0].Picks != 4 || got.SlotFeedback[0].Skips != 1 {
		t.Fatalf("unexpected slot feedback: %+v", got.SlotFeedback)
	}
}

func TestTripAnalyticsHandlerWithoutDatabase(t *testing.T) {
	rec := httptest.NewRecorder()
	(&Server{}).handleAdminTripAnalytics(rec, httptest.NewRequest(http.MethodGet, "/admin/trips/analytics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", rec.Code)
	}
	var body adminTripAnalytics
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Available {
		t.Fatalf("want available=false without a database, got %+v", body)
	}
}

func TestTripAnalyticsRouteNeedsAuth(t *testing.T) {
	rec := httptest.NewRecorder()
	newUnitRouter(config.Config{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/trips/analytics", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous GET /admin/trips/analytics: got %d, want 401", rec.Code)
	}
}
