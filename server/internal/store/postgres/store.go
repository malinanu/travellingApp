// Package postgres is the pgx-backed store used by the API and seed command.
package postgres

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/spotto/server/internal/bgjobs"
	"github.com/spotto/server/internal/brand"
	"github.com/spotto/server/internal/domain"
)

//go:embed migrations/*.sql
var migrations embed.FS

var ErrNotFound = errors.New("not found")

// BadReviewFlagThreshold is how many 1-2 star reviews a vendor accumulates
// before the admin map shows it red-flagged.
const BadReviewFlagThreshold = 5

type Store struct {
	Pool *pgxpool.Pool
	// Jobs, when set, lets store methods queue a background job inside the
	// transaction of the write that needs it (see bgjobs). The API and the
	// worker set it at startup; tests and CLI tools may leave it nil.
	Jobs bgjobs.TxInserter

	embeddingVecOnce sync.Once
	embeddingVecOK   bool
}

func (s *Store) hasEmbeddingVec(ctx context.Context) bool {
	if s.Pool == nil {
		return false
	}
	s.embeddingVecOnce.Do(func() {
		var ok bool
		if err := s.Pool.QueryRow(ctx,
			`SELECT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema = current_schema()
				  AND table_name = 'places'
				  AND column_name = 'embedding_vec'
			)`).Scan(&ok); err == nil {
			s.embeddingVecOK = ok
		}
	})
	return s.embeddingVecOK
}

// DefaultMaxConns is the pool size when neither DATABASE_URL's
// pool_max_conns nor DB_MAX_CONNS sets one. pgx's own default is
// max(4, NumCPU), which queues requests under load on a small VM.
const DefaultMaxConns = 25

// MaxPoolConns caps DB_MAX_CONNS.
const MaxPoolConns = 1000

// PoolConfig parses url and applies the pool sizing: pool_max_conns in the
// URL wins, then DB_MAX_CONNS (passed as maxConns > 0), then DefaultMaxConns.
func PoolConfig(url string, maxConns int32) (*pgxpool.Config, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// pgconn masks the password in its parse error.
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	if !strings.Contains(url, "pool_max_conns") {
		if maxConns <= 0 {
			maxConns = DefaultMaxConns
		}
		// Postgres can't serve more than a few hundred connections anyway.
		if maxConns > MaxPoolConns {
			maxConns = MaxPoolConns
		}
		cfg.MaxConns = maxConns
	}
	if !strings.Contains(url, "pool_max_conn_idle_time") {
		cfg.MaxConnIdleTime = 5 * time.Minute
	}
	if !strings.Contains(url, "pool_max_conn_lifetime") {
		cfg.MaxConnLifetime = time.Hour
	}
	return cfg, nil
}

// Connect opens the pool sized by DB_MAX_CONNS (see PoolConfig).
func Connect(ctx context.Context, url string) (*Store, error) {
	cfg, err := poolConfigFromEnv(url)
	if err != nil {
		return nil, err
	}
	return connectPool(ctx, cfg)
}

func poolConfigFromEnv(url string) (*pgxpool.Config, error) {
	// bitSize 32: an out-of-range value fails to parse and falls back to the default.
	maxConns, _ := strconv.ParseInt(strings.TrimSpace(os.Getenv("DB_MAX_CONNS")), 10, 32)
	return PoolConfig(url, int32(maxConns))
}

func connectPool(ctx context.Context, cfg *pgxpool.Config) (*Store, error) {
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open database pool (host=%s db=%s): %w", cfg.ConnConfig.Host, cfg.ConnConfig.Database, err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("reach database (host=%s db=%s): %w", cfg.ConnConfig.Host, cfg.ConnConfig.Database, err)
	}
	return &Store{Pool: pool}, nil
}

func (s *Store) Close() { s.Pool.Close() }

// migrateLockKey is the pg_advisory_lock key held while migrating, so the
// API and the worker (or two API replicas) starting together don't apply
// the same migration twice.
const migrateLockKey int64 = 0x53504f54544f // "SPOTTO"

// Migrate applies embedded numbered migrations not yet recorded in
// schema_migrations, then River's own job-queue migrations (rivermigrate
// keeps its own river_migration table, so upgrading River later only needs
// a new library version). One process migrates at a time.
func (s *Store) Migrate(ctx context.Context) error {
	// Migrating runs on its own small pool without the API's session
	// limits: waiting for another process's migration, or building an index
	// on a big table, can take longer than statement_timeout.
	mp, err := migrationPool(ctx, s.Pool)
	if err != nil {
		return fmt.Errorf("open migration pool: %w", err)
	}
	defer mp.Close()
	m := &Store{Pool: mp}
	return m.migrate(ctx)
}

func (s *Store) migrate(ctx context.Context) error {
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return wrapErr("migrate: acquire connection", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, migrateLockKey); err != nil {
		return fmt.Errorf("migration lock: %w", err)
	}
	defer conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, migrateLockKey)

	if err := s.migrateApp(ctx); err != nil {
		return fmt.Errorf("app migrations: %w", err)
	}
	migrator, err := rivermigrate.New(riverpgxv5.New(s.Pool), nil)
	if err != nil {
		return fmt.Errorf("river migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("river migrations: %w", err)
	}
	return nil
}

func (s *Store) migrateApp(ctx context.Context) error {
	if _, err := s.Pool.Exec(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return wrapErr("create schema_migrations", err)
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		var done bool
		if err := s.Pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name=$1)`, name).Scan(&done); err != nil {
			return wrapErr(fmt.Sprintf("check migration %s", name), err)
		}
		if done {
			continue
		}
		sql, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			return wrapErr(fmt.Sprintf("migration %s: begin transaction", name), err)
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			tx.Rollback(ctx)
			return wrapErr(fmt.Sprintf("migration %s: record in schema_migrations", name), err)
		}
		if err := tx.Commit(ctx); err != nil {
			return wrapErr(fmt.Sprintf("migration %s: commit", name), err)
		}
	}
	return nil
}

func jsonb(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// nullJSON stores an already-encoded JSON document, or SQL NULL when empty.
func nullJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

// ---- users ----

func (s *Store) CreateUser(ctx context.Context, u domain.User) error {
	vendorRole := u.VendorRole
	if vendorRole == "" {
		vendorRole = domain.VendorRoleOwner
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO users (id, email, password_hash, role, name, country, travel_style, interests, vendor_id, extra, created_at, vendor_role, phone, admin_group_id, demo_privilege, demo_location, demo_lat, demo_lng, email_verified_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18, CASE WHEN $19 THEN now() END)`,
		u.ID, u.Email, u.PasswordHash, u.Role, u.Name, u.Country, jsonb(u.TravelStyle),
		jsonb(u.Interests), u.VendorID, u.Extra, u.CreatedAt, vendorRole, u.Phone, u.AdminGroupID, u.DemoPrivilege, u.DemoLocation, u.DemoLat, u.DemoLng, u.EmailVerified)
	return wrapErr("CreateUser: insert into users", err)
}

// IsUniqueViolation reports whether err is Postgres refusing a write that
// would break a UNIQUE constraint or index (SQLSTATE 23505).
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func scanUser(row pgx.Row) (domain.User, error) {
	var u domain.User
	var travelStyle, interests []byte
	err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Name, &u.Country,
		&travelStyle, &interests, &u.VendorID, &u.Extra, &u.CreatedAt,
		&u.TOTPSecret, &u.TOTPPendingSecret, &u.TOTPEnabled, &u.TokenVersion,
		&u.ShareLocation, &u.Lat, &u.Lng, &u.LocationUpdatedAt,
		&u.Phone, &u.VendorRole, &u.NotifyRedemptions, &u.NotifyReviews, &u.NotifyPayouts, &u.NotifyGrowthTips, &u.NotifyWeeklyReport,
		&u.GoogleID, &u.AvatarURL, &u.PhoneVerified, &u.UsageAnalytics, &u.Publisher,
		&u.VisibleToGroup, &u.CountVibeVotes, &u.PersonalisedOffers,
		&u.DemoPrivilege, &u.DemoLocation, &u.DemoLat, &u.DemoLng, &u.AdminGroupID, &u.EmailVerified)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	if err != nil {
		return u, wrapErr("scanUser: read row", err)
	}
	json.Unmarshal(travelStyle, &u.TravelStyle)
	json.Unmarshal(interests, &u.Interests)
	return u, nil
}

const userCols = `id, email, password_hash, role, name, country, travel_style, interests, vendor_id, extra, created_at, totp_secret, totp_pending_secret, totp_enabled, token_version, share_location, lat, lng, location_updated_at, phone, vendor_role, notify_redemptions, notify_reviews, notify_payouts, notify_growth_tips, notify_weekly_report, google_id, avatar_url, phone_verified_at IS NOT NULL, usage_analytics, publisher, visible_to_group, count_vibe_votes, personalised_offers, COALESCE(demo_privilege, false), COALESCE(demo_location, ''), demo_lat, demo_lng, admin_group_id, email_verified_at IS NOT NULL`

func (s *Store) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE lower(email)=lower($1)`, email))
}

func (s *Store) UserByID(ctx context.Context, id string) (domain.User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id=$1`, id))
}

// UserByGoogleID looks up an account previously linked to a Google
// identity — used by the OAuth callback to find a returning user.
func (s *Store) UserByGoogleID(ctx context.Context, googleID string) (domain.User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE google_id=$1`, googleID))
}

// LinkUserGoogleID records a Google identity against an existing account
// (matched by email) the first time it signs in with Google.
func (s *Store) LinkUserGoogleID(ctx context.Context, userID, googleID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET google_id=$2 WHERE id=$1`, userID, googleID)
	return wrapErr("LinkUserGoogleID: update users", err)
}

func (s *Store) GetUserByAppleID(ctx context.Context, appleID string) (domain.User, error) {
	row := s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE apple_id = $1`, appleID)
	return scanUser(row)
}

func (s *Store) LinkUserAppleID(ctx context.Context, userID, appleID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET apple_id=$2 WHERE id=$1`, userID, appleID)
	return wrapErr("LinkUserAppleID: update users", err)
}

// UsersByIDs resolves group member IDs to full profiles (used to show real
// names/emails instead of bare IDs on the trip-invite sheet). Silently
// drops any ID that no longer matches a user rather than erroring — a
// group member who deleted their account shouldn't break the whole group.
func (s *Store) UsersByIDs(ctx context.Context, ids []string) ([]domain.User, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+userCols+` FROM users WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, wrapErr("UsersByIDs: query", err)
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UpdateUserProfile(ctx context.Context, id, name, country string, style, interests []string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET name=$2, country=$3, travel_style=$4, interests=$5 WHERE id=$1`,
		id, name, country, jsonb(style), jsonb(interests))
	return wrapErr("UpdateUserProfile: update users", err)
}

// UpdateUserPassword sets a new password hash and bumps token_version, since
// a password change — like a 2FA disable — should invalidate any session
// token issued before it (e.g. one leaked before the change).
func (s *Store) UpdateUserPassword(ctx context.Context, id, passwordHash string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET password_hash=$2, token_version=token_version+1 WHERE id=$1`,
		id, passwordHash)
	return wrapErr("UpdateUserPassword: update users", err)
}

// SetUserRole changes a user's role and bumps token_version, so tokens
// issued under the old role stop working.
func (s *Store) SetUserRole(ctx context.Context, id string, role domain.Role) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET role=$2, token_version=token_version+1 WHERE id=$1`, id, role)
	return wrapErr("SetUserRole: update users", err)
}

// LockUsersByEmail makes every account whose email matches the LIKE
// pattern (except keepEmail) impossible to log into. '!locked' is not a
// bcrypt hash, so no password matches it. It also signs those accounts out
// everywhere. Accounts that are already locked are skipped, so it's cheap
// to run at every boot. Returns how many were newly locked.
func (s *Store) LockUsersByEmail(ctx context.Context, pattern, keepEmail string) (int64, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return 0, wrapErr("LockUsersByEmail: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx,
		`UPDATE users SET password_hash='!locked', token_version=token_version+1
		WHERE email LIKE $1 AND lower(email) <> lower($2) AND password_hash <> '!locked'`,
		pattern, keepEmail)
	if err != nil {
		return 0, wrapErr("LockUsersByEmail: update users", err)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE user_sessions SET revoked_at=now() WHERE revoked_at IS NULL
		AND user_id IN (SELECT id FROM users WHERE email LIKE $1 AND lower(email) <> lower($2))`,
		pattern, keepEmail); err != nil {
		return 0, wrapErr("LockUsersByEmail: update user_sessions", err)
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}

// UpdateUserEmail changes the login email. Callers check uniqueness first;
// the users.email UNIQUE constraint still guards against a race.
//
// A new address is unconfirmed, so email_verified_at is cleared when the
// email actually changes (not for a change of case only).
func (s *Store) UpdateUserEmail(ctx context.Context, id, email string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET email=$2,
		email_verified_at = CASE WHEN lower(email) = lower($2) THEN email_verified_at END
		WHERE id=$1`, id, email)
	return wrapErr("UpdateUserEmail: update users", err)
}

// LockUserPassword makes the account impossible to log into with any
// password ('!locked' is not a bcrypt hash) and bumps token_version, until
// a password is set again (e.g. through a reset link).
func (s *Store) LockUserPassword(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET password_hash='!locked', token_version=token_version+1 WHERE id=$1`, id)
	return wrapErr("LockUserPassword: update users", err)
}

// AdminPermissions lists the extra powers granted to an admin (see
// migration 042 and 054). Combines direct user permissions and inherited group permissions.
// Super-admins hold every permission implicitly; that's checked by the caller, not stored here.
func (s *Store) AdminPermissions(ctx context.Context, userID string) ([]string, error) {
	var userPerms []string
	var groupPerms []string
	err := s.Pool.QueryRow(ctx, `
		SELECT COALESCE(u.admin_permissions, '{}'), COALESCE(g.permissions, '{}')
		FROM users u
		LEFT JOIN admin_groups g ON g.id = u.admin_group_id
		WHERE u.id=$1`, userID).Scan(&userPerms, &groupPerms)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, wrapErr("AdminPermissions: select from users", err)
	}
	merged := make([]string, 0, len(userPerms)+len(groupPerms))
	seen := make(map[string]bool)
	for _, p := range groupPerms {
		if !seen[p] && p != "" {
			seen[p] = true
			merged = append(merged, p)
		}
	}
	for _, p := range userPerms {
		if !seen[p] && p != "" {
			seen[p] = true
			merged = append(merged, p)
		}
	}
	return merged, nil
}

// SetAdminPermission grants or removes one permission, without duplicates.
func (s *Store) SetAdminPermission(ctx context.Context, userID, perm string, on bool) error {
	q := `UPDATE users SET admin_permissions=array_remove(admin_permissions, $2) WHERE id=$1`
	if on {
		q = `UPDATE users SET admin_permissions=array_append(array_remove(admin_permissions, $2), $2) WHERE id=$1`
	}
	tag, err := s.Pool.Exec(ctx, q, userID, perm)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("SetAdminPermission: exec", err)
}

// SetAdminPermissions replaces all permissions for an admin account.
func (s *Store) SetAdminPermissions(ctx context.Context, userID string, perms []string) error {
	if perms == nil {
		perms = []string{}
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE users SET admin_permissions=$2 WHERE id=$1 AND role='admin'`, userID, perms)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("SetAdminPermissions: update users", err)
}

// ListAdminUsers returns all admin accounts, their groups, permissions, and activity.
func (s *Store) ListAdminUsers(ctx context.Context) ([]domain.AdminAccessUser, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT u.id, COALESCE(u.name, ''), u.email, u.role, COALESCE(u.admin_permissions, '{}'),
		       (SELECT COUNT(*) FROM user_sessions us
		        WHERE us.user_id = u.id AND us.revoked_at IS NULL AND us.expires_at > now()),
		       (SELECT MAX(us.last_used_at) FROM user_sessions us WHERE us.user_id = u.id),
		       u.created_at,
		       u.admin_group_id,
		       COALESCE(g.name, ''),
		       u.totp_enabled
		FROM users u
		LEFT JOIN admin_groups g ON g.id = u.admin_group_id
		WHERE u.role = 'admin'
		ORDER BY u.created_at ASC`)
	if err != nil {
		return nil, wrapErr("ListAdminUsers: select from users", err)
	}
	defer rows.Close()
	out := []domain.AdminAccessUser{}
	for rows.Next() {
		var u domain.AdminAccessUser
		var perms []string
		if err := rows.Scan(&u.ID, &u.Name, &u.Email, &u.Role, &perms, &u.ActiveSessions, &u.LastActiveAt, &u.CreatedAt, &u.AdminGroupID, &u.AdminGroupName, &u.TOTPEnabled); err != nil {
			return nil, wrapErr("ListAdminUsers: read row", err)
		}
		if perms == nil {
			perms = []string{}
		}
		u.AdminPermissions = perms
		out = append(out, u)
	}
	return out, rows.Err()
}

// ListAdminGroups returns all access control groups with member counts.
func (s *Store) ListAdminGroups(ctx context.Context) ([]domain.AdminGroup, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT g.id, g.name, g.description, g.icon, g.is_system, g.permissions, g.created_at, g.updated_at,
		       COUNT(u.id)
		FROM admin_groups g
		LEFT JOIN users u ON u.admin_group_id = g.id AND u.role = 'admin'
		GROUP BY g.id
		ORDER BY g.is_system DESC, g.name ASC`)
	if err != nil {
		return nil, wrapErr("ListAdminGroups: select from admin_groups", err)
	}
	defer rows.Close()
	out := []domain.AdminGroup{}
	for rows.Next() {
		var g domain.AdminGroup
		var perms []string
		if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.Icon, &g.IsSystem, &perms, &g.CreatedAt, &g.UpdatedAt, &g.MemberCount); err != nil {
			return nil, wrapErr("ListAdminGroups: read row", err)
		}
		if perms == nil {
			perms = []string{}
		}
		g.Permissions = perms
		out = append(out, g)
	}
	return out, rows.Err()
}

// AdminGroupByID returns one access control group by ID.
func (s *Store) AdminGroupByID(ctx context.Context, id string) (domain.AdminGroup, error) {
	var g domain.AdminGroup
	var perms []string
	err := s.Pool.QueryRow(ctx, `
		SELECT id, name, description, icon, is_system, permissions, created_at, updated_at
		FROM admin_groups WHERE id = $1`, id).
		Scan(&g.ID, &g.Name, &g.Description, &g.Icon, &g.IsSystem, &perms, &g.CreatedAt, &g.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, wrapErr("AdminGroupByID: select from admin_groups", err)
	}
	if perms == nil {
		perms = []string{}
	}
	g.Permissions = perms
	return g, nil
}

// CreateAdminGroup inserts a new access control group.
func (s *Store) CreateAdminGroup(ctx context.Context, g domain.AdminGroup) error {
	if g.Permissions == nil {
		g.Permissions = []string{}
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO admin_groups (id, name, description, icon, is_system, permissions, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		g.ID, g.Name, g.Description, g.Icon, g.IsSystem, g.Permissions, g.CreatedAt, g.UpdatedAt)
	return wrapErr("CreateAdminGroup: insert into admin_groups", err)
}

// UpdateAdminGroup updates a custom access control group's details and permissions.
func (s *Store) UpdateAdminGroup(ctx context.Context, g domain.AdminGroup) error {
	if g.Permissions == nil {
		g.Permissions = []string{}
	}
	tag, err := s.Pool.Exec(ctx, `
		UPDATE admin_groups
		SET name = $2, description = $3, icon = $4, permissions = $5, updated_at = now()
		WHERE id = $1`,
		g.ID, g.Name, g.Description, g.Icon, g.Permissions)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("UpdateAdminGroup: update admin_groups", err)
}

// DeleteAdminGroup deletes a custom group if it is not a system group.
func (s *Store) DeleteAdminGroup(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM admin_groups WHERE id = $1 AND is_system = false`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("DeleteAdminGroup: delete from admin_groups", err)
}

// SetUserAdminGroup reassigns an admin user to an access control group.
func (s *Store) SetUserAdminGroup(ctx context.Context, userID string, groupID *string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE users SET admin_group_id = $2 WHERE id = $1 AND role = 'admin'`, userID, groupID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("SetUserAdminGroup: update users", err)
}

// SetUserPublisher lets the account write travel content in the Command
// Center, or stops it. Their posts stay either way.
func (s *Store) SetUserPublisher(ctx context.Context, userID string, on bool) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE users SET publisher=$2 WHERE id=$1`, userID, on)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("SetUserPublisher: update users", err)
}

// SetUserDemoPrivilege toggles demo privilege and optional location name and coordinates.
func (s *Store) SetUserDemoPrivilege(ctx context.Context, userID string, on bool, location string, lat, lng *float64) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE users SET demo_privilege=$2, demo_location=$3, demo_lat=$4, demo_lng=$5 WHERE id=$1`, userID, on, location, lat, lng)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("SetUserDemoPrivilege: update users", err)
}

// SetShareLocation toggles the traveller's nearby-travellers consent. When
// turned off, any previously reported position is cleared immediately
// rather than left stale and merely unqueried.
func (s *Store) SetShareLocation(ctx context.Context, id string, share bool) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET share_location=$2, lat=CASE WHEN $2 THEN lat ELSE NULL END,
			lng=CASE WHEN $2 THEN lng ELSE NULL END,
			location_updated_at=CASE WHEN $2 THEN location_updated_at ELSE NULL END
		WHERE id=$1`,
		id, share)
	return wrapErr("SetShareLocation: update users", err)
}

// SetUsageAnalytics saves the traveller's "Usage analytics" switch. Turning
// it off also deletes the rough areas and matching activity recorded for
// them so far.
func (s *Store) SetUsageAnalytics(ctx context.Context, id string, on bool) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("SetUsageAnalytics: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE users SET usage_analytics=$2 WHERE id=$1`, id, on); err != nil {
		return wrapErr("SetUsageAnalytics: update users", err)
	}
	if !on {
		if _, err := tx.Exec(ctx, `DELETE FROM traveller_presence WHERE user_id=$1`, id); err != nil {
			return wrapErr("SetUsageAnalytics: delete from traveller_presence", err)
		}
		// And their matching activity log (engine_events.go).
		if _, err := tx.Exec(ctx, `DELETE FROM engine_events WHERE user_id=$1`, id); err != nil {
			return wrapErr("SetUsageAnalytics: delete from engine_events", err)
		}
	}
	return wrapErr("SetUsageAnalytics: commit", tx.Commit(ctx))
}

// SetVisibleToGroup toggles whether the traveller appears in group member lists.
func (s *Store) SetVisibleToGroup(ctx context.Context, id string, visible bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET visible_to_group=$2 WHERE id=$1`, id, visible)
	return wrapErr("SetVisibleToGroup: update users", err)
}

// SetCountVibeVotes toggles whether the traveller's vibe votes count in public stats.
func (s *Store) SetCountVibeVotes(ctx context.Context, id string, count bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET count_vibe_votes=$2 WHERE id=$1`, id, count)
	return wrapErr("SetCountVibeVotes: update users", err)
}

// SetPersonalisedOffers toggles personalised offers/marketing.
func (s *Store) SetPersonalisedOffers(ctx context.Context, id string, personalised bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET personalised_offers=$2 WHERE id=$1`, id, personalised)
	return wrapErr("SetPersonalisedOffers: update users", err)
}

// RecordTravellerPresence notes the rough area (a cell of degrees x 100,
// about 1.1 km) a traveller is using the app from, once per cell per UTC
// day — only for travellers, and only while their usage analytics is on.
// The exact position is never stored.
func (s *Store) RecordTravellerPresence(ctx context.Context, userID string, lat, lng float64) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO traveller_presence (user_id, day, cell_lat, cell_lng)
		SELECT id, (now() AT TIME ZONE 'UTC')::date, round($2::float8 * 100)::int, round($3::float8 * 100)::int
		FROM users WHERE id=$1 AND role='traveller' AND usage_analytics
		ON CONFLICT DO NOTHING`, userID, lat, lng)
	return wrapErr("RecordTravellerPresence: insert into traveller_presence", err)
}

// PruneTravellerPresence deletes recorded areas from before the given day.
func (s *Store) PruneTravellerPresence(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM traveller_presence WHERE day < $1::date`, before.UTC().Format("2006-01-02"))
	if err != nil {
		return 0, wrapErr("PruneTravellerPresence: delete from traveller_presence", err)
	}
	return tag.RowsAffected(), nil
}

// UpdateUserLocation records the traveller's current position. Callers
// must check share_location themselves first (see handleUpdateMyLocation) —
// this just writes whatever it's given.
func (s *Store) UpdateUserLocation(ctx context.Context, id string, lat, lng float64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET lat=$2, lng=$3, location_updated_at=now() WHERE id=$1`,
		id, lat, lng)
	return wrapErr("UpdateUserLocation: update users", err)
}

// DeleteUser deletes a user record by ID.
func (s *Store) DeleteUser(ctx context.Context, id string) error {
	res, err := s.Pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, id)
	if err != nil {
		return wrapErr("DeleteUser: delete from users", err)
	}
	if res.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// NearbyTraveller is the coarse, privacy-conscious shape returned by
// NearbyTravellers — never another traveller's exact lat/lng, just enough
// to show them as a nearby pin at a rounded distance.
type NearbyTraveller struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	TravelStyle []string `json:"travelStyle"`
	DistanceKm  float64  `json:"distanceKm"`
}

