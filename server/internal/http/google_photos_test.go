package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/googleplaces"
	"github.com/spotto/server/internal/media"
	"github.com/spotto/server/internal/store/postgres"
)

func TestPlaceHasOwnPhoto(t *testing.T) {
	cases := []struct {
		data map[string]any
		want bool
	}{
		{map[string]any{}, false},
		{map[string]any{"cover": "  "}, false},
		{map[string]any{"gallery": []any{}}, false},
		{map[string]any{"cover": "https://cdn/x.jpg"}, true},
		{map[string]any{"gallery": []any{"https://cdn/y.jpg"}}, true},
	}
	for i, c := range cases {
		if got := placeHasOwnPhoto(c.data); got != c.want {
			t.Errorf("case %d: placeHasOwnPhoto(%v) = %v, want %v", i, c.data, got, c.want)
		}
	}
}

// Without Redis the cap counts in memory, and 0 turns live photos off.
func TestTakeGooglePhotoCap(t *testing.T) {
	s := &Server{GooglePhotoDailyCap: 2}
	ctx := context.Background()
	if !s.takeGooglePhoto(ctx) || !s.takeGooglePhoto(ctx) {
		t.Fatal("the first two lookups should be allowed")
	}
	if s.takeGooglePhoto(ctx) {
		t.Fatal("the third lookup should be over the cap")
	}
	off := &Server{GooglePhotoDailyCap: 0}
	if off.takeGooglePhoto(ctx) {
		t.Fatal("a cap of 0 should turn live photos off")
	}
}

