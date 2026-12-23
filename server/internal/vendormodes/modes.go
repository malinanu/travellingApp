// Package vendormodes holds the rules for vendor modes (Matching &
// Onboarding Spec, section 6 "V3 Modes" to "V7", and "Rules that keep the
// tags honest"): what a mode may contain, that a vendor's modes never
// overlap, which occasions fit a mode's hours, and whether a mode is on at
// a given moment. It has no database or HTTP code, so the matching engine
// can call ModeActiveAt / ActiveMode directly.
package vendormodes

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spotto/server/internal/domain"
	"github.com/spotto/server/internal/taxonomy"
)

// Limits from the spec.
const (
	MaxModes       = 3  // 1 to 3 modes per vendor
	MaxOccasions   = 3  // ranked, best first
	MaxCompany     = 3  // who it is great for
	MaxVibeTags    = 3  // vibe words
	MaxCuisines    = 3  // place level
	MaxNameRunes   = 40 // e.g. "Café", "Bar"
	SliderMin      = 1
	SliderMax      = 5
	SliderDefault  = 3
	minutesPerDay  = 24 * 60
	minutesPerWeek = 7 * minutesPerDay
)

// Weekdays are the day keys a mode stores, Monday first.
var Weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// ErrOverlap is the message when two modes share time on the same day.
const ErrOverlap = "Two modes can't overlap on the same day."

// ValidationError is a rule a vendor broke; Error is shown to them as is.
type ValidationError struct {
	Field string `json:"field,omitempty"`
	Msg   string `json:"error"`
}

func (e *ValidationError) Error() string { return e.Msg }

func invalid(field, format string, args ...any) error {
	return &ValidationError{Field: field, Msg: fmt.Sprintf(format, args...)}
}

// Input is a mode as a vendor or staff sends it. Zero sliders mean
// "not set" and become the middle value, 3.
type Input struct {
	Name              string   `json:"name"`
	Days              []string `json:"days"`
	Start             string   `json:"start"`
	End               string   `json:"end"`
	Occasions         []string `json:"occasions"`
	Company           []string `json:"company"`
	Energy            int      `json:"energy"`
	Style             int      `json:"style"`
	Crowd             int      `json:"crowd"`
	VibeTags          []string `json:"vibeTags"`
	ModeFacts         []string `json:"modeFacts"`
	SpendPerPersonLKR int      `json:"spendPerPersonLkr"`
}

// Normalize checks one mode on its own and returns it cleaned: unknown or
// wrong-kind IDs dropped (taxonomy.FilterKnown), days in Monday-first
// order, budget tier derived from spend. A mode may be saved half done
// (no occasions or spend yet, so a vendor can save and continue later);
// Missing says what still has to be filled before it can be submitted.
// It does not look at the vendor's other modes; see CheckSet.
func Normalize(in Input) (domain.VendorMode, error) {
	var m domain.VendorMode
	m.Name = strings.Join(strings.Fields(in.Name), " ")
	if m.Name == "" {
		return m, invalid("name", "Give this mode a name, like Café or Bar.")
	}
	if utf8.RuneCountInString(m.Name) > MaxNameRunes {
		return m, invalid("name", "Keep the mode name to %d characters or fewer.", MaxNameRunes)
	}

	days, err := normalizeDays(in.Days)
	if err != nil {
		return m, err
	}
	m.Days = days

	start, err1 := ParseClock(in.Start)
	end, err2 := ParseClock(in.End)
	if err1 != nil {
		return m, invalid("start", "Pick a start time (HH:MM).")
	}
	if err2 != nil {
		return m, invalid("end", "Pick an end time (HH:MM).")
	}
	if start == end {
		return m, invalid("end", "A mode can't start and end at the same time.")
	}
	m.Start, m.End = FormatClock(start), FormatClock(end)

	m.Occasions = onlyKind(in.Occasions, taxonomy.KindOccasion)
	if len(m.Occasions) > MaxOccasions {
		return m, invalid("occasions", "Pick up to %d occasions, best one first.", MaxOccasions)
	}
	if err := checkOccasionsFit(m.Occasions, start, end); err != nil {
		return m, err
	}

	m.Company = onlyKind(in.Company, taxonomy.KindCompany)
	if len(m.Company) > MaxCompany {
		return m, invalid("company", "Pick up to %d types of company.", MaxCompany)
	}

	for _, s := range []struct {
		field string
		in    int
		out   *int
	}{{"energy", in.Energy, &m.Energy}, {"style", in.Style, &m.Style}, {"crowd", in.Crowd, &m.Crowd}} {
		v := s.in
		if v == 0 {
			v = SliderDefault
		}
		if v < SliderMin || v > SliderMax {
			return m, invalid(s.field, "Vibe sliders go from %d to %d.", SliderMin, SliderMax)
		}
		*s.out = v
	}

	m.VibeTags = onlyKind(in.VibeTags, taxonomy.KindVibe)
	if len(m.VibeTags) > MaxVibeTags {
		return m, invalid("vibeTags", "Pick up to %d words.", MaxVibeTags)
	}

	m.ModeFacts = modeFacts(in.ModeFacts)

	if in.SpendPerPersonLKR < 0 {
		return m, invalid("spendPerPersonLkr", "Spend per person can't be negative.")
	}
	m.SpendPerPersonLKR = in.SpendPerPersonLKR
	if m.SpendPerPersonLKR > 0 {
		m.BudgetTier = taxonomy.BudgetTierForSpend(m.SpendPerPersonLKR)
	}
	return m, nil
}