// NearbyTravellers finds other opted-in, recently-active travellers within
// radiusKm of (lat, lng), nearest first. "Recently active" means a location
// report in the last 15 minutes — older reports are treated as stale and
// excluded rather than shown at a wrong position.
func (s *Store) NearbyTravellers(ctx context.Context, callerID string, lat, lng, radiusKm float64) ([]NearbyTraveller, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, name, travel_style, distance_km FROM (
			SELECT id, name, travel_style,
				6371 * acos(LEAST(1, GREATEST(-1,
					cos(radians($1)) * cos(radians(lat)) * cos(radians(lng) - radians($2))
					+ sin(radians($1)) * sin(radians(lat))
				))) AS distance_km
			FROM users
			WHERE share_location = true
				AND id != $3
				AND lat IS NOT NULL AND lng IS NOT NULL
				AND location_updated_at > now() - interval '15 minutes'
		) nearby
		WHERE distance_km <= $4
		ORDER BY distance_km ASC`,
		lat, lng, callerID, radiusKm)
	if err != nil {
		return nil, wrapErr("NearbyTravellers: select", err)
	}
	defer rows.Close()
	out := []NearbyTraveller{}
	for rows.Next() {
		var t NearbyTraveller
		var travelStyle []byte
		if err := rows.Scan(&t.ID, &t.Name, &travelStyle, &t.DistanceKm); err != nil {
			return nil, wrapErr("NearbyTravellers: read row", err)
		}
		json.Unmarshal(travelStyle, &t.TravelStyle)
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateUserContact updates the vendor account settings page's editable
// fields. Callers must check email uniqueness themselves first (see
// handleUpdateMyContact) — this just writes whatever it's given.
// phoneChanged clears the number's verification and any code in flight.
func (s *Store) UpdateUserContact(ctx context.Context, id, name, email, phone string, phoneChanged bool) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("UpdateUserContact: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx,
		`UPDATE users SET name=$2, email=$3, phone=$4,
			phone_verified_at = CASE WHEN $5 THEN NULL ELSE phone_verified_at END
		WHERE id=$1`,
		id, name, email, phone, phoneChanged); err != nil {
		return wrapErr("UpdateUserContact: update users", err)
	}
	if phoneChanged {
		if _, err := tx.Exec(ctx, `DELETE FROM phone_verifications WHERE user_id=$1`, id); err != nil {
			return wrapErr("UpdateUserContact: delete from phone_verifications", err)
		}
	}
	return wrapErr("UpdateUserContact: commit", tx.Commit(ctx))
}

// UpdateNotificationPrefs saves the account page's notification toggles.
// weeklyReport is optional so clients that predate the toggle don't switch
// the report off by omitting it.
func (s *Store) UpdateNotificationPrefs(ctx context.Context, id string, redemptions, reviews, payouts, growthTips bool, weeklyReport *bool) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET notify_redemptions=$2, notify_reviews=$3, notify_payouts=$4, notify_growth_tips=$5,
			notify_weekly_report=COALESCE($6, notify_weekly_report) WHERE id=$1`,
		id, redemptions, reviews, payouts, growthTips, weeklyReport)
	return wrapErr("UpdateNotificationPrefs: update users", err)
}

// VendorTeamMembers lists everyone (owner + staff) currently attached to a
// vendor account, oldest first (so the owner — always created first —
// naturally sorts to the top).
func (s *Store) VendorTeamMembers(ctx context.Context, vendorID string) ([]domain.User, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+userCols+` FROM users WHERE vendor_id=$1 ORDER BY created_at ASC`, vendorID)
	if err != nil {
		return nil, wrapErr("VendorTeamMembers: query", err)
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// RemoveVendorTeamMember detaches a staff or manager member from the
// vendor account (clears vendor_id/role rather than deleting the account
// outright, so their login persists but loses all vendor access) — scoped
// to vendorID and vendor_role<>'owner' so an owner can't be removed this way.
func (s *Store) RemoveVendorTeamMember(ctx context.Context, vendorID, userID string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("RemoveVendorTeamMember: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	// token_version bump and ended sessions: the removed member's tokens
	// still name this vendor, so they must stop working now, not at expiry.
	tag, err := tx.Exec(ctx,
		`UPDATE users SET vendor_id=NULL, vendor_role='', token_version=token_version+1
		 WHERE id=$1 AND vendor_id=$2 AND vendor_role<>$3`,
		userID, vendorID, domain.VendorRoleOwner)
	if err != nil {
		return wrapErr("RemoveVendorTeamMember: update users", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx,
		`UPDATE user_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, userID); err != nil {
		return wrapErr("RemoveVendorTeamMember: update user_sessions", err)
	}
	return wrapErr("RemoveVendorTeamMember: commit", tx.Commit(ctx))
}

// ErrSeatLimit is returned when a vendor's plan has no free team seat.
var ErrSeatLimit = errors.New("no free team seats on this plan")

// seatsInUseSQL counts a vendor's team seats: members other than the
// owner, plus invites still waiting to be accepted (not revoked, not
// expired), since each of those will take a seat when accepted.
const seatsInUseSQL = `
	SELECT (SELECT count(*) FROM users WHERE vendor_id = $1 AND vendor_role IN ('manager', 'staff'))
	     + (SELECT count(*) FROM vendor_invites
	        WHERE vendor_id = $1 AND accepted_at IS NULL AND revoked = false AND expires_at > now())`

// VendorSeatsInUse counts the team seats a vendor is using.
func (s *Store) VendorSeatsInUse(ctx context.Context, vendorID string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, seatsInUseSQL, vendorID).Scan(&n)
	return n, wrapErr("VendorSeatsInUse: query row", err)
}

// CreateVendorInviteWithinSeats stores an invite if the vendor has a free
// team seat (seats < 0 means unlimited), else returns ErrSeatLimit. A
// per-vendor advisory lock keeps two invites from taking the last seat.
func (s *Store) CreateVendorInviteWithinSeats(ctx context.Context, inv domain.VendorInvite, seats int) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("CreateVendorInviteWithinSeats: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('team_seats:' || $1))`, inv.VendorID); err != nil {
		return wrapErr("CreateVendorInviteWithinSeats: select", err)
	}
	if seats >= 0 {
		var used int
		if err := tx.QueryRow(ctx, seatsInUseSQL, inv.VendorID).Scan(&used); err != nil {
			return wrapErr("CreateVendorInviteWithinSeats: query row", err)
		}
		if used >= seats {
			return ErrSeatLimit
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO vendor_invites (id, vendor_id, code, email, role, created_by, created_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		inv.ID, inv.VendorID, inv.Code, inv.Email, inv.Role, inv.CreatedBy, inv.CreatedAt, inv.ExpiresAt); err != nil {
		return wrapErr("CreateVendorInviteWithinSeats: insert into vendor_invites", err)
	}
	return wrapErr("CreateVendorInviteWithinSeats: commit", tx.Commit(ctx))
}

// CreateVendorInvite stores a freshly generated invite code.
func (s *Store) CreateVendorInvite(ctx context.Context, inv domain.VendorInvite) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO vendor_invites (id, vendor_id, code, email, role, created_by, created_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		inv.ID, inv.VendorID, inv.Code, inv.Email, inv.Role, inv.CreatedBy, inv.CreatedAt, inv.ExpiresAt)
	return wrapErr("CreateVendorInvite: insert into vendor_invites", err)
}

func scanVendorInvite(row pgx.Row) (domain.VendorInvite, error) {
	var inv domain.VendorInvite
	err := row.Scan(&inv.ID, &inv.VendorID, &inv.Code, &inv.Email, &inv.Role, &inv.CreatedBy, &inv.CreatedAt,
		&inv.ExpiresAt, &inv.AcceptedAt, &inv.AcceptedUserID, &inv.Revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return inv, ErrNotFound
	}
	return inv, wrapErr("scanVendorInvite: read row", err)
}

const vendorInviteCols = `id, vendor_id, code, email, role, created_by, created_at, expires_at, accepted_at, accepted_user_id, revoked`

func (s *Store) VendorInviteByCode(ctx context.Context, code string) (domain.VendorInvite, error) {
	return scanVendorInvite(s.Pool.QueryRow(ctx, `SELECT `+vendorInviteCols+` FROM vendor_invites WHERE code=$1`, code))
}

// VendorInvites lists still-pending (not accepted, not revoked) invites for
// a vendor — expired-but-otherwise-pending ones are included so the owner
// can see and clean them up, rather than having them vanish silently.
func (s *Store) VendorInvites(ctx context.Context, vendorID string) ([]domain.VendorInvite, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+vendorInviteCols+` FROM vendor_invites WHERE vendor_id=$1 AND accepted_at IS NULL AND revoked=false ORDER BY created_at DESC`,
		vendorID)
	if err != nil {
		return nil, wrapErr("VendorInvites: query", err)
	}
	defer rows.Close()
	var out []domain.VendorInvite
	for rows.Next() {
		inv, err := scanVendorInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (s *Store) AcceptVendorInvite(ctx context.Context, id, userID string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE vendor_invites SET accepted_at=now(), accepted_user_id=$2 WHERE id=$1`, id, userID)
	return wrapErr("AcceptVendorInvite: update vendor_invites", err)
}

// RevokeVendorInvite is scoped to vendorID so one vendor's owner can't
// revoke another vendor's invite by guessing an id.
func (s *Store) RevokeVendorInvite(ctx context.Context, id, vendorID string) error {
	tag, err := s.Pool.Exec(ctx,
		`UPDATE vendor_invites SET revoked=true WHERE id=$1 AND vendor_id=$2`, id, vendorID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("RevokeVendorInvite: update vendor_invites", err)
}

// CreateVendorProfileGrant stores a freshly generated PIN grant (hash only —
// the raw PIN is never persisted).
func (s *Store) CreateVendorProfileGrant(ctx context.Context, g domain.VendorProfileGrant) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO vendor_profile_grants (id, vendor_id, grantee_id, created_by, pin_hash, duration_mins, created_at, pin_expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		g.ID, g.VendorID, g.GranteeID, g.CreatedBy, g.PinHash, g.DurationMins, g.CreatedAt, g.PinExpiresAt)
	return wrapErr("CreateVendorProfileGrant: insert into vendor_profile_grants", err)
}

const vendorProfileGrantCols = `id, vendor_id, grantee_id, created_by, pin_hash, duration_mins, created_at, pin_expires_at, redeemed_at, access_expires_at, revoked_at, revoked_by`

func scanVendorProfileGrant(row pgx.Row) (domain.VendorProfileGrant, error) {
	var g domain.VendorProfileGrant
	var revokedBy *string
	err := row.Scan(&g.ID, &g.VendorID, &g.GranteeID, &g.CreatedBy, &g.PinHash, &g.DurationMins, &g.CreatedAt,
		&g.PinExpiresAt, &g.RedeemedAt, &g.AccessExpiresAt, &g.RevokedAt, &revokedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotFound
	}
	if revokedBy != nil {
		g.RevokedBy = *revokedBy
	}
	return g, wrapErr("scanVendorProfileGrant: read row", err)
}

func (s *Store) VendorProfileGrantByID(ctx context.Context, id string) (domain.VendorProfileGrant, error) {
	return scanVendorProfileGrant(s.Pool.QueryRow(ctx, `SELECT `+vendorProfileGrantCols+` FROM vendor_profile_grants WHERE id=$1`, id))
}

// RedeemVendorProfileGrant marks a grant as redeemed and starts its access
// window (redeemed_at + duration_mins) — scoped to id only; callers must
// have already verified the PIN and ownership before calling this.
func (s *Store) RedeemVendorProfileGrant(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE vendor_profile_grants
		SET redeemed_at=now(), access_expires_at=now() + make_interval(mins => duration_mins)
		WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("RedeemVendorProfileGrant: update vendor_profile_grants", err)
}

// ActiveVendorProfileGrant reports whether granteeID currently has a
// redeemed, unrevoked, unexpired grant on vendorID — the real authorization
// check used by requireBusinessProfileAccess.
func (s *Store) ActiveVendorProfileGrant(ctx context.Context, vendorID, granteeID string) (bool, error) {
	var exists bool
	err := s.Pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM vendor_profile_grants
			WHERE vendor_id=$1 AND grantee_id=$2 AND revoked_at IS NULL
			  AND access_expires_at IS NOT NULL AND access_expires_at > now()
		)`, vendorID, granteeID).Scan(&exists)
	return exists, wrapErr("ActiveVendorProfileGrant: select", err)
}

// LatestVendorProfileGrantForUser returns the most recent non-revoked grant
// for a grantee on a vendor (pending-PIN or active), for the Profile page's
// countdown/PIN-entry UI.
func (s *Store) LatestVendorProfileGrantForUser(ctx context.Context, vendorID, granteeID string) (domain.VendorProfileGrant, error) {
	return scanVendorProfileGrant(s.Pool.QueryRow(ctx, `
		SELECT `+vendorProfileGrantCols+` FROM vendor_profile_grants
		WHERE vendor_id=$1 AND grantee_id=$2 AND revoked_at IS NULL
		ORDER BY created_at DESC LIMIT 1`, vendorID, granteeID))
}

// VendorProfileGrants lists all grants for a vendor (any status), newest
// first, so an owner can see and revoke pending or active ones.
func (s *Store) VendorProfileGrants(ctx context.Context, vendorID string) ([]domain.VendorProfileGrant, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+vendorProfileGrantCols+` FROM vendor_profile_grants WHERE vendor_id=$1 ORDER BY created_at DESC`, vendorID)
	if err != nil {
		return nil, wrapErr("VendorProfileGrants: query", err)
	}
	defer rows.Close()
	var out []domain.VendorProfileGrant
	for rows.Next() {
		g, err := scanVendorProfileGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// RevokeVendorProfileGrant is scoped to vendorID so one vendor's owner can't
// revoke another vendor's grant by guessing an id.
func (s *Store) RevokeVendorProfileGrant(ctx context.Context, id, vendorID, revokedBy string) error {
	tag, err := s.Pool.Exec(ctx,
		`UPDATE vendor_profile_grants SET revoked_at=now(), revoked_by=$3 WHERE id=$1 AND vendor_id=$2`, id, vendorID, revokedBy)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("RevokeVendorProfileGrant: update vendor_profile_grants", err)
}

// AdminVendorGrantView is a joined, display-ready row for the platform
// admin's cross-vendor grant list — status is computed here rather than
// stored, since "active"/"pending"/"expired"/"revoked" all derive from the
// same timestamp columns.
type AdminVendorGrantView struct {
	domain.VendorProfileGrant
	VendorName  string `json:"vendorName"`
	GranteeName string `json:"granteeName"`
	OwnerName   string `json:"ownerName"`
	Status      string `json:"status"`
}

// AdminListVendorProfileGrants lists grants across all vendors, optionally
// filtered by computed status ("active", "pending", or "" for all).
func (s *Store) AdminListVendorProfileGrants(ctx context.Context, status string) ([]AdminVendorGrantView, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT g.id, g.vendor_id, g.grantee_id, g.created_by, g.pin_hash, g.duration_mins, g.created_at,
		       g.pin_expires_at, g.redeemed_at, g.access_expires_at, g.revoked_at, g.revoked_by,
		       v.name, grantee.name, owner.name
		FROM vendor_profile_grants g
		JOIN vendors v ON v.id = g.vendor_id
		JOIN users grantee ON grantee.id = g.grantee_id
		JOIN users owner ON owner.id = g.created_by
		ORDER BY g.created_at DESC`)
	if err != nil {
		return nil, wrapErr("AdminListVendorProfileGrants: select from vendor_profile_grants", err)
	}
	defer rows.Close()
	// Initialised (not nil) so an empty result serialises to JSON [] rather
	// than null — the admin Access-grants page does grants.filter() and a
	// null crashes it. Matches AdminSearch/AdminNotifications.
	out := []AdminVendorGrantView{}
	for rows.Next() {
		var v AdminVendorGrantView
		var revokedBy *string
		if err := rows.Scan(&v.ID, &v.VendorID, &v.GranteeID, &v.CreatedBy, &v.PinHash, &v.DurationMins, &v.CreatedAt,
			&v.PinExpiresAt, &v.RedeemedAt, &v.AccessExpiresAt, &v.RevokedAt, &revokedBy,
			&v.VendorName, &v.GranteeName, &v.OwnerName); err != nil {
			return nil, wrapErr("AdminListVendorProfileGrants: read row", err)
		}
		if revokedBy != nil {
			v.RevokedBy = *revokedBy
		}
		v.Status = vendorGrantStatus(v.VendorProfileGrant)
		if status == "" || status == v.Status {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

func vendorGrantStatus(g domain.VendorProfileGrant) string {
	now := time.Now()
	switch {
	case g.RevokedAt != nil:
		return "revoked"
	case g.AccessExpiresAt != nil && g.AccessExpiresAt.After(now):
		return "active"
	case g.RedeemedAt == nil && g.PinExpiresAt.After(now):
		return "pending"
	default:
		return "expired"
	}
}

// AdminAdjustVendorProfileGrant extends (positive) or shortens (negative)
// whichever expiry is currently in play — access_expires_at once redeemed,
// otherwise pin_expires_at — clamped so it can never be pushed before now
// (use revoke for an immediate cutoff instead).
func (s *Store) AdminAdjustVendorProfileGrant(ctx context.Context, id string, minutesDelta int) error {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE vendor_profile_grants SET
			access_expires_at = CASE WHEN redeemed_at IS NOT NULL
				THEN GREATEST(now(), access_expires_at + make_interval(mins => $2)) END,
			pin_expires_at = CASE WHEN redeemed_at IS NULL
				THEN GREATEST(now(), pin_expires_at + make_interval(mins => $2))
				ELSE pin_expires_at END
		WHERE id=$1`, id, minutesDelta)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("AdminAdjustVendorProfileGrant: update vendor_profile_grants", err)
}

// ---- password reset ----

// ResetToken is never returned with its raw token — only token_hash is
// stored/compared, same never-store-the-secret pattern as TOTP secrets.
type ResetToken struct {
	ID        string
	UserID    string
	ExpiresAt time.Time
	UsedAt    *time.Time
}

func (s *Store) CreatePasswordResetToken(ctx context.Context, id, userID, tokenHash string, expiresAt time.Time) error {
	// Purge any existing tokens for this user and any globally expired tokens
	// so only the latest valid reset link exists in the database.
	if _, err := s.Pool.Exec(ctx,
		`DELETE FROM password_reset_tokens WHERE user_id=$1 OR expires_at < now()`,
		userID); err != nil {
		// Best effort: the new link still goes out, but older links stay
		// valid until they expire, so say so.
		log.Printf("store: purge old password reset links failed, earlier links stay valid until they expire (user_id=%s): %v", userID, err)
	}
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO password_reset_tokens (id, user_id, token_hash, expires_at) VALUES ($1,$2,$3,$4)`,
		id, userID, tokenHash, expiresAt)
	return wrapErr("CreatePasswordResetToken: insert into password_reset_tokens", err)
}

// InvalidatePasswordResetTokens purges every reset link for the user.
// as used. Called when an admin moves the account to a new email, since
// earlier links went to the old inbox.
func (s *Store) InvalidatePasswordResetTokens(ctx context.Context, userID string) error {
	_, err := s.Pool.Exec(ctx,
		`DELETE FROM password_reset_tokens WHERE user_id=$1`, userID)
	return wrapErr("InvalidatePasswordResetTokens: delete from password_reset_tokens", err)
}

func (s *Store) PasswordResetTokenByHash(ctx context.Context, tokenHash string) (ResetToken, error) {
	var t ResetToken
	err := s.Pool.QueryRow(ctx,
		`SELECT id, user_id, expires_at, used_at FROM password_reset_tokens WHERE token_hash=$1`, tokenHash,
	).Scan(&t.ID, &t.UserID, &t.ExpiresAt, &t.UsedAt)
	err = s.checkAndPurgeResetToken(ctx, &t, err)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func (s *Store) MarkPasswordResetTokenUsed(ctx context.Context, id string) error {
	// Delete the token immediately upon usage to prevent token reuse or retention.
	_, err := s.Pool.Exec(ctx, `DELETE FROM password_reset_tokens WHERE id=$1`, id)
	return wrapErr("MarkPasswordResetTokenUsed: delete from password_reset_tokens", err)
}

func (s *Store) checkAndPurgeResetToken(ctx context.Context, t *ResetToken, err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return wrapErr("PasswordResetTokenByHash: select from password_reset_tokens", err)
	}
	if t.UsedAt != nil || time.Now().After(t.ExpiresAt) {
		if _, err := s.Pool.Exec(ctx, `DELETE FROM password_reset_tokens WHERE id=$1`, t.ID); err != nil {
			// The token is refused either way; the row is only left behind.
			log.Printf("store: delete used or expired password reset token failed (token_id=%s user_id=%s): %v", t.ID, t.UserID, err)
		}
		return ErrNotFound
	}
	return nil
}

// SetUserTOTPPending stores a freshly generated (not yet active) secret.
func (s *Store) SetUserTOTPPending(ctx context.Context, id, pendingSecret string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET totp_pending_secret=$2 WHERE id=$1`, id, pendingSecret)
	return wrapErr("SetUserTOTPPending: update users", err)
}

// EnableUserTOTP promotes the pending secret to active and clears it.
func (s *Store) EnableUserTOTP(ctx context.Context, id, secret string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET totp_secret=$2, totp_pending_secret='', totp_enabled=true WHERE id=$1`,
		id, secret)
	return wrapErr("EnableUserTOTP: update users", err)
}

// DisableUserTOTP clears both secrets, turns 2FA off, and bumps
// token_version so any session token issued while 2FA was still active
// (e.g. one leaked before this call) stops being accepted immediately.
func (s *Store) DisableUserTOTP(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE users SET totp_secret='', totp_pending_secret='', totp_enabled=false, token_version=token_version+1 WHERE id=$1`, id)
	return wrapErr("DisableUserTOTP: update users", err)
}

// UserTokenVersion fetches just the token_version column, for cheap
// per-request revocation checks in Server.Authenticated.
func (s *Store) UserTokenVersion(ctx context.Context, id string) (int, error) {
	var v int
	err := s.Pool.QueryRow(ctx, `SELECT token_version FROM users WHERE id=$1`, id).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return v, wrapErr("UserTokenVersion: select from users", err)
}

// ---- vendors ----

const vendorCols = `id, name, category, town, country, region_id, owner, status, priority, docs, photos, wifi_score, flags, note, tier, profile, menu, submitted_at, lat, lng, br_cert_number, br_cert_ocr_status, br_cert_verify_status, br_cert_company_name, br_cert_message, br_cert_attempts, br_cert_verified_at, google_place_id, kind`

func scanVendor(row pgx.Row) (domain.Vendor, error) {
	var v domain.Vendor
	var flags []byte
	err := row.Scan(&v.ID, &v.Name, &v.Category, &v.Town, &v.Country, &v.RegionID, &v.Owner, &v.Status,
		&v.Priority, &v.Docs, &v.Photos, &v.WifiScore, &flags, &v.Note, &v.Tier,
		&v.Profile, &v.Menu, &v.SubmittedAt, &v.Lat, &v.Lng,
		&v.BRCertNumber, &v.BRCertOCRStatus, &v.BRCertVerifyStatus, &v.BRCertCompanyName,
		&v.BRCertMessage, &v.BRCertAttempts, &v.BRCertVerifiedAt, &v.GooglePlaceID, &v.Kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	if err != nil {
		return v, wrapErr("scanVendor: read row", err)
	}
	json.Unmarshal(flags, &v.Flags)
	return v, nil
}

// execer is what both the pool and a transaction offer, so a write can run
// standalone or as one step of a larger transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func (s *Store) UpsertVendor(ctx context.Context, v domain.Vendor) error {
	return upsertVendor(ctx, s.Pool, v)
}

func upsertVendor(ctx context.Context, q execer, v domain.Vendor) error {
	if v.Country == "" {
		// Matches migration 009's column default — callers that don't know
		// or haven't been updated to set this (seed/gendata scripts, older
		// code paths) shouldn't silently write an empty string instead of
		// the correct default.
		v.Country = "LK"
	}
	if strings.TrimSpace(v.Category) == "" {
		// Same normalisation migration 032 applied to existing rows: the
		// fk_vendors_category constraint has no "" row, so an unset category
		// would otherwise fail the whole insert.
		v.Category = "uncategorized"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO vendors (id, name, category, town, country, region_id, owner, status, priority, docs, photos, wifi_score, flags, note, tier, profile, menu, submitted_at, lat, lng,
			br_cert_number, br_cert_ocr_status, br_cert_verify_status, br_cert_company_name, br_cert_message, br_cert_attempts, br_cert_verified_at, google_place_id, kind)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29)
		ON CONFLICT (id) DO UPDATE SET
			name=EXCLUDED.name, category=EXCLUDED.category, town=EXCLUDED.town, country=EXCLUDED.country,
			region_id=EXCLUDED.region_id, owner=EXCLUDED.owner, status=EXCLUDED.status,
			priority=EXCLUDED.priority, docs=EXCLUDED.docs, photos=EXCLUDED.photos,
			wifi_score=EXCLUDED.wifi_score, flags=EXCLUDED.flags, note=EXCLUDED.note,
			tier=EXCLUDED.tier, profile=EXCLUDED.profile, menu=EXCLUDED.menu,
			submitted_at=EXCLUDED.submitted_at, lat=EXCLUDED.lat, lng=EXCLUDED.lng,
			br_cert_number=EXCLUDED.br_cert_number, br_cert_ocr_status=EXCLUDED.br_cert_ocr_status,
			br_cert_verify_status=EXCLUDED.br_cert_verify_status, br_cert_company_name=EXCLUDED.br_cert_company_name,
			br_cert_message=EXCLUDED.br_cert_message, br_cert_attempts=EXCLUDED.br_cert_attempts,
			br_cert_verified_at=EXCLUDED.br_cert_verified_at, google_place_id=EXCLUDED.google_place_id, kind=EXCLUDED.kind`,
		v.ID, v.Name, v.Category, v.Town, v.Country, v.RegionID, v.Owner, v.Status, v.Priority,
		v.Docs, v.Photos, v.WifiScore, jsonb(v.Flags), v.Note, v.Tier,
		orEmptyObj(v.Profile), orEmptyObj(v.Menu), v.SubmittedAt, v.Lat, v.Lng,
		v.BRCertNumber, v.BRCertOCRStatus, v.BRCertVerifyStatus, v.BRCertCompanyName,
		v.BRCertMessage, v.BRCertAttempts, v.BRCertVerifiedAt, v.GooglePlaceID, vendorKind(v.Kind))
	return wrapErr("upsertVendor: insert into vendors", err)
}

// vendorKind defaults an unset kind to venue.
func vendorKind(k string) string {
	if k == domain.VendorKindHost {
		return k
	}
	return domain.VendorKindVenue
}

// VendorsForMap returns every vendor with lat/lng and a computed
// badReviewCount/flagged (>=5 reviews rated 1-2), for the admin geo map.
func (s *Store) VendorsForMap(ctx context.Context) ([]domain.Vendor, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT v.`+vendorColsPrefixed()+`,
			COALESCE(r.bad_count, 0) AS bad_count
		FROM vendors v
		LEFT JOIN (
			SELECT vendor_id, count(*) AS bad_count
			FROM reviews
			WHERE vendor_id IS NOT NULL AND rating <= 2
			GROUP BY vendor_id
		) r ON r.vendor_id = v.id
		WHERE v.lat != 0 OR v.lng != 0
		ORDER BY v.name`)
	if err != nil {
		return nil, wrapErr("VendorsForMap: query", err)
	}
	defer rows.Close()
	var out []domain.Vendor
	for rows.Next() {
		v, badCount, err := scanVendorWithBadCount(rows)
		if err != nil {
			return nil, err
		}
		v.BadReviewCount = badCount
		v.Flagged = badCount >= BadReviewFlagThreshold
		out = append(out, v)
	}
	return out, rows.Err()
}

func vendorColsPrefixed() string {
	return "id, name, category, town, country, region_id, owner, status, priority, docs, photos, wifi_score, flags, note, tier, profile, menu, submitted_at, lat, lng, br_cert_number, br_cert_ocr_status, br_cert_verify_status, br_cert_company_name, br_cert_message, br_cert_attempts, br_cert_verified_at, google_place_id"
}

func scanVendorWithBadCount(row pgx.Row) (domain.Vendor, int, error) {
	var v domain.Vendor
	var flags []byte
	var badCount int
	err := row.Scan(&v.ID, &v.Name, &v.Category, &v.Town, &v.Country, &v.RegionID, &v.Owner, &v.Status,
		&v.Priority, &v.Docs, &v.Photos, &v.WifiScore, &flags, &v.Note, &v.Tier,
		&v.Profile, &v.Menu, &v.SubmittedAt, &v.Lat, &v.Lng,
		&v.BRCertNumber, &v.BRCertOCRStatus, &v.BRCertVerifyStatus, &v.BRCertCompanyName,
		&v.BRCertMessage, &v.BRCertAttempts, &v.BRCertVerifiedAt, &v.GooglePlaceID, &badCount)
	if err != nil {
		return v, 0, wrapErr("scanVendorWithBadCount: read row", err)
	}
	json.Unmarshal(flags, &v.Flags)
	return v, badCount, nil
}

func orEmptyObj(m json.RawMessage) json.RawMessage {
	if len(m) == 0 {
		return json.RawMessage(`{}`)
	}
	return m
}

func (s *Store) VendorByID(ctx context.Context, id string) (domain.Vendor, error) {
	return scanVendor(s.Pool.QueryRow(ctx, `SELECT `+vendorCols+` FROM vendors WHERE id=$1`, id))
}

// VendorByGooglePlaceID finds the vendor already holding a Google Place ID
// (at most one can — see migration 026's unique index).
func (s *Store) VendorByGooglePlaceID(ctx context.Context, placeID string) (domain.Vendor, error) {
	return scanVendor(s.Pool.QueryRow(ctx, `SELECT `+vendorCols+` FROM vendors WHERE google_place_id=$1`, placeID))
}

// DeleteVendor removes a vendor row. Only used to roll back a registration
// whose user insert failed, before anything else can reference the vendor.
func (s *Store) DeleteVendor(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM vendors WHERE id=$1`, id)
	return wrapErr("DeleteVendor: delete from vendors", err)
}

func (s *Store) Vendors(ctx context.Context, status string) ([]domain.Vendor, error) {
	return s.vendorsWithCols(ctx, vendorCols, status)
}

// adminVendorCols is vendorCols with docs, photos and wifi_score worked out
// from the vendor's real data instead of the stored columns, which only the
// demo data generator fills: docs is whether a document or BR certificate
// upload exists, photos counts the cover and gallery images, and the Wi-Fi
// score is the one in the vendor's profile when they offer Wi-Fi.
var adminVendorCols = strings.Replace(vendorCols, "docs, photos, wifi_score", `
	EXISTS (SELECT 1 FROM media m WHERE m.owner_type = 'vendor' AND m.owner_id = vendors.id
	        AND m.role IN ('doc', 'br_cert') AND m.status = 'ready') AS docs,
	(SELECT count(*)::int FROM media m WHERE m.owner_type = 'vendor' AND m.owner_id = vendors.id
	        AND m.kind = 'image' AND m.role IN ('cover', 'gallery') AND m.status = 'ready') AS photos,
	CASE WHEN profile->'wifi'->'enabled' = 'true'::jsonb AND jsonb_typeof(profile->'wifi'->'score') = 'number'
	     THEN (profile->'wifi'->>'score')::double precision END AS wifi_score`, 1)

// AdminVendors is Vendors for the admin queue and vendor list, with the
// docs / photos / Wi-Fi values computed from real uploads and the profile.
func (s *Store) AdminVendors(ctx context.Context, status string) ([]domain.Vendor, error) {
	return s.vendorsWithCols(ctx, adminVendorCols, status)
}

func (s *Store) vendorsWithCols(ctx context.Context, cols, status string) ([]domain.Vendor, error) {
	q := `SELECT ` + cols + ` FROM vendors`
	args := []any{}
	if status != "" {
		q += ` WHERE status=$1`
		args = append(args, status)
	}
	q += ` ORDER BY submitted_at DESC`
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("vendorsWithCols: query", err)
	}
	defer rows.Close()
	var out []domain.Vendor
	for rows.Next() {
		v, err := scanVendor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// AdminVendorStats is the per-vendor activity roll-up behind the admin
// Vendors page's monitor pane. Everything here is derived on read — there
// is no stats table — so it always reflects live data, unlike the
// vendor-facing dashboard/growth/reports blobs (see VendorBlob).
type AdminVendorStats struct {
	// Redemptions come from claims: Claimed is every claim raised against
	// the vendor, Redeemed only those actually validated at the counter.
	Claimed        int     `json:"claimed"`
	Redeemed       int     `json:"redeemed"`
	Redeemed30d    int     `json:"redeemed30d"`
	Checkins       int     `json:"checkins"`
	Checkins30d    int     `json:"checkins30d"`
	Reviews        int     `json:"reviews"`
	AvgRating      float64 `json:"avgRating"`
	BadReviews     int     `json:"badReviews"`
	Flagged        bool    `json:"flagged"`
	Offers         int     `json:"offers"`
	OffersLive     int     `json:"offersLive"`
	OffersDraft    int     `json:"offersDraft"`
	TeamTotal      int     `json:"teamTotal"`
	TeamManagers   int     `json:"teamManagers"`
	TeamStaff      int     `json:"teamStaff"`
	PendingInvites int     `json:"pendingInvites"`
	// Subscription fields are nil for a vendor that has never had a paid
	// plan (vendor_subscriptions row) — the common case. SubMRR is the
	// monthly-equivalent LKR amount; SubState is vendor_subscriptions.status.
	SubTier     *string    `json:"subTier,omitempty"`
	SubMRR      *int       `json:"subMrr,omitempty"`
	SubState    *string    `json:"subState,omitempty"`
	SubRenewsAt *time.Time `json:"subRenewsAt,omitempty"`
}

// VendorStats rolls up one vendor's activity for the admin monitor pane.
// Written as scalar subqueries against a single vendors row so the whole
// pane costs one round trip; every source table is already indexed on
// vendor_id (claims_vendor_idx, reviews_vendor_idx, and the offers FK).
//
// One join is not by vendor_id: checkins carry only a place_id, so they
// reach the vendor through places.vendor_id.
func (s *Store) VendorStats(ctx context.Context, vendorID string) (AdminVendorStats, error) {
	var st AdminVendorStats
	err := s.Pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM claims WHERE vendor_id = v.id),
			(SELECT count(*) FROM claims WHERE vendor_id = v.id AND redeemed_at IS NOT NULL),
			(SELECT count(*) FROM claims WHERE vendor_id = v.id AND redeemed_at >= now() - interval '30 days'),
			(SELECT count(*) FROM checkins c JOIN places p ON p.id = c.place_id WHERE p.vendor_id = v.id),
			(SELECT count(*) FROM checkins c JOIN places p ON p.id = c.place_id
				WHERE p.vendor_id = v.id AND c.created_at >= now() - interval '30 days'),
			(SELECT count(*) FROM reviews WHERE vendor_id = v.id),
			(SELECT COALESCE(avg(rating), 0) FROM reviews WHERE vendor_id = v.id),
			(SELECT count(*) FROM reviews WHERE vendor_id = v.id AND rating <= 2),
			(SELECT count(*) FROM offers WHERE vendor_id = v.id),
			(SELECT count(*) FROM offers WHERE vendor_id = v.id AND status = 'live'),
			(SELECT count(*) FROM offers WHERE vendor_id = v.id AND status = 'draft'),
			(SELECT count(*) FROM users WHERE vendor_id = v.id),
			(SELECT count(*) FROM users WHERE vendor_id = v.id AND vendor_role = 'manager'),
			(SELECT count(*) FROM users WHERE vendor_id = v.id AND vendor_role = 'staff'),
			(SELECT count(*) FROM vendor_invites WHERE vendor_id = v.id
				AND accepted_at IS NULL AND NOT revoked AND expires_at > now()),
			sub.tier, sub.mrr, sub.state, sub.renews_at
		FROM vendors v
		LEFT JOIN LATERAL (
			SELECT package_slug AS tier,
			       CASE billing_interval WHEN 'yearly' THEN amount / 12 WHEN 'six_month' THEN amount / 6 ELSE amount END AS mrr,
			       status AS state, current_period_end AS renews_at
			FROM vendor_subscriptions WHERE vendor_id = v.id
		) sub ON true
		WHERE v.id = $1`, vendorID).Scan(
		&st.Claimed, &st.Redeemed, &st.Redeemed30d,
		&st.Checkins, &st.Checkins30d,
		&st.Reviews, &st.AvgRating, &st.BadReviews,
		&st.Offers, &st.OffersLive, &st.OffersDraft,
		&st.TeamTotal, &st.TeamManagers, &st.TeamStaff, &st.PendingInvites,
		&st.SubTier, &st.SubMRR, &st.SubState, &st.SubRenewsAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, ErrNotFound
	}
	if err != nil {
		return st, wrapErr("VendorStats: select from vendors", err)
	}
	// Same threshold the geo map flags on, so the two views agree.
	st.Flagged = st.BadReviews >= BadReviewFlagThreshold
	return st, nil
}

