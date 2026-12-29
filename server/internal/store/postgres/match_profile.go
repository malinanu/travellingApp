package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/spotto/server/internal/matchprofile"
)

// MatchProfileRow is a stored user_match_profiles row.
type MatchProfileRow struct {
	matchprofile.Profile
	OnboardingCompletedAt *time.Time
	UpdatedAt             time.Time
}

const matchProfileCols = `home_area, home_area_defaulted, work_area, usual_company,
	energy::float8, style::float8, crowd::float8, affinity, learned_affinity, budget_tier,
	dietary, alcohol, value_tags, must_haves, answers, skipped_questions, profile_completion,
	onboarding_completed_at, updated_at, user_kind, to_char(visit_until, 'YYYY-MM-DD'),
	learned_sliders, occasion_picks`

func scanMatchProfile(row pgx.Row) (MatchProfileRow, error) {
	var r MatchProfileRow
	var aff, learned, answers, sliders, picks []byte
	var budget, completion int16
	p := &r.Profile
	if err := row.Scan(&p.HomeArea, &p.HomeAreaDefaulted, &p.WorkArea, &p.UsualCompany,
		&p.Energy, &p.Style, &p.Crowd, &aff, &learned, &budget,
		&p.Dietary, &p.Alcohol, &p.Values, &p.MustHaves, &answers, &p.SkippedQuestions, &completion,
		&r.OnboardingCompletedAt, &r.UpdatedAt, &p.UserKind, &p.VisitUntil, &sliders, &picks); err != nil {
		return r, wrapErr("scanMatchProfile: read row", err)
	}
	p.BudgetTier, p.ProfileCompletion = int(budget), int(completion)
	p.Affinity, p.LearnedAffinity = map[string]float64{}, map[string]float64{}
	_ = json.Unmarshal(aff, &p.Affinity)
	_ = json.Unmarshal(learned, &p.LearnedAffinity)
	_ = json.Unmarshal(answers, &p.Answers)
	p.SliderDrift, p.OccasionPicks = map[string]float64{}, map[string]map[string]float64{}
	_ = json.Unmarshal(sliders, &p.SliderDrift)
	_ = json.Unmarshal(picks, &p.OccasionPicks)
	if len(p.UsualCompany) > 0 {
		p.DefaultCompany = p.UsualCompany[0]
	}
	for _, l := range []*[]string{&p.UsualCompany, &p.Dietary, &p.Values, &p.MustHaves, &p.SkippedQuestions} {
		if *l == nil {
			*l = []string{}
		}
	}
	return r, nil
}

// MatchProfile returns the user's match profile, ErrNotFound if they have
// none yet.
func (s *Store) MatchProfile(ctx context.Context, userID string) (MatchProfileRow, error) {
	r, err := scanMatchProfile(s.Pool.QueryRow(ctx,
		`SELECT `+matchProfileCols+` FROM user_match_profiles WHERE user_id=$1`, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// UpdateMatchProfile reads the row under a lock (nil prev when there is
// none), lets apply compute the new profile, and writes it back, so two
// saves at once can't lose each other's answers. complete sets
// onboarding_completed_at the first time. An error from apply is returned
// as is and nothing is written.
func (s *Store) UpdateMatchProfile(ctx context.Context, userID string, complete bool,
	apply func(prev *matchprofile.Profile) (matchprofile.Profile, error)) (MatchProfileRow, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return MatchProfileRow{}, wrapErr("UpdateMatchProfile: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	var prev *matchprofile.Profile
	cur, err := scanMatchProfile(tx.QueryRow(ctx,
		`SELECT `+matchProfileCols+` FROM user_match_profiles WHERE user_id=$1 FOR UPDATE`, userID))
	switch {
	case err == nil:
		prev = &cur.Profile
	case !errors.Is(err, pgx.ErrNoRows):
		return MatchProfileRow{}, err
	}
	p, err := apply(prev)
	if err != nil {
		return MatchProfileRow{}, err
	}
	aff, _ := json.Marshal(p.Affinity)
	learned, _ := json.Marshal(p.LearnedAffinity)
	answers, err := json.Marshal(p.Answers)
	if err != nil {
		return MatchProfileRow{}, wrapErr("UpdateMatchProfile: encode json", err)
	}
	out, err := scanMatchProfile(tx.QueryRow(ctx, `
		INSERT INTO user_match_profiles (user_id, home_area, home_area_defaulted, work_area, usual_company,
			energy, style, crowd, affinity, learned_affinity, budget_tier, dietary, alcohol, value_tags,
			must_haves, answers, skipped_questions, profile_completion, onboarding_completed_at,
			user_kind, visit_until)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18,
			CASE WHEN $19 THEN now() END, $20, $21::date)
		ON CONFLICT (user_id) DO UPDATE SET
			home_area = EXCLUDED.home_area, home_area_defaulted = EXCLUDED.home_area_defaulted,
			work_area = EXCLUDED.work_area, usual_company = EXCLUDED.usual_company,
			energy = EXCLUDED.energy, style = EXCLUDED.style, crowd = EXCLUDED.crowd,
			affinity = EXCLUDED.affinity, learned_affinity = EXCLUDED.learned_affinity,
			budget_tier = EXCLUDED.budget_tier, dietary = EXCLUDED.dietary, alcohol = EXCLUDED.alcohol,
			value_tags = EXCLUDED.value_tags, must_haves = EXCLUDED.must_haves, answers = EXCLUDED.answers,
			skipped_questions = EXCLUDED.skipped_questions, profile_completion = EXCLUDED.profile_completion,
			onboarding_completed_at = COALESCE(user_match_profiles.onboarding_completed_at, EXCLUDED.onboarding_completed_at),
			user_kind = EXCLUDED.user_kind, visit_until = EXCLUDED.visit_until,
			updated_at = now()
		RETURNING `+matchProfileCols,
		userID, p.HomeArea, p.HomeAreaDefaulted, p.WorkArea, p.UsualCompany,
		p.Energy, p.Style, p.Crowd, aff, learned, p.BudgetTier, p.Dietary, p.Alcohol, p.Values,
		p.MustHaves, answers, p.SkippedQuestions, p.ProfileCompletion, complete,
		userKindOrLocal(p.UserKind), p.VisitUntil))
	if err != nil {
		return MatchProfileRow{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MatchProfileRow{}, wrapErr("UpdateMatchProfile: commit", err)
	}
	return out, nil
}

// userKindOrLocal keeps an empty kind (a profile built without Apply) from
// failing the column's check.
func userKindOrLocal(k string) string {
	if k == "" {
		return matchprofile.KindLocal
	}
	return k
}
