package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/taste"
)

// Taste profiles and traveller types (migration 216; package taste).
// Everything here is for travellers with "Learn my taste" on
// (users.taste_learning), and only from activity since they turned it on.

// TasteSettings reads the taste config (defaults, switched off, when none
// is saved).
func (s *Store) TasteSettings(ctx context.Context) (taste.Config, error) {
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = $1`, taste.SettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return taste.Defaults(), nil
	}
	if err != nil {
		return taste.Defaults(), err
	}
	cfg := taste.Defaults()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return taste.Defaults(), err
	}
	return cfg.Normalize(), nil
}

// SetTasteSettings saves the taste config. The caller validates it.
func (s *Store) SetTasteSettings(ctx context.Context, cfg taste.Config) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, taste.SettingsKey, jsonb(cfg))
	return err
}

// TasteLearning says whether the traveller has "Learn my taste" on.
func (s *Store) TasteLearning(ctx context.Context, userID string) (bool, error) {
	var on bool
	err := s.Pool.QueryRow(ctx, `SELECT taste_learning FROM users WHERE id = $1`, userID).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrNotFound
	}
	return on, err
}

// SetTasteLearning turns "Learn my taste" on or off. Turning it on starts
// learning from now (older activity is never read). Turning it off deletes
// what was learned, the traveller's type and every stay (dwell) recorded.
func (s *Store) SetTasteLearning(ctx context.Context, userID string, on bool) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		if on {
			_, err = tx.Exec(ctx, `UPDATE users SET taste_learning = true,
				taste_learning_at = CASE WHEN taste_learning THEN taste_learning_at ELSE now() END
				WHERE id = $1`, userID)
		} else {
			_, err = tx.Exec(ctx, `UPDATE users SET taste_learning = false, taste_learning_at = NULL WHERE id = $1`, userID)
		}
		if err != nil || on {
			return err
		}
		return forgetTaste(ctx, tx, userID)
	})
}

// ResetTasteProfile deletes what was learned about the traveller and their
// stays, and starts learning again from now. "Learn my taste" stays as it
// was.
func (s *Store) ResetTasteProfile(ctx context.Context, userID string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET taste_learning_at = now() WHERE id = $1 AND taste_learning`, userID); err != nil {
			return err
		}
		return forgetTaste(ctx, tx, userID)
	})
}

func forgetTaste(ctx context.Context, tx pgx.Tx, userID string) error {
	for _, q := range []string{
		`DELETE FROM user_taste_profiles WHERE user_id = $1`,
		`DELETE FROM user_traveller_types WHERE user_id = $1`,
		`DELETE FROM engine_events WHERE user_id = $1 AND kind IN ('dwell', 'pass')`,
	} {
		if _, err := tx.Exec(ctx, q, userID); err != nil {
			return err
		}
	}
	return nil
}

// TasteState is where the taste job is.
type TasteState struct {
	LastEventID   int64
	LastDecayAt   *time.Time
	LastGroupedAt *time.Time
}

// TasteJobState reads the taste job's cursor.
func (s *Store) TasteJobState(ctx context.Context) (TasteState, error) {
	var st TasteState
	err := s.Pool.QueryRow(ctx, `SELECT last_event_id, last_decay_at, last_grouped_at FROM taste_state WHERE id = 1`).
		Scan(&st.LastEventID, &st.LastDecayAt, &st.LastGroupedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		_, err = s.Pool.Exec(ctx, `INSERT INTO taste_state (id) VALUES (1) ON CONFLICT DO NOTHING`)
	}
	return st, err
}

// TasteEvent is one event of one traveller, for the taste job.
type TasteEvent struct {
	ID      int64
	UserID  string
	PlaceID string
	taste.Event
}

