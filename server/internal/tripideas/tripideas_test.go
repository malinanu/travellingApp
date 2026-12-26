package tripideas

import (
	"math/rand/v2"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/taxonomy"
)

// seedDestinations reads the rows migration 141 seeds, so the rules are
// tested against the data production starts with.
func seedDestinations(t *testing.T) []domain.Destination {
	t.Helper()
	raw, err := os.ReadFile("../store/postgres/migrations/141_destinations.sql")
	if err != nil {
		t.Fatal(err)
	}
	str := `'((?:[^']|'')*)'`
	num := `(-?[0-9.]+)`
	row := regexp.MustCompile(`\(` + str + `, ` + str + `, ` + str + `, ` + num + `, ` + num + `, ` + num + `, ` +
		str + `, ` + str + `, ` + str + `,\s+` + str + `, ([0-9]+)\)`)
	list := func(s string) []string {
		s = strings.Trim(s, "{}")
		if s == "" {
			return []string{}
		}
		return strings.Split(s, ",")
	}
	f := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
	var out []domain.Destination
	for _, m := range row.FindAllStringSubmatch(string(raw), -1) {
		d := domain.Destination{
			ID: m[1], Name: strings.ReplaceAll(m[2], "''", "'"), Region: m[3],
			Lat: f(m[4]), Lng: f(m[5]), RadiusKm: f(m[6]),
			Tags: list(m[8]), AreaIDs: list(m[9]), Blurb: strings.ReplaceAll(m[10], "''", "'"), Active: true,
		}
		for _, s := range list(m[7]) {
			n, _ := strconv.Atoi(s)
			d.BestMonths = append(d.BestMonths, n)
		}
		d.Sort, _ = strconv.Atoi(m[11])
		out = append(out, d)
	}
	return out
}

func TestSeedIsValid(t *testing.T) {
	dests := seedDestinations(t)
	if len(dests) != 32 {
		t.Fatalf("parsed %d seeded destinations, want 32 (the app's bundled catalog)", len(dests))
	}
	known := func(id string) bool { _, ok := taxonomy.Area(id); return ok }
	seen := map[string]bool{}
	for _, d := range dests {
		if seen[d.ID] {
			t.Errorf("duplicate id %s", d.ID)
		}
		seen[d.ID] = true
		n := d
		n.Normalize()
		if msg := n.Validate(known); msg != "" {
			t.Errorf("%s: %s", d.ID, msg)
		}
		if len(d.Tags) == 0 || len(d.BestMonths) == 0 {
			t.Errorf("%s: needs tags and best months", d.ID)
		}
	}
	// Every template stop must be a seeded destination.
	for _, tpl := range templates {
		for _, s := range tpl.stops {
			if !seen[s.id] {
				t.Errorf("template %s names unknown destination %s", tpl.key, s.id)
			}
		}
	}
	// The locals engine's areas around Colombo all map to a destination.
	mapped := map[string]bool{}
	for _, d := range dests {
		for _, a := range d.AreaIDs {
			mapped[a] = true
		}
	}
	for i := 1; i <= 15; i++ {
		id := "area_colombo_" + strconv.Itoa(100 + i)[1:]
		if !mapped[id] {
			t.Errorf("%s is not mapped to a destination", id)
		}
	}
}

func ids(r Route) []string {
	out := make([]string, len(r.Stops))
	for i, s := range r.Stops {
		out[i] = s.DestinationID
	}
	return out
}

func totalNights(r Route) int {
	n := 0
	for _, s := range r.Stops {
		n += s.Nights
	}
	return n
}

func byID(dests []domain.Destination) map[string]domain.Destination {
	m := map[string]domain.Destination{}
	for _, d := range dests {
		m[d.ID] = d
	}
	return m
}