// Missing lists what a saved mode still needs before the vendor can submit
// it: at least one occasion, at least one type of company and a spend per
// person. Empty means the mode is complete and can be matched.
func Missing(m domain.VendorMode) []string {
	var out []string
	if len(m.Occasions) == 0 {
		out = append(out, "occasions")
	}
	if len(m.Company) == 0 {
		out = append(out, "company")
	}
	if m.SpendPerPersonLKR <= 0 {
		out = append(out, "spendPerPersonLkr")
	}
	return out
}

// Complete reports whether a mode has everything matching needs.
func Complete(m domain.VendorMode) bool { return len(Missing(m)) == 0 }

// CheckSet checks a vendor's modes together: at most MaxModes, and no two
// share time on the same day. A mode that runs past midnight also holds
// the early hours of the next day, so a Friday 18:00–02:00 mode clashes
// with a Saturday 01:00–10:00 one.
func CheckSet(modes []domain.VendorMode) error {
	if len(modes) > MaxModes {
		return invalid("modes", "A place can have up to %d modes.", MaxModes)
	}
	for i := 0; i < len(modes); i++ {
		for j := i + 1; j < len(modes); j++ {
			if Overlap(modes[i], modes[j]) {
				return invalid("modes", "%s", ErrOverlap)
			}
		}
	}
	return nil
}

// CheckSubmit is the V10 check before "Submit for review": 1 to 3 modes,
// none overlapping, each complete.
func CheckSubmit(modes []domain.VendorMode) error {
	if len(modes) == 0 {
		return invalid("modes", "Add at least one mode before you submit.")
	}
	if err := CheckSet(modes); err != nil {
		return err
	}
	for _, m := range modes {
		if miss := Missing(m); len(miss) > 0 {
			return invalid("modes", "%s still needs %s.", m.Name, missingWords(miss))
		}
	}
	return nil
}

