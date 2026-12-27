package domain

import "testing"

func vals(p []*int) []int {
	out := make([]int, len(p))
	for i, v := range p {
		if v == nil {
			out[i] = -1
		} else {
			out[i] = *v
		}
	}
	return out
}

func eq(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Counts 1..min-1 are hidden (-1 here), zero stays; with the total shown,
// a lone hidden count takes the next smallest with it.
func TestSuppressCounts(t *testing.T) {
	for _, c := range []struct {
		in         []int
		min        int
		totalShown bool
		want       []int
	}{
		{[]int{0, 1, 2, 3, 10}, 3, false, []int{0, -1, -1, 3, 10}},
		{[]int{0, 1, 5, 9}, 3, true, []int{0, -1, -1, 9}}, // 1 alone: 5 goes too
		{[]int{0, 1, 2, 9}, 3, true, []int{0, -1, -1, 9}}, // two hidden already
		{[]int{4, 0, 7}, 3, true, []int{4, 0, 7}},         // nothing small
		{[]int{2, 0, 0}, 3, true, []int{-1, 0, 0}},        // nothing else to hide
		{[]int{1, 4}, 5, false, []int{-1, -1}},            // min 5
		{[]int{1, 4}, 2, false, []int{-1, 4}},             // min 2
	} {
		if got := vals(SuppressCounts(c.in, c.min, c.totalShown)); !eq(got, c.want) {
			t.Errorf("SuppressCounts(%v, %d, %v) = %v, want %v", c.in, c.min, c.totalShown, got, c.want)
		}
	}
}

func TestDealReportActivity(t *testing.T) {
	if (DealReport{}).HasActivity() {
		t.Error("an empty month has activity")
	}
	if !(DealReport{Totals: DealNumbers{Claimed: 1}}).HasActivity() {
		t.Error("a claimed coupon is activity")
	}
}