// AdminVendorSummary is the network-wide vendor roll-up behind the Vendors
// page's aggregate band — the same activity metrics as AdminVendorStats but
// summed across every vendor, plus a status breakdown. Derived on read; no
// stats table.
type AdminVendorSummary struct {
	// Vendor counts: Total plus one field per status the directory shows.
	Total     int `json:"total"`
	Pending   int `json:"pending"`
	Approved  int `json:"approved"`
	Edits     int `json:"edits"`
	Suspended int `json:"suspended"`
	Rejected  int `json:"rejected"`
	// Flagged counts vendors (not reviews) at/over BadReviewFlagThreshold,
	// matching the geo map's red-flag rule.
	Flagged     int     `json:"flagged"`
	Redeemed    int     `json:"redeemed"`
	Redeemed30d int     `json:"redeemed30d"`
	Checkins    int     `json:"checkins"`
	Checkins30d int     `json:"checkins30d"`
	Reviews     int     `json:"reviews"`
	AvgRating   float64 `json:"avgRating"`
	BadReviews  int     `json:"badReviews"`
	Offers      int     `json:"offers"`
	OffersLive  int     `json:"offersLive"`
	OffersDraft int     `json:"offersDraft"`
	ActiveSubs  int     `json:"activeSubs"`
	MRR         int     `json:"mrr"`
}

// VendorSummary rolls up every vendor's activity for the Vendors page's
// aggregate band. Like VendorStats it's a single round trip of scalar
// subqueries, but un-scoped (no per-vendor filter). Check-ins reach a vendor
// through places.vendor_id, same as the per-vendor query. Flagged reuses the
// bad-review-count-per-vendor shape from AdminNotifications (store.go ~1768).
func (s *Store) VendorSummary(ctx context.Context) (AdminVendorSummary, error) {
	var sm AdminVendorSummary
	err := s.Pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM vendors),
			(SELECT count(*) FROM vendors WHERE status = 'pending'),
			(SELECT count(*) FROM vendors WHERE status = 'approved'),
			(SELECT count(*) FROM vendors WHERE status = 'edits'),
			(SELECT count(*) FROM vendors WHERE status = 'suspended'),
			(SELECT count(*) FROM vendors WHERE status = 'rejected'),
			(SELECT count(*) FROM (
				SELECT vendor_id FROM reviews
				WHERE vendor_id IS NOT NULL AND rating <= 2
				GROUP BY vendor_id HAVING count(*) >= $1
			) f),
			(SELECT count(*) FROM claims WHERE vendor_id IS NOT NULL AND redeemed_at IS NOT NULL),
			(SELECT count(*) FROM claims WHERE vendor_id IS NOT NULL AND redeemed_at >= now() - interval '30 days'),
			(SELECT count(*) FROM checkins c JOIN places p ON p.id = c.place_id WHERE p.vendor_id IS NOT NULL),
			(SELECT count(*) FROM checkins c JOIN places p ON p.id = c.place_id
				WHERE p.vendor_id IS NOT NULL AND c.created_at >= now() - interval '30 days'),
			(SELECT count(*) FROM reviews WHERE vendor_id IS NOT NULL),
			(SELECT COALESCE(avg(rating), 0) FROM reviews WHERE vendor_id IS NOT NULL),
			(SELECT count(*) FROM reviews WHERE vendor_id IS NOT NULL AND rating <= 2),
			(SELECT count(*) FROM offers),
			(SELECT count(*) FROM offers WHERE status = 'live'),
			(SELECT count(*) FROM offers WHERE status = 'draft'),
			(SELECT count(*) FROM vendor_subscriptions
				WHERE provider = 'payhere' AND status IN ('active','past_due')),
			(SELECT COALESCE(sum(CASE billing_interval WHEN 'yearly' THEN amount / 12 WHEN 'six_month' THEN amount / 6 ELSE amount END), 0)
				FROM vendor_subscriptions
				WHERE provider = 'payhere' AND status IN ('active','past_due') AND NOT cancel_at_period_end)`,
		BadReviewFlagThreshold).Scan(
		&sm.Total, &sm.Pending, &sm.Approved, &sm.Edits, &sm.Suspended, &sm.Rejected,
		&sm.Flagged,
		&sm.Redeemed, &sm.Redeemed30d,
		&sm.Checkins, &sm.Checkins30d,
		&sm.Reviews, &sm.AvgRating, &sm.BadReviews,
		&sm.Offers, &sm.OffersLive, &sm.OffersDraft,
		&sm.ActiveSubs, &sm.MRR)
	if err != nil {
		return sm, wrapErr("VendorSummary: select", err)
	}
	return sm, nil
}

func (s *Store) SetVendorStatus(ctx context.Context, id string, status domain.VendorStatus) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE vendors SET status=$2 WHERE id=$1`, id, status)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("SetVendorStatus: update vendors", err)
}

func (s *Store) UpdateVendorProfile(ctx context.Context, id string, profile json.RawMessage) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendors SET profile=$2 WHERE id=$1`, id, profile)
	return wrapErr("UpdateVendorProfile: update vendors", err)
}

// UpdateVendorCategory changes the business type shown on the map pin and
// used to gate the Menu tab (see isFoodCategory in the vendor web app) —
// a top-level vendors.category column, not part of the profile JSON blob.
func (s *Store) UpdateVendorCategory(ctx context.Context, id, category string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendors SET category=$2 WHERE id=$1`, id, category)
	return wrapErr("UpdateVendorCategory: update vendors", err)
}

// UpdateVendorIdentity corrects business name/town/map-pin location —
// otherwise set once at registration (see handleRegister) and never
// touched again by any other handler.
func (s *Store) UpdateVendorIdentity(ctx context.Context, id, name, town string, lat, lng float64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE vendors SET name=$2, town=$3, lat=$4, lng=$5 WHERE id=$1`, id, name, town, lat, lng)
	return wrapErr("UpdateVendorIdentity: update vendors", err)
}

func (s *Store) UpdateVendorMenu(ctx context.Context, id string, menu json.RawMessage) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendors SET menu=$2 WHERE id=$1`, id, menu)
	return wrapErr("UpdateVendorMenu: update vendors", err)
}

// ---- media (R2 uploads) ----

const mediaCols = `id, owner_type, owner_id, kind, role, object_key, url, thumb_key, micro_thumb, thumb_status, content_type, size, width, height, uploaded_by, status, sort, created_at`

func scanMedia(row pgx.Row) (domain.Media, error) {
	var m domain.Media
	err := row.Scan(&m.ID, &m.OwnerType, &m.OwnerID, &m.Kind, &m.Role, &m.ObjectKey, &m.URL, &m.ThumbKey, &m.MicroThumb, &m.ThumbStatus,
		&m.ContentType, &m.Size, &m.Width, &m.Height, &m.UploadedBy, &m.Status, &m.Sort, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, wrapErr("scanMedia: read row", err)
}

func (s *Store) InsertMedia(ctx context.Context, m domain.Media) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO media (`+mediaCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
		m.ID, m.OwnerType, m.OwnerID, m.Kind, m.Role, m.ObjectKey, m.URL, m.ThumbKey, m.MicroThumb, m.ThumbStatus,
		m.ContentType, m.Size, m.Width, m.Height, m.UploadedBy, m.Status, m.Sort, m.CreatedAt)
	return wrapErr("InsertMedia: exec", err)
}

// MediaPendingThumbnails lists the oldest images still awaiting background
// thumbnail generation, for the thumbnail worker's sweep (see
// internal/http/thumbnail_worker.go). limit caps how much one tick takes on.
func (s *Store) MediaPendingThumbnails(ctx context.Context, limit int) ([]domain.Media, error) {
	// Claim the batch and count the attempt before any decoding happens, so
	// an image that crashes the process is given up on after three tries
	// instead of being retried on every restart.
	rows, err := s.Pool.Query(ctx, `
		UPDATE media SET thumb_attempts = thumb_attempts + 1,
			thumb_status = CASE WHEN thumb_attempts >= 2 THEN 'error' ELSE thumb_status END,
			thumb_error = CASE WHEN thumb_attempts >= 2 THEN 'Gave up after 3 tries' ELSE thumb_error END
		WHERE id IN (
			SELECT id FROM media
			WHERE kind='image' AND status='ready' AND thumb_status='pending'
			ORDER BY created_at ASC LIMIT $1
			FOR UPDATE SKIP LOCKED)
		RETURNING `+mediaCols, limit)
	if err != nil {
		return nil, wrapErr("MediaPendingThumbnails: query", err)
	}
	defer rows.Close()
	var out []domain.Media
	for rows.Next() {
		m, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SetMediaThumbnails records a completed background thumbnail pass.
func (s *Store) SetMediaThumbnails(ctx context.Context, id, thumbKey, microThumb string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE media SET thumb_key=$2, micro_thumb=$3, thumb_status='done', thumb_error='' WHERE id=$1`,
		id, thumbKey, microThumb)
	return wrapErr("SetMediaThumbnails: update media", err)
}

// SetMediaThumbnailError records a failed thumbnail pass (bad/undecodable
// image, fetch error) — not retried, since a decode failure is almost
// always deterministic rather than transient. message is shown on the
// admin Processing queues page (cut to 500 characters).
func (s *Store) SetMediaThumbnailError(ctx context.Context, id, message string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE media SET thumb_status='error', thumb_error=left($2, 500) WHERE id=$1`, id, message)
	return wrapErr("SetMediaThumbnailError: update media", err)
}

func (s *Store) MediaByID(ctx context.Context, id string) (domain.Media, error) {
	return scanMedia(s.Pool.QueryRow(ctx, `SELECT `+mediaCols+` FROM media WHERE id=$1`, id))
}

// MediaByOwner lists an owner's media, cover first then by sort/newest — the
// order galleries render in.
func (s *Store) MediaByOwner(ctx context.Context, ownerType, ownerID string) ([]domain.Media, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT `+mediaCols+` FROM media
		WHERE owner_type=$1 AND owner_id=$2 AND status='ready'
		ORDER BY (role='cover') DESC, sort ASC, created_at DESC`, ownerType, ownerID)
	if err != nil {
		return nil, wrapErr("MediaByOwner: query", err)
	}
	defer rows.Close()
	out := []domain.Media{}
	for rows.Next() {
		m, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) DeleteMedia(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM media WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("DeleteMedia: delete from media", err)
}

// ClearOwnerRole removes existing media for an owner+role, used to enforce
// single-value roles (a vendor has one cover, one promo video; a user one
// avatar). Returns the removed rows so the caller can delete their R2
// objects.
func (s *Store) ClearOwnerRole(ctx context.Context, ownerType, ownerID, role string) ([]domain.Media, error) {
	rows, err := s.Pool.Query(ctx,
		// Seeded Google photo copies (status google_copy) are left alone:
		// removing them waits for PURGE_SEED_GOOGLE_PHOTOS (seed_photo_purge.go).
		`DELETE FROM media WHERE owner_type=$1 AND owner_id=$2 AND role=$3 AND status <> 'google_copy' RETURNING `+mediaCols,
		ownerType, ownerID, role)
	if err != nil {
		return nil, wrapErr("ClearOwnerRole: query", err)
	}
	defer rows.Close()
	out := []domain.Media{}
	for rows.Next() {
		m, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SetUserAvatar(ctx context.Context, userID, url string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE users SET avatar_url=$2 WHERE id=$1`, userID, url)
	return wrapErr("SetUserAvatar: update users", err)
}

// SetVendorDocs flips the vendor's "has verification documents" flag, kept in
// sync as docs are uploaded/removed so the admin's docs indicator is honest.
func (s *Store) SetVendorDocs(ctx context.Context, vendorID string, has bool) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendors SET docs=$2 WHERE id=$1`, vendorID, has)
	return wrapErr("SetVendorDocs: update vendors", err)
}

// ---- BR certificate OCR pre-fill + eROC verification (see
// internal/gemini, internal/eroc, http.br_cert_scheduler.go) ----

// SetVendorBRCertNumber sets the vendor-confirmed/edited certificate
// number and re-queues verification — editing the number always
// invalidates any prior verification result.
func (s *Store) SetVendorBRCertNumber(ctx context.Context, vendorID, certNo string) error {
	verifyStatus := domain.BRCertVerifyNone
	if certNo != "" {
		verifyStatus = domain.BRCertVerifyPending
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE vendors SET br_cert_number=$2, br_cert_verify_status=$3,
			br_cert_company_name='', br_cert_message='', br_cert_attempts=0, br_cert_verified_at=NULL
		WHERE id=$1`, vendorID, certNo, verifyStatus)
	return wrapErr("SetVendorBRCertNumber: update vendors", err)
}

// StartVendorBRCertOCR queues a freshly-uploaded br_cert doc for the
// scheduler's OCR sweep — leaves any already-set number/verify state
// untouched (a re-upload doesn't clobber a confirmed number).
func (s *Store) StartVendorBRCertOCR(ctx context.Context, vendorID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendors SET br_cert_ocr_status=$2, br_cert_ocr_error='' WHERE id=$1`, vendorID, domain.BRCertOCRPending)
	return wrapErr("StartVendorBRCertOCR: update vendors", err)
}

// ResetVendorBRCertOCR clears OCR status when the br_cert doc is deleted —
// there's nothing left to OCR, but a previously confirmed/verified number
// is preserved.
func (s *Store) ResetVendorBRCertOCR(ctx context.Context, vendorID string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendors SET br_cert_ocr_status=$2, br_cert_ocr_error='' WHERE id=$1`, vendorID, domain.BRCertOCRNone)
	return wrapErr("ResetVendorBRCertOCR: update vendors", err)
}

// SetVendorBRCertOCRResult records a completed OCR pass. candidate may be
// "" (Gemini found nothing plausible) — the number/verify-status columns
// only get filled in if the vendor doesn't already have a number set, so
// OCR never overwrites a value the vendor typed themselves while it ran.
func (s *Store) SetVendorBRCertOCRResult(ctx context.Context, vendorID, candidate string) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE vendors SET
			br_cert_ocr_status = $2, br_cert_ocr_error = '',
			br_cert_number = CASE WHEN br_cert_number = '' AND $3 <> '' THEN $3 ELSE br_cert_number END,
			br_cert_verify_status = CASE WHEN br_cert_number = '' AND $3 <> '' THEN $4 ELSE br_cert_verify_status END
		WHERE id = $1`, vendorID, domain.BRCertOCRDone, candidate, domain.BRCertVerifyPending)
	return wrapErr("SetVendorBRCertOCRResult: update vendors", err)
}

