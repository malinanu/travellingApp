package httpapi

import (
	"slices"
	"testing"
	"time"

	"github.com/spotto/server/internal/weather"
)

func TestForecastAtOnlyInsideTheForecast(t *testing.T) {
	start := time.Date(2027, 3, 9, 6, 0, 0, 0, time.UTC)
	snap := &weather.Snapshot{}
	for h := 0; h < 48; h++ {
		cond := "sunny"
		if h == 10 {
			cond = "rainy"
		}
		snap.Hourly = append(snap.Hourly, weather.HourlyPoint{Time: start.Add(time.Duration(h) * time.Hour), Condition: cond})
	}
	if h, ok := forecastAt(snap, start.Add(10*time.Hour+20*time.Minute)); !ok || h.Condition != "rainy" {
		t.Errorf("inside the forecast: %v %v", h.Condition, ok)
	}
	if _, ok := forecastAt(snap, start.Add(47*time.Hour+30*time.Minute)); !ok {
		t.Errorf("half an hour after the last point should still count")
	}
	if _, ok := forecastAt(snap, start.Add(72*time.Hour)); ok {
		t.Errorf("a day past the forecast counted as forecast")
	}
	if _, ok := forecastAt(nil, start); ok {
		t.Errorf("no snapshot counted as forecast")
	}
}

func TestCleanIDs(t *testing.T) {
	got := cleanIDs([]string{" a ", "", "b", "a", "c", "d"}, 3, func(id string) bool { return id != "c" })
	if !slices.Equal(got, []string{"a", "b", "d"}) {
		t.Errorf("cleanIDs = %v", got)
	}
}