// TasteEventsAfter lists up to limit taste events after afterID stored
// before settled, oldest first, with the place's tags. Only events of
// travellers who have both usage analytics and "Learn my taste" on, made
// since they turned it on, come back; maxID is the last id looked at, so
// the cursor moves past the rest too.
func (s *Store) TasteEventsAfter(ctx context.Context, afterID int64, settled time.Time, limit int) (events []TasteEvent, maxID int64, err error) {
	err = s.Pool.QueryRow(ctx, `
		SELECT COALESCE(MAX(id), $1) FROM (
			SELECT id FROM engine_events
			WHERE id > $1 AND received_at < $2 AND kind = ANY($3)
			ORDER BY id LIMIT $4) x`, afterID, settled, taste.LearnKinds, limit).Scan(&maxID)
	if err != nil {
		return nil, afterID, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT e.id, e.user_id, e.place_id, e.kind, e.created_at, e.data,
		       COALESCE(p.data->'tags', '[]'::jsonb)
		FROM engine_events e
		JOIN users u ON u.id = e.user_id
		LEFT JOIN places p ON p.id = e.place_id AND e.place_id <> ''
		WHERE e.id > $1 AND e.id <= $2 AND e.kind = ANY($3)
		  AND u.taste_learning AND u.usage_analytics
		  AND u.taste_learning_at IS NOT NULL AND e.created_at >= u.taste_learning_at
		ORDER BY e.id`, afterID, maxID, taste.LearnKinds)
	if err != nil {
		return nil, afterID, err
	}
	defer rows.Close()
	for rows.Next() {
		var e TasteEvent
		var data, tags []byte
		if err := rows.Scan(&e.ID, &e.UserID, &e.PlaceID, &e.Kind, &e.At, &data, &tags); err != nil {
			return nil, afterID, err
		}
		_ = json.Unmarshal(data, &e.Data)
		_ = json.Unmarshal(tags, &e.Tags)
		events = append(events, e)
	}
	return events, maxID, rows.Err()
}

type tasteRow struct {
	usual, mood []byte
	moodAt      *time.Time
}

func (r tasteRow) profile() taste.Profile {
	p := taste.Profile{Usual: map[string]float64{}, Mood: map[string]float64{}}
	_ = json.Unmarshal(r.usual, &p.Usual)
	_ = json.Unmarshal(r.mood, &p.Mood)
	if r.moodAt != nil {
		p.MoodAt = *r.moodAt
	}
	return p
}

func readTasteForUpdate(ctx context.Context, tx pgx.Tx, userID string) (taste.Profile, error) {
	var r tasteRow
	err := tx.QueryRow(ctx, `SELECT usual, mood, mood_at FROM user_taste_profiles WHERE user_id = $1 FOR UPDATE`, userID).
		Scan(&r.usual, &r.mood, &r.moodAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return taste.Profile{Usual: map[string]float64{}, Mood: map[string]float64{}}, nil
	}
	return r.profile(), err
}

func writeTaste(ctx context.Context, tx pgx.Tx, userID string, p taste.Profile) error {
	var moodAt *time.Time
	if !p.MoodAt.IsZero() {
		moodAt = &p.MoodAt
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO user_taste_profiles (user_id, usual, mood, mood_at, updated_at)
		SELECT $1, $2, $3, $4, now() WHERE EXISTS (SELECT 1 FROM users WHERE id = $1 AND taste_learning)
		ON CONFLICT (user_id) DO UPDATE SET usual = EXCLUDED.usual, mood = EXCLUDED.mood,
			mood_at = EXCLUDED.mood_at, updated_at = now()`, userID, jsonb(p.Usual), jsonb(p.Mood), moodAt)
	return err
}

// ApplyTasteEvents applies events with learn and moves the cursor to
// lastID, in one transaction, so a batch counts once. A traveller who
// turned learning off meanwhile is not written.
func (s *Store) ApplyTasteEvents(ctx context.Context, events []TasteEvent, lastID int64,
	learn func(p *taste.Profile, e taste.Event)) (users int, err error) {
	byUser := map[string][]taste.Event{}
	var order []string
	for _, e := range events {
		if _, ok := byUser[e.UserID]; !ok {
			order = append(order, e.UserID)
		}
		byUser[e.UserID] = append(byUser[e.UserID], e.Event)
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, uid := range order {
			p, err := readTasteForUpdate(ctx, tx, uid)
			if err != nil {
				return err
			}
			for _, e := range byUser[uid] {
				learn(&p, e)
			}
			if err := writeTaste(ctx, tx, uid, p); err != nil {
				return err
			}
			users++
		}
		_, err := tx.Exec(ctx, `UPDATE taste_state SET last_event_id = GREATEST(last_event_id, $1), updated_at = now() WHERE id = 1`, lastID)
		return err
	})
	return users, err
}