// SetVendorBRCertOCRError records that the OCR pipeline itself failed
// (network/decode/rate-limit) — distinct from a clean run that simply
// found no number, which is SetVendorBRCertOCRResult with "". message is
// shown on the admin Processing queues page (cut to 500 characters).
func (s *Store) SetVendorBRCertOCRError(ctx context.Context, vendorID, message string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendors SET br_cert_ocr_status=$2, br_cert_ocr_error=left($3, 500) WHERE id=$1`, vendorID, domain.BRCertOCRError, message)
	return wrapErr("SetVendorBRCertOCRError: update vendors", err)
}

// SetVendorBRCertVerifyResult records a definitive eROC outcome
// (verified or invalid) and resets the retry-attempt counter. verifiedAt
// is only stamped for a "verified" status.
func (s *Store) SetVendorBRCertVerifyResult(ctx context.Context, vendorID string, status domain.BRCertVerifyStatus, companyName, message string) error {
	if status == domain.BRCertVerifyVerified {
		_, err := s.Pool.Exec(ctx, `
			UPDATE vendors SET br_cert_verify_status=$2, br_cert_company_name=$3, br_cert_message=$4,
				br_cert_attempts=0, br_cert_verified_at=now()
			WHERE id=$1`, vendorID, status, companyName, message)
		return wrapErr("SetVendorBRCertVerifyResult: update vendors", err)
	}
	_, err := s.Pool.Exec(ctx, `
		UPDATE vendors SET br_cert_verify_status=$2, br_cert_company_name=$3, br_cert_message=$4, br_cert_attempts=0
		WHERE id=$1`, vendorID, status, companyName, message)
	return wrapErr("SetVendorBRCertVerifyResult: update vendors", err)
}

// SetVendorBRCertVerifyAttempt records a transient verify failure —
// verify_status stays "pending" so the scheduler retries it next sweep,
// up to br_cert_scheduler.go's brCertMaxVerifyAttempts cap.
func (s *Store) SetVendorBRCertVerifyAttempt(ctx context.Context, vendorID string, attempts int, message string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE vendors SET br_cert_attempts=$2, br_cert_message=$3 WHERE id=$1`, vendorID, attempts, message)
	return wrapErr("SetVendorBRCertVerifyAttempt: update vendors", err)
}

// VendorsPendingBRCertOCR lists vendors whose uploaded br_cert doc hasn't
// been OCR'd yet, for the scheduler's OCR sweep.
func (s *Store) VendorsPendingBRCertOCR(ctx context.Context) ([]domain.Vendor, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+vendorCols+` FROM vendors WHERE br_cert_ocr_status=$1`, domain.BRCertOCRPending)
	if err != nil {
		return nil, wrapErr("VendorsPendingBRCertOCR: query", err)
	}
	defer rows.Close()
	var out []domain.Vendor
	for rows.Next() {
		v, err := scanVendor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// VendorsPendingBRCertVerify lists vendors with a certificate number
// awaiting eROC verification, for the scheduler's verify sweep.
func (s *Store) VendorsPendingBRCertVerify(ctx context.Context) ([]domain.Vendor, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+vendorCols+` FROM vendors WHERE br_cert_verify_status=$1`, domain.BRCertVerifyPending)
	if err != nil {
		return nil, wrapErr("VendorsPendingBRCertVerify: query", err)
	}
	defer rows.Close()
	var out []domain.Vendor
	for rows.Next() {
		v, err := scanVendor(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ---- offers ----

const offerCols = `id, vendor_id, title, type, value, status, start_at, end_at, starts_at, ends_at, terms, category, reservation_required, service_id, lim, views, updated_at, daily_start, daily_end, limit_per`

// scanOffer does NOT populate Claimed/Redeemed — those are live-computed
// from the claims table (see ClaimCountsByOfferIDs) and merged in by
// OffersByVendor/OfferByID after scanning.
func scanOffer(row pgx.Row) (domain.Offer, error) {
	var o domain.Offer
	err := row.Scan(&o.ID, &o.VendorID, &o.Title, &o.Type, &o.Value, &o.Status,
		&o.StartAt, &o.EndAt, &o.StartsAt, &o.EndsAt, &o.Terms, &o.Category, &o.ReservationRequired, &o.ServiceID,
		&o.Limit, &o.Views, &o.UpdatedAt, &o.DailyStart, &o.DailyEnd, &o.LimitPer)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, ErrNotFound
	}
	return o, wrapErr("scanOffer: read row", err)
}

// UpsertOffer never writes Claimed/Redeemed (live-computed, not stored) or
// Views (only IncrementOfferViews touches that column, so an edit doesn't
// reset a offer's real view count).
func (s *Store) UpsertOffer(ctx context.Context, o domain.Offer) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO offers (id, vendor_id, title, type, value, status, start_at, end_at, starts_at, ends_at, terms, category, reservation_required, lim, service_id, daily_start, daily_end, limit_per, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18, now())
		ON CONFLICT (id) DO UPDATE SET
			title=EXCLUDED.title, type=EXCLUDED.type, value=EXCLUDED.value,
			status=CASE WHEN offers.taken_down_at IS NULL THEN EXCLUDED.status ELSE offers.status END,
			start_at=EXCLUDED.start_at, end_at=EXCLUDED.end_at,
			starts_at=EXCLUDED.starts_at, ends_at=EXCLUDED.ends_at,
			terms=EXCLUDED.terms, category=EXCLUDED.category,
			reservation_required=EXCLUDED.reservation_required,
			service_id=EXCLUDED.service_id,
			lim=EXCLUDED.lim, daily_start=EXCLUDED.daily_start, daily_end=EXCLUDED.daily_end,
			limit_per=EXCLUDED.limit_per, updated_at=now()
		WHERE offers.vendor_id = EXCLUDED.vendor_id`,
		o.ID, o.VendorID, o.Title, o.Type, o.Value, o.Status, o.StartAt, o.EndAt,
		o.StartsAt, o.EndsAt, o.Terms, o.Category, o.ReservationRequired, o.Limit, o.ServiceID,
		o.DailyStart, o.DailyEnd, limitPerOrTotal(o.LimitPer))
	return wrapErr("UpsertOffer: insert into offers", err)
}

// limitPerOrTotal stores an unset LimitPer as the default, "total".
func limitPerOrTotal(per string) string {
	if per == domain.LimitPerDay {
		return per
	}
	return domain.LimitPerTotal
}

// OfferCounts holds live claimed/redeemed totals for one offer.
type OfferCounts struct {
	Claimed  int
	Redeemed int
	// CustomerUsed is coupons the customer said they used (their answer,
	// not a staff scan).
	CustomerUsed int
}

// ClaimCountsByOfferIDs computes claimed/redeemed directly from the claims
// table (grouped by offer_id) rather than trusting a stored counter,
// avoiding drift/double-counting. Call once per vendor with all of that
// vendor's offer IDs, not once per offer.
func (s *Store) ClaimCountsByOfferIDs(ctx context.Context, offerIDs []string) (map[string]OfferCounts, error) {
	if len(offerIDs) == 0 {
		return map[string]OfferCounts{}, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT offer_id, count(*), count(*) FILTER (WHERE status='redeemed'),
			count(*) FILTER (WHERE confirmed_by_customer)
		FROM claims WHERE offer_id = ANY($1) GROUP BY offer_id`, offerIDs)
	if err != nil {
		return nil, wrapErr("ClaimCountsByOfferIDs: select from claims", err)
	}
	defer rows.Close()
	out := map[string]OfferCounts{}
	for rows.Next() {
		var id string
		var c OfferCounts
		if err := rows.Scan(&id, &c.Claimed, &c.Redeemed, &c.CustomerUsed); err != nil {
			return nil, wrapErr("ClaimCountsByOfferIDs: read row", err)
		}
		out[id] = c
	}
	return out, rows.Err()
}

func (s *Store) OffersByVendor(ctx context.Context, vendorID string) ([]domain.Offer, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+offerCols+` FROM offers WHERE vendor_id=$1 ORDER BY id`, vendorID)
	if err != nil {
		return nil, wrapErr("OffersByVendor: query", err)
	}
	defer rows.Close()
	var out []domain.Offer
	for rows.Next() {
		o, err := scanOffer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapErr("OffersByVendor: read rows", err)
	}
	ids := make([]string, len(out))
	for i, o := range out {
		ids[i] = o.ID
	}
	counts, err := s.ClaimCountsByOfferIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		c := counts[out[i].ID]
		out[i].Claimed, out[i].Redeemed, out[i].CustomerUsed = c.Claimed, c.Redeemed, c.CustomerUsed
	}
	return out, nil
}

func (s *Store) OfferByID(ctx context.Context, id string) (domain.Offer, error) {
	o, err := scanOffer(s.Pool.QueryRow(ctx, `SELECT `+offerCols+` FROM offers WHERE id=$1`, id))
	if err != nil {
		return o, err
	}
	counts, err := s.ClaimCountsByOfferIDs(ctx, []string{id})
	if err != nil {
		return o, err
	}
	c := counts[id]
	o.Claimed, o.Redeemed, o.CustomerUsed = c.Claimed, c.Redeemed, c.CustomerUsed
	return o, nil
}

// IncrementOfferViews records one real traveller impression.
func (s *Store) IncrementOfferViews(ctx context.Context, offerID string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE offers SET views = views + 1 WHERE id=$1`, offerID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("IncrementOfferViews: update offers", err)
}

func (s *Store) SetOfferStatus(ctx context.Context, id, vendorID string, status domain.OfferStatus) error {
	tag, err := s.Pool.Exec(ctx,
		`UPDATE offers SET status=$3, updated_at=now() WHERE id=$1 AND vendor_id=$2 AND taken_down_at IS NULL`, id, vendorID, status)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("SetOfferStatus: update offers", err)
}

// TakeDownOffer ends an offer by admin decision. taken_down_at stops the
// vendor (SetOfferStatus, UpsertOffer) from changing its status again.
func (s *Store) TakeDownOffer(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx,
		`UPDATE offers SET status='ended', taken_down_at=COALESCE(taken_down_at, now()), updated_at=now() WHERE id=$1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("TakeDownOffer: update offers", err)
}

func (s *Store) DeleteOffer(ctx context.Context, id, vendorID string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM offers WHERE id=$1 AND vendor_id=$2`, id, vendorID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return wrapErr("DeleteOffer: delete from offers", err)
}

// ---- places ----

func (s *Store) UpsertPlace(ctx context.Context, p domain.Place) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO places (id, name, vendor_id, data) VALUES ($1,$2,$3,$4)
		ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, vendor_id=EXCLUDED.vendor_id, data=EXCLUDED.data`,
		p.ID, p.Name, p.VendorID, orEmptyObj(p.Data))
	return wrapErr("UpsertPlace: insert into places", err)
}

// placeVisibleWhere hides a vendor's traveller-facing place while that vendor
// is not approved (suspended/rejected/pending/edits) — this is what an
// admin emergency takedown, and an ordinary suspend, rely on to pull a
// listing from the feed. Curated places (no vendor_id) show unless an admin
// hid them or merged them into another place (admin_places.go).
const placeVisibleWhere = `(p.hidden_at IS NULL AND p.merged_into IS NULL AND (p.vendor_id IS NULL OR EXISTS (
	SELECT 1 FROM vendors v WHERE v.id = p.vendor_id AND v.status = 'approved')))`

func (s *Store) Places(ctx context.Context) ([]domain.Place, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT p.id, p.name, p.vendor_id, p.data, p.embedding FROM places p WHERE `+placeVisibleWhere+` ORDER BY p.id`)
	if err != nil {
		return nil, wrapErr("Places: query", err)
	}
	defer rows.Close()
	var out []domain.Place
	for rows.Next() {
		var p domain.Place
		var embedding []byte
		if err := rows.Scan(&p.ID, &p.Name, &p.VendorID, &p.Data, &embedding); err != nil {
			return nil, wrapErr("Places: read row", err)
		}
		_ = json.Unmarshal(embedding, &p.Embedding)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) PlaceByID(ctx context.Context, id string) (domain.Place, error) {
	var p domain.Place
	var embedding []byte
	err := s.Pool.QueryRow(ctx,
		`SELECT p.id, p.name, p.vendor_id, p.data, p.embedding FROM places p WHERE p.id=$1 AND `+placeVisibleWhere, id).
		Scan(&p.ID, &p.Name, &p.VendorID, &p.Data, &embedding)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, wrapErr("PlaceByID: query row", err)
	}
	_ = json.Unmarshal(embedding, &p.Embedding)
	return p, nil
}

// PlaceByName resolves a free-text place name (e.g. "Ella") to the best-
// matching place — an exact case-insensitive match wins if one exists,
// otherwise the shortest substring match (so "Ella" beats "Ella Rock" when
// both match but neither is exact). Used by Local Guide's get_weather tool
// to answer questions about somewhere other than the traveller's own
// location — sri_lanka_spots.json's imported landmarks/towns already give
// this real coverage without needing a separate geocoding API.
func (s *Store) PlaceByName(ctx context.Context, name string) (domain.Place, error) {
	var p domain.Place
	var embedding []byte
	err := s.Pool.QueryRow(ctx, `
		SELECT p.id, p.name, p.vendor_id, p.data, p.embedding FROM places p
		WHERE p.name ILIKE $1 AND `+placeVisibleWhere+`
		ORDER BY (lower(p.name) = lower($2)) DESC, length(p.name) ASC
		LIMIT 1`, "%"+name+"%", name).
		Scan(&p.ID, &p.Name, &p.VendorID, &p.Data, &embedding)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, wrapErr("PlaceByName: query row", err)
	}
	_ = json.Unmarshal(embedding, &p.Embedding)
	return p, nil
}

// PlacesMissingEmbedding returns up to limit places whose semantic-search
// embedding hasn't been computed yet, hasn't been stored in embedding_vec, or
// was computed with a different model than the current one (vectors from
// different models aren't comparable) — used by the background embedding worker
// (internal/http/embedding_worker.go) to backfill in small batches.
func (s *Store) PlacesMissingEmbedding(ctx context.Context, model string, limit int) ([]domain.Place, error) {
	where := `embedding IS NULL OR embedding_model IS DISTINCT FROM $1`
	if s.hasEmbeddingVec(ctx) {
		where = `embedding IS NULL OR embedding_vec IS NULL OR embedding_model IS DISTINCT FROM $1`
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT id, name, vendor_id, data FROM places
		 WHERE `+where+`
		 LIMIT $2`, model, limit)
	if err != nil {
		return nil, wrapErr("PlacesMissingEmbedding: query", err)
	}
	defer rows.Close()
	var out []domain.Place
	for rows.Next() {
		var p domain.Place
		if err := rows.Scan(&p.ID, &p.Name, &p.VendorID, &p.Data); err != nil {
			return nil, wrapErr("PlacesMissingEmbedding: read row", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// FormatVectorLiteral formats a float64 slice as a pgvector text literal
// ("[v1,v2,...]"). Returns "" if vec is empty or contains non-finite floats.
func FormatVectorLiteral(vec []float64) string {
	if len(vec) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(vec)*12 + 2)
	b.WriteByte('[')
	for i, v := range vec {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return ""
		}
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
	}
	b.WriteByte(']')
	return b.String()
}

// SetPlaceEmbedding stores a place's semantic-search embedding (both JSONB and
// pgvector vector(768) when 768-dim and finite) and the model that produced it.
func (s *Store) SetPlaceEmbedding(ctx context.Context, id string, embedding []float64, model string) error {
	b, err := json.Marshal(embedding)
	if err != nil {
		return wrapErr("SetPlaceEmbedding: encode json", err)
	}
	if !s.hasEmbeddingVec(ctx) {
		_, err = s.Pool.Exec(ctx,
			`UPDATE places SET embedding=$2, embedding_model=$3 WHERE id=$1`,
			id, b, model)
		return wrapErr("SetPlaceEmbedding: update places", err)
	}
	if len(embedding) == 768 {
		if vecLit := FormatVectorLiteral(embedding); vecLit != "" {
			_, err = s.Pool.Exec(ctx,
				`UPDATE places SET embedding=$2, embedding_model=$3, embedding_vec=$4::vector WHERE id=$1`,
				id, b, model, vecLit)
			return wrapErr("SetPlaceEmbedding: update places", err)
		}
	}
	_, err = s.Pool.Exec(ctx,
		`UPDATE places SET embedding=$2, embedding_model=$3, embedding_vec=NULL WHERE id=$1`,
		id, b, model)
	return wrapErr("SetPlaceEmbedding: update places", err)
}

// NearestPlaces returns up to limit visible places ordered by pgvector cosine
// distance to queryEmbedding (with an optional geo bounding-box prefilter when
// maxDistKm > 0 and lat/lng are known). Falls back to Places() if pgvector
// is unavailable, queryEmbedding is not 768-dim, contains non-finite values, or
// no vectorized places match yet.
func (s *Store) NearestPlaces(ctx context.Context, queryEmbedding []float64, lat, lng float64, maxDistKm *float64, limit int) ([]domain.Place, error) {
	if !s.hasEmbeddingVec(ctx) || len(queryEmbedding) != 768 || limit <= 0 {
		return s.Places(ctx)
	}
	vecLit := FormatVectorLiteral(queryEmbedding)
	if vecLit == "" {
		return s.Places(ctx)
	}
	args := []any{vecLit, limit}
	where := placeVisibleWhere + ` AND p.embedding_vec IS NOT NULL`

	if maxDistKm != nil && *maxDistKm > 0 && (lat != 0 || lng != 0) {
		latDelta := *maxDistKm / 111.0
		cosLat := math.Cos(lat * math.Pi / 180.0)
		if cosLat < 0.1 {
			cosLat = 0.1
		}
		lngDelta := *maxDistKm / (111.0 * cosLat)
		where += fmt.Sprintf(
			` AND (p.data->>'lat')::double precision BETWEEN $3 AND $4 AND (p.data->>'lng')::double precision BETWEEN $5 AND $6`,
		)
		args = append(args, lat-latDelta, lat+latDelta, lng-lngDelta, lng+lngDelta)
	}

	q := `SELECT p.id, p.name, p.vendor_id, p.data, p.embedding FROM places p WHERE ` +
		where + ` ORDER BY p.embedding_vec <=> $1::vector LIMIT $2`
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("NearestPlaces: query", err)
	}
	defer rows.Close()
	var out []domain.Place
	for rows.Next() {
		var p domain.Place
		var embedding []byte
		if err := rows.Scan(&p.ID, &p.Name, &p.VendorID, &p.Data, &embedding); err != nil {
			return nil, wrapErr("NearestPlaces: read row", err)
		}
		_ = json.Unmarshal(embedding, &p.Embedding)
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, wrapErr("NearestPlaces: read rows", err)
	}
	if len(out) == 0 {
		// No spot has a vector yet, or none is inside the distance: fall
		// back to the nearest spots (with their embeddings, so callers can
		// still rank by meaning), never to every spot. Loading them all
		// here would grow with the catalogue on every search.
		q := PlacesNearQuery{Limit: limit, WithEmbedding: true}
		if lat != 0 || lng != 0 {
			q.HasLoc, q.Lat, q.Lng = true, lat, lng
			if maxDistKm != nil && *maxDistKm > 0 {
				q.MaxKm = *maxDistKm
			}
		}
		return s.PlacesNear(ctx, q)
	}
	return out, nil
}

// PlaceByVendorID looks up the (at most one, enforced by a partial unique
// index) Place row for a vendor — used by syncVendorPlace to find or
// lazily create the vendor's traveller-facing listing.
func (s *Store) PlaceByVendorID(ctx context.Context, vendorID string) (domain.Place, error) {
	var p domain.Place
	err := s.Pool.QueryRow(ctx,
		`SELECT id, name, vendor_id, data FROM places WHERE vendor_id=$1`, vendorID).
		Scan(&p.ID, &p.Name, &p.VendorID, &p.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, wrapErr("PlaceByVendorID: select from places", err)
}

// ---- claims ----

// claimCols joins traveller display fields for vendor-facing views.
const claimCols = `c.id, c.code, c.place_id, c.offer_id, c.offer_label, c.offer_value, c.vendor_id, c.traveller_id, c.status, c.claimed_at, c.redeemed_at,
	c.expires_at, c.period_start, COALESCE(c.token,''), COALESCE(p.name,''),
	COALESCE(c.redeemed_by,''), COALESCE(rb.name,''), c.confirmed_by_customer, c.customer_asked_at,
	COALESCE(u.name,''), COALESCE(u.country,''), COALESCE(u.travel_style,'[]'::jsonb)`
const claimJoins = ` LEFT JOIN users u ON u.id = c.traveller_id LEFT JOIN places p ON p.id = c.place_id LEFT JOIN users rb ON rb.id = c.redeemed_by `
const claimFrom = ` FROM claims c` + claimJoins

func scanClaim(row pgx.Row) (domain.Claim, error) {
	var c domain.Claim
	var travelStyle []byte
	err := row.Scan(&c.ID, &c.Code, &c.PlaceID, &c.OfferID, &c.OfferLabel, &c.OfferValue,
		&c.VendorID, &c.TravellerID, &c.Status, &c.ClaimedAt, &c.RedeemedAt,
		&c.ExpiresAt, &c.PeriodStart, &c.Token, &c.PlaceName, &c.RedeemedBy, &c.RedeemedByName,
		&c.ConfirmedByCustomer, &c.CustomerAskedAt,
		&c.TravellerName, &c.TravellerCountry, &travelStyle)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, wrapErr("scanClaim: read row", err)
	}
	json.Unmarshal(travelStyle, &c.TravellerStyle)
	return c, nil
}

// insertClaimSQL writes every stored claim column; insertClaimArgs pairs
// with it.
const insertClaimSQL = `
		INSERT INTO claims (id, code, place_id, offer_id, offer_label, offer_value, vendor_id, traveller_id, status, claimed_at, redeemed_at, expires_at, period_start, token)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,NULLIF($14,''))`

func insertClaimArgs(c domain.Claim) []any {
	return []any{c.ID, c.Code, c.PlaceID, c.OfferID, c.OfferLabel, c.OfferValue, c.VendorID, c.TravellerID,
		c.Status, c.ClaimedAt, c.RedeemedAt, c.ExpiresAt, c.PeriodStart, c.Token}
}

func (s *Store) CreateClaim(ctx context.Context, c domain.Claim) error {
	_, err := s.Pool.Exec(ctx, insertClaimSQL, insertClaimArgs(c)...)
	return wrapErr("CreateClaim: exec", err)
}

// ClaimsByOfferID lists claims linked to one vendor Offer, most recent
// first — drives the vendor portal's offer detail drawer. Claims made
// before the offer_id column existed (or where the submitted offerId
// didn't resolve) never match here, by design.
func (s *Store) ClaimsByOfferID(ctx context.Context, offerID string) ([]domain.Claim, error) {
	return s.claimList(ctx,
		`SELECT `+claimCols+claimFrom+`WHERE c.offer_id=$1 ORDER BY c.claimed_at DESC`, offerID)
}

func (s *Store) ClaimByCode(ctx context.Context, code string) (domain.Claim, error) {
	return scanClaim(s.Pool.QueryRow(ctx,
		`SELECT `+claimCols+claimFrom+`WHERE upper(c.code)=upper($1)`, code))
}

// ClaimByToken finds the coupon a QR code's token belongs to.
func (s *Store) ClaimByToken(ctx context.Context, token string) (domain.Claim, error) {
	return scanClaim(s.Pool.QueryRow(ctx,
		`SELECT `+claimCols+claimFrom+`WHERE c.token=$1`, token))
}

func (s *Store) ClaimsByTraveller(ctx context.Context, travellerID string) ([]domain.Claim, error) {
	return s.claimList(ctx,
		`SELECT `+claimCols+claimFrom+`WHERE c.traveller_id=$1 ORDER BY c.claimed_at DESC`, travellerID)
}

// ClaimForTravellerPlace supports idempotent claiming per traveller+place.
func (s *Store) ClaimForTravellerPlace(ctx context.Context, travellerID, placeID string) (domain.Claim, error) {
	return scanClaim(s.Pool.QueryRow(ctx,
		`SELECT `+claimCols+claimFrom+`WHERE c.traveller_id=$1 AND c.place_id=$2 ORDER BY c.claimed_at DESC LIMIT 1`,
		travellerID, placeID))
}

// RedeemClaim confirms an unused, unexpired coupon, recording who scanned
// it (by, a user id; may be empty). It's one conditional UPDATE, so two
// scans of one code at once confirm it once: the loser gets ErrNotFound.
func (s *Store) RedeemClaim(ctx context.Context, id, by string) (domain.Claim, error) {
	return scanClaim(s.Pool.QueryRow(ctx, `
		WITH upd AS (
			UPDATE claims SET status='redeemed', redeemed_at=now(), redeemed_by=NULLIF($2,'')
			WHERE id=$1 AND status='claimed' AND (expires_at IS NULL OR expires_at > now())
			RETURNING *
		)
		SELECT `+claimCols+` FROM upd c`+claimJoins, id, by))
}

// DealScan is one coupon scan at a vendor's counter, counted or refused.
type DealScan struct {
	VendorID  string
	ScannedBy string
	ClaimID   *string
	Result    string
	Via       string // "qr" or "code"
}

