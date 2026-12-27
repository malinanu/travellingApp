package httpapi

// The engine_learning scheduled task (River): learning from behaviour
// (matching/learning.go), switched on from the admin matching settings
// ("Learning from behaviour", off by default; meant for about four weeks
// after launch). While it is off the task does nothing, so the events
// logged until then are learned from once it is turned on.
//
// Each pass reads engine_events after its cursor in batches, applies them
// to each user's learned affinity, slider drift and occasion picks, and
// moves the cursor in the same transaction. Once a week it decays every
// learned value. Only travellers with "Usage analytics" on have events,
// so only they are learned about.

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/spotto/server/internal/matching"
)

const (
	engineLearningTask     = "engine_learning"
	engineLearningInterval = time.Hour
	engineLearningBatch    = 2000
	// engineLearningBudget bounds one pass (the first one after switching
	// on may have weeks of events); the next pass carries on.
	engineLearningBudget = 20 * time.Minute
	engineLearningDecay  = 7 * 24 * time.Hour
	// engineLearningSettle: events stored this recently wait for the next
	// pass, so one committed late (with a lower id) isn't skipped.
	engineLearningSettle = time.Minute
)

func (s *Server) runEngineLearning(ctx context.Context) error {
	_, err := s.RunEngineLearning(ctx, time.Now())
	return err
}

// RunEngineLearning is one pass at now. It returns how many events it
// learned from.
func (s *Server) RunEngineLearning(ctx context.Context, now time.Time) (int, error) {
	cfg, err := s.Store.MatchSettings(ctx)
	if err != nil {
		return 0, fmt.Errorf("engine learning: settings: %w", err)
	}
	l := cfg.Learning
	if !l.Enabled {
		return 0, nil
	}
	st, err := s.Store.EngineLearningState(ctx)
	if err != nil {
		return 0, fmt.Errorf("engine learning: state: %w", err)
	}
	if st.LastDecayAt == nil {
		// The first pass starts the weekly clock; nothing to decay yet.
		if _, err := s.Store.DecayLearning(ctx, now, func(*matching.LearnedProfile) {}); err != nil {
			return 0, fmt.Errorf("engine learning: start decay clock: %w", err)
		}
	} else if now.Sub(*st.LastDecayAt) >= engineLearningDecay {
		n, err := s.Store.DecayLearning(ctx, now, l.DecayProfile)
		if err != nil {
			return 0, fmt.Errorf("engine learning: decay: %w", err)
		}
		log.Printf("engine learning: weekly decay of %d profiles", n)
	}
	learned, cursor := 0, st.LastEventID
	deadline := time.Now().Add(engineLearningBudget)
	for time.Now().Before(deadline) {
		events, err := s.Store.LearnEventsAfter(ctx, cursor, now.Add(-engineLearningSettle), engineLearningBatch)
		if err != nil {
			return learned, fmt.Errorf("engine learning: read events: %w", err)
		}
		if len(events) == 0 {
			break
		}
		last := events[len(events)-1].ID
		if _, err := s.Store.ApplyLearnEvents(ctx, events, last, l.Learn); err != nil {
			return learned, fmt.Errorf("engine learning: apply: %w", err)
		}
		learned += len(events)
		cursor = last
		if len(events) < engineLearningBatch {
			break
		}
	}
	if learned > 0 {
		log.Printf("engine learning: learned from %d events", learned)
	}
	return learned, nil
}