// DecayTaste applies decay to every taste profile, then records now as
// the last decay. Profiles of travellers who turned learning off (there
// should be none) are deleted on the way.
func (s *Store) DecayTaste(ctx context.Context, now time.Time, decay func(p *taste.Profile)) (int, error) {
	if _, err := s.Pool.Exec(ctx, `DELETE FROM user_taste_profiles t USING users u
		WHERE u.id = t.user_id AND NOT u.taste_learning`); err != nil {
		return 0, err
	}
	n, after := 0, ""
	for {
		var ids []string
		rows, err := s.Pool.Query(ctx, `SELECT user_id FROM user_taste_profiles WHERE user_id > $1 ORDER BY user_id LIMIT 500`, after)
		if err != nil {
			return n, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return n, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return n, err
		}
		if len(ids) == 0 {
			break
		}
		err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			for _, uid := range ids {
				p, err := readTasteForUpdate(ctx, tx, uid)
				if err != nil {
					return err
				}
				decay(&p)
				if err := writeTaste(ctx, tx, uid, p); err != nil {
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
	_, err := s.Pool.Exec(ctx, `UPDATE taste_state SET last_decay_at = $1, updated_at = now() WHERE id = 1`, now)
	return n, err
}

// TasteMember is one traveller who can be grouped: their picked interests
// and learned taste.
type TasteMember struct {
	UserID    string
	Interests []string
	Profile   taste.Profile
}

// TasteMembers lists every traveller with "Learn my taste" (and usage
// analytics) on, with their interests and learned taste.
func (s *Store) TasteMembers(ctx context.Context) ([]TasteMember, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT u.id, u.interests, COALESCE(t.usual, '{}'), COALESCE(t.mood, '{}'), t.mood_at
		FROM users u LEFT JOIN user_taste_profiles t ON t.user_id = u.id
		WHERE u.taste_learning AND u.usage_analytics AND u.role = 'traveller'
		ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TasteMember
	for rows.Next() {
		var m TasteMember
		var interests []byte
		var r tasteRow
		if err := rows.Scan(&m.UserID, &interests, &r.usual, &r.mood, &r.moodAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(interests, &m.Interests)
		m.Profile = r.profile()
		out = append(out, m)
	}
	return out, rows.Err()
}

// TasteVisits streams the positive actions of travellers with "Learn my
// taste" on, since since, for the heat maps.
func (s *Store) TasteVisits(ctx context.Context, since time.Time, fn func(taste.Visit)) error {
	rows, err := s.Pool.Query(ctx, `
		SELECT e.user_id, e.place_id, e.kind, e.data
		FROM engine_events e JOIN users u ON u.id = e.user_id
		WHERE e.created_at >= GREATEST($1, u.taste_learning_at) AND e.kind = ANY($2) AND e.place_id <> ''
		  AND u.taste_learning AND u.usage_analytics`, since, taste.LearnKinds)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var v taste.Visit
		var data []byte
		if err := rows.Scan(&v.UserID, &v.PlaceID, &v.Event.Kind, &data); err != nil {
			return err
		}
		_ = json.Unmarshal(data, &v.Event.Data)
		fn(v)
	}
	return rows.Err()
}

// TravellerTypeRow is one stored traveller type.
type TravellerTypeRow struct {
	ID          string             `json:"id"`
	Label       string             `json:"label"`
	TopTags     []string           `json:"topTags"`
	Centroid    map[string]float64 `json:"-"`
	MemberCount int                `json:"memberCount"`
	Places      int                `json:"places"`
	ComputedAt  time.Time          `json:"computedAt"`
}

// TravellerTypes lists the stored types, biggest first.
func (s *Store) TravellerTypes(ctx context.Context) ([]TravellerTypeRow, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT t.id, t.label, t.top_tags, t.centroid, t.member_count, t.computed_at,
		       (SELECT count(*) FROM traveller_type_places p WHERE p.type_id = t.id)
		FROM traveller_types t ORDER BY t.member_count DESC, t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TravellerTypeRow{}
	for rows.Next() {
		var t TravellerTypeRow
		var centroid []byte
		if err := rows.Scan(&t.ID, &t.Label, &t.TopTags, &centroid, &t.MemberCount, &t.ComputedAt, &t.Places); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(centroid, &t.Centroid)
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReplaceTravellerTypes stores a new grouping in one transaction: types,
// memberships and heat maps replace the old ones, and the grouping time is
// recorded. Memberships are only kept for travellers who still have
// learning on.
func (s *Store) ReplaceTravellerTypes(ctx context.Context, types []taste.Type, heat map[string][]taste.PlaceHeat, now time.Time) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM user_traveller_types`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM traveller_type_places`); err != nil {
			return err
		}
		ids := make([]string, 0, len(types))
		for _, t := range types {
			ids = append(ids, t.ID)
			if _, err := tx.Exec(ctx, `
				INSERT INTO traveller_types (id, label, top_tags, centroid, member_count, computed_at)
				VALUES ($1, $2, $3, $4, $5, $6)
				ON CONFLICT (id) DO UPDATE SET label = EXCLUDED.label, top_tags = EXCLUDED.top_tags,
					centroid = EXCLUDED.centroid, member_count = EXCLUDED.member_count, computed_at = EXCLUDED.computed_at`,
				t.ID, t.Label, t.TopTags, jsonb(t.Centroid), len(t.Members), now); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM traveller_types WHERE NOT (id = ANY($1))`, ids); err != nil {
			return err
		}
		var members [][]any
		for _, t := range types {
			for _, m := range t.Members {
				members = append(members, []any{m.UserID, t.ID, m.Similarity, now})
			}
		}
		if len(members) > 0 {
			if _, err := tx.CopyFrom(ctx, pgx.Identifier{"user_traveller_types"},
				[]string{"user_id", "type_id", "similarity", "assigned_at"}, pgx.CopyFromRows(members)); err != nil {
				return err
			}
			// Someone who turned learning off while the grouping ran.
			if _, err := tx.Exec(ctx, `DELETE FROM user_traveller_types m USING users u
				WHERE u.id = m.user_id AND NOT u.taste_learning`); err != nil {
				return err
			}
		}
		var places [][]any
		for typeID, ps := range heat {
			for _, p := range ps {
				places = append(places, []any{typeID, p.PlaceID, p.Score, p.Visitors})
			}
		}
		if len(places) > 0 {
			if _, err := tx.CopyFrom(ctx, pgx.Identifier{"traveller_type_places"},
				[]string{"type_id", "place_id", "score", "visitors"}, pgx.CopyFromRows(places)); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE taste_state SET last_grouped_at = $1, updated_at = now() WHERE id = 1`, now)
		return err
	})
}

// TypePlace is one place on a type's heat map, for the admin page.
type TypePlace struct {
	PlaceID  string  `json:"placeId"`
	Name     string  `json:"name"`
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	Score    float64 `json:"score"`
	Visitors int     `json:"visitors"`
}

// TravellerTypePlaces is a type's heat map, best first.
func (s *Store) TravellerTypePlaces(ctx context.Context, typeID string, limit int) ([]TypePlace, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT h.place_id, p.name, COALESCE((p.data->>'lat')::float8, 0), COALESCE((p.data->>'lng')::float8, 0), h.score, h.visitors
		FROM traveller_type_places h JOIN places p ON p.id = h.place_id
		WHERE h.type_id = $1 ORDER BY h.score DESC, h.place_id LIMIT $2`, typeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TypePlace{}
	for rows.Next() {
		var p TypePlace
		if err := rows.Scan(&p.PlaceID, &p.Name, &p.Lat, &p.Lng, &p.Score, &p.Visitors); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// TasteContext is what suggestions need about one traveller: whether they
// have learning on, their interests, learned taste and type.
type TasteContext struct {
	On        bool
	Interests []string
	Profile   taste.Profile
	TypeID    string
	TypeLabel string
}

// UserTasteContext reads a traveller's taste context. Off (and nothing
// else) when learning is off.
func (s *Store) UserTasteContext(ctx context.Context, userID string) (TasteContext, error) {
	var c TasteContext
	var interests []byte
	var r tasteRow
	var typeID, label *string
	err := s.Pool.QueryRow(ctx, `
		SELECT u.taste_learning AND u.usage_analytics, u.interests,
		       COALESCE(t.usual, '{}'), COALESCE(t.mood, '{}'), t.mood_at, m.type_id, tt.label
		FROM users u
		LEFT JOIN user_taste_profiles t ON t.user_id = u.id
		LEFT JOIN user_traveller_types m ON m.user_id = u.id
		LEFT JOIN traveller_types tt ON tt.id = m.type_id
		WHERE u.id = $1`, userID).Scan(&c.On, &interests, &r.usual, &r.mood, &r.moodAt, &typeID, &label)
	if errors.Is(err, pgx.ErrNoRows) {
		return TasteContext{}, ErrNotFound
	}
	if err != nil || !c.On {
		return TasteContext{On: false}, err
	}
	_ = json.Unmarshal(interests, &c.Interests)
	c.Profile = r.profile()
	if typeID != nil {
		c.TypeID = *typeID
	}
	if label != nil {
		c.TypeLabel = *label
	}
	return c, nil
}

// TypePlaceScores is how much a type loves each of these places (0..1);
// places not on its heat map are left out.
func (s *Store) TypePlaceScores(ctx context.Context, typeID string, placeIDs []string) (map[string]float64, error) {
	out := map[string]float64{}
	if typeID == "" || len(placeIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT place_id, score FROM traveller_type_places WHERE type_id = $1 AND place_id = ANY($2)`, typeID, placeIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var sc float64
		if err := rows.Scan(&id, &sc); err != nil {
			return nil, err
		}
		out[id] = sc
	}
	return out, rows.Err()
}