// LogDealScan records a coupon scan (deal_scans).
func (s *Store) LogDealScan(ctx context.Context, d DealScan) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO deal_scans (vendor_id, scanned_by, claim_id, result, via) VALUES ($1,$2,$3,$4,$5)`,
		d.VendorID, d.ScannedBy, d.ClaimID, d.Result, d.Via)
	return wrapErr("LogDealScan: insert into deal_scans", err)
}

func (s *Store) RedemptionsByVendor(ctx context.Context, vendorID string, after *string) ([]domain.Claim, error) {
	q := `SELECT ` + claimCols + claimFrom + `WHERE c.vendor_id=$1 AND c.status='redeemed'`
	args := []any{vendorID}
	if after != nil && *after != "" {
		q += ` AND c.redeemed_at > $2`
		args = append(args, *after)
	}
	q += ` ORDER BY c.redeemed_at DESC LIMIT 50`
	return s.claimList(ctx, q, args...)
}

func (s *Store) claimList(ctx context.Context, q string, args ...any) ([]domain.Claim, error) {
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("claimList: query", err)
	}
	defer rows.Close()
	var out []domain.Claim
	for rows.Next() {
		c, err := scanClaim(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- bookable_services ----

// ErrServiceInactive/ErrBookingFull are returned by CreateBooking — see
// its doc comment for when each applies.
var ErrServiceInactive = errors.New("service inactive")
var ErrBookingFull = errors.New("no capacity for requested time")

// BookingHoldDuration is how long a paid booking keeps its seats while the
// traveller completes payment.
const BookingHoldDuration = 15 * time.Minute

// ErrInvalidTransition is returned when a booking status change isn't
// allowed from the booking's current status (see domain.CanTransition).
var ErrInvalidTransition = errors.New("booking status change not allowed")

const serviceCols = `id, vendor_id, type, name, description, duration_mins, capacity, capacity_unit, party_size_min, party_size_max, guests_per_room, price_label, availability, active, archived_at, created_at, updated_at,
	price_minor, currency, pricing_mode, free_cancel_hours, late_cancel_refund_pct, scheduling, blackout_dates, meeting_point,
	taken_down_at, takedown_reason`

func scanBookableService(row pgx.Row) (domain.BookableService, error) {
	var svc domain.BookableService
	var availability, meetingPoint []byte
	err := row.Scan(&svc.ID, &svc.VendorID, &svc.Type, &svc.Name, &svc.Description,
		&svc.DurationMins, &svc.Capacity, &svc.CapacityUnit, &svc.PartySizeMin, &svc.PartySizeMax, &svc.GuestsPerRoom,
		&svc.PriceLabel, &availability, &svc.Active, &svc.ArchivedAt, &svc.CreatedAt, &svc.UpdatedAt,
		&svc.PriceMinor, &svc.Currency, &svc.PricingMode, &svc.FreeCancelHours, &svc.LateCancelRefundPct,
		&svc.Scheduling, &svc.BlackoutDates, &meetingPoint,
		&svc.TakenDownAt, &svc.TakedownReason)
	if errors.Is(err, pgx.ErrNoRows) {
		return svc, ErrNotFound
	}
	if err != nil {
		return svc, wrapErr("scanBookableService: read row", err)
	}
	if len(availability) > 0 {
		var doc domain.ServiceAvailabilityDoc
		if json.Unmarshal(availability, &doc) == nil {
			svc.Availability = &doc
		}
	}
	if len(meetingPoint) > 0 {
		var mp domain.MeetingPoint
		if json.Unmarshal(meetingPoint, &mp) == nil {
			svc.MeetingPoint = &mp
		}
	}
	if svc.BlackoutDates == nil {
		svc.BlackoutDates = []string{}
	}
	return svc, nil
}

// UpsertBookableService never writes CreatedAt (only the initial INSERT's
// default now() sets it) — same convention as UpsertOffer not touching
// live-computed/append-only columns.
func (s *Store) UpsertBookableService(ctx context.Context, svc domain.BookableService) error {
	var availability, meetingPoint []byte
	if svc.Availability != nil {
		availability = jsonb(*svc.Availability)
	}
	if svc.MeetingPoint != nil {
		meetingPoint = jsonb(*svc.MeetingPoint)
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO bookable_services (id, vendor_id, type, name, description, duration_mins, capacity, party_size_min, party_size_max, guests_per_room, price_label, availability, active, capacity_unit,
			price_minor, currency, pricing_mode, free_cancel_hours, late_cancel_refund_pct, scheduling, blackout_dates, meeting_point, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22, now())
		ON CONFLICT (id) DO UPDATE SET
			type=EXCLUDED.type, name=EXCLUDED.name, description=EXCLUDED.description,
			duration_mins=EXCLUDED.duration_mins, capacity=EXCLUDED.capacity, capacity_unit=EXCLUDED.capacity_unit,
			party_size_min=EXCLUDED.party_size_min, party_size_max=EXCLUDED.party_size_max,
			guests_per_room=EXCLUDED.guests_per_room, price_label=EXCLUDED.price_label,
			availability=EXCLUDED.availability,
			-- A service an admin took down stays off until reinstated; the
			-- vendor's on/off choice meanwhile is kept for the reinstate.
			active=EXCLUDED.active AND bookable_services.taken_down_at IS NULL,
			active_before_takedown=CASE WHEN bookable_services.taken_down_at IS NULL
				THEN bookable_services.active_before_takedown ELSE EXCLUDED.active END,
			price_minor=EXCLUDED.price_minor, currency=EXCLUDED.currency, pricing_mode=EXCLUDED.pricing_mode,
			free_cancel_hours=EXCLUDED.free_cancel_hours, late_cancel_refund_pct=EXCLUDED.late_cancel_refund_pct,
			scheduling=EXCLUDED.scheduling, blackout_dates=EXCLUDED.blackout_dates, meeting_point=EXCLUDED.meeting_point,
			updated_at=now()`,
		svc.ID, svc.VendorID, svc.Type, svc.Name, svc.Description, svc.DurationMins, svc.Capacity,
		svc.PartySizeMin, svc.PartySizeMax, svc.GuestsPerRoom, svc.PriceLabel, availability, svc.Active, capacityUnit(svc.CapacityUnit),
		svc.PriceMinor, currencyOrLKR(svc.Currency), pricingMode(svc.PricingMode), svc.FreeCancelHours, svc.LateCancelRefundPct,
		scheduling(svc.Scheduling), orEmptyStrings(svc.BlackoutDates), meetingPoint)
	return wrapErr("UpsertBookableService: insert into bookable_services", err)
}

func (s *Store) BookableServicesByVendor(ctx context.Context, vendorID string, activeOnly bool) ([]domain.BookableService, error) {
	q := `SELECT ` + serviceCols + ` FROM bookable_services WHERE vendor_id=$1 AND archived_at IS NULL`
	if activeOnly {
		q += ` AND active=true`
	}
	q += ` ORDER BY name`
	rows, err := s.Pool.Query(ctx, q, vendorID)
	if err != nil {
		return nil, wrapErr("BookableServicesByVendor: query", err)
	}
	defer rows.Close()
	var out []domain.BookableService
	for rows.Next() {
		svc, err := scanBookableService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, svc)
	}
	return out, rows.Err()
}

func (s *Store) BookableServiceByID(ctx context.Context, id string) (domain.BookableService, error) {
	return scanBookableService(s.Pool.QueryRow(ctx, `SELECT `+serviceCols+` FROM bookable_services WHERE id=$1`, id))
}

// DeleteBookableService hard-deletes a service with no bookings. One with
// booking history is archived instead (inactive and hidden from lists) so
// its bookings keep their reference — archived reports which happened.
func (s *Store) DeleteBookableService(ctx context.Context, id, vendorID string) (archived bool, err error) {
	tag, err := s.Pool.Exec(ctx, `
		UPDATE bookable_services SET active=false, archived_at=now(), updated_at=now()
		WHERE id=$1 AND vendor_id=$2 AND archived_at IS NULL
		  AND EXISTS (SELECT 1 FROM bookings WHERE service_id=$1)`, id, vendorID)
	if err != nil {
		return false, wrapErr("DeleteBookableService: update bookable_services", err)
	}
	if tag.RowsAffected() > 0 {
		return true, nil
	}
	tag, err = s.Pool.Exec(ctx, `
		DELETE FROM bookable_services b WHERE b.id=$1 AND b.vendor_id=$2 AND b.archived_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM bookings WHERE service_id=b.id)`, id, vendorID)
	if err == nil && tag.RowsAffected() == 0 {
		return false, ErrNotFound
	}
	return false, wrapErr("DeleteBookableService: delete from bookable_services", err)
}

// scheduling defaults an unset scheduling to weekly windows.
func scheduling(sc domain.Scheduling) domain.Scheduling {
	if sc == domain.SchedulingOccurrences {
		return sc
	}
	return domain.SchedulingWeekly
}

func orEmptyStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// currencyOrLKR defaults an unset currency to LKR.
func currencyOrLKR(c string) string {
	if c == "" {
		return domain.CurrencyLKR
	}
	return c
}

// pricingMode defaults an unset mode to free, the pre-057 behaviour.
func pricingMode(m domain.PricingMode) domain.PricingMode {
	if m == "" {
		return domain.PricingFree
	}
	return m
}

// capacityUnit defaults an unset unit to bookings, the pre-055 behaviour.
func capacityUnit(u domain.CapacityUnit) domain.CapacityUnit {
	if u == domain.CapacityGuests {
		return u
	}
	return domain.CapacityBookings
}

// heldCapacitySQL is the capacity a service's overlapping bookings use:
// a row count, or the summed party size when the service counts guests.
// Confirmed bookings always hold capacity; a booking awaiting payment holds
// it only until its hold expires. $1 is the service id, $2/$3 the window,
// $4 the service's capacity unit.
const heldCapacitySQL = `
	SELECT COALESCE(CASE WHEN $4 = 'guests' THEN sum(party_size) ELSE count(*) END, 0)
	FROM bookings
	WHERE service_id=$1 AND start_at < $3 AND end_at > $2
	  AND (status='confirmed' OR (status='awaiting_payment' AND hold_expires_at > now()))`

// heldOccurrenceCapacitySQL is heldCapacitySQL for one dated occurrence:
// $1 is the occurrence id, $2 the service's capacity unit.
const heldOccurrenceCapacitySQL = `
	SELECT COALESCE(CASE WHEN $2 = 'guests' THEN sum(party_size) ELSE count(*) END, 0)
	FROM bookings
	WHERE occurrence_id=$1
	  AND (status='confirmed' OR (status='awaiting_payment' AND hold_expires_at > now()))`

// VendorBookingCount is how many bookings a vendor has ever had; a vendor
// with any cannot be hard-deleted.
func (s *Store) VendorBookingCount(ctx context.Context, vendorID string) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM bookings WHERE vendor_id=$1`, vendorID).Scan(&n)
	return n, wrapErr("VendorBookingCount: select from bookings", err)
}

// ---- bookings ----

const bookingCols = `b.id, b.code, b.vendor_id, b.service_id, b.type, b.place_id, b.traveller_id,
	b.start_at, b.end_at, b.party_size, b.status, b.note, b.created_at,
	b.cancelled_at, b.cancelled_by, b.checked_in_at, b.reminder_sent_at,
	b.hold_expires_at, b.amount_minor, b.currency, b.payment_status, b.refunded_minor,
	b.commission_mode, b.commission_rate_bps, b.fee_per_guest_minor, b.commission_minor, b.vendor_net_minor,
	b.free_cancel_hours, b.late_cancel_refund_pct, b.occurrence_id,
	COALESCE(sv.name,''), COALESCE(u.name,''), COALESCE(u.country,''), COALESCE(u.email,''), COALESCE(v.name,'')`
const bookingFrom = ` FROM bookings b
	LEFT JOIN bookable_services sv ON sv.id = b.service_id
	LEFT JOIN users u ON u.id = b.traveller_id
	LEFT JOIN vendors v ON v.id = b.vendor_id `

func scanBooking(row pgx.Row) (domain.Booking, error) {
	var b domain.Booking
	err := row.Scan(&b.ID, &b.Code, &b.VendorID, &b.ServiceID, &b.Type, &b.PlaceID, &b.TravellerID,
		&b.StartAt, &b.EndAt, &b.PartySize, &b.Status, &b.Note, &b.CreatedAt,
		&b.CancelledAt, &b.CancelledBy, &b.CheckedInAt, &b.ReminderSentAt,
		&b.HoldExpiresAt, &b.AmountMinor, &b.Currency, &b.PaymentStatus, &b.RefundedMinor,
		&b.CommissionMode, &b.CommissionRateBps, &b.FeePerGuestMinor, &b.CommissionMinor, &b.VendorNetMinor,
		&b.FreeCancelHours, &b.LateCancelRefundPct, &b.OccurrenceID,
		&b.ServiceName, &b.TravellerName, &b.TravellerCountry, &b.TravellerEmail, &b.VendorName)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	return b, wrapErr("scanBooking: read row", err)
}

func (s *Store) bookingList(ctx context.Context, q string, args ...any) ([]domain.Booking, error) {
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("bookingList: query", err)
	}
	defer rows.Close()
	var out []domain.Booking
	for rows.Next() {
		b, err := scanBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// HeldCapacity is the read-only version of the capacity check, used by the
// traveller-facing availability endpoint (not the atomic write path — see
// CreateBooking for that). It returns capacity used in the service's own
// unit: bookings, or guests.
func (s *Store) HeldCapacity(ctx context.Context, svc domain.BookableService, startAt, endAt time.Time) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, heldCapacitySQL, svc.ID, startAt, endAt, string(capacityUnit(svc.CapacityUnit))).Scan(&n)
	return n, wrapErr("HeldCapacity: query row", err)
}

// CreateBooking atomically checks capacity and inserts. A capacity check
// needs to serialize *multiple* concurrent inserts against the same
// service — done by locking the bookable_services row first (SELECT ...
// FOR UPDATE), then counting overlaps and inserting inside the same
// transaction. A second concurrent call for the same service blocks on the
// row lock until the first commits, then re-reads a consistent count — no
// double-booking race. Unlike RedeemClaim's single UPDATE...WHERE
// status='claimed' (safe because it's one row keyed by primary key), this
// needs the row lock because it's checking an aggregate over many rows.
func (s *Store) CreateBooking(ctx context.Context, b domain.Booking) (domain.Booking, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return b, wrapErr("CreateBooking: begin transaction", err)
	}
	defer tx.Rollback(ctx)

	var capacity int
	var active bool
	var unit string
	err = tx.QueryRow(ctx, `SELECT capacity, active, capacity_unit FROM bookable_services WHERE id=$1 AND archived_at IS NULL FOR UPDATE`, b.ServiceID).
		Scan(&capacity, &active, &unit)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	if err != nil {
		return b, wrapErr("CreateBooking: select from bookable_services", err)
	}
	if !active {
		return b, ErrServiceInactive
	}

	var existing int
	if b.OccurrenceID != nil {
		// A dated occurrence has its own times and may override capacity.
		var occCapacity *int
		var occStatus string
		err := tx.QueryRow(ctx, `SELECT capacity, status, start_at, end_at FROM service_occurrences WHERE id=$1 AND service_id=$2`,
			*b.OccurrenceID, b.ServiceID).Scan(&occCapacity, &occStatus, &b.StartAt, &b.EndAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return b, ErrNotFound
		}
		if err != nil {
			return b, wrapErr("CreateBooking: select from service_occurrences", err)
		}
		if occStatus != "scheduled" {
			return b, ErrServiceInactive
		}
		if occCapacity != nil {
			capacity = *occCapacity
		}
		if err := tx.QueryRow(ctx, heldOccurrenceCapacitySQL, *b.OccurrenceID, unit).Scan(&existing); err != nil {
			return b, wrapErr("CreateBooking: query row", err)
		}
	} else if err := tx.QueryRow(ctx, heldCapacitySQL, b.ServiceID, b.StartAt, b.EndAt, unit).Scan(&existing); err != nil {
		return b, err
	}
	need := 1
	if unit == string(domain.CapacityGuests) {
		need = b.PartySize
	}
	if existing+need > capacity {
		return b, ErrBookingFull
	}

	// A free booking is confirmed straight away; a paid one waits for its
	// payment, holding its seats until HoldExpiresAt.
	b.Status, b.PaymentStatus, b.HoldExpiresAt = domain.BookingConfirmed, domain.PaymentNotRequired, nil
	if b.AmountMinor > 0 {
		hold := time.Now().Add(BookingHoldDuration)
		b.Status, b.PaymentStatus, b.HoldExpiresAt = domain.BookingAwaitingPayment, domain.PaymentPending, &hold
	}
	b.Currency = currencyOrLKR(b.Currency)
	if b.CommissionMode == "" {
		b.CommissionMode = domain.CommissionNone
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO bookings (id, code, vendor_id, service_id, type, place_id, traveller_id, start_at, end_at, party_size, status, note,
			hold_expires_at, amount_minor, currency, payment_status, commission_mode, commission_rate_bps,
			fee_per_guest_minor, commission_minor, vendor_net_minor, free_cancel_hours, late_cancel_refund_pct, occurrence_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
		b.ID, b.Code, b.VendorID, b.ServiceID, b.Type, b.PlaceID, b.TravellerID, b.StartAt, b.EndAt, b.PartySize, b.Status, b.Note,
		b.HoldExpiresAt, b.AmountMinor, b.Currency, b.PaymentStatus, b.CommissionMode, b.CommissionRateBps,
		b.FeePerGuestMinor, b.CommissionMinor, b.VendorNetMinor, b.FreeCancelHours, b.LateCancelRefundPct, b.OccurrenceID); err != nil {
		return b, wrapErr("CreateBooking: insert into bookings", err)
	}
	if _, err := insertOutboxEvent(ctx, tx, domain.TopicBookings, b.ID, "booking.created", map[string]any{
		"bookingId":     b.ID,
		"code":          b.Code,
		"vendorId":      b.VendorID,
		"serviceId":     b.ServiceID,
		"travellerId":   b.TravellerID,
		"status":        b.Status,
		"paymentStatus": b.PaymentStatus,
		"amountMinor":   b.AmountMinor,
		"currency":      b.Currency,
		"partySize":     b.PartySize,
		"startAt":       b.StartAt,
		"endAt":         b.EndAt,
	}); err != nil {
		return b, err
	}
	if err := tx.Commit(ctx); err != nil {
		return b, wrapErr("CreateBooking: commit", err)
	}
	b.CreatedAt = time.Now()
	return b, nil
}

func (s *Store) BookingsByVendor(ctx context.Context, vendorID string) ([]domain.Booking, error) {
	return s.bookingList(ctx, `SELECT `+bookingCols+bookingFrom+`WHERE b.vendor_id=$1 ORDER BY b.start_at DESC`, vendorID)
}

func (s *Store) BookingsByTraveller(ctx context.Context, travellerID string) ([]domain.Booking, error) {
	return s.bookingList(ctx, `SELECT `+bookingCols+bookingFrom+`WHERE b.traveller_id=$1 ORDER BY b.start_at DESC`, travellerID)
}

func (s *Store) BookingByID(ctx context.Context, id string) (domain.Booking, error) {
	return scanBooking(s.Pool.QueryRow(ctx, `SELECT `+bookingCols+bookingFrom+`WHERE b.id=$1`, id))
}

func (s *Store) BookingByCode(ctx context.Context, code string) (domain.Booking, error) {
	return scanBooking(s.Pool.QueryRow(ctx, `SELECT `+bookingCols+bookingFrom+`WHERE upper(b.code)=upper($1)`, code))
}

func (s *Store) CancelBookingAsTraveller(ctx context.Context, id, travellerID string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("CancelBookingAsTraveller: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE bookings SET status='cancelled', cancelled_at=now(), cancelled_by='traveller'
		WHERE id=$1 AND traveller_id=$2 AND status IN ('confirmed','awaiting_payment')`, id, travellerID)
	if err != nil {
		return wrapErr("CancelBookingAsTraveller: update bookings", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := insertOutboxEvent(ctx, tx, domain.TopicBookings, id, "booking.cancelled", map[string]any{
		"bookingId":   id,
		"travellerId": travellerID,
		"cancelledBy": "traveller",
	}); err != nil {
		return err
	}
	return wrapErr("CancelBookingAsTraveller: commit", tx.Commit(ctx))
}

func (s *Store) CancelBookingAsVendor(ctx context.Context, id, vendorID string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("CancelBookingAsVendor: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE bookings SET status='cancelled', cancelled_at=now(), cancelled_by='vendor'
		WHERE id=$1 AND vendor_id=$2 AND status IN ('confirmed','awaiting_payment')`, id, vendorID)
	if err != nil {
		return wrapErr("CancelBookingAsVendor: update bookings", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := insertOutboxEvent(ctx, tx, domain.TopicBookings, id, "booking.cancelled", map[string]any{
		"bookingId":   id,
		"vendorId":    vendorID,
		"cancelledBy": "vendor",
	}); err != nil {
		return err
	}
	return wrapErr("CancelBookingAsVendor: commit", tx.Commit(ctx))
}

// SetBookingStatus lets a vendor mark a booking no_show/completed by hand —
// covers a phone booking or a no-show whose code was never scanned — or
// undo a no-show (status confirmed). The update only applies from a status
// domain.VendorSetStatusFrom allows; corrections out of no_show only while
// the booking ended less than domain.VendorCorrectionWindow ago, so a
// cancelled or completed booking can't be brought back. Marking a free
// booking completed charges its per-guest fee, as a scan would.
func (s *Store) SetBookingStatus(ctx context.Context, id, vendorID string, status domain.BookingStatus) error {
	normal, corrections := domain.VendorSetStatusFrom(status)
	if len(normal)+len(corrections) == 0 {
		// Cancelling goes through CancelBookingWithRefund.
		return ErrInvalidTransition
	}
	toStrs := func(list []domain.BookingStatus) []string {
		out := make([]string, len(list))
		for i, f := range list {
			out[i] = string(f)
		}
		return out
	}
	fromStrs, correctionStrs := toStrs(normal), toStrs(corrections)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("SetBookingStatus: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE bookings SET status=$3,
			checked_in_at = CASE WHEN $3='completed' THEN COALESCE(checked_in_at, now()) ELSE checked_in_at END
		WHERE id=$1 AND vendor_id=$2 AND (status = ANY($4)
			OR (status = ANY($5) AND end_at > now() - make_interval(secs => $6)))`,
		id, vendorID, status, fromStrs, correctionStrs, domain.VendorCorrectionWindow.Seconds())
	if err != nil {
		return wrapErr("SetBookingStatus: update bookings", err)
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM bookings WHERE id=$1 AND vendor_id=$2)`, id, vendorID).Scan(&exists); err != nil {
			return wrapErr("SetBookingStatus: select", err)
		}
		if exists {
			return ErrInvalidTransition
		}
		return ErrNotFound
	}
	if status == domain.BookingCompleted {
		b, err := scanBooking(tx.QueryRow(ctx, `SELECT `+bookingCols+bookingFrom+`WHERE b.id=$1`, id))
		if err != nil {
			return err
		}
		if err := chargePerGuestFee(ctx, tx, b, "vendor:"+vendorID); err != nil {
			return err
		}
	}
	if _, err := insertOutboxEvent(ctx, tx, domain.TopicBookings, id, "booking.status_changed", map[string]any{
		"bookingId": id,
		"vendorId":  vendorID,
		"status":    status,
	}); err != nil {
		return err
	}
	return wrapErr("SetBookingStatus: commit", tx.Commit(ctx))
}

// CheckInBooking marks a confirmed booking completed when its code is
// scanned, and charges the vendor's per-guest fee for a free booking, in
// one transaction. The status flip is guarded by the WHERE clause, so a
// concurrent second scan finds nothing to update (ErrNotFound).
func (s *Store) CheckInBooking(ctx context.Context, id string) (domain.Booking, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return domain.Booking{}, wrapErr("CheckInBooking: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE bookings SET checked_in_at=now(), status='completed' WHERE id=$1 AND status='confirmed'`, id)
	if err != nil {
		return domain.Booking{}, wrapErr("CheckInBooking: update bookings", err)
	}
	if tag.RowsAffected() == 0 {
		return domain.Booking{}, ErrNotFound
	}
	b, err := scanBooking(tx.QueryRow(ctx, `SELECT `+bookingCols+bookingFrom+`WHERE b.id=$1`, id))
	if err != nil {
		return b, err
	}
	if err := chargePerGuestFee(ctx, tx, b, "checkin"); err != nil {
		return b, err
	}
	if _, err := insertOutboxEvent(ctx, tx, domain.TopicBookings, b.ID, "booking.checked_in", map[string]any{
		"bookingId":   b.ID,
		"code":        b.Code,
		"vendorId":    b.VendorID,
		"travellerId": b.TravellerID,
		"status":      b.Status,
	}); err != nil {
		return b, err
	}
	if err := tx.Commit(ctx); err != nil {
		return b, wrapErr("CheckInBooking: commit", err)
	}
	return s.BookingByID(ctx, id)
}

// BookingsForReminder returns confirmed bookings starting within
// [windowStart, windowEnd) that haven't had a reminder sent yet — drives
// booking_reminder_scheduler.go. reminder_sent_at IS NULL is the idempotency
// guard: a re-run only ever picks up rows not yet marked sent.
func (s *Store) BookingsForReminder(ctx context.Context, windowStart, windowEnd time.Time) ([]domain.Booking, error) {
	return s.bookingList(ctx, `
		SELECT `+bookingCols+bookingFrom+`
		WHERE b.status='confirmed' AND b.reminder_sent_at IS NULL
		AND b.start_at >= $1 AND b.start_at < $2`, windowStart, windowEnd)
}

func (s *Store) MarkBookingReminderSent(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE bookings SET reminder_sent_at=now() WHERE id=$1`, id)
	return wrapErr("MarkBookingReminderSent: update bookings", err)
}

// ---- trips / groups ----

func (s *Store) UpsertTrip(ctx context.Context, t domain.Trip) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO trips (owner_id, name, code, start_date, collab, days, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,now())
		ON CONFLICT (owner_id) DO UPDATE SET
			name=EXCLUDED.name, code=EXCLUDED.code, start_date=EXCLUDED.start_date,
			collab=EXCLUDED.collab, days=EXCLUDED.days, updated_at=now()`,
		t.OwnerID, t.Name, t.Code, t.StartDate, jsonb(t.Collab), orEmptyArr(t.Days))
	return wrapErr("UpsertTrip: insert into trips", err)
}

func orEmptyArr(m json.RawMessage) json.RawMessage {
	if len(m) == 0 {
		return json.RawMessage(`[]`)
	}
	return m
}

func (s *Store) TripByOwner(ctx context.Context, ownerID string) (domain.Trip, error) {
	var t domain.Trip
	var collab []byte
	err := s.Pool.QueryRow(ctx,
		`SELECT owner_id, name, code, start_date, collab, days, updated_at FROM trips WHERE owner_id=$1`,
		ownerID).Scan(&t.OwnerID, &t.Name, &t.Code, &t.StartDate, &collab, &t.Days, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, wrapErr("TripByOwner: select from trips", err)
	}
	json.Unmarshal(collab, &t.Collab)
	return t, nil
}

func (s *Store) UpsertGroup(ctx context.Context, g domain.Group) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO groups (owner_id, name, code, member_ids) VALUES ($1,$2,$3,$4)
		ON CONFLICT (owner_id) DO UPDATE SET
			name=EXCLUDED.name, code=EXCLUDED.code, member_ids=EXCLUDED.member_ids`,
		g.OwnerID, g.Name, g.Code, jsonb(g.MemberIDs))
	return wrapErr("UpsertGroup: insert into groups", err)
}

// GroupCodeTaken reports whether a group other than ownerID's already uses
// this code.
func (s *Store) GroupCodeTaken(ctx context.Context, code, ownerID string) (bool, error) {
	var taken bool
	err := s.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM groups WHERE code=$1 AND owner_id<>$2)`,
		code, ownerID).Scan(&taken)
	return taken, wrapErr("GroupCodeTaken: select", err)
}

