package domain

import "time"

// Time blocks (tb_*) from the Matching & Onboarding spec, section 3. The
// IDs are fixed and shared by onboarding, matching and analytics; labels
// and hours live here, not in screens. All times are Sri Lanka time.
const (
	TimeBlockEarly     = "tb_early"
	TimeBlockMorning   = "tb_morning"
	TimeBlockMidday    = "tb_midday"
	TimeBlockAfternoon = "tb_afternoon"
	TimeBlockSunset    = "tb_sunset"
	TimeBlockEvening   = "tb_evening"
	TimeBlockLate      = "tb_late"
)

// TimeBlockDef is one time block: its ID, label and Colombo start and end
// (minutes after midnight; End may be past midnight for tb_late).
type TimeBlockDef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Hours string `json:"hours"`
	Start int    `json:"-"`
	End   int    `json:"-"`
}

// TimeBlocks lists the blocks in day order, early morning first.
var TimeBlocks = []TimeBlockDef{
	{ID: TimeBlockEarly, Label: "Early morning", Hours: "05:00–08:00", Start: 5 * 60, End: 8 * 60},
	{ID: TimeBlockMorning, Label: "Morning", Hours: "08:00–11:30", Start: 8 * 60, End: 11*60 + 30},
	{ID: TimeBlockMidday, Label: "Midday", Hours: "11:30–14:30", Start: 11*60 + 30, End: 14*60 + 30},
	{ID: TimeBlockAfternoon, Label: "Afternoon", Hours: "14:30–17:00", Start: 14*60 + 30, End: 17 * 60},
	{ID: TimeBlockSunset, Label: "Sunset", Hours: "17:00–19:00", Start: 17 * 60, End: 19 * 60},
	{ID: TimeBlockEvening, Label: "Evening", Hours: "19:00–22:30", Start: 19 * 60, End: 22*60 + 30},
	// 22:30–03:00; the spec also puts 03:00–05:00 in tb_late.
	{ID: TimeBlockLate, Label: "Late night", Hours: "22:30–03:00", Start: 22*60 + 30, End: 27 * 60},
}

// TimeBlockForMinute returns the block for a minute of the Colombo day
// (0–1439). Everything outside 05:00–22:30 is tb_late, as the spec says.
func TimeBlockForMinute(minute int) string {
	minute = ((minute % 1440) + 1440) % 1440
	for _, b := range TimeBlocks[:len(TimeBlocks)-1] {
		if minute >= b.Start && minute < b.End {
			return b.ID
		}
	}
	return TimeBlockLate
}

// TimeBlockAt returns the block that t falls in, in Sri Lanka time.
func TimeBlockAt(t time.Time) string {
	l := t.In(ColomboTZ)
	return TimeBlockForMinute(l.Hour()*60 + l.Minute())
}
