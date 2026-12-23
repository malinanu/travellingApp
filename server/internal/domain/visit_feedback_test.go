package domain

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.0005 }

func TestVibeAnswerValue(t *testing.T) {
	for answer, want := range map[string]int{VibeQuieter: -1, VibeAsExpected: 0, VibeLivelier: 1} {
		if v, ok := VibeAnswerValue(answer); !ok || v != want {
			t.Errorf("%s = %d %v, want %d", answer, v, ok, want)
		}
	}
	if _, ok := VibeAnswerValue("loud"); ok {
		t.Error("unknown answer accepted")
	}
}

// Spec section 10: guest_energy = vendor energy + average answer (1-5);
// matching uses the vendor value under 10 answers, 0.5/0.5 at 10-29 and
// 0.3/0.7 from 30.
func TestGuestAndMatchingEnergy(t *testing.T) {
	if g := GuestEnergy(4.5, 1); g != 5 {
		t.Errorf("clamped high = %v", g)
	}
	if g := GuestEnergy(1.2, -1); g != 1 {
		t.Errorf("clamped low = %v", g)
	}
	if e := MatchingEnergy(3, 1, 9); e != 3 {
		t.Errorf("9 answers = %v, want the vendor's 3", e)
	}
	if e := MatchingEnergy(3, 1, 10); !near(e, 3.5) {
		t.Errorf("10 answers = %v, want 3.5", e)
	}
	if e := MatchingEnergy(3, 1, 30); !near(e, 3.7) {
		t.Errorf("30 answers = %v, want 3.7", e)
	}
}

// The worked example in spec section 8: A has 40 ratings averaging 4.4
// (Q 0.830), B has 120 averaging 4.6 (Q 0.888); no ratings gives 0.75.
func TestRatingQualityWorkedExample(t *testing.T) {
	if q := RatingQuality(40*4.4, 40); !near(q, 0.830) {
		t.Errorf("A = %v, want 0.830", q)
	}
	if q := RatingQuality(120*4.6, 120); math.Abs(q-0.888) > 0.001 {
		t.Errorf("B = %v, want 0.888", q)
	}
	if q := RatingQuality(0, 0); q != 0.75 {
		t.Errorf("new place = %v, want 0.75", q)
	}
}

func TestFinishVibeSummary(t *testing.T) {
	s := VibeFeedbackSummary{Answers: 12, Quieter: 2, AsExpected: 4, Livelier: 6, Ratings: 3}
	s.FinishVibeSummary(13)
	if !near(s.EnergyShift, 0.33) || !s.GuestEnergyReady || s.AvgRating != 4.3 {
		t.Errorf("summary = %+v", s)
	}
	empty := VibeFeedbackSummary{}
	empty.FinishVibeSummary(0)
	if empty.EnergyShift != 0 || empty.GuestEnergyReady || empty.AvgRating != 0 {
		t.Errorf("empty = %+v", empty)
	}
}