func missingWords(miss []string) string {
	words := map[string]string{
		"occasions":         "what guests come for",
		"company":           "who it's great for",
		"spendPerPersonLkr": "a spend per person",
	}
	parts := make([]string, len(miss))
	for i, k := range miss {
		parts[i] = words[k]
	}
	switch len(parts) {
	case 1:
		return parts[0]
	case 2:
		return parts[0] + " and " + parts[1]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// Overlap reports whether two modes share any minute of the week.
func Overlap(a, b domain.VendorMode) bool {
	wa, wb := weekWindows(a), weekWindows(b)
	for _, x := range wa {
		for _, y := range wb {
			if intersects(x, y) {
				return true
			}
		}
	}
	return false
}

type window struct{ start, end int } // minutes from Monday 00:00, end exclusive, may pass minutesPerWeek

func weekWindows(m domain.VendorMode) []window {
	start, err1 := ParseClock(m.Start)
	end, err2 := ParseClock(m.End)
	if err1 != nil || err2 != nil {
		return nil
	}
	length := end - start
	if length <= 0 {
		length += minutesPerDay
	}
	var out []window
	for _, d := range m.Days {
		i := dayIndex(d)
		if i < 0 {
			continue
		}
		s := i*minutesPerDay + start
		out = append(out, window{s, s + length})
	}
	return out
}

// intersects compares two windows on the circular week (Sunday night runs
// into Monday morning).
func intersects(a, b window) bool {
	for _, shift := range []int{-minutesPerWeek, 0, minutesPerWeek} {
		if a.start < b.end+shift && b.start+shift < a.end {
			return true
		}
	}
	return false
}

// ModeActiveAt reports whether the mode is on at t (read in Sri Lanka
// time). A window belongs to the day it starts: a Monday 20:00–02:00 mode
// is on Monday 23:30 and Tuesday 01:00, not Tuesday 03:00, and not on
// Monday 01:00 unless Sunday is also one of its days.
func ModeActiveAt(m domain.VendorMode, t time.Time) bool {
	start, err1 := ParseClock(m.Start)
	end, err2 := ParseClock(m.End)
	if err1 != nil || err2 != nil || start == end {
		return false
	}
	lt := t.In(taxonomy.Colombo())
	minute := lt.Hour()*60 + lt.Minute()
	today := dayKey(lt.Weekday())
	yesterday := dayKey((lt.Weekday() + 6) % 7)
	if start < end {
		return hasDay(m.Days, today) && minute >= start && minute < end
	}
	// Runs past midnight.
	if hasDay(m.Days, today) && minute >= start {
		return true
	}
	return hasDay(m.Days, yesterday) && minute < end
}

// ActiveMode returns the vendor's mode that is on at t. Modes never
// overlap, so there is at most one. Half-done modes (see Complete) are
// skipped, so a vendor who hasn't finished setting up is never matched on
// a mode with no occasions.
func ActiveMode(modes []domain.VendorMode, t time.Time) (domain.VendorMode, bool) {
	for _, m := range modes {
		if Complete(m) && ModeActiveAt(m, t) {
			return m, true
		}
	}
	return domain.VendorMode{}, false
}

// StartDay returns the weekday key whose window holds t, for a mode that
// is on at t: the spec keeps day_type "as at the start of the mode", so a
// Friday 18:00–02:00 mode still counts as Friday at 01:00 Saturday.
func StartDay(m domain.VendorMode, t time.Time) (string, bool) {
	if !ModeActiveAt(m, t) {
		return "", false
	}
	lt := t.In(taxonomy.Colombo())
	start, _ := ParseClock(m.Start)
	end, _ := ParseClock(m.End)
	today := dayKey(lt.Weekday())
	if start > end && !(hasDay(m.Days, today) && lt.Hour()*60+lt.Minute() >= start) {
		return dayKey((lt.Weekday() + 6) % 7), true
	}
	return today, true
}

// TimeBlocksIn lists the taxonomy time blocks (tb_*) a window from start
// to end touches, in day order from start. The spec only lets a vendor
// pick occasions allowed in these blocks (V4).
func TimeBlocksIn(start, end int) []string {
	length := end - start
	if length <= 0 {
		length += minutesPerDay
	}
	seen := map[string]bool{}
	var out []string
	base := time.Date(2026, 1, 5, 0, 0, 0, 0, taxonomy.Colombo()) // any day: blocks don't depend on it
	for i := 0; i < length; i++ {
		m := (start + i) % minutesPerDay
		b := taxonomy.TimeBlockAt(base.Add(time.Duration(m) * time.Minute))
		if !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	return out
}

// OccasionsAllowed lists the occasions a mode from start to end may pick,
// in taxonomy order.
func OccasionsAllowed(start, end int) []string {
	blocks := map[string]bool{}
	for _, b := range TimeBlocksIn(start, end) {
		blocks[b] = true
	}
	var out []string
	for _, o := range taxonomy.Get().Occasions {
		if occasionFits(o, blocks) {
			out = append(out, o.ID)
		}
	}
	return out
}

func occasionFits(o taxonomy.Occasion, blocks map[string]bool) bool {
	for _, b := range o.AllowedTimeBlocks {
		if blocks[b] {
			return true
		}
	}
	return false
}

func checkOccasionsFit(occasions []string, start, end int) error {
	if len(occasions) == 0 {
		return nil
	}
	blocks := map[string]bool{}
	for _, b := range TimeBlocksIn(start, end) {
		blocks[b] = true
	}
	for _, id := range occasions {
		o, _ := taxonomy.OccasionByID(id)
		if !occasionFits(o, blocks) {
			return invalid("occasions", "%s doesn't fit %s–%s. Pick occasions for the hours this mode runs.",
				taxonomy.Label(id), FormatClock(start), FormatClock(end))
		}
	}
	return nil
}

// DayHours is one weekday of the vendor's opening hours.
type DayHours struct {
	Open, Close string // "HH:MM"; Close <= Open runs past midnight
	Closed      bool
}

// HoursWarnings lists the days on which a mode runs while the place is
// closed, going by its opening hours (keyed "mon".."sun"). The spec wants
// modes inside opening hours; this is a warning, not an error, because
// opening hours can be one range a day while a "same all day" mode covers
// the widest one. Days with no hours on file are not checked.
func HoursWarnings(m domain.VendorMode, hours map[string]DayHours) []string {
	start, err1 := ParseClock(m.Start)
	end, err2 := ParseClock(m.End)
	if err1 != nil || err2 != nil || len(hours) == 0 {
		return nil
	}
	var out []string
	for _, d := range m.Days {
		h, ok := hours[d]
		if !ok {
			continue
		}
		label := DayLabel(d)
		if h.Closed {
			out = append(out, fmt.Sprintf("%s runs on %s, but you're closed that day.", m.Name, label))
			continue
		}
		open, e1 := ParseClock(h.Open)
		closeAt, e2 := ParseClock(h.Close)
		if e1 != nil || e2 != nil {
			continue
		}
		if !within(start, end, open, closeAt) {
			out = append(out, fmt.Sprintf("%s runs %s–%s on %s, outside your opening hours (%s–%s).",
				m.Name, m.Start, m.End, label, h.Open, h.Close))
		}
	}
	return out
}

func within(start, end, open, closeAt int) bool {
	mEnd := end
	if mEnd <= start {
		mEnd += minutesPerDay
	}
	hEnd := closeAt
	if hEnd <= open {
		hEnd += minutesPerDay
	}
	return start >= open && mEnd <= hEnd
}

// ParseClock reads "HH:MM" (or "HH:MM:SS" from Postgres) as minutes after
// midnight.
func ParseClock(s string) (int, error) {
	s = strings.TrimSpace(s)
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	h, err1 := strconv.Atoi(parts[0])
	mm, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || mm < 0 || mm > 59 || len(parts[1]) != 2 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	return h*60 + mm, nil
}

// FormatClock writes minutes after midnight as "HH:MM".
func FormatClock(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// DayLabel is a short English day name for messages ("Mon").
func DayLabel(key string) string {
	if key == "" {
		return key
	}
	return strings.ToUpper(key[:1]) + key[1:]
}

func normalizeDays(in []string) ([]string, error) {
	set := map[string]bool{}
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		if len(d) > 3 {
			d = d[:3] // accept "monday"
		}
		if dayIndex(d) < 0 {
			return nil, invalid("days", "Unknown day %q.", d)
		}
		set[d] = true
	}
	if len(set) == 0 {
		return nil, invalid("days", "Pick at least one day for this mode.")
	}
	out := make([]string, 0, len(set))
	for _, d := range Weekdays {
		if set[d] {
			out = append(out, d)
		}
	}
	return out, nil
}

func dayIndex(d string) int {
	for i, w := range Weekdays {
		if w == d {
			return i
		}
	}
	return -1
}

// dayKey maps time.Weekday (Sunday = 0) to "mon".."sun".
func dayKey(wd time.Weekday) string { return Weekdays[(int(wd)+6)%7] }

func hasDay(days []string, d string) bool {
	for _, x := range days {
		if x == d {
			return true
		}
	}
	return false
}

func onlyKind(ids []string, kind string) []string {
	out := []string{}
	for _, id := range taxonomy.FilterKnown(ids) {
		if taxonomy.Kind(id) == kind {
			out = append(out, id)
		}
	}
	return out
}

// modeFacts keeps feat_* IDs whose level is "mode" and that a vendor ticks
// (not the automatic happy-hour fact, which deals set).
func modeFacts(ids []string) []string {
	return factsAt(ids, taxonomy.LevelMode)
}

func factsAt(ids []string, level string) []string {
	auto := map[string]bool{}
	for _, f := range taxonomy.Get().Facts {
		if f.Auto {
			auto[f.ID] = true
		}
	}
	out := []string{}
	for _, id := range onlyKind(ids, taxonomy.KindFact) {
		if taxonomy.FactLevel(id) == level && !auto[id] {
			out = append(out, id)
		}
	}
	return out
}

// NormalizePlaceFacts cleans the place-level part of V6/V7 and the
// values: place-level feat_* only, up to 3 cuisines, known diet_* and
// val_* IDs.
func NormalizePlaceFacts(in domain.VendorPlaceFacts) (domain.VendorPlaceFacts, error) {
	out := domain.VendorPlaceFacts{
		Facts:          factsAt(in.Facts, taxonomy.LevelPlace),
		Cuisines:       onlyKind(in.Cuisines, taxonomy.KindCuisine),
		DietaryOptions: onlyKind(in.DietaryOptions, taxonomy.KindDietary),
		Values:         onlyKind(in.Values, taxonomy.KindValue),
	}
	if len(out.Cuisines) > MaxCuisines {
		return out, invalid("cuisines", "Pick up to %d cuisines.", MaxCuisines)
	}
	return out, nil
}
