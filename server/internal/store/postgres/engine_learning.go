package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/matching"
	"github.com/spotto/server/internal/taxonomy"
)

// Learning from behaviour (migration 205; matching/learning.go): the
// engine_learning job reads engine_events after its cursor, applies them
// to each user's learned values, and once a week decays them.

// LearningState is where the engine_learning job is.
type LearningState struct {
	LastEventID int64
	LastDecayAt *time.Time
}

// EngineLearningState reads the job's cursor.
func (s *Store) EngineLearningState(ctx context.Context) (LearningState, error) {
	var st LearningState
	err := s.Pool.QueryRow(ctx, `SELECT last_event_id, last_decay_at FROM engine_learning_state WHERE id = 1`).
		Scan(&st.LastEventID, &st.LastDecayAt)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = s.Pool.Exec(ctx, `INSERT INTO engine_learning_state (id) VALUES (1) ON CONFLICT DO NOTHING`)
	}
	return st, wrapErr("EngineLearningState: read or create engine_learning_state", err)
}

// UserLearnEvent is one engine event of one user, for learning.
type UserLearnEvent struct {
	ID     int64
	UserID string
	matching.LearnEvent
}

// LearnEventsAfter lists up to limit learning events after afterID that
// were stored before settled (so an event committed late isn't skipped),
// oldest first, with the visited mode's tags and sliders.
func (s *Store) LearnEventsAfter(ctx context.Context, afterID int64, settled time.Time, limit int) ([]UserLearnEvent, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT e.id, e.user_id, e.kind, e.created_at, e.data,
		       COALESCE(vm.occasions, '{}') || COALESCE(vm.vibe_tags, '{}'),
		       vm.energy, vm.style, vm.crowd,
		       COALESCE(p.data->'tags', '[]'::jsonb)
		FROM engine_events e
		LEFT JOIN vendor_modes vm ON vm.id = e.mode_id
		LEFT JOIN places p ON p.id = e.place_id AND e.place_id <> ''
		WHERE e.id > $1 AND e.received_at < $2 AND e.kind = ANY($3)
		ORDER BY e.id
		LIMIT $4`, afterID, settled, matching.LearnKinds, limit)
	if err != nil {
		return nil, wrapErr("LearnEventsAfter: select from engine_events", err)
	}
	defer rows.Close()
	var out []UserLearnEvent
	for rows.Next() {
		var e UserLearnEvent
		var data, placeTags []byte
		var energy, style, crowd *int
		if err := rows.Scan(&e.ID, &e.UserID, &e.Kind, &e.At, &data, &e.Tags, &energy, &style, &crowd, &placeTags); err != nil {
			return nil, wrapErr("LearnEventsAfter: read row", err)
		}
		_ = json.Unmarshal(data, &e.Data)
		if energy != nil && style != nil && crowd != nil {
			e.ModeSliders = map[string]float64{"energy": float64(*energy), "style": float64(*style), "crowd": float64(*crowd)}
		}
		if len(e.Tags) == 0 {
			var tags []string
			if json.Unmarshal(placeTags, &tags) == nil {
				e.Tags = taxonomy.FilterKnown(tags)
			}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func scanLearned(row pgx.Row) (matching.LearnedProfile, error) {
	var p matching.LearnedProfile
	var aff, sliders, picks []byte
	if err := row.Scan(&p.Energy, &p.Style, &p.Crowd, &aff, &sliders, &picks); err != nil {
		return p, wrapErr("scanLearned: read row", err)
	}
	p.Affinity, p.Sliders, p.OccasionPicks = map[string]float64{}, map[string]float64{}, map[string]map[string]float64{}
	_ = json.Unmarshal(aff, &p.Affinity)
	_ = json.Unmarshal(sliders, &p.Sliders)
	_ = json.Unmarshal(picks, &p.OccasionPicks)
	return p, nil
}

func writeLearned(ctx context.Context, tx pgx.Tx, userID string, p matching.LearnedProfile) error {
	aff, _ := json.Marshal(p.Affinity)
	sliders, _ := json.Marshal(p.Sliders)
	picks, _ := json.Marshal(p.OccasionPicks)
	_, err := tx.Exec(ctx, `UPDATE user_match_profiles
		SET learned_affinity = $2, learned_sliders = $3, occasion_picks = $4
		WHERE user_id = $1`, userID, aff, sliders, picks)
	return wrapErr("writeLearned: update user_match_profiles", err)
}

// ApplyLearnEvents applies events (from LearnEventsAfter) with learn, in
// one transaction with moving the cursor to lastID, so a batch counts
// once. Users with no match profile are skipped (nothing to learn into).
func (s *Store) ApplyLearnEvents(ctx context.Context, events []UserLearnEvent, lastID int64,
	learn func(p *matching.LearnedProfile, e matching.LearnEvent)) (users int, err error) {
	byUser := map[string][]matching.LearnEvent{}
	var order []string
	for _, e := range events {
		if _, ok := byUser[e.UserID]; !ok {
			order = append(order, e.UserID)
		}
		byUser[e.UserID] = append(byUser[e.UserID], e.LearnEvent)
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, uid := range order {
			p, err := scanLearned(tx.QueryRow(ctx, `SELECT energy::float8, style::float8, crowd::float8,
				learned_affinity, learned_sliders, occasion_picks
				FROM user_match_profiles WHERE user_id = $1 FOR UPDATE`, uid))
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			for _, e := range byUser[uid] {
				learn(&p, e)
			}
			if err := writeLearned(ctx, tx, uid, p); err != nil {
				return err
			}
			users++
		}
		_, err := tx.Exec(ctx, `UPDATE engine_learning_state SET last_event_id = GREATEST(last_event_id, $1), updated_at = now() WHERE id = 1`, lastID)
		return wrapErr("ApplyLearnEvents: update engine_learning_state", err)
	})
	return users, err
}

// DecayLearning applies decay to every profile with learned values, then
// records now as the last decay. Run at most once a week (the caller
// checks LastDecayAt).
func (s *Store) DecayLearning(ctx context.Context, now time.Time, decay func(p *matching.LearnedProfile)) (int, error) {
	n := 0
	after := ""
	for {
		var ids []string
		rows, err := s.Pool.Query(ctx, `SELECT user_id FROM user_match_profiles
			WHERE user_id > $1 AND (learned_affinity <> '{}' OR learned_sliders <> '{}' OR occasion_picks <> '{}')
			ORDER BY user_id LIMIT 500`, after)
		if err != nil {
			return n, wrapErr("DecayLearning: select from user_match_profiles", err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return n, wrapErr("DecayLearning: read row", err)
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return n, wrapErr("DecayLearning: read rows", err)
		}
		if len(ids) == 0 {
			break
		}
		err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			for _, uid := range ids {
				p, err := scanLearned(tx.QueryRow(ctx, `SELECT energy::float8, style::float8, crowd::float8,
					learned_affinity, learned_sliders, occasion_picks
					FROM user_match_profiles WHERE user_id = $1 FOR UPDATE`, uid))
				if errors.Is(err, pgx.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				decay(&p)
				if err := writeLearned(ctx, tx, uid, p); err != nil {
					return err
				}
				n++
			}
			return nil
		})
		if err != nil {
			return n, err
		}
		after = ids[len(ids)-1]
	}
	_, err := s.Pool.Exec(ctx, `UPDATE engine_learning_state SET last_decay_at = $1, updated_at = now() WHERE id = 1`, now)
	return n, wrapErr("DecayLearning: update engine_learning_state", err)
}
