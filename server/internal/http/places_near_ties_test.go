package httpapi_test

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/spotto/server/internal/store/postgres"
)

// Places at exactly the same spot (one mall, one building) come back in one
// order on every call, so paging through them never repeats or skips one.
func TestPlacesNearKeepsTiesInOrder(t *testing.T) {
	store := mustConnect(t)
	ctx := context.Background()
	purge := func() { store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_tie_%'`) }
	purge()
	t.Cleanup(purge)
	const lat, lng = 9.7123, 80.0111 // far from other tests' places
	var want []string
	for i := 11; i >= 0; i-- {
		id := fmt.Sprintf("plc_tie_%02d", i)
		want = append(want, id)
		execSQL(t, store, fmt.Sprintf(`INSERT INTO places (id, name, data) VALUES ('%s', '%s', '{"lat":%v,"lng":%v}')`, id, id, lat, lng))
	}
	slices.Sort(want)
	// Rewrite a few rows so the table's own row order no longer matches the ids.
	execSQL(t, store, `UPDATE places SET name = name || ' ' WHERE id IN ('plc_tie_03', 'plc_tie_07', 'plc_tie_00')`)

	q := postgres.PlacesNearQuery{Lat: lat, Lng: lng, HasLoc: true, MaxKm: 1, Limit: 5}
	var got []string
	for page := 0; page < 4; page++ {
		q.Offset = page * q.Limit
		list, err := store.PlacesNear(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range list {
			got = append(got, p.ID)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("paged places at one spot:\n got %v\nwant %v", got, want)
	}
	all, err := store.PlacesNear(ctx, postgres.PlacesNearQuery{Lat: lat, Lng: lng, HasLoc: true, MaxKm: 1})
	if err != nil || len(all) != len(want) || all[0].ID != want[0] {
		t.Fatalf("unpaged: %d places, err %v", len(all), err)
	}
}
