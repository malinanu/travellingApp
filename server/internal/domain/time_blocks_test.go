package domain

import (
	"testing"
	"time"
)

// The spec's blocks, boundaries included: a block starts at its first
// minute and ends just before the next one; 03:00–05:00 counts as tb_late.
func TestTimeBlockForMinute(t *testing.T) {
	cases := []struct {
		hhmm string
		want string
	}{
		{"05:00", TimeBlockEarly}, {"07:59", TimeBlockEarly},
		{"08:00", TimeBlockMorning}, {"11:29", TimeBlockMorning},
		{"11:30", TimeBlockMidday}, {"14:29", TimeBlockMidday},
		{"14:30", TimeBlockAfternoon}, {"16:59", TimeBlockAfternoon},
		{"17:00", TimeBlockSunset}, {"18:59", TimeBlockSunset},
		{"19:00", TimeBlockEvening}, {"22:29", TimeBlockEvening},
		{"22:30", TimeBlockLate}, {"23:59", TimeBlockLate},
		{"00:00", TimeBlockLate}, {"02:59", TimeBlockLate},
		{"03:00", TimeBlockLate}, {"04:59", TimeBlockLate},
	}
	for _, c := range cases {
		tm, err := time.Parse("15:04", c.hhmm)
		if err != nil {
			t.Fatal(err)
		}
		if got := TimeBlockForMinute(tm.Hour()*60 + tm.Minute()); got != c.want {
			t.Errorf("%s: got %s, want %s", c.hhmm, got, c.want)
		}
	}
	if got := TimeBlockForMinute(1440 + 9*60); got != TimeBlockMorning {
		t.Errorf("minute past a day wraps: got %s", got)
	}
}

// TimeBlockAt reads the clock in Sri Lanka, not UTC.
func TestTimeBlockAt(t *testing.T) {
	// 03:00 UTC is 08:30 in Colombo.
	if got := TimeBlockAt(time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)); got != TimeBlockMorning {
		t.Errorf("03:00 UTC: got %s, want tb_morning", got)
	}
	// 17:00 UTC is 22:30 in Colombo.
	if got := TimeBlockAt(time.Date(2026, 12, 23, 17, 0, 0, 0, time.UTC)); got != TimeBlockLate {
		t.Errorf("17:00 UTC: got %s, want tb_late", got)
	}
}

func TestTimeBlocksConfig(t *testing.T) {
	if len(TimeBlocks) != 7 {
		t.Fatalf("want 7 blocks, got %d", len(TimeBlocks))
	}
	for i := 1; i < len(TimeBlocks); i++ {
		if TimeBlocks[i].Start != TimeBlocks[i-1].End {
			t.Errorf("%s does not start where %s ends", TimeBlocks[i].ID, TimeBlocks[i-1].ID)
		}
	}
}