func fakeGooglePhotos(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch {
		case strings.HasSuffix(r.URL.Path, "/media"):
			_, _ = io.WriteString(w, `{"photoUri":"https://lh3.googleusercontent.com/p/live=w1000"}`)
		case strings.HasPrefix(r.URL.Path, "/v1/places/"):
			_, _ = io.WriteString(w, `{"photos":[{"name":"places/ChIJtest/photos/abc","widthPx":2000,"heightPx":1500,
				"authorAttributions":[{"displayName":"Nimal","uri":"https://maps.google.com/maps/contrib/1","photoUri":"https://lh3/a"}]}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func getGooglePhoto(s *Server, handler http.HandlerFunc, id string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/x/"+id+"/google-photo", nil)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", id)
	r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, rc))
	w := httptest.NewRecorder()
	handler(w, r)
	return w
}

// A spot with no photo of its own gets Google's live photo with its
// author's credit and no-store; a spot with its own photo never calls
// Google; the cap stops lookups.
func TestPlaceGooglePhoto(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	google, calls := fakeGooglePhotos(t)
	s := &Server{
		Store:               store,
		Places:              &googleplaces.Client{APIKey: "k", BaseURL: google.URL, HTTP: google.Client()},
		GooglePhotoDailyCap: 1,
	}
	bare := newID("plc_gp")
	own := newID("plc_gp")
	for id, data := range map[string]string{
		bare: `{"sourceId":"ChIJtest"}`,
		own:  `{"sourceId":"ChIJtest","cover":"https://cdn/own.jpg"}`,
	} {
		if err := store.UpsertPlace(ctx, domain.Place{ID: id, Name: "Test " + id, Data: json.RawMessage(data)}); err != nil {
			t.Fatalf("upsert place: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM places WHERE id = ANY($1)`, []string{bare, own})
	})

	w := getGooglePhoto(s, s.handlePlaceGooglePhoto, own)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "has_own_photo") || *calls != 0 {
		t.Fatalf("own photo: code %d body %s calls %d", w.Code, w.Body, *calls)
	}

	w = getGooglePhoto(s, s.handlePlaceGooglePhoto, bare)
	if w.Code != http.StatusOK {
		t.Fatalf("live photo: code %d body %s", w.Code, w.Body)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	var got struct {
		URL     string `json:"url"`
		Source  string `json:"source"`
		Authors []struct {
			Name string `json:"name"`
		} `json:"authors"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://lh3.googleusercontent.com/p/live=w1000" || got.Source != "Google Maps" || len(got.Authors) != 1 || got.Authors[0].Name != "Nimal" {
		t.Errorf("unexpected body: %+v", got)
	}

	// The daily cap of 1 is used up.
	w = getGooglePhoto(s, s.handlePlaceGooglePhoto, bare)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "photo_limit") {
		t.Fatalf("over cap: code %d body %s", w.Code, w.Body)
	}
}

type purgeUploader struct {
	media.Uploader
	deleted []string
	fail    map[string]bool
}

func (u *purgeUploader) Delete(_ context.Context, key string) error {
	if u.fail[key] {
		return io.ErrUnexpectedEOF
	}
	u.deleted = append(u.deleted, key)
	return nil
}

// The purge only ever touches seeded Google copies, does nothing when off,
// only counts on a dry run, and on delete removes the R2 object, its thumb
// and the row; a vendor's own photo is never touched.
func TestPurgeSeedGooglePhotos(t *testing.T) {
	store := connectTestStore(t)
	ctx := context.Background()
	up := &purgeUploader{fail: map[string]bool{}}
	s := &Server{Store: store, Media: up}

	vendorID := newID("ven_gp")
	seeded := domain.Media{ID: newID("m_gp"), OwnerType: "vendor", OwnerID: vendorID, Kind: "image", Role: "gallery",
		ObjectKey: "vendor/" + vendorID + "/seed.jpg", ThumbKey: "vendor/" + vendorID + "/seed_thumb.jpg",
		ContentType: "image/jpeg", UploadedBy: "system-import", Status: postgres.MediaStatusGoogleCopy, CreatedAt: time.Now()}
	// A copy with the right status but another uploader must never match.
	lookalike := seeded
	lookalike.ID, lookalike.ObjectKey, lookalike.ThumbKey, lookalike.UploadedBy = newID("m_gp"), "vendor/"+vendorID+"/vendor.jpg", "", "usr_vendor"
	own := lookalike
	own.ID, own.ObjectKey, own.Status = newID("m_gp"), "vendor/"+vendorID+"/own.jpg", "ready"
	for _, m := range []domain.Media{seeded, lookalike, own} {
		if err := store.InsertMedia(ctx, m); err != nil {
			t.Fatalf("insert media: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM media WHERE owner_id = $1`, vendorID)
	})
	exists := func(id string) bool {
		var n int
		_ = store.Pool.QueryRow(ctx, `SELECT count(*) FROM media WHERE id = $1`, id).Scan(&n)
		return n == 1
	}

	res, err := s.purgeSeedGooglePhotos(ctx, "", 10000)
	if err != nil || res.Mode != "off" || len(up.deleted) != 0 {
		t.Fatalf("off: %+v %v %v", res, err, up.deleted)
	}
	res, err = s.purgeSeedGooglePhotos(ctx, "dry_run", 10000)
	if err != nil || res.Remaining < 1 || len(up.deleted) != 0 || !exists(seeded.ID) {
		t.Fatalf("dry run: %+v %v %v", res, err, up.deleted)
	}

	// A failed R2 delete leaves the row for the next run.
	up.fail[seeded.ObjectKey] = true
	if res, err = s.purgeSeedGooglePhotos(ctx, "delete", 10000); err != nil || !exists(seeded.ID) || res.Failed < 1 {
		t.Fatalf("failed delete: %+v %v", res, err)
	}
	up.fail = map[string]bool{}
	up.deleted = nil
	if res, err = s.purgeSeedGooglePhotos(ctx, "delete", 10000); err != nil || res.Deleted < 1 {
		t.Fatalf("delete: %+v %v", res, err)
	}
	if exists(seeded.ID) {
		t.Error("seeded copy row should be gone")
	}
	if !exists(lookalike.ID) || !exists(own.ID) {
		t.Error("rows the seed import didn't make must stay")
	}
	wantGone := map[string]bool{seeded.ObjectKey: false, seeded.ThumbKey: false}
	for _, k := range up.deleted {
		if k == own.ObjectKey || k == lookalike.ObjectKey {
			t.Errorf("deleted a key that isn't a seeded copy: %s", k)
		}
		if _, ok := wantGone[k]; ok {
			wantGone[k] = true
		}
	}
	for k, gone := range wantGone {
		if !gone {
			t.Errorf("%s was not deleted from R2", k)
		}
	}
}