func TestMarchTwoWeeksLeadsWithTheClassicRoute(t *testing.T) {
	dests := seedDestinations(t)
	routes := Suggest(dests, Request{Days: 14, Month: 3})
	if len(routes) == 0 || len(routes) > MaxRoutes {
		t.Fatalf("got %d routes", len(routes))
	}
	if routes[0].Title != "Culture triangle, tea country and the south coast" {
		t.Errorf("first route = %q, want the classic route", routes[0].Title)
	}
	m := byID(dests)
	for _, r := range routes {
		if totalNights(r) != 13 {
			t.Errorf("%s: %d nights, want 13", r.Title, totalNights(r))
		}
		inSeason := 0
		for _, s := range r.Stops {
			if m[s.DestinationID].InSeason(3) {
				inSeason++
			}
			if s.Nights < 2 {
				t.Errorf("%s: %s has %d nights, want at least 2", r.Title, s.DestinationID, s.Nights)
			}
		}
		if inSeason*2 < len(r.Stops) {
			t.Errorf("%s: only %d of %d stops in season in March", r.Title, inSeason, len(r.Stops))
		}
		if r.Why == "" || !strings.Contains(r.Why, "March") {
			t.Errorf("%s: why = %q", r.Title, r.Why)
		}
	}
}

func TestJulyBeachesGoEast(t *testing.T) {
	dests := seedDestinations(t)
	routes := Suggest(dests, Request{Days: 10, Month: 7, Interests: []string{"int_beaches"}})
	if len(routes) == 0 {
		t.Fatal("no routes")
	}
	east := map[string]bool{"trincomalee": true, "pasikuda": true, "arugam-bay": true, "batticaloa": true}
	hasEast := false
	for _, id := range ids(routes[0]) {
		if east[id] {
			hasEast = true
		}
		if id == "mirissa" || id == "unawatuna" || id == "bentota" {
			t.Errorf("first July beach route includes south/west beach %s: %v", id, ids(routes[0]))
		}
	}
	if !hasEast {
		t.Errorf("first July beach route has no east-coast stop: %v", ids(routes[0]))
	}
	for _, r := range routes {
		if r.Title == "South coast beaches" {
			t.Errorf("south coast beaches suggested for July")
		}
	}
}