// IsGroupParticipant reports whether userID owns, or is listed as a member
// of, a group with this code.
func (s *Store) IsGroupParticipant(ctx context.Context, code, userID string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM groups WHERE code=$1 AND (owner_id=$2 OR member_ids ? $2))`,
		code, userID).Scan(&ok)
	return ok, wrapErr("IsGroupParticipant: select", err)
}

func (s *Store) GroupByOwner(ctx context.Context, ownerID string) (domain.Group, error) {
	var g domain.Group
	var members []byte
	err := s.Pool.QueryRow(ctx,
		`SELECT owner_id, name, code, member_ids FROM groups WHERE owner_id=$1`, ownerID).
		Scan(&g.OwnerID, &g.Name, &g.Code, &members)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, wrapErr("GroupByOwner: select from groups", err)
	}
	json.Unmarshal(members, &g.MemberIDs)
	return g, nil
}

// ---- regions / subscriptions ----

func (s *Store) UpsertRegion(ctx context.Context, r domain.Region) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO regions (id, name, x, y, lat, lng, travelers, vendors) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (id) DO UPDATE SET name=EXCLUDED.name, x=EXCLUDED.x, y=EXCLUDED.y,
			lat=EXCLUDED.lat, lng=EXCLUDED.lng,
			travelers=EXCLUDED.travelers, vendors=EXCLUDED.vendors`,
		r.ID, r.Name, r.X, r.Y, r.Lat, r.Lng, r.Travelers, r.Vendors)
	return wrapErr("UpsertRegion: insert into regions", err)
}

func (s *Store) Regions(ctx context.Context) ([]domain.Region, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, name, x, y, lat, lng, travelers, vendors FROM regions ORDER BY id`)
	if err != nil {
		return nil, wrapErr("Regions: select from regions", err)
	}
	defer rows.Close()
	var out []domain.Region
	for rows.Next() {
		var r domain.Region
		if err := rows.Scan(&r.ID, &r.Name, &r.X, &r.Y, &r.Lat, &r.Lng, &r.Travelers, &r.Vendors); err != nil {
			return nil, wrapErr("Regions: read row", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- reviews ----

const reviewCols = `r.id, r.place_id, r.vendor_id, r.traveller_id, r.rating, r.sub_ratings, r.text, r.created_at, COALESCE(u.name,'')`
const reviewFrom = ` FROM reviews r LEFT JOIN users u ON u.id = r.traveller_id `

func scanReview(row pgx.Row) (domain.Review, error) {
	var rv domain.Review
	var subRaw []byte
	err := row.Scan(&rv.ID, &rv.PlaceID, &rv.VendorID, &rv.TravellerID, &rv.Rating, &subRaw, &rv.Text,
		&rv.CreatedAt, &rv.TravellerName)
	if errors.Is(err, pgx.ErrNoRows) {
		return rv, ErrNotFound
	}
	if err != nil {
		return rv, wrapErr("scanReview: read row", err)
	}
	if len(subRaw) > 0 && string(subRaw) != "{}" {
		var m map[string]int
		if json.Unmarshal(subRaw, &m) == nil && len(m) > 0 {
			rv.SubRatings = m
		}
	}
	return rv, nil
}

// ReviewIDForTravellerPlace returns the stored review id for a traveller's
// review of a place — used after UpsertReview (whose ON CONFLICT keeps the
// original id) so callers get the real id to attach photos to.
func (s *Store) ReviewIDForTravellerPlace(ctx context.Context, travellerID, placeID string) (string, error) {
	var id string
	err := s.Pool.QueryRow(ctx,
		`SELECT id FROM reviews WHERE place_id=$1 AND traveller_id=$2`, placeID, travellerID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, wrapErr("ReviewIDForTravellerPlace: select from reviews", err)
}

// ReviewPhotos batch-loads the attached photos (url + thumb key) for a set
// of reviews, keyed by review id — one query for a whole reviews list (no
// N+1). Returned URL/ThumbKey are unsigned/unresolved — handlePlaceReviews
// signs URL and resolves+signs ThumbKey into ThumbURL, same as
// signMediaList does for every other media listing endpoint.
func (s *Store) ReviewPhotos(ctx context.Context, reviewIDs []string) (map[string][]domain.ReviewPhoto, error) {
	out := map[string][]domain.ReviewPhoto{}
	if len(reviewIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx,
		`SELECT owner_id, url, thumb_key, micro_thumb FROM media
		 WHERE owner_type='review' AND role='review' AND status='ready' AND owner_id = ANY($1)
		 ORDER BY created_at ASC`, reviewIDs)
	if err != nil {
		return nil, wrapErr("ReviewPhotos: select from media", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ownerID string
		var p domain.ReviewPhoto
		if err := rows.Scan(&ownerID, &p.URL, &p.ThumbKey, &p.MicroThumb); err != nil {
			return nil, wrapErr("ReviewPhotos: read row", err)
		}
		out[ownerID] = append(out[ownerID], p)
	}
	return out, rows.Err()
}

// UpsertReview is idempotent per traveller+place (one review each, editable).
func (s *Store) UpsertReview(ctx context.Context, rv domain.Review) error {
	subJSON, err := json.Marshal(rv.SubRatings)
	if err != nil || rv.SubRatings == nil {
		subJSON = []byte("{}")
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO reviews (id, place_id, vendor_id, traveller_id, rating, sub_ratings, text, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (place_id, traveller_id) DO UPDATE SET
			rating=EXCLUDED.rating, sub_ratings=EXCLUDED.sub_ratings, text=EXCLUDED.text, created_at=EXCLUDED.created_at`,
		rv.ID, rv.PlaceID, rv.VendorID, rv.TravellerID, rv.Rating, subJSON, rv.Text, rv.CreatedAt)
	return wrapErr("UpsertReview: insert into reviews", err)
}

// VendorSubRatings returns per-dimension average sub-ratings for a vendor
// alongside the category median across vendors in the same category.
func (s *Store) VendorSubRatings(ctx context.Context, vendorID, category string) ([]domain.SubRatingBreakdown, error) {
	rows, err := s.Pool.Query(ctx, `
		WITH vendor_scores AS (
			SELECT kv.key AS dim,
			       avg((kv.value)::double precision) AS vendor_avg,
			       count(*)::int AS cnt
			FROM reviews r,
			     jsonb_each_text(r.sub_ratings) AS kv
			WHERE r.vendor_id = $1
			  AND kv.value ~ '^[1-5]$'
			GROUP BY kv.key
		),
		cat_vendor_avgs AS (
			SELECT r.vendor_id,
			       kv.key AS dim,
			       avg((kv.value)::double precision) AS v_avg
			FROM reviews r
			JOIN vendors v ON v.id = r.vendor_id,
			     jsonb_each_text(r.sub_ratings) AS kv
			WHERE $2 <> '' AND lower(v.category) = lower($2)
			  AND kv.value ~ '^[1-5]$'
			GROUP BY r.vendor_id, kv.key
		),
		cat_medians AS (
			SELECT dim,
			       percentile_cont(0.5) WITHIN GROUP (ORDER BY v_avg) AS med
			FROM cat_vendor_avgs
			GROUP BY dim
		)
		SELECT vs.dim,
		       round(vs.vendor_avg::numeric, 1)::double precision,
		       round(cm.med::numeric, 1)::double precision,
		       vs.cnt
		FROM vendor_scores vs
		LEFT JOIN cat_medians cm ON cm.dim = vs.dim
		ORDER BY vs.vendor_avg ASC, vs.dim ASC`,
		vendorID, category)
	if err != nil {
		return nil, wrapErr("VendorSubRatings: query vendor_scores", err)
	}
	defer rows.Close()
	out := []domain.SubRatingBreakdown{}
	for rows.Next() {
		var b domain.SubRatingBreakdown
		if err := rows.Scan(&b.Dimension, &b.VendorAvg, &b.CategoryMedian, &b.Count); err != nil {
			return nil, wrapErr("VendorSubRatings: read row", err)
		}
		b.Low = b.VendorAvg < 3.5 || (b.CategoryMedian != nil && b.VendorAvg < *b.CategoryMedian)
		out = append(out, b)
	}
	return out, rows.Err()
}

// PlaceSubRatings returns per-dimension average sub-ratings and counts for
// a single place (public aggregate shown on GET /places/{id}).
func (s *Store) PlaceSubRatings(ctx context.Context, placeID string) ([]domain.PlaceSubRating, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT kv.key AS dim,
		       round(avg((kv.value)::double precision)::numeric, 1)::double precision AS avg,
		       count(*)::int AS cnt
		FROM reviews r,
		     jsonb_each_text(r.sub_ratings) AS kv
		WHERE r.place_id = $1 AND r.hidden_at IS NULL
		  AND kv.value ~ '^[1-5]$'
		GROUP BY kv.key
		ORDER BY cnt DESC, dim ASC`,
		placeID)
	if err != nil {
		return nil, wrapErr("PlaceSubRatings: select from reviews", err)
	}
	defer rows.Close()
	var out []domain.PlaceSubRating
	for rows.Next() {
		var sr domain.PlaceSubRating
		if err := rows.Scan(&sr.Dimension, &sr.Avg, &sr.Count); err != nil {
			return nil, wrapErr("PlaceSubRatings: read row", err)
		}
		out = append(out, sr)
	}
	return out, rows.Err()
}

// DeleteReview deletes a review by ID (e.g. for content moderation).
func (s *Store) DeleteReview(ctx context.Context, id string) error {
	res, err := s.Pool.Exec(ctx, `DELETE FROM reviews WHERE id=$1`, id)
	if err != nil {
		return wrapErr("DeleteReview: delete from reviews", err)
	}
	if res.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ReviewsByPlace(ctx context.Context, placeID string) ([]domain.Review, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+reviewCols+reviewFrom+`WHERE r.place_id=$1 AND r.hidden_at IS NULL ORDER BY r.created_at DESC`, placeID)
	if err != nil {
		return nil, wrapErr("ReviewsByPlace: query", err)
	}
	defer rows.Close()
	var out []domain.Review
	for rows.Next() {
		rv, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	return out, rows.Err()
}

// ReviewsByVendorBad returns only the low (<=2) ratings for a vendor — the
// ones behind an admin-map flag.
func (s *Store) ReviewsByVendorBad(ctx context.Context, vendorID string) ([]domain.Review, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+reviewCols+reviewFrom+`WHERE r.vendor_id=$1 AND r.rating <= 2 ORDER BY r.created_at DESC`, vendorID)
	if err != nil {
		return nil, wrapErr("ReviewsByVendorBad: query", err)
	}
	defer rows.Close()
	var out []domain.Review
	for rows.Next() {
		rv, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	return out, rows.Err()
}

// ReviewByID fetches one review — used to verify the author before letting a
// traveller attach photos to it.
func (s *Store) ReviewByID(ctx context.Context, id string) (domain.Review, error) {
	return scanReview(s.Pool.QueryRow(ctx, `SELECT `+reviewCols+reviewFrom+`WHERE r.id=$1`, id))
}

// ReviewsByVendor lists every review for a vendor (all ratings), newest
// first — the admin vendor-detail Reviews tab. ReviewsByVendorBad stays the
// geo map's flag source.
func (s *Store) ReviewsByVendor(ctx context.Context, vendorID string) ([]domain.Review, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+reviewCols+reviewFrom+`WHERE r.vendor_id=$1 ORDER BY r.created_at DESC`, vendorID)
	if err != nil {
		return nil, wrapErr("ReviewsByVendor: query", err)
	}
	defer rows.Close()
	var out []domain.Review
	for rows.Next() {
		rv, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	return out, rows.Err()
}

// VoidClaim deletes or voids a claim record by ID for admin correction.
// ReviewsByTraveller lists reviews written by a traveller, newest first.
func (s *Store) ReviewsByTraveller(ctx context.Context, travellerID string) ([]domain.Review, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT `+reviewCols+reviewFrom+`WHERE r.traveller_id=$1 ORDER BY r.created_at DESC LIMIT 50`, travellerID)
	if err != nil {
		return nil, wrapErr("ReviewsByTraveller: query", err)
	}
	defer rows.Close()
	var out []domain.Review
	for rows.Next() {
		rv, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rv)
	}
	return out, rows.Err()
}

func (s *Store) VoidClaim(ctx context.Context, claimID string) error {
	res, err := s.Pool.Exec(ctx, `DELETE FROM claims WHERE id=$1`, claimID)
	if err != nil {
		return wrapErr("VoidClaim: delete from claims", err)
	}
	if res.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TripsByOwner retrieves all trips owned by a traveler.
func (s *Store) TripsByOwner(ctx context.Context, ownerID string) ([]domain.Trip, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT name, code, start_date, collab, days FROM trips WHERE owner_id=$1 ORDER BY updated_at DESC`, ownerID)
	if err != nil {
		return nil, wrapErr("TripsByOwner: select from trips", err)
	}
	defer rows.Close()
	out := []domain.Trip{}
	for rows.Next() {
		var t domain.Trip
		t.OwnerID = ownerID
		if err := rows.Scan(&t.Name, &t.Code, &t.StartDate, &t.Collab, &t.Days); err != nil {
			return nil, wrapErr("TripsByOwner: read row", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---- vibes / checkins ----

// AddVibeCheckin always inserts a new row — unlike the old vibe_votes it
// replaces, a traveller's rating is never overwritten, only added to, so
// the full history stays available for future vibe-based recommendations.
func (s *Store) AddVibeCheckin(ctx context.Context, placeID, travellerID string, productive, loud, crowded int) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO vibe_checkins (place_id, traveller_id, productive, loud, crowded)
		VALUES ($1,$2,$3,$4,$5)`, placeID, travellerID, productive, loud, crowded)
	return wrapErr("AddVibeCheckin: insert into vibe_checkins", err)
}

// UpsertVibeCheckin updates the traveller's check-in for placeID if one was created
// within cooldownWindow, updating created_at to now() and updating any dimensions with
// values > 0 (or keeping existing values when the dimension is 0). If no check-in exists
// within cooldownWindow, a new row is inserted.
func (s *Store) UpsertVibeCheckin(ctx context.Context, placeID, travellerID string, productive, loud, crowded int, cooldownWindow time.Duration) (domain.VibeCheckin, error) {
	var c domain.VibeCheckin
	if cooldownWindow > 0 {
		err := s.Pool.QueryRow(ctx, `
			WITH latest AS (
				SELECT id
				FROM vibe_checkins
				WHERE place_id = $1 AND traveller_id = $2 AND created_at > now() - make_interval(secs => $6)
				ORDER BY created_at DESC
				LIMIT 1
			)
			UPDATE vibe_checkins
			SET productive = CASE WHEN $3 > 0 THEN $3 ELSE productive END,
			    loud = CASE WHEN $4 > 0 THEN $4 ELSE loud END,
			    crowded = CASE WHEN $5 > 0 THEN $5 ELSE crowded END,
			    created_at = now()
			WHERE id = (SELECT id FROM latest)
			RETURNING place_id, traveller_id, productive, loud, crowded, created_at`,
			placeID, travellerID, productive, loud, crowded, cooldownWindow.Seconds(),
		).Scan(&c.PlaceID, &c.TravellerID, &c.Productive, &c.Loud, &c.Crowded, &c.CreatedAt)
		if err == nil {
			return c, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return c, wrapErr("UpsertVibeCheckin: update vibe_checkins", err)
		}
	}

	err := s.Pool.QueryRow(ctx, `
		INSERT INTO vibe_checkins (place_id, traveller_id, productive, loud, crowded)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING place_id, traveller_id, productive, loud, crowded, created_at`,
		placeID, travellerID, productive, loud, crowded,
	).Scan(&c.PlaceID, &c.TravellerID, &c.Productive, &c.Loud, &c.Crowded, &c.CreatedAt)
	return c, wrapErr("UpsertVibeCheckin: insert into vibe_checkins", err)
}

