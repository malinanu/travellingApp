package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/spotto/server/internal/auth"
	"github.com/spotto/server/internal/config"
	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/gemini"
	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/store/postgres"
)

func TestParseVisitProposal(t *testing.T) {
	got, err := parseVisitProposal("Sure!\n```json\n" + `{"highlight": true, "bestTime": "Early", "visitMinutes": 120.0,
		"entryPriceLkr": 0, "occasions": ["occ_heritage", "occ_dinner", "occ_viewpoint", "occ_bogus"],
		"bestMonths": [2, 1, 13, 1.5, 2]}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	free := 0
	want := domain.PlaceVisit{Highlight: true, BestTime: "early", VisitMinutes: 120, EntryPriceLKR: &free,
		Occasions: []string{"occ_heritage", "occ_viewpoint"}, BestMonths: []int{1, 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parsed = %+v, want %+v", got, want)
	}
	// Unknown price and out-of-range values are dropped, not fatal.
	got, err = parseVisitProposal(`{"bestTime": "noon", "visitMinutes": -5, "entryPriceLkr": null, "occasions": [], "bestMonths": []}`)
	if err != nil || got.EntryPriceLKR != nil || got.BestTime != "" || got.VisitMinutes != 0 || !got.IsZero() {
		t.Errorf("lenient parse = %+v, %v", got, err)
	}
	for _, bad := range []string{"no json here", `{"highlight": "yes"`, `{"highlight": "yes"}`} {
		if _, err := parseVisitProposal(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestClampImportLimit(t *testing.T) {
	for in, want := range map[int]int{-1: 25, 0: 25, 1: 1, 50: 50, 100: 100, 101: 100, 5000: 100} {
		if got := clampImportLimit(in); got != want {
			t.Errorf("clamp(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestVisitProposalOccasions(t *testing.T) {
	got := visitProposalOccasions()
	for _, id := range []string{"occ_sightseeing", "occ_heritage", "occ_wellness", "occ_sunset"} {
		if !slices.Contains(got, id) {
			t.Errorf("%s missing from %v", id, got)
		}
	}
	if slices.Contains(got, "occ_dinner") || slices.Contains(got, "occ_activity") {
		t.Errorf("local occasions offered: %v", got)
	}
}

// fakeVisitChat answers every call with reply (or err), recording the
// prompts it saw.
type fakeVisitChat struct {
	mu      sync.Mutex
	reply   string
	err     error
	prompts []string
}

func (f *fakeVisitChat) Complete(_ context.Context, msgs []gemini.Message, _ []gemini.Tool) (*gemini.Message, *gemini.Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, msgs[len(msgs)-1].Content)
	if f.err != nil {
		return nil, nil, f.err
	}
	return &gemini.Message{Role: "assistant", Content: f.reply}, nil, nil
}

// The import queues proposals without touching the places; approving one
// writes it into the place's data, rejecting one leaves the place alone,
// and neither place is asked about again.
func TestAttractionImportReviewFlow(t *testing.T) {
	store := connectTestStore(t)
	t.Cleanup(store.Close)
	ctx := context.Background()
	purge := func() {
		store.Pool.Exec(ctx, `DELETE FROM place_visit_proposals WHERE place_id LIKE 'plc_aitest_%'`)
		store.Pool.Exec(ctx, `DELETE FROM places WHERE id LIKE 'plc_aitest_%'`)
	}
	purge()
	t.Cleanup(purge)

	mk := func(id, cat, extra string) {
		t.Helper()
		data := fmt.Sprintf(`{"categoryId":%q,"lat":7.29,"lng":80.64,"town":"Kandy","blurb":"x"%s}`, cat, extra)
		if err := store.UpsertPlace(ctx, domain.Place{ID: id, Name: "Test " + id, Data: json.RawMessage(data)}); err != nil {
			t.Fatal(err)
		}
	}
	mk("plc_aitest_temple", "attractions", "")
	mk("plc_aitest_park", "parks", "")
	mk("plc_aitest_food", "restaurants", "")
	mk("plc_aitest_done", "museums", `,"visit":{"visitMinutes":30}`)

	ids := func() []string {
		t.Helper()
		cands, err := store.VisitImportCandidates(ctx, matching.VisitorCategories(), 100000)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range cands {
			if strings.HasPrefix(c.ID, "plc_aitest_") {
				out = append(out, c.ID)
			}
		}
		slices.Sort(out)
		return out
	}
	if got := ids(); !slices.Equal(got, []string{"plc_aitest_park", "plc_aitest_temple"}) {
		t.Fatalf("candidates = %v, want park and temple only", got)
	}
	cands, _ := store.VisitImportCandidates(ctx, matching.VisitorCategories(), 100000)
	var mine []postgres.VisitImportCandidate
	for _, c := range cands {
		if strings.HasPrefix(c.ID, "plc_aitest_") {
			mine = append(mine, c)
		}
	}

	s := New(store, auth.NewTokens("test"), config.Config{})
	chat := &fakeVisitChat{reply: `{"highlight":true,"bestTime":"morning","visitMinutes":90,"entryPriceLkr":2500,"occasions":["occ_heritage"],"bestMonths":[1,2]}`}
	s.chatCompleter = chat
	res, err := s.importVisitProposals(ctx, mine)
	if err != nil || res.Asked != 2 || res.Queued != 2 || res.Failed != 0 {
		t.Fatalf("import = %+v, %v", res, err)
	}
	if len(chat.prompts) != 2 || !strings.Contains(chat.prompts[0], `"town":"Kandy"`) {
		t.Errorf("prompts = %v", chat.prompts)
	}
	// Nothing is live yet, and neither place is asked about again.
	for _, id := range []string{"plc_aitest_temple", "plc_aitest_park"} {
		p, _ := store.AdminPlaceByID(ctx, id)
		if p.Visit != nil {
			t.Errorf("%s has visit details before review: %+v", id, p.Visit)
		}
	}
	if got := ids(); len(got) != 0 {
		t.Errorf("candidates with pending proposals = %v", got)
	}
	// A second import of the same places queues nothing new.
	if res, _ := s.importVisitProposals(ctx, mine); res.Queued != 0 {
		t.Errorf("re-import queued %d", res.Queued)
	}

	rows, _, err := store.PlaceVisitProposals(ctx, postgres.VisitProposalPending, 200, 0)
	if err != nil {
		t.Fatal(err)
	}
	byPlace := map[string]postgres.PlaceVisitProposal{}
	for _, r := range rows {
		byPlace[r.PlaceID] = r
	}
	temple, park := byPlace["plc_aitest_temple"], byPlace["plc_aitest_park"]
	if temple.ID == 0 || park.ID == 0 || temple.Proposal.VisitMinutes != 90 || temple.PlaceName != "Test plc_aitest_temple" {
		t.Fatalf("pending = %+v", byPlace)
	}

	placeIDs, err := store.ApprovePlaceVisitProposals(ctx, []int64{temple.ID}, "")
	if err != nil || !slices.Equal(placeIDs, []string{"plc_aitest_temple"}) {
		t.Fatalf("approve = %v, %v", placeIDs, err)
	}
	p, _ := store.AdminPlaceByID(ctx, "plc_aitest_temple")
	price := 2500
	want := domain.PlaceVisit{Highlight: true, BestTime: "morning", VisitMinutes: 90, EntryPriceLKR: &price,
		Occasions: []string{"occ_heritage"}, BestMonths: []int{1, 2}}
	if p.Visit == nil || !reflect.DeepEqual(*p.Visit, want) {
		t.Errorf("approved visit = %+v, want %+v", p.Visit, want)
	}
	// The rest of the place's data is kept.
	var data map[string]any
	_ = json.Unmarshal(p.Data, &data)
	if data["town"] != "Kandy" || data["categoryId"] != "attractions" {
		t.Errorf("data after approve = %v", data)
	}
	// Approving again does nothing.
	if again, _ := store.ApprovePlaceVisitProposals(ctx, []int64{temple.ID}, ""); len(again) != 0 {
		t.Errorf("second approve changed %v", again)
	}

	n, err := store.RejectPlaceVisitProposals(ctx, []int64{park.ID, temple.ID}, "")
	if err != nil || n != 1 {
		t.Fatalf("reject = %d, %v (want only the pending park)", n, err)
	}
	if p, _ := store.AdminPlaceByID(ctx, "plc_aitest_park"); p.Visit != nil {
		t.Errorf("rejected proposal reached the place: %+v", p.Visit)
	}
	if got := ids(); len(got) != 0 {
		t.Errorf("candidates after review = %v (rejected place asked again?)", got)
	}

	// Gemini failing on every place fails the run; a rate limit stops it
	// quietly.
	mk("plc_aitest_beach", "attractions", "")
	beach := []postgres.VisitImportCandidate{{ID: "plc_aitest_beach", Name: "Beach", CategoryID: "attractions"}}
	chat.err = errors.New("boom")
	if _, err := s.importVisitProposals(ctx, beach); err == nil {
		t.Error("all-failed run returned no error")
	}
	chat.err = fmt.Errorf("%w: chat", gemini.ErrRateLimited)
	if res, err := s.importVisitProposals(ctx, beach); err != nil || res.Failed != 1 {
		t.Errorf("rate-limited run = %+v, %v", res, err)
	}
}
