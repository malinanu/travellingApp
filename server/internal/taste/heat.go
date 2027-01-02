package taste

import (
	"math"
	"sort"
)

// Visit is one member's positive action at a place, for the heat maps.
type Visit struct {
	UserID  string
	PlaceID string
	Event   Event
}

// PlaceHeat is how much one traveller type loves one place: Score 0..1
// (1 for the type's favourite) and how many different members were there.
type PlaceHeat struct {
	PlaceID  string
	Score    float64
	Visitors int
}

// Heat builds each type's favourite places from its members' visits. Each
// visit counts its step (only positive ones: saves, directions, bookings,
// redeems, stays, "would go back"), one member's total at a place is
// capped at PerPersonCap, and a place is kept only once MinPlaceVisitors
// different members were there, so a heat map never shows where one or two
// people go. Scores are scaled so the type's top place is 1, and only the
// MaxPlacesPerType best are kept. typeOf maps user id -> type id.
func (c Config) Heat(visits []Visit, typeOf map[string]string) map[string][]PlaceHeat {
	c = c.WithDefaults()
	type key struct{ t, p string }
	perPerson := map[key]map[string]float64{}
	for _, v := range visits {
		t := typeOf[v.UserID]
		if t == "" || v.PlaceID == "" {
			continue
		}
		step := c.Step(v.Event)
		if step <= 0 {
			continue
		}
		k := key{t, v.PlaceID}
		if perPerson[k] == nil {
			perPerson[k] = map[string]float64{}
		}
		perPerson[k][v.UserID] = math.Min(c.PerPersonCap, perPerson[k][v.UserID]+step)
	}
	raw := map[string][]PlaceHeat{}
	for k, people := range perPerson {
		if len(people) < c.MinPlaceVisitors {
			continue
		}
		var sum float64
		for _, w := range people {
			sum += w
		}
		raw[k.t] = append(raw[k.t], PlaceHeat{PlaceID: k.p, Score: sum, Visitors: len(people)})
	}
	for t, ps := range raw {
		sort.Slice(ps, func(i, j int) bool {
			if ps[i].Score != ps[j].Score {
				return ps[i].Score > ps[j].Score
			}
			return ps[i].PlaceID < ps[j].PlaceID
		})
		if len(ps) > c.MaxPlacesPerType {
			ps = ps[:c.MaxPlacesPerType]
		}
		top := ps[0].Score
		for i := range ps {
			ps[i].Score = round4(ps[i].Score / top)
		}
		raw[t] = ps
	}
	return raw
}

// Points is what the traveller's taste and type add to a match, out of
// 100: TastePoints times the taste fit (0..1) and TypePoints times how
// much their type loves the place (0..1). Zero when switched off.
func (c Config) Points(fit, typeScore float64) float64 {
	if !c.Enabled {
		return 0
	}
	c = c.WithDefaults()
	return c.TastePoints*clamp01(fit) + c.TypePoints*clamp01(typeScore)
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return math.Max(0, math.Min(1, v))
}
