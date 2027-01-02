package matching

import (
	"slices"
	"time"

	"github.com/spotto/server/internal/holidays"
	"github.com/spotto/server/internal/taxonomy"
)

// Day types (spec section 7, step 1).
const (
	DayWeekday = "weekday"
	DayWeekend = "weekend"
)

// PredictedCount is how many occasion chips the moment bar shows.
const PredictedCount = 4

// rulesTable is step 2: the base occasions per time block, weekday and
// weekend, in order.
var rulesTable = map[string]map[string][]string{
	"tb_early": {
		DayWeekday: {"occ_coffee", "occ_breakfast", "occ_activity", "occ_work_cafe"},
		DayWeekend: {"occ_activity", "occ_coffee", "occ_breakfast", "occ_brunch"},
	},
	"tb_morning": {
		DayWeekday: {"occ_coffee", "occ_work_cafe", "occ_breakfast", "occ_brunch"},
		DayWeekend: {"occ_brunch", "occ_breakfast", "occ_coffee", "occ_activity"},
	},
	"tb_midday": {
		DayWeekday: {"occ_lunch_quick", "occ_work_cafe", "occ_lunch_long", "occ_coffee"},
		DayWeekend: {"occ_lunch_long", "occ_brunch", "occ_family_meal", "occ_lunch_quick"},
	},
	"tb_afternoon": {
		DayWeekday: {"occ_coffee", "occ_work_cafe", "occ_dessert", "occ_hangout"},
		DayWeekend: {"occ_hangout", "occ_activity", "occ_coffee", "occ_dessert"},
	},
	"tb_sunset": {
		DayWeekday: {"occ_after_work", "occ_sunset", "occ_coffee", "occ_hangout"},
		DayWeekend: {"occ_sunset", "occ_drinks", "occ_hangout", "occ_date_night"},
	},
	"tb_evening": {
		DayWeekday: {"occ_dinner", "occ_date_night", "occ_drinks", "occ_family_meal"},
		DayWeekend: {"occ_dinner", "occ_date_night", "occ_group_dinner", "occ_live_music"},
	},
	"tb_late": {
		DayWeekday: {"occ_late_bite", "occ_drinks", "occ_dessert", "occ_live_music"},
		DayWeekend: {"occ_party", "occ_live_music", "occ_late_bite", "occ_drinks"},
	},
}

// alcoholOccasions are dropped for alcohol = no (step 4) and on Poya days
// (step 5).
var alcoholOccasions = []string{"occ_drinks", "occ_after_work", "occ_party"}

// IsAlcoholOccasion reports whether id is one of the occasions built around
// alcohol (drinks, after work, party).
func IsAlcoholOccasion(id string) bool { return slices.Contains(alcoholOccasions, id) }

// DayType is weekday or weekend for t: weekend runs from Friday 17:00 to
// Sunday 17:00, and every public holiday (Poya days included) is weekend.
func DayType(t time.Time) string {
	lt := t.In(taxonomy.Colombo())
	m := lt.Hour()*60 + lt.Minute()
	switch {
	case holidays.IsSriLankaPublicHoliday(lt):
		return DayWeekend
	case lt.Weekday() == time.Friday && m >= 17*60,
		lt.Weekday() == time.Saturday,
		lt.Weekday() == time.Sunday && m < 17*60:
		return DayWeekend
	}
	return DayWeekday
}

// PredictInput is what moment prediction reads.
type PredictInput struct {
	TimeBlock string
	DayType   string
	Company   string
	// Affinity is the user's effective tag affinity (onboarding plus
	// learned plus this session's boosts).
	Affinity map[string]float64
	Alcohol  string // yes | sometimes | no
	Poya     bool
	Rain     bool
}

// Predict returns the predicted occasions for the moment, best first
// (spec section 7, steps 2 to 5; step 6, personal learning, is switched on
// after launch). Steps that remove an occasion fill the list back up to 4
// from the same time block row: the day type's own list first, then the
// other day type's, in order, skipping anything removed. A row can run
// out (family with kids late at night), so the list may be shorter than 4.
func Predict(in PredictInput) []string {
	row := rulesTable[in.TimeBlock]
	if row == nil {
		row = rulesTable[taxonomy.Get().TimeBlockFallback]
	}
	other := DayWeekend
	if in.DayType == DayWeekend {
		other = DayWeekday
	}
	pool := append(slices.Clone(row[in.DayType]), row[other]...)
	removed := map[string]bool{}
	list := slices.Clone(row[in.DayType])
	if len(list) == 0 {
		list = slices.Clone(row[DayWeekday])
	}

	remove := func(ids ...string) {
		for _, id := range ids {
			removed[id] = true
		}
		list = slices.DeleteFunc(list, func(o string) bool { return removed[o] })
	}
	fill := func() {
		for _, o := range pool {
			if len(list) >= PredictedCount {
				break
			}
			if !removed[o] && !slices.Contains(list, o) {
				list = append(list, o)
			}
		}
	}
	moveTo := func(id string, pos int) { // pos is 0-based
		if removed[id] {
			return
		}
		list = slices.DeleteFunc(list, func(o string) bool { return o == id })
		if pos > len(list) {
			pos = len(list)
		}
		list = slices.Insert(list, pos, id)
		if len(list) > PredictedCount {
			list = list[:PredictedCount]
		}
	}
	tb := in.TimeBlock

	// Step 3: company.
	switch in.Company {
	case "comp_family_kids":
		remove("occ_party", "occ_drinks", "occ_after_work", "occ_live_music", "occ_late_bite")
		if tb == "tb_midday" || tb == "tb_evening" {
			moveTo("occ_family_meal", 0)
		}
	case "comp_couple":
		if tb == "tb_sunset" || tb == "tb_evening" {
			moveTo("occ_date_night", 0)
		}
	case "comp_colleagues":
		switch tb {
		case "tb_midday":
			moveTo("occ_lunch_quick", 0)
		case "tb_sunset":
			moveTo("occ_after_work", 0)
		case "tb_evening":
			moveTo("occ_group_dinner", 0)
		}
	case "comp_solo":
		if (tb == "tb_morning" || tb == "tb_midday" || tb == "tb_afternoon") && in.Affinity["occ_work_cafe"] >= 0.5 {
			moveTo("occ_work_cafe", 0)
		}
	case "comp_friends", "comp_large_group":
		if tb == "tb_evening" {
			moveTo("occ_group_dinner", 1)
		}
	}
	fill()

	// Step 4: profile.
	if in.Alcohol == "no" {
		remove(alcoholOccasions...)
		fill()
	}
	for _, id := range slices.Clone(list) {
		if in.Affinity[id] < 0.8 {
			continue
		}
		if i := slices.Index(list, id); i > 0 {
			list[i-1], list[i] = list[i], list[i-1]
		}
	}

	// Step 5: day and weather.
	if in.Poya {
		remove(alcoholOccasions...)
		fill()
	}
	if in.Rain {
		for _, id := range []string{"occ_sunset", "occ_hangout"} {
			if slices.Contains(list, id) {
				moveTo(id, PredictedCount-1)
			}
		}
	}
	return list
}