func TestInterestsShapeTheRoutes(t *testing.T) {
	dests := seedDestinations(t)
	routes := Suggest(dests, Request{Days: 8, Month: 1, Interests: []string{"int_surfing"}})
	if len(routes) == 0 || routes[0].Title != "South coast surf" {
		t.Fatalf("January surf: first route = %+v", routes)
	}
	if !strings.Contains(routes[0].Why, "surfing") {
		t.Errorf("why doesn't mention surfing: %q", routes[0].Why)
	}
	// Plain tags work as interests too.
	routes = Suggest(dests, Request{Days: 6, Month: 2, Interests: []string{"wildlife"}})
	if len(routes) == 0 {
		t.Fatal("no routes for wildlife")
	}
	m := byID(dests)
	found := false
	for _, id := range ids(routes[0]) {
		for _, tag := range m[id].Tags {
			if tag == "wildlife" {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("first wildlife route has no wildlife stop: %v", ids(routes[0]))
	}
}

func TestDeterministic(t *testing.T) {
	dests := seedDestinations(t)
	req := Request{Days: 12, Month: 8, Interests: []string{"int_heritage_temples", "int_hiking"}, Party: "couple"}
	want := Suggest(dests, req)
	for i := 0; i < 20; i++ {
		shuffled := append([]domain.Destination(nil), dests...)
		rand.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		if got := Suggest(shuffled, req); !reflect.DeepEqual(got, want) {
			t.Fatalf("run %d differs:\n got %+v\nwant %+v", i, got, want)
		}
	}
}

func TestRoutesAreDistinctAndCapped(t *testing.T) {
	dests := seedDestinations(t)
	for _, days := range []int{1, 2, 3, 5, 7, 21, 60, 90} {
		for month := 0; month <= 12; month++ {
			routes := Suggest(dests, Request{Days: days, Month: month})
			if len(routes) == 0 || len(routes) > MaxRoutes {
				t.Fatalf("days=%d month=%d: %d routes", days, month, len(routes))
			}
			seen := map[string]bool{}
			for _, r := range routes {
				sig := strings.Join(ids(r), ",")
				if seen[sig] {
					t.Errorf("days=%d month=%d: duplicate route %s", days, month, sig)
				}
				seen[sig] = true
				if totalNights(r) != Nights(days) {
					t.Errorf("days=%d: route has %d nights, want %d", days, totalNights(r), Nights(days))
				}
			}
		}
	}
}

func TestShortTripIsOneStop(t *testing.T) {
	routes := Suggest(seedDestinations(t), Request{Days: 2, Month: 3})
	for _, r := range routes {
		if len(r.Stops) != 1 || r.Stops[0].Nights != 1 {
			t.Errorf("2-day trip: %+v", r)
		}
	}
}

func TestStartDestinationComesFirst(t *testing.T) {
	dests := seedDestinations(t)
	routes := Suggest(dests, Request{Days: 14, Month: 2, StartDestinationID: "galle"})
	if len(routes) == 0 {
		t.Fatal("no routes")
	}
	for _, r := range routes {
		if r.Stops[0].DestinationID != "galle" {
			t.Errorf("%s starts at %s, want galle", r.Title, r.Stops[0].DestinationID)
		}
	}
	// The classic route is travelled backwards from Galle: Kandy comes
	// after Ella.
	for _, r := range routes {
		if r.Title != "Culture triangle, tea country and the south coast" {
			continue
		}
		pos := map[string]int{}
		for i, id := range ids(r) {
			pos[id] = i
		}
		if ki, ok := pos["kandy"]; ok {
			if ei, ok := pos["ella"]; ok && ki < ei {
				t.Errorf("classic from Galle not reversed: %v", ids(r))
			}
		}
	}
	// From the middle of a route: on along it first, then back past the
	// start to the rest, nearest first.
	for _, r := range routes {
		if r.Title == "South coast beaches" {
			want := []string{"galle", "unawatuna", "mirissa", "tangalle", "hikkaduwa", "bentota"}
			if !reflect.DeepEqual(ids(r), want) {
				t.Errorf("south coast from Galle = %v, want %v", ids(r), want)
			}
		}
	}
	// A start that's on no route still opens every route.
	routes = Suggest(dests, Request{Days: 9, Month: 2, StartDestinationID: "kalpitiya"})
	for _, r := range routes {
		if r.Stops[0].DestinationID != "kalpitiya" {
			t.Errorf("%s starts at %s, want kalpitiya", r.Title, r.Stops[0].DestinationID)
		}
	}
}

func TestInactiveDestinationsAreSkipped(t *testing.T) {
	dests := seedDestinations(t)
	for i := range dests {
		if dests[i].ID == "sigiriya" {
			dests[i].Active = false
		}
	}
	for _, month := range []int{3, 7} {
		for _, r := range Suggest(dests, Request{Days: 14, Month: month}) {
			for _, id := range ids(r) {
				if id == "sigiriya" {
					t.Errorf("inactive sigiriya suggested in %s", r.Title)
				}
			}
		}
	}
	if got := Suggest(nil, Request{Days: 5, Month: 3}); got == nil || len(got) != 0 {
		t.Errorf("no destinations: got %#v, want empty slice", got)
	}
}

func TestStopCountAndSplit(t *testing.T) {
	cases := map[int]int{1: 1, 2: 1, 3: 1, 4: 2, 5: 2, 6: 3, 7: 3, 13: 6}
	for nights, want := range cases {
		if got := StopCount(nights); got != want {
			t.Errorf("StopCount(%d) = %d, want %d", nights, got, want)
		}
	}
	if got := SplitNights(7, []float64{1, 3, 2}); !reflect.DeepEqual(got, []int{2, 3, 2}) {
		t.Errorf("SplitNights(7) = %v", got)
	}
	if got := SplitNights(8, []float64{1, 3, 2}); !reflect.DeepEqual(got, []int{2, 3, 3}) {
		t.Errorf("SplitNights(8) = %v", got)
	}
	if got := SplitNights(6, []float64{1, 1, 1}); !reflect.DeepEqual(got, []int{2, 2, 2}) {
		t.Errorf("SplitNights(6) = %v", got)
	}
	if Nights(1) != 1 || Nights(7) != 6 {
		t.Errorf("Nights: %d %d", Nights(1), Nights(7))
	}
}