// VibeAggregate averages each traveller's most recent check-in at placeID
// from the last 30 days — a rolling "current vibe" reading, not an all-time
// blend that would never reflect a place's vibe actually changing.
// VibeAggregates is VibeAggregate for many places in one query (the places
// list used to run one query per place). Places with no recent check-ins
// get a zero aggregate, matching VibeAggregate's coalesce.
func (s *Store) VibeAggregates(ctx context.Context, placeIDs []string) (map[string]domain.VibeAggregate, error) {
	out := make(map[string]domain.VibeAggregate, len(placeIDs))
	if len(placeIDs) == 0 {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT place_id, avg(productive), avg(loud), avg(crowded), count(*)
		FROM (
			SELECT DISTINCT ON (place_id, traveller_id) place_id, productive, loud, crowded
			FROM vibe_checkins
			WHERE place_id = ANY($1) AND created_at > now() - interval '30 days'
			ORDER BY place_id, traveller_id, created_at DESC
		) latest
		GROUP BY place_id`, placeIDs)
	if err != nil {
		return nil, wrapErr("VibeAggregates: select", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var agg domain.VibeAggregate
		if err := rows.Scan(&id, &agg.Productive, &agg.Loud, &agg.Crowded, &agg.SampleSize); err != nil {
			return nil, wrapErr("VibeAggregates: read row", err)
		}
		out[id] = agg
	}
	if err := rows.Err(); err != nil {
		return nil, wrapErr("VibeAggregates: read rows", err)
	}
	for _, id := range placeIDs {
		if _, ok := out[id]; !ok {
			out[id] = domain.VibeAggregate{}
		}
	}
	return out, nil
}

func (s *Store) VibeAggregate(ctx context.Context, placeID string) (domain.VibeAggregate, error) {
	var agg domain.VibeAggregate
	err := s.Pool.QueryRow(ctx, `
		SELECT coalesce(avg(productive), 0), coalesce(avg(loud), 0), coalesce(avg(crowded), 0), count(*)
		FROM (
			SELECT DISTINCT ON (traveller_id) productive, loud, crowded
			FROM vibe_checkins
			WHERE place_id=$1 AND created_at > now() - interval '30 days'
			ORDER BY traveller_id, created_at DESC
		) latest`, placeID).Scan(&agg.Productive, &agg.Loud, &agg.Crowded, &agg.SampleSize)
	return agg, wrapErr("VibeAggregate: select", err)
}

// MyLatestVibeCheckin returns one traveller's most recent check-in at a
// place, how ever old — unlike VibeAggregate this has no recency window,
// since "what I last rated it" should never just disappear.
func (s *Store) MyLatestVibeCheckin(ctx context.Context, placeID, travellerID string) (domain.VibeCheckin, error) {
	c := domain.VibeCheckin{PlaceID: placeID, TravellerID: travellerID}
	err := s.Pool.QueryRow(ctx, `
		SELECT productive, loud, crowded, created_at FROM vibe_checkins
		WHERE place_id=$1 AND traveller_id=$2
		ORDER BY created_at DESC LIMIT 1`, placeID, travellerID).
		Scan(&c.Productive, &c.Loud, &c.Crowded, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, wrapErr("MyLatestVibeCheckin: select from vibe_checkins", err)
}

// VibeCheckinsByTraveller returns all vibe checkins for a traveller, newest first.
func (s *Store) VibeCheckinsByTraveller(ctx context.Context, travellerID string) ([]domain.VibeCheckin, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT place_id, traveller_id, productive, loud, crowded, created_at
		FROM vibe_checkins
		WHERE traveller_id=$1
		ORDER BY created_at DESC`, travellerID)
	if err != nil {
		return nil, wrapErr("VibeCheckinsByTraveller: select from vibe_checkins", err)
	}
	defer rows.Close()
	out := []domain.VibeCheckin{}
	for rows.Next() {
		var c domain.VibeCheckin
		if err := rows.Scan(&c.PlaceID, &c.TravellerID, &c.Productive, &c.Loud, &c.Crowded, &c.CreatedAt); err != nil {
			return nil, wrapErr("VibeCheckinsByTraveller: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GuideConversationsByTraveller returns all guide conversations for a traveller, newest first.
func (s *Store) GuideConversationsByTraveller(ctx context.Context, travellerID string) ([]domain.GuideConversation, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, created_at, updated_at
		FROM guide_conversations
		WHERE traveller_id=$1
		ORDER BY updated_at DESC`, travellerID)
	if err != nil {
		return nil, wrapErr("GuideConversationsByTraveller: select from guide_conversations", err)
	}
	defer rows.Close()
	out := []domain.GuideConversation{}
	for rows.Next() {
		var c domain.GuideConversation
		if err := rows.Scan(&c.ID, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, wrapErr("GuideConversationsByTraveller: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- Local Guide chat (see internal/http/guide.go) ----

// CreateGuideConversation starts a new conversation with the given id
// (caller-generated, see newID("gconv")).
func (s *Store) CreateGuideConversation(ctx context.Context, id, travellerID string) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO guide_conversations (id, traveller_id) VALUES ($1,$2)`, id, travellerID)
	return wrapErr("CreateGuideConversation: insert into guide_conversations", err)
}

// LatestGuideConversation returns the traveller's most recently updated
// conversation, so the app can resume it on reopen.
func (s *Store) LatestGuideConversation(ctx context.Context, travellerID string) (domain.GuideConversation, error) {
	var c domain.GuideConversation
	err := s.Pool.QueryRow(ctx, `
		SELECT id, created_at, updated_at FROM guide_conversations
		WHERE traveller_id=$1 ORDER BY updated_at DESC LIMIT 1`, travellerID).
		Scan(&c.ID, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, wrapErr("LatestGuideConversation: select from guide_conversations", err)
}

// GuideConversationOwner returns the traveller_id a conversation belongs
// to, for an ownership check before appending to or reading it.
func (s *Store) GuideConversationOwner(ctx context.Context, conversationID string) (string, error) {
	var travellerID string
	err := s.Pool.QueryRow(ctx,
		`SELECT traveller_id FROM guide_conversations WHERE id=$1`, conversationID).Scan(&travellerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return travellerID, wrapErr("GuideConversationOwner: select from guide_conversations", err)
}

// InsertGuideMessage appends one turn and bumps the conversation's
// updated_at (so LatestGuideConversation reflects real recency).
// ClearGuideConversation deletes a conversation and its messages.
func (s *Store) ClearGuideConversation(ctx context.Context, conversationID, travellerID string) error {
	_, err := s.Pool.Exec(ctx,
		`DELETE FROM guide_conversations WHERE id=$1 AND traveller_id=$2`, conversationID, travellerID)
	return wrapErr("ClearGuideConversation: delete from guide_conversations", err)
}

// ClearLatestGuideConversation deletes all guide conversations for a traveller.
func (s *Store) ClearLatestGuideConversation(ctx context.Context, travellerID string) error {
	_, err := s.Pool.Exec(ctx,
		`DELETE FROM guide_conversations WHERE traveller_id=$1`, travellerID)
	return wrapErr("ClearLatestGuideConversation: delete from guide_conversations", err)
}

func (s *Store) InsertGuideMessage(ctx context.Context, m domain.GuideMessage) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("InsertGuideMessage: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO guide_messages (conversation_id, role, content, place_ids, payload)
		VALUES ($1,$2,$3,$4,$5)`,
		m.ConversationID, m.Role, m.Content, jsonb(m.PlaceIDs), nullJSON(m.Payload)); err != nil {
		return wrapErr("InsertGuideMessage: insert into guide_messages", err)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE guide_conversations SET updated_at=now() WHERE id=$1`, m.ConversationID); err != nil {
		return wrapErr("InsertGuideMessage: update guide_conversations", err)
	}
	return wrapErr("InsertGuideMessage: commit", tx.Commit(ctx))
}

// GuideMessagesByConversation lists a conversation's turns oldest-first,
// for both replaying history to the traveller and as context for the LLM.
func (s *Store) GuideMessagesByConversation(ctx context.Context, conversationID string) ([]domain.GuideMessage, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT role, content, place_ids, payload, created_at FROM guide_messages
		WHERE conversation_id=$1 ORDER BY created_at ASC`, conversationID)
	if err != nil {
		return nil, wrapErr("GuideMessagesByConversation: select from guide_messages", err)
	}
	defer rows.Close()
	out := []domain.GuideMessage{}
	for rows.Next() {
		var m domain.GuideMessage
		var placeIDs []byte
		if err := rows.Scan(&m.Role, &m.Content, &placeIDs, &m.Payload, &m.CreatedAt); err != nil {
			return nil, wrapErr("GuideMessagesByConversation: read row", err)
		}
		m.ConversationID = conversationID
		json.Unmarshal(placeIDs, &m.PlaceIDs)
		out = append(out, m)
	}
	return out, rows.Err()
}

// GuideMessagesByTraveller returns all user-visible turns for a given traveller across all conversations
func (s *Store) GuideMessagesByTraveller(ctx context.Context, travellerID string) ([]domain.GuideMessage, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT m.conversation_id, m.role, m.content, m.place_ids, m.payload, m.created_at
		FROM guide_messages m
		JOIN guide_conversations c ON m.conversation_id = c.id
		WHERE c.traveller_id = $1
		ORDER BY m.created_at ASC`, travellerID)
	if err != nil {
		return nil, wrapErr("GuideMessagesByTraveller: select from guide_messages", err)
	}
	defer rows.Close()
	out := []domain.GuideMessage{}
	for rows.Next() {
		var m domain.GuideMessage
		var placeIDs []byte
		if err := rows.Scan(&m.ConversationID, &m.Role, &m.Content, &placeIDs, &m.Payload, &m.CreatedAt); err != nil {
			return nil, wrapErr("GuideMessagesByTraveller: read row", err)
		}
		json.Unmarshal(placeIDs, &m.PlaceIDs)
		out = append(out, m)
	}
	return out, rows.Err()
}

// InsertGuideRequest records telemetry for one POST /guide/chat call,
// success or failure — see recordGuideRequest in internal/http/guide.go.
func (s *Store) InsertGuideRequest(ctx context.Context, r domain.GuideRequest) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO guide_requests
			(conversation_id, traveller_id, status, error_message, latency_ms, tools_used, used_semantic_query, input_tokens, output_tokens)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		r.ConversationID, r.TravellerID, r.Status, r.ErrorMessage, r.LatencyMs,
		jsonb(r.ToolsUsed), r.UsedSemanticQuery, r.InputTokens, r.OutputTokens)
	return wrapErr("InsertGuideRequest: insert into guide_requests", err)
}

// GuideStats aggregates Local Guide usage/reliability for the admin
// dashboard — same scalar-correlated-subquery pattern as VendorSummary.
func (s *Store) GuideStats(ctx context.Context) (domain.GuideStats, error) {
	var st domain.GuideStats
	err := s.Pool.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM guide_conversations),
			(SELECT count(*) FROM guide_messages),
			(SELECT count(*) FROM guide_messages WHERE created_at >= date_trunc('day', now())),
			(SELECT count(*) FROM guide_messages WHERE created_at >= now() - interval '7 days'),
			(SELECT count(*) FROM guide_requests WHERE created_at >= now() - interval '7 days'),
			(SELECT count(*) FROM guide_requests WHERE created_at >= now() - interval '7 days' AND status = 'ok'),
			(SELECT count(*) FROM guide_requests WHERE created_at >= now() - interval '7 days' AND status = 'rate_limited'),
			(SELECT count(*) FROM guide_requests WHERE created_at >= now() - interval '7 days' AND status = 'error'),
			(SELECT COALESCE(avg(latency_ms), 0) FROM guide_requests WHERE created_at >= now() - interval '7 days'),
			(SELECT count(*) FROM guide_requests WHERE created_at >= now() - interval '7 days' AND used_semantic_query),
			(SELECT count(*) FROM places WHERE embedding IS NOT NULL),
			(SELECT count(*) FROM places)`).Scan(
		&st.TotalConversations, &st.TotalMessages, &st.MessagesToday, &st.Messages7d,
		&st.Requests7d, &st.OkCount7d, &st.RateLimitedCount7d, &st.ErrorCount7d,
		&st.AvgLatencyMs7d, &st.SemanticQueryCount7d, &st.PlacesEmbedded, &st.PlacesTotal,
	)
	return st, wrapErr("GuideStats: select", err)
}

// GuideToolUsage breaks down tool-call counts over the trailing 7 days —
// the one place this needs an actual GROUP BY, since tool names live inside
// a JSONB array column rather than a scalar one.
func (s *Store) GuideToolUsage(ctx context.Context) ([]domain.ToolUsageCount, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT tool, count(*) FROM guide_requests, jsonb_array_elements_text(tools_used) AS tool
		WHERE created_at >= now() - interval '7 days'
		GROUP BY tool ORDER BY count(*) DESC`)
	if err != nil {
		return nil, wrapErr("GuideToolUsage: select from guide_requests", err)
	}
	defer rows.Close()
	out := []domain.ToolUsageCount{}
	for rows.Next() {
		var t domain.ToolUsageCount
		if err := rows.Scan(&t.Tool, &t.Count); err != nil {
			return nil, wrapErr("GuideToolUsage: read row", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RecentGuideUsers lists the most recently active Local Guide users
// for the admin dashboard's browsable list, along with their analytics.
func (s *Store) RecentGuideUsers(ctx context.Context, limit int) ([]domain.GuideUserSummary, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT
			u.id,
			COALESCE(u.name, ''),
			COALESCE((SELECT count(*) FROM guide_messages m 
				JOIN guide_conversations c ON m.conversation_id = c.id 
				WHERE c.traveller_id = u.id), 0) AS total_messages,
			COALESCE((SELECT count(*) FROM guide_requests r 
				WHERE r.traveller_id = u.id AND r.status = 'error'), 0) AS error_count,
			COALESCE((SELECT sum(input_tokens) FROM guide_requests r 
				WHERE r.traveller_id = u.id), 0) AS input_tokens,
			COALESCE((SELECT sum(output_tokens) FROM guide_requests r 
				WHERE r.traveller_id = u.id), 0) AS output_tokens,
			COALESCE((SELECT count(*) FROM trips t 
				WHERE t.owner_id = u.id), 0) AS trips_planned,
			COALESCE((SELECT max(created_at) FROM guide_requests r 
				WHERE r.traveller_id = u.id), u.created_at) AS last_active_at
		FROM users u
		WHERE EXISTS (SELECT 1 FROM guide_requests r WHERE r.traveller_id = u.id)
		ORDER BY last_active_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, wrapErr("RecentGuideUsers: select from users", err)
	}
	defer rows.Close()
	out := []domain.GuideUserSummary{}
	for rows.Next() {
		var g domain.GuideUserSummary
		if err := rows.Scan(&g.TravellerID, &g.TravellerName, &g.TotalMessages, &g.ErrorCount, &g.InputTokens, &g.OutputTokens, &g.TripsPlanned, &g.LastActiveAt); err != nil {
			return nil, wrapErr("RecentGuideUsers: read row", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// RecentGuideConversations lists the most recently updated conversations
// for the admin dashboard's browsable list.
func (s *Store) RecentGuideConversations(ctx context.Context, limit int) ([]domain.GuideConversationSummary, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT c.id, COALESCE(u.name, ''),
			(SELECT count(*) FROM guide_messages m WHERE m.conversation_id = c.id),
			COALESCE((SELECT content FROM guide_messages m
				WHERE m.conversation_id = c.id ORDER BY m.created_at DESC LIMIT 1), ''),
			c.updated_at
		FROM guide_conversations c
		LEFT JOIN users u ON u.id = c.traveller_id
		ORDER BY c.updated_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, wrapErr("RecentGuideConversations: select from guide_conversations", err)
	}
	defer rows.Close()
	out := []domain.GuideConversationSummary{}
	for rows.Next() {
		var g domain.GuideConversationSummary
		if err := rows.Scan(&g.ID, &g.TravellerName, &g.MessageCount, &g.LastMessage, &g.UpdatedAt); err != nil {
			return nil, wrapErr("RecentGuideConversations: read row", err)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) AddCheckin(ctx context.Context, placeID, travellerID string) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO checkins (place_id, traveller_id) VALUES ($1,$2)`, placeID, travellerID)
	return wrapErr("AddCheckin: insert into checkins", err)
}

// CheckinsByTraveller returns all checkins for a traveller, newest first.
func (s *Store) CheckinsByTraveller(ctx context.Context, travellerID string) ([]domain.Checkin, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, place_id, traveller_id, created_at
		FROM checkins
		WHERE traveller_id=$1
		ORDER BY created_at DESC`, travellerID)
	if err != nil {
		return nil, wrapErr("CheckinsByTraveller: select from checkins", err)
	}
	defer rows.Close()
	out := []domain.Checkin{}
	for rows.Next() {
		var c domain.Checkin
		if err := rows.Scan(&c.ID, &c.PlaceID, &c.TravellerID, &c.CreatedAt); err != nil {
			return nil, wrapErr("CheckinsByTraveller: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetDailyQuestProgress counts the distinct places a traveller has checked
// into since dayStart — the start of the UTC quest day, passed in rather than
// taken from Postgres CURRENT_DATE so it can't disagree with the UTC date the
// quest schedule is looked up by.
func (s *Store) GetDailyQuestProgress(ctx context.Context, travellerID string, dayStart time.Time) (int, error) {
	var count int
	err := s.Pool.QueryRow(ctx,
		`SELECT COUNT(DISTINCT place_id)
		 FROM checkins
		 WHERE traveller_id = $1
		 AND created_at >= $2`, travellerID, dayStart).Scan(&count)
	return count, wrapErr("GetDailyQuestProgress: select from checkins", err)
}

// RecordQuestCompletion saves that a traveller finished a day's quest, once
// per traveller and day, and returns when it was first recorded.
func (s *Store) RecordQuestCompletion(ctx context.Context, c domain.QuestCompletion) (time.Time, error) {
	var at time.Time
	// DO UPDATE with a no-op set (rather than DO NOTHING) so RETURNING also
	// yields the existing row's completed_at on repeat calls.
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO quest_completions (traveller_id, date, vendor_id, goal, reward_description)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (traveller_id, date) DO UPDATE SET traveller_id = quest_completions.traveller_id
		RETURNING completed_at`,
		c.TravellerID, c.Date, c.VendorID, c.Goal, c.RewardDescription).Scan(&at)
	return at, wrapErr("RecordQuestCompletion: insert into quest_completions", err)
}

// QuestClaimedAt is when a traveller's reward for date was scanned, or nil.
func (s *Store) QuestClaimedAt(ctx context.Context, travellerID, date string) (*time.Time, error) {
	var at time.Time
	err := s.Pool.QueryRow(ctx,
		`SELECT claimed_at FROM quest_claims WHERE traveller_id = $1 AND date = $2`, travellerID, date).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, wrapErr("QuestClaimedAt: select from quest_claims", err)
	}
	return &at, nil
}

// ListQuestCompletions returns completions newest first, with the
// traveller's name/email, the sponsor's name, and when (if) the reward was
// redeemed.
func (s *Store) ListQuestCompletions(ctx context.Context, f domain.QuestCompletionFilter) ([]domain.QuestCompletion, error) {
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT qc.traveller_id, COALESCE(u.name, ''), COALESCE(u.email, ''), qc.date, qc.vendor_id,
		       COALESCE(v.name, $7), qc.goal, qc.reward_description, qc.completed_at, cl.claimed_at
		FROM quest_completions qc
		LEFT JOIN users u ON u.id = qc.traveller_id
		LEFT JOIN vendors v ON v.id = qc.vendor_id
		LEFT JOIN quest_claims cl ON cl.traveller_id = qc.traveller_id AND cl.date = qc.date
		WHERE ($1 = '' OR qc.date = $1)
		  AND ($2 = '' OR qc.date >= $2)
		  AND ($3 = '' OR qc.vendor_id = $3)
		  AND ($4 = '' OR qc.traveller_id = $4)
		  AND ($5::timestamptz IS NULL OR qc.completed_at < $5)
		ORDER BY qc.completed_at DESC
		LIMIT $6`,
		f.Date, f.Since, f.VendorID, f.TravellerID, f.Before, limit, brand.Name)
	if err != nil {
		return nil, wrapErr("ListQuestCompletions: select from quest_completions", err)
	}
	defer rows.Close()
	out := []domain.QuestCompletion{}
	for rows.Next() {
		var c domain.QuestCompletion
		if err := rows.Scan(&c.TravellerID, &c.TravellerName, &c.TravellerEmail, &c.Date, &c.VendorID,
			&c.SponsorName, &c.Goal, &c.RewardDescription, &c.CompletedAt, &c.RedeemedAt); err != nil {
			return nil, wrapErr("ListQuestCompletions: read row", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// QuestCompletionsCount is how many travellers finished vendorID's quest on date.
func (s *Store) QuestCompletionsCount(ctx context.Context, vendorID, date string) (int, error) {
	var count int
	err := s.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM quest_completions WHERE vendor_id = $1 AND date = $2`, vendorID, date).Scan(&count)
	return count, wrapErr("QuestCompletionsCount: select from quest_completions", err)
}

// ---- vendor notifications ----

// UpsertVendorNotification stores n. CreatedAt is when it happened (now if
// zero); the display time is worked out from it when the list is read.
func (s *Store) UpsertVendorNotification(ctx context.Context, vendorID string, n domain.VendorNotification) error {
	createdAt := time.Now()
	if n.CreatedAt != nil {
		createdAt = *n.CreatedAt
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO vendor_notifications (id, vendor_id, icon, tone, title, sub, t, unread, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (id) DO UPDATE SET icon=EXCLUDED.icon, tone=EXCLUDED.tone,
			title=EXCLUDED.title, sub=EXCLUDED.sub, t=EXCLUDED.t, unread=EXCLUDED.unread`,
		n.ID, vendorID, n.Icon, n.Tone, n.Title, n.Sub, n.Time, n.Unread, createdAt)
	return wrapErr("UpsertVendorNotification: insert into vendor_notifications", err)
}

// vendorNotificationLimit caps the vendor's notification list.
const vendorNotificationLimit = 100

// VendorNotifications returns the vendor's newest notifications first.
// Rows from before created_at existed keep their stored display text and
// sort after the rest.
func (s *Store) VendorNotifications(ctx context.Context, vendorID string) ([]domain.VendorNotification, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT id, icon, tone, title, sub, t, unread, created_at FROM vendor_notifications WHERE vendor_id=$1
		 ORDER BY created_at DESC NULLS LAST, id LIMIT $2`,
		vendorID, vendorNotificationLimit)
	if err != nil {
		return nil, wrapErr("VendorNotifications: select from vendor_notifications", err)
	}
	defer rows.Close()
	var out []domain.VendorNotification
	for rows.Next() {
		var n domain.VendorNotification
		if err := rows.Scan(&n.ID, &n.Icon, &n.Tone, &n.Title, &n.Sub, &n.Time, &n.Unread, &n.CreatedAt); err != nil {
			return nil, wrapErr("VendorNotifications: read row", err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) MarkVendorNotificationsRead(ctx context.Context, vendorID string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE vendor_notifications SET unread=false WHERE vendor_id=$1`, vendorID)
	return wrapErr("MarkVendorNotificationsRead: update vendor_notifications", err)
}

// ---- admin audit log ----

func (s *Store) InsertAdminAuditLog(ctx context.Context, e domain.AdminAuditLog) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO admin_audit_log (actor_id, actor_email, actor_name, action, target_type, target_id, metadata, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		e.ActorID, e.ActorEmail, e.ActorName, e.Action, e.TargetType, e.TargetID, e.Metadata, e.CreatedAt)
	return wrapErr("InsertAdminAuditLog: insert into admin_audit_log", err)
}

// AdminAuditLogs lists entries most-recent-first, optionally filtered by
// targetType and/or actorID, cursor-paginated by id (beforeID=0 starts
// from the newest row).
func (s *Store) AdminAuditLogs(ctx context.Context, beforeID int64, targetType, actorID string, limit int) ([]domain.AdminAuditLog, error) {
	q := `SELECT id, actor_id, actor_email, actor_name, action, target_type, target_id, metadata, created_at
		FROM admin_audit_log WHERE ($1 = 0 OR id < $1)`
	args := []any{beforeID}
	if targetType != "" {
		args = append(args, targetType)
		q += fmt.Sprintf(` AND target_type=$%d`, len(args))
	}
	if actorID != "" {
		args = append(args, actorID)
		q += fmt.Sprintf(` AND actor_id=$%d`, len(args))
	}
	q += fmt.Sprintf(` ORDER BY id DESC LIMIT %d`, limit)
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, wrapErr("AdminAuditLogs: query", err)
	}
	defer rows.Close()
	var out []domain.AdminAuditLog
	for rows.Next() {
		var e domain.AdminAuditLog
		if err := rows.Scan(&e.ID, &e.ActorID, &e.ActorEmail, &e.ActorName, &e.Action,
			&e.TargetType, &e.TargetID, &e.Metadata, &e.CreatedAt); err != nil {
			return nil, wrapErr("AdminAuditLogs: read row", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// AuditLogsByTarget returns the admin-action history for one specific entity
// (e.g. a single vendor), newest first — powers the vendor-detail History
// tab. AdminAuditLogs filters by target *type* and actor, not target id.
func (s *Store) AuditLogsByTarget(ctx context.Context, targetType, targetID string, limit int) ([]domain.AdminAuditLog, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, actor_id, actor_email, actor_name, action, target_type, target_id, metadata, created_at
		FROM admin_audit_log
		WHERE target_type=$1 AND target_id=$2
		ORDER BY id DESC LIMIT $3`, targetType, targetID, limit)
	if err != nil {
		return nil, wrapErr("AuditLogsByTarget: select from admin_audit_log", err)
	}
	defer rows.Close()
	out := []domain.AdminAuditLog{}
	for rows.Next() {
		var e domain.AdminAuditLog
		if err := rows.Scan(&e.ID, &e.ActorID, &e.ActorEmail, &e.ActorName, &e.Action,
			&e.TargetType, &e.TargetID, &e.Metadata, &e.CreatedAt); err != nil {
			return nil, wrapErr("AuditLogsByTarget: read row", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- admin search ----

// AdminSearchResults is a query-response shape (not a persisted entity),
// so it lives here rather than in package domain.
type AdminSearchResults struct {
	Vendors       []domain.Vendor       `json:"vendors"`
	Subscriptions []domain.Subscription `json:"subscriptions"`
}

// AdminSearch runs two independent ILIKE lookups (vendor and subscription
// name) — data volumes here don't warrant full-text-search infra.
func (s *Store) AdminSearch(ctx context.Context, q string, limit int) (AdminSearchResults, error) {
	out := AdminSearchResults{Vendors: []domain.Vendor{}, Subscriptions: []domain.Subscription{}}
	pattern := "%" + q + "%"

	vendorRows, err := s.Pool.Query(ctx,
		`SELECT `+vendorCols+` FROM vendors WHERE name ILIKE $1 ORDER BY name LIMIT $2`, pattern, limit)
	if err != nil {
		return out, wrapErr("AdminSearch: query", err)
	}
	for vendorRows.Next() {
		v, err := scanVendor(vendorRows)
		if err != nil {
			vendorRows.Close()
			return out, err
		}
		out.Vendors = append(out.Vendors, v)
	}
	vendorRows.Close()
	if err := vendorRows.Err(); err != nil {
		return out, wrapErr("AdminSearch: read rows", err)
	}

	subs, err := s.adminSubscriptions(ctx, `WHERE v.name ILIKE $1 ORDER BY v.name LIMIT $2`, pattern, limit)
	if err != nil {
		return out, err
	}
	out.Subscriptions = subs
	return out, nil
}

// ---- admin notifications ----

func (s *Store) MarkAdminNotificationsRead(ctx context.Context, adminID string) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO admin_notification_reads (admin_id, last_read_at) VALUES ($1, now())
		ON CONFLICT (admin_id) DO UPDATE SET last_read_at = EXCLUDED.last_read_at`, adminID)
	return wrapErr("MarkAdminNotificationsRead: insert into admin_notification_reads", err)
}

// pluralSuffix is a tiny English-only helper for the notification copy
// below — "1 vendor" vs "2 vendors".
func pluralSuffix(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// AdminNotifications derives up to 3 buckets — pending-approval vendors,
// phone-code limits nearly used up, and bad-review-flagged vendors — live
// from current data rather than from stored discrete rows, so they can
// never drift out of sync with the underlying state (matches how
// CountPendingVendors already works). Each bucket is marked unread if its latest-activity timestamp is
// after adminID's last read (see MarkAdminNotificationsRead).
func (s *Store) AdminNotifications(ctx context.Context, adminID string) ([]domain.AdminNotification, error) {
	var lastRead time.Time
	if err := s.Pool.QueryRow(ctx,
		`SELECT COALESCE((SELECT last_read_at FROM admin_notification_reads WHERE admin_id=$1), '1970-01-01')`, adminID,
	).Scan(&lastRead); err != nil {
		return nil, wrapErr("AdminNotifications: select", err)
	}

	out := []domain.AdminNotification{}

	var pendingCount int
	var pendingLatest time.Time
	if err := s.Pool.QueryRow(ctx,
		`SELECT count(*), COALESCE(max(submitted_at), '1970-01-01') FROM vendors WHERE status='pending'`,
	).Scan(&pendingCount, &pendingLatest); err != nil {
		return nil, wrapErr("AdminNotifications: select from vendors", err)
	}
	if pendingCount > 0 {
		out = append(out, domain.AdminNotification{
			ID: "pending-vendors", Icon: "UserCheck", Tone: "sun",
			Title:  fmt.Sprintf("%d vendor%s awaiting approval", pendingCount, pluralSuffix(pendingCount)),
			Sub:    "Review new listings in the approval queue.",
			Time:   pendingLatest.Format("Jan 2, 3:04 PM"),
			Unread: pendingLatest.After(lastRead),
		})
	}

	if n, err := s.phoneCodeNotification(ctx, lastRead); err != nil {
		return nil, err
	} else if n != nil {
		out = append(out, *n)
	}

	var badVendorCount int
	var badLatest time.Time
	if err := s.Pool.QueryRow(ctx, `
		SELECT count(*), COALESCE(max(r.max_created), '1970-01-01') FROM (
			SELECT vendor_id, max(created_at) AS max_created
			FROM reviews
			WHERE vendor_id IS NOT NULL AND rating <= 2
			GROUP BY vendor_id
			HAVING count(*) >= $1
		) r`, BadReviewFlagThreshold,
	).Scan(&badVendorCount, &badLatest); err != nil {
		return nil, wrapErr("AdminNotifications: select", err)
	}
	if badVendorCount > 0 {
		out = append(out, domain.AdminNotification{
			ID: "bad-review-vendors", Icon: "ShieldAlert", Tone: "muted",
			Title:  fmt.Sprintf("%d vendor%s flagged for bad reviews", badVendorCount, pluralSuffix(badVendorCount)),
			Sub:    "Check red-flagged pins on geo-analytics.",
			Time:   badLatest.Format("Jan 2, 3:04 PM"),
			Unread: badLatest.After(lastRead),
		})
	}

	return out, nil
}

// phoneCodeNotification warns once 80% of a daily phone-code limit has
// gone out in the last 24 hours, so admins can raise it before real
// sign-ups are refused. Nil when both groups are under 80%.
func (s *Store) phoneCodeNotification(ctx context.Context, lastRead time.Time) (*domain.AdminNotification, error) {
	lim, err := s.PhoneCodeLimits(ctx)
	if err != nil {
		return nil, err
	}
	used, err := s.PhoneCodesSentLast24h(ctx)
	if err != nil {
		return nil, err
	}
	group, sent, limit := "", 0, 0
	// Report whichever group is closest to its limit.
	for _, g := range []struct {
		name        string
		sent, limit int
	}{{"Sri Lanka", used.SriLanka, lim.SriLanka}, {"foreign numbers", used.Other, lim.Other}} {
		if g.limit > 0 && g.sent*5 >= g.limit*4 && (group == "" || g.sent*limit > sent*g.limit) {
			group, sent, limit = g.name, g.sent, g.limit
		}
	}
	if group == "" {
		return nil, nil
	}
	title := fmt.Sprintf("Phone codes: %d of %d used in 24h (%s)", sent, limit, group)
	if sent >= limit {
		title = fmt.Sprintf("Daily phone-code limit reached (%s)", group)
	}
	return &domain.AdminNotification{
		ID: "phone-codes", Icon: "Smartphone", Tone: "sun",
		Title:  title,
		Sub:    "Raise the limit on the dashboard if these are real sign-ups.",
		Time:   used.LastSent.Format("Jan 2, 3:04 PM"),
		Unread: used.LastSent.After(lastRead),
	}, nil
}

// ---- misc ----

// Wipe truncates all data tables (used by cmd/seed for idempotent reloads).
func (s *Store) Wipe(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `
		TRUNCATE users, offers, claims, trips, groups,
			regions, vendor_subscriptions, payment_orders, payment_transactions, payment_methods, content_items, vibe_checkins, checkins,
			vendor_notifications, reviews, vendor_invites, admin_audit_log,
			admin_notification_reads CASCADE`)
	return wrapErr("Wipe: truncate", err)
}

func (s *Store) CountPendingVendors(ctx context.Context) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM vendors WHERE status='pending'`).Scan(&n)
	return n, wrapErr("CountPendingVendors: select from vendors", err)
}

// ---- push notification tokens ----

// UpsertUserPushToken registers a device for a user. A device token belongs
// to one install, so it is first removed from any other account: otherwise
// a phone that switched accounts without signing out would keep getting the
// previous account's notifications.
func (s *Store) UpsertUserPushToken(ctx context.Context, token domain.UserPushToken) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return wrapErr("UpsertUserPushToken: begin transaction", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx,
		`DELETE FROM user_push_tokens WHERE device_token = $1 AND user_id <> $2`,
		token.DeviceToken, token.UserID); err != nil {
		return wrapErr("UpsertUserPushToken: delete from user_push_tokens", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO user_push_tokens (id, user_id, device_token, platform, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (user_id, device_token) DO UPDATE SET
			platform = EXCLUDED.platform, updated_at = now()`,
		token.ID, token.UserID, token.DeviceToken, token.Platform,
	); err != nil {
		return wrapErr("UpsertUserPushToken: insert into user_push_tokens", err)
	}
	return wrapErr("UpsertUserPushToken: commit", tx.Commit(ctx))
}

// DeleteDeadPushTokens removes device tokens FCM reported as no longer
// valid, for whichever account holds them.
func (s *Store) DeleteDeadPushTokens(ctx context.Context, deviceTokens []string) (int64, error) {
	if len(deviceTokens) == 0 {
		return 0, nil
	}
	tag, err := s.Pool.Exec(ctx, `DELETE FROM user_push_tokens WHERE device_token = ANY($1)`, deviceTokens)
	if err != nil {
		return 0, wrapErr("DeleteDeadPushTokens: delete from user_push_tokens", err)
	}
	return tag.RowsAffected(), nil
}

// PruneStalePushTokens deletes tokens the app hasn't re-registered since
// before cutoff. The app registers on every launch, and FCM treats tokens
// idle for 270 days as expired.
func (s *Store) PruneStalePushTokens(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM user_push_tokens WHERE updated_at < $1`, cutoff)
	if err != nil {
		return 0, wrapErr("PruneStalePushTokens: delete from user_push_tokens", err)
	}
	return tag.RowsAffected(), nil
}

func (s *Store) DeleteUserPushToken(ctx context.Context, userID, deviceToken string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM user_push_tokens WHERE user_id = $1 AND device_token = $2`, userID, deviceToken)
	return wrapErr("DeleteUserPushToken: delete from user_push_tokens", err)
}

func (s *Store) UserPushTokens(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT device_token FROM user_push_tokens WHERE user_id = $1`, userID)
	if err != nil {
		return nil, wrapErr("UserPushTokens: select from user_push_tokens", err)
	}
	defer rows.Close()

	var tokens []string
	for rows.Next() {
		var tok string
		if err := rows.Scan(&tok); err != nil {
			return nil, wrapErr("UserPushTokens: read row", err)
		}
		tokens = append(tokens, tok)
	}
	return tokens, rows.Err()
}

func (s *Store) GetVendorSponsorship(ctx context.Context, idOrVendorID string) (domain.VendorSponsorship, error) {
	var v domain.VendorSponsorship
	err := s.Pool.QueryRow(ctx, `
		SELECT vs.id, vs.vendor_id, COALESCE(vs.title, ''), vs.reward_description, vs.reward_limit, vs.is_active, vs.status, vs.created_at, vs.updated_at,
		       COALESCE(vn.name, ''), COALESCE(vn.category, ''), COALESCE(vn.town, '')
		FROM vendor_sponsorships vs
		LEFT JOIN vendors vn ON vn.id = vs.vendor_id
		WHERE vs.id = $1 OR vs.vendor_id = $1
		ORDER BY CASE WHEN vs.id = $1 THEN 0 WHEN vs.status = 'approved' AND vs.is_active THEN 1 WHEN vs.status = 'approved' THEN 2 ELSE 3 END, vs.created_at DESC
		LIMIT 1`, idOrVendorID).
		Scan(&v.ID, &v.VendorID, &v.Title, &v.RewardDescription, &v.RewardLimit, &v.IsActive, &v.Status, &v.CreatedAt, &v.UpdatedAt,
			&v.VendorName, &v.VendorCategory, &v.VendorTown)
	if err == pgx.ErrNoRows {
		return domain.VendorSponsorship{}, ErrNotFound
	}
	return v, wrapErr("GetVendorSponsorship: select from vendor_sponsorships", err)
}

func (s *Store) ListVendorSponsorships(ctx context.Context, vendorID string) ([]domain.VendorSponsorship, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT vs.id, vs.vendor_id, COALESCE(vs.title, ''), vs.reward_description, vs.reward_limit, vs.is_active, vs.status, vs.created_at, vs.updated_at,
		       COALESCE(vn.name, ''), COALESCE(vn.category, ''), COALESCE(vn.town, '')
		FROM vendor_sponsorships vs
		LEFT JOIN vendors vn ON vn.id = vs.vendor_id
		WHERE vs.vendor_id = $1
		ORDER BY vs.created_at DESC`, vendorID)
	if err != nil {
		return nil, wrapErr("ListVendorSponsorships: select from vendor_sponsorships", err)
	}
	defer rows.Close()
	var res []domain.VendorSponsorship
	for rows.Next() {
		var v domain.VendorSponsorship
		if err := rows.Scan(&v.ID, &v.VendorID, &v.Title, &v.RewardDescription, &v.RewardLimit, &v.IsActive, &v.Status, &v.CreatedAt, &v.UpdatedAt,
			&v.VendorName, &v.VendorCategory, &v.VendorTown); err != nil {
			return nil, wrapErr("ListVendorSponsorships: read row", err)
		}
		res = append(res, v)
	}
	return res, rows.Err()
}

func (s *Store) CreateVendorSponsorship(ctx context.Context, v domain.VendorSponsorship) error {
	if v.ID == "" {
		v.ID = fmt.Sprintf("spon_%d", time.Now().UnixNano())
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO vendor_sponsorships (id, vendor_id, title, reward_description, reward_limit, is_active, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending', now(), now())`,
		v.ID, v.VendorID, v.Title, v.RewardDescription, v.RewardLimit, v.IsActive)
	return wrapErr("CreateVendorSponsorship: insert into vendor_sponsorships", err)
}

func (s *Store) UpdateVendorSponsorship(ctx context.Context, v domain.VendorSponsorship) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE vendor_sponsorships SET
			title = $2,
			reward_limit = $4,
			is_active = $5,
			status = CASE
				WHEN status = 'rejected' THEN 'pending'
				WHEN reward_description != $3 OR title != $2 THEN 'pending'
				ELSE status
			END,
			reward_description = $3,
			updated_at = now()
		WHERE id = $1 AND vendor_id = $6`,
		v.ID, v.Title, v.RewardDescription, v.RewardLimit, v.IsActive, v.VendorID)
	return wrapErr("UpdateVendorSponsorship: update vendor_sponsorships", err)
}

func (s *Store) DeleteVendorSponsorship(ctx context.Context, id, vendorID string) error {
	var count int
	today := time.Now().UTC().Format("2006-01-02")
	if err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM daily_quests WHERE sponsorship_id = $1 AND date >= $2`, id, today).Scan(&count); err != nil {
		// Without the count the scheduled-quest guard can't be checked, so
		// don't delete.
		return wrapErr(fmt.Sprintf("DeleteVendorSponsorship: count upcoming daily_quests (sponsorship_id=%s)", id), err)
	}
	if count > 0 {
		// Shown to the vendor as is (handleDeleteSponsorship matches "scheduled").
		return errors.New("This reward is scheduled for an upcoming daily quest, so it can't be deleted yet.")
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM vendor_sponsorships WHERE id = $1 AND vendor_id = $2`, id, vendorID)
	return wrapErr("DeleteVendorSponsorship: delete from vendor_sponsorships", err)
}

func (s *Store) UpsertVendorSponsorship(ctx context.Context, v *domain.VendorSponsorship) error {
	if v.ID == "" {
		// Look for an existing pending or rejected sponsorship for this vendor to update.
		// NEVER overwrite an approved quest reward.
		var existingID string
		err := s.Pool.QueryRow(ctx, `
			SELECT id FROM vendor_sponsorships
			WHERE vendor_id = $1 AND status IN ('pending', 'rejected')
			ORDER BY CASE WHEN status = 'pending' THEN 1 ELSE 2 END, created_at DESC
			LIMIT 1`, v.VendorID).Scan(&existingID)
		if err == nil {
			v.ID = existingID
		}
	}
	if v.ID != "" {
		return s.UpdateVendorSponsorship(ctx, *v)
	}
	v.ID = fmt.Sprintf("spon_%d", time.Now().UnixNano())
	return s.CreateVendorSponsorship(ctx, *v)
}

func (s *Store) CreateQuestClaim(ctx context.Context, claim domain.QuestClaim) error {
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO quest_claims (id, traveller_id, vendor_id, date, claimed_at)
		VALUES ($1, $2, $3, $4, now())`,
		claim.ID, claim.TravellerID, claim.VendorID, claim.Date)
	return wrapErr("CreateQuestClaim: insert into quest_claims", err)
}

func (s *Store) GetQuestClaimsCount(ctx context.Context, vendorID, date string) (int, error) {
	var count int
	err := s.Pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM quest_claims WHERE vendor_id = $1 AND date = $2`,
		vendorID, date).Scan(&count)
	return count, wrapErr("GetQuestClaimsCount: select from quest_claims", err)
}

func (s *Store) ListVendorSponsorshipsByStatus(ctx context.Context, status string) ([]domain.VendorSponsorship, error) {
	query := `
		SELECT vs.id, vs.vendor_id, COALESCE(vs.title, ''), vs.reward_description, vs.reward_limit, vs.is_active, vs.status, vs.created_at, vs.updated_at,
		       COALESCE(v.name, ''), COALESCE(v.category, ''), COALESCE(v.town, '')
		FROM vendor_sponsorships vs
		LEFT JOIN vendors v ON v.id = vs.vendor_id`
	var rows pgx.Rows
	var err error
	if status != "" && status != "all" {
		query += ` WHERE vs.status = $1 ORDER BY vs.created_at DESC`
		rows, err = s.Pool.Query(ctx, query, status)
	} else {
		query += ` ORDER BY vs.created_at DESC`
		rows, err = s.Pool.Query(ctx, query)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []domain.VendorSponsorship
	for rows.Next() {
		var v domain.VendorSponsorship
		if err := rows.Scan(&v.ID, &v.VendorID, &v.Title, &v.RewardDescription, &v.RewardLimit, &v.IsActive, &v.Status, &v.CreatedAt, &v.UpdatedAt,
			&v.VendorName, &v.VendorCategory, &v.VendorTown); err != nil {
			return nil, wrapErr("ListVendorSponsorshipsByStatus: read row", err)
		}
		res = append(res, v)
	}
	return res, rows.Err()
}

func (s *Store) UpdateVendorSponsorshipStatus(ctx context.Context, idOrVendorID, status string) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE vendor_sponsorships SET status = $1, updated_at = now() WHERE id = $2`, status, idOrVendorID)
	if err != nil {
		return wrapErr("UpdateVendorSponsorshipStatus: update vendor_sponsorships", err)
	}
	if tag.RowsAffected() == 0 {
		_, err = s.Pool.Exec(ctx, `
			UPDATE vendor_sponsorships SET status = $1, updated_at = now()
			WHERE id = (
				SELECT id FROM vendor_sponsorships
				WHERE vendor_id = $2
				ORDER BY CASE WHEN status = 'pending' THEN 1 ELSE 2 END, created_at DESC
				LIMIT 1
			)`, status, idOrVendorID)
	}
	return wrapErr("UpdateVendorSponsorshipStatus: update vendor_sponsorships", err)
}

func (s *Store) GetQuestSchedule(ctx context.Context, date string) (domain.QuestSchedule, error) {
	var q domain.QuestSchedule
	err := s.Pool.QueryRow(ctx, `
		SELECT d.date, d.vendor_id, COALESCE(d.sponsorship_id, ''), d.goal,
		       COALESCE(v.name, d.vendor_id),
		       COALESCE(vs.title, ''),
		       COALESCE(vs.reward_description, ''),
		       COALESCE(v.category, ''), COALESCE(v.town, '')
		FROM daily_quests d
		LEFT JOIN vendors v ON v.id = d.vendor_id
		LEFT JOIN vendor_sponsorships vs ON vs.id = COALESCE(d.sponsorship_id, (
			SELECT id FROM vendor_sponsorships WHERE vendor_id = d.vendor_id
			ORDER BY CASE WHEN status = 'approved' THEN 1 ELSE 2 END, created_at DESC LIMIT 1
		))
		WHERE d.date = $1`, date).
		Scan(&q.Date, &q.VendorID, &q.SponsorshipID, &q.Goal, &q.SponsorName,
			&q.RewardTitle, &q.RewardDescription, &q.VendorCategory, &q.VendorTown)
	if err == pgx.ErrNoRows {
		return domain.QuestSchedule{}, ErrNotFound
	}
	return q, wrapErr("GetQuestSchedule: select from daily_quests", err)
}

func (s *Store) SetQuestSchedule(ctx context.Context, q domain.QuestSchedule) error {
	if q.SponsorshipID == "" {
		// No approved reward is fine (the quest runs without one); any
		// other failure is a real error.
		if err := s.Pool.QueryRow(ctx, `
			SELECT id FROM vendor_sponsorships
			WHERE vendor_id = $1 AND status = 'approved' AND is_active = true
			ORDER BY created_at DESC LIMIT 1`, q.VendorID).Scan(&q.SponsorshipID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return wrapErr(fmt.Sprintf("SetQuestSchedule: find active sponsorship (vendor_id=%s)", q.VendorID), err)
		}
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO daily_quests (date, vendor_id, sponsorship_id, goal, created_at)
		VALUES ($1, $2, NULLIF($3, ''), $4, now())
		ON CONFLICT (date) DO UPDATE SET
			vendor_id = EXCLUDED.vendor_id,
			sponsorship_id = EXCLUDED.sponsorship_id,
			goal = EXCLUDED.goal`,
		q.Date, q.VendorID, q.SponsorshipID, q.Goal)
	return wrapErr("SetQuestSchedule: insert into daily_quests", err)
}

func (s *Store) DeleteQuestSchedule(ctx context.Context, date string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM daily_quests WHERE date = $1`, date)
	return wrapErr("DeleteQuestSchedule: delete from daily_quests", err)
}

func (s *Store) ListQuestSchedules(ctx context.Context) ([]domain.QuestSchedule, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT d.date, d.vendor_id, COALESCE(d.sponsorship_id, ''), d.goal,
		       COALESCE(v.name, d.vendor_id),
		       COALESCE(vs.title, ''),
		       COALESCE(vs.reward_description, ''),
		       COALESCE(v.category, ''), COALESCE(v.town, ''),
		       (SELECT COUNT(*) FROM quest_completions qc WHERE qc.date = d.date),
		       (SELECT COUNT(*) FROM quest_claims cl WHERE cl.date = d.date)
		FROM daily_quests d
		LEFT JOIN vendors v ON v.id = d.vendor_id
		LEFT JOIN vendor_sponsorships vs ON vs.id = COALESCE(d.sponsorship_id, (
			SELECT id FROM vendor_sponsorships WHERE vendor_id = d.vendor_id
			ORDER BY CASE WHEN status = 'approved' THEN 1 ELSE 2 END, created_at DESC LIMIT 1
		))
		ORDER BY d.date DESC LIMIT 50`)
	if err != nil {
		return nil, wrapErr("ListQuestSchedules: select from daily_quests", err)
	}
	defer rows.Close()
	var res []domain.QuestSchedule
	for rows.Next() {
		var q domain.QuestSchedule
		if err := rows.Scan(&q.Date, &q.VendorID, &q.SponsorshipID, &q.Goal, &q.SponsorName,
			&q.RewardTitle, &q.RewardDescription, &q.VendorCategory, &q.VendorTown, &q.Completions, &q.Redemptions); err != nil {
			return nil, wrapErr("ListQuestSchedules: read row", err)
		}
		res = append(res, q)
	}
	return res, rows.Err()
}

func (s *Store) ListVendorQuestSchedules(ctx context.Context, vendorID string) ([]domain.QuestSchedule, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT d.date, d.vendor_id, COALESCE(d.sponsorship_id, ''), d.goal,
		       COALESCE(v.name, d.vendor_id),
		       COALESCE(vs.title, ''),
		       COALESCE(vs.reward_description, ''),
		       COALESCE(v.category, ''), COALESCE(v.town, ''),
		       (SELECT COUNT(*) FROM quest_completions qc WHERE qc.date = d.date),
		       (SELECT COUNT(*) FROM quest_claims cl WHERE cl.date = d.date)
		FROM daily_quests d
		LEFT JOIN vendors v ON v.id = d.vendor_id
		LEFT JOIN vendor_sponsorships vs ON vs.id = COALESCE(d.sponsorship_id, (
			SELECT id FROM vendor_sponsorships WHERE vendor_id = d.vendor_id
			ORDER BY CASE WHEN status = 'approved' THEN 1 ELSE 2 END, created_at DESC LIMIT 1
		))
		WHERE d.vendor_id = $1
		ORDER BY d.date DESC LIMIT 50`, vendorID)
	if err != nil {
		return nil, wrapErr("ListVendorQuestSchedules: select from daily_quests", err)
	}
	defer rows.Close()
	var res []domain.QuestSchedule
	for rows.Next() {
		var q domain.QuestSchedule
		if err := rows.Scan(&q.Date, &q.VendorID, &q.SponsorshipID, &q.Goal, &q.SponsorName,
			&q.RewardTitle, &q.RewardDescription, &q.VendorCategory, &q.VendorTown, &q.Completions, &q.Redemptions); err != nil {
			return nil, wrapErr("ListVendorQuestSchedules: read row", err)
		}
		res = append(res, q)
	}
	return res, rows.Err()
}

// PlatformAnalytics counts the admin dashboard's headline totals. Users are
// real travellers only, by the same rule as the investor metrics (role
// traveller, no demo privilege, not on cfg's test e-mail / id lists), and
// locked accounts (demo and import logins) are left out too. Vendors count
// only when a real account (not demo, test, locked or an import
// placeholder) belongs to them, so the placeholder vendors made for
// imported spots don't inflate the number.
func (s *Store) PlatformAnalytics(ctx context.Context, cfg MetricsConfig) (domain.PlatformAnalytics, error) {
	var a domain.PlatformAnalytics
	err := s.Pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM users u
			 WHERE `+metricsEligibleUser+` AND u.password_hash <> '!locked'),
			(SELECT COUNT(*) FROM vendors v WHERE EXISTS (
				SELECT 1 FROM users ou
				WHERE ou.vendor_id = v.id AND ou.password_hash <> '!locked'
				  AND ou.email NOT LIKE 'import\_%@spotto.dev'
				  AND NOT COALESCE(ou.demo_privilege, false)
				  AND NOT (lower(ou.email) LIKE ANY($1::text[])) AND NOT (ou.id = ANY($2::text[])))),
			(SELECT COUNT(*) FROM claims),
			(SELECT COUNT(*) FROM reviews)
	`, cfg.emailPatterns(), cfg.userIDs()).Scan(&a.TotalUsers, &a.TotalVendors, &a.TotalClaims, &a.TotalReviews)
	return a, wrapErr("PlatformAnalytics: query row", err)
}

func (s *Store) GetRateLimitRPM(ctx context.Context) (int, error) {
	if s == nil || s.Pool == nil {
		return 200, nil
	}
	var val string
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = 'rate_limit_rpm'`).Scan(&val)
	if err != nil {
		return 200, wrapErr("GetRateLimitRPM: select from platform_settings", err)
	}
	var limit int
	if err := json.Unmarshal([]byte(val), &limit); err != nil {
		return 200, wrapErr("GetRateLimitRPM: decode json", err)
	}
	return limit, nil
}

func (s *Store) SetRateLimitRPM(ctx context.Context, limit int) error {
	if s == nil || s.Pool == nil {
		return nil
	}
	b, _ := json.Marshal(limit)
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ('rate_limit_rpm', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value
	`, b)
	return wrapErr("SetRateLimitRPM: insert into platform_settings", err)
}

func (s *Store) GetGuideRateLimitRPM(ctx context.Context) (int, error) {
	if s == nil || s.Pool == nil {
		return 15, nil
	}
	var val string
	err := s.Pool.QueryRow(ctx, `SELECT value FROM platform_settings WHERE key = 'guide_rate_limit_rpm'`).Scan(&val)
	if err == pgx.ErrNoRows {
		return 15, nil
	}
	if err != nil {
		return 15, wrapErr("GetGuideRateLimitRPM: select from platform_settings", err)
	}
	var limit int
	if err := json.Unmarshal([]byte(val), &limit); err != nil {
		return 15, wrapErr("GetGuideRateLimitRPM: decode json", err)
	}
	return limit, nil
}

func (s *Store) SetGuideRateLimitRPM(ctx context.Context, limit int) error {
	b, _ := json.Marshal(limit)
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO platform_settings (key, value) VALUES ('guide_rate_limit_rpm', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value
	`, b)
	return wrapErr("SetGuideRateLimitRPM: insert into platform_settings", err)
}

// PlacesNearQuery selects a page of visible places for GET /places, the
// map tiles and matching, read straight from the places_geo_visible_idx
// index rather than from every place.
type PlacesNearQuery struct {
	// HasLoc orders nearest first from Lat/Lng; without it places come in
	// id order, as Places returns them.
	HasLoc   bool
	Lat, Lng float64
	// MaxKm > 0 keeps only places within that straight-line distance (it
	// needs HasLoc).
	MaxKm         float64
	Offset, Limit int
	// SponsoredOnly returns only paid places (for the sponsored slot).
	SponsoredOnly bool
	// WithEmbedding also loads each place's embedding (matching and vibe
	// sort need it; the list does not).
	WithEmbedding bool
}

// haversineSQL is the great-circle distance in km from ($1 lat, $2 lng) to
// the place's point, for the MaxKm filter.
const haversineSQL = `(2 * 6371 * asin(sqrt(power(sin(radians(p.geo[1] - $1) / 2), 2) +
	cos(radians($1)) * cos(radians(p.geo[1])) * power(sin(radians(p.geo[0] - $2) / 2), 2))))`

// PlacesNear returns visible places for q, nearest first when q.HasLoc.
func (s *Store) PlacesNear(ctx context.Context, q PlacesNearQuery) ([]domain.Place, error) {
	cols := `p.id, p.name, p.vendor_id, p.data, NULL::jsonb AS embedding`
	if q.WithEmbedding {
		cols = `p.id, p.name, p.vendor_id, p.data, p.embedding`
	}
	// $1 and $2 are lat/lng only when they are used: Postgres refuses a
	// parameter it can't give a type to.
	var args []any
	where := placeVisibleWhere
	if q.SponsoredOnly {
		where += ` AND p.sponsored`
	}
	order := ` ORDER BY p.id`
	if q.HasLoc {
		args = append(args, q.Lat, q.Lng)
		order = ` ORDER BY p.geo <-> point($2, $1)`
		if q.MaxKm > 0 {
			// A box around the circle lets the index skip far places; the
			// exact distance then trims its corners.
			dLat := q.MaxKm / 110.574
			cosLat := math.Cos(q.Lat * math.Pi / 180)
			if cosLat < 0.01 {
				cosLat = 0.01
			}
			dLng := q.MaxKm / (111.320 * cosLat)
			args = append(args, q.Lng-dLng, q.Lat-dLat, q.Lng+dLng, q.Lat+dLat, q.MaxKm)
			where += ` AND p.geo <@ box(point($3, $4), point($5, $6)) AND ` + haversineSQL + ` <= $7`
		}
	}
	if q.HasLoc {
		return s.scanPlaces(ctx, placesNearestSQL(cols, where, q, &args), args...)
	}
	sql := `SELECT ` + cols + ` FROM places p WHERE ` + where + order
	if q.Offset > 0 {
		args = append(args, q.Offset)
		sql += fmt.Sprintf(` OFFSET $%d`, len(args))
	}
	if q.Limit > 0 {
		args = append(args, q.Limit)
		sql += fmt.Sprintf(` LIMIT $%d`, len(args))
	}
	return s.scanPlaces(ctx, sql, args...)
}

// placesNearestSQL orders places nearest first with the id breaking ties,
// so places at the same spot (a mall, one building, a town's centre point
// that an import used for every place) keep one order, and a page never
// repeats or skips one.
//
// Postgres walks the geo index only for "distance" alone, never for
// "distance, then id", and sorting every place by both would undo the
// index. So k walks the index for the rows up to the end of the page, e
// is the spot of the last of them, and t adds every other place at that
// same spot, which the walk may have cut off at random. Everything nearer
// than that spot is already in k, so k and t sorted by distance and id
// hold the page exactly. Places at different spots that happen to be the
// very same distance away are left in walk order; that is rare enough to
// not matter.
func placesNearestSQL(cols, where string, q PlacesNearQuery, args *[]any) string {
	if q.Limit <= 0 {
		sql := `SELECT ` + cols + ` FROM places p WHERE ` + where + ` ORDER BY p.geo <-> point($2, $1), p.id`
		if q.Offset > 0 {
			*args = append(*args, q.Offset)
			sql += fmt.Sprintf(` OFFSET $%d`, len(*args))
		}
		return sql
	}
	*args = append(*args, q.Offset+q.Limit)
	walk := len(*args)
	*args = append(*args, q.Offset)
	off := len(*args)
	*args = append(*args, q.Limit)
	lim := len(*args)
	near := `, p.geo, p.geo <-> point($2, $1) AS near_d FROM places p`
	return fmt.Sprintf(`WITH k AS (SELECT %[1]s%[2]s WHERE %[3]s ORDER BY p.geo <-> point($2, $1) LIMIT $%[4]d),
		e AS (SELECT geo FROM k ORDER BY near_d DESC LIMIT 1),
		t AS (SELECT %[1]s%[2]s, e WHERE %[3]s AND p.geo ~= e.geo AND p.id NOT IN (SELECT id FROM k))
		SELECT id, name, vendor_id, data, embedding FROM (
			SELECT id, name, vendor_id, data, embedding, near_d FROM k
			UNION ALL SELECT id, name, vendor_id, data, embedding, near_d FROM t) u
		ORDER BY near_d, id OFFSET $%[5]d LIMIT $%[6]d`, cols, near, where, walk, off, lim)
}

// PlacesInTile returns up to grid x grid visible places inside the box
// minLng,minLat to maxLng,maxLat: the box is cut into grid x grid cells and
// each cell gives the place nearest its middle. That spreads the pins over
// the map the way map apps do, and costs the same however many places
// there are, because each cell is one index lookup.
func (s *Store) PlacesInTile(ctx context.Context, minLat, minLng, maxLat, maxLng float64, grid int) ([]domain.Place, error) {
	if grid < 1 {
		grid = 1
	}
	cellLng := (maxLng - minLng) / float64(grid)
	cellLat := (maxLat - minLat) / float64(grid)
	sql := `WITH g AS (
		SELECT box(point($1::float8 + i * $3::float8, $2::float8 + j * $4::float8),
		           point($1::float8 + (i + 1) * $3::float8, $2::float8 + (j + 1) * $4::float8)) AS b,
		       point($1::float8 + (i + 0.5) * $3::float8, $2::float8 + (j + 0.5) * $4::float8) AS c
		FROM generate_series(0, $5::int - 1) i, generate_series(0, $5::int - 1) j)
	SELECT q.id, q.name, q.vendor_id, q.data, NULL::jsonb FROM g CROSS JOIN LATERAL (
		SELECT p.id, p.name, p.vendor_id, p.data FROM places p
		WHERE p.geo <@ g.b AND ` + placeVisibleWhere + `
		ORDER BY p.geo <-> g.c LIMIT 1) q`
	return s.scanPlaces(ctx, sql, minLng, minLat, cellLng, cellLat, grid)
}

func (s *Store) scanPlaces(ctx context.Context, sql string, args ...any) ([]domain.Place, error) {
	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, wrapErr("scanPlaces: query", err)
	}
	defer rows.Close()
	var out []domain.Place
	for rows.Next() {
		var p domain.Place
		var embedding []byte
		if err := rows.Scan(&p.ID, &p.Name, &p.VendorID, &p.Data, &embedding); err != nil {
			return nil, wrapErr("scanPlaces: read row", err)
		}
		if len(embedding) > 0 {
			_ = json.Unmarshal(embedding, &p.Embedding)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
