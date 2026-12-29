package httpapi_test

import (
	"context"
	"testing"
)

// The Local Guide finds spots named in its reply with one bounded query,
// instead of loading every spot: hidden spots and names under 4 letters
// don't count, and the limit holds.
func TestPlacesNamedIn(t *testing.T) {
	store := mustConnect(t)
	ctx := context.Background()
	purge := func() { store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_named_%'`) }
	purge()
	t.Cleanup(purge)
	execSQL(t, store, `INSERT INTO places (id, name, data) VALUES
		('plc_named_a', 'Lotus Cafe', '{"lat":6.9,"lng":79.8}'),
		('plc_named_b', 'Ox', '{"lat":6.9,"lng":79.8}'),
		('plc_named_c', 'Quiet Garden', '{"lat":6.9,"lng":79.8}'),
		('plc_named_d', 'Sunset Deck', '{"lat":6.9,"lng":79.8}')`)
	execSQL(t, store, `UPDATE places SET hidden_at = now() WHERE id = 'plc_named_c'`)

	reply := "Try LOTUS cafe for breakfast, Ox for lunch, the Quiet Garden, then Sunset Deck."
	got, err := store.PlacesNamedIn(ctx, reply, 4)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range got {
		if len(p.ID) > 10 && p.ID[:10] == "plc_named_" {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) != 2 || ids[0] != "plc_named_a" || ids[1] != "plc_named_d" {
		t.Fatalf("named spots: %v, want plc_named_a and plc_named_d", ids)
	}
	if one, err := store.PlacesNamedIn(ctx, reply, 1); err != nil || len(one) != 1 {
		t.Fatalf("limit 1: %d spots, err %v", len(one), err)
	}
	if none, err := store.PlacesNamedIn(ctx, "", 4); err != nil || len(none) != 0 {
		t.Fatalf("empty reply: %d spots, err %v", len(none), err)
	}
}
