package auth

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrations embed.FS

const dbTime = "2006-01-02T15:04:05.000000000Z"

// Store keeps users and sessions in the same SQLite file as tasks, with its
// own migration table, so one file holds everything to back up.
type Store struct {
	db *sql.DB
}

func OpenStore(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("database path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	if !strings.HasPrefix(uri.Path, "/") {
		uri.Path = "/" + uri.Path
	}
	uri.RawQuery = url.Values{"_pragma": {"foreign_keys(1)", "busy_timeout(5000)", "journal_mode(WAL)"}}.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func migrate(ctx context.Context, db *sql.DB) error {
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS auth_schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		return err
	}
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM auth_schema_migrations`).Scan(&version); err != nil {
		return err
	}
	if version > len(files) {
		return fmt.Errorf("user database version %d is newer than this binary (%d)", version, len(files))
	}
	for i, file := range files[version:] {
		sqlText, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(sqlText)); err != nil {
			return fmt.Errorf("user migration %s: %w", file.Name(), err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO auth_schema_migrations (version) VALUES (?)`, version+i+1); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func timestamp(t time.Time) string { return t.UTC().Format(dbTime) }

func parseTime(value string) time.Time {
	t, _ := time.Parse(dbTime, value)
	return t
}

const userColumns = `id, username, display_name, role, disabled, must_change_password, created_at, updated_at`

type scanner interface{ Scan(...any) error }

func scanUser(row scanner, extra ...any) (User, error) {
	var user User
	var role, created, updated string
	dest := append([]any{&user.ID, &user.Username, &user.DisplayName, &role, &user.Disabled, &user.MustChangePassword, &created, &updated}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	user.Role, user.CreatedAt, user.UpdatedAt = Role(role), parseTime(created), parseTime(updated)
	return user, nil
}

// NewUser describes an account to create. PasswordHash comes from
// HashPassword.
type NewUser struct {
	ID, Username, DisplayName, PasswordHash string
	Role                                    Role
	MustChangePassword                      bool
}

func (s *Store) CreateUser(ctx context.Context, n NewUser, now time.Time) (User, error) {
	at := timestamp(now)
	_, err := s.db.ExecContext(ctx, `INSERT INTO users (id, username, display_name, password_hash, role, must_change_password,
		created_at, updated_at, password_changed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		n.ID, n.Username, n.DisplayName, n.PasswordHash, string(n.Role), n.MustChangePassword, at, at, at)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: users.username") {
			return User{}, ErrUsernameTaken
		}
		return User{}, err
	}
	return s.UserByID(ctx, n.ID)
}

func (s *Store) UserByID(ctx context.Context, id string) (User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

// UserByUsername returns the user and their password hash.
func (s *Store) UserByUsername(ctx context.Context, username string) (User, string, error) {
	var hash string
	user, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userColumns+`, password_hash FROM users WHERE username = ?`, username), &hash)
	return user, hash, err
}

func (s *Store) PasswordHash(ctx context.Context, userID string) (string, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = ?`, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return hash, err
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

// CountActiveAdmins counts admins who are not disabled.
func (s *Store) CountActiveAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&n)
	return n, err
}

// SetPassword replaces a user's password hash and ends every session of
// theirs except keepSession, which may be empty.
func (s *Store) SetPassword(ctx context.Context, userID, hash string, mustChange bool, keepSession string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	at := timestamp(now)
	result, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = ?, must_change_password = ?, password_changed_at = ?,
		updated_at = ? WHERE id = ?`, hash, mustChange, at, at, userID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id != ?`, userID, keepSession); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateSession(ctx context.Context, session Session) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (id, user_id, created_at, last_seen_at, expires_at, ip, user_agent)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, session.ID, session.UserID, timestamp(session.CreatedAt), timestamp(session.LastSeenAt),
		timestamp(session.ExpiresAt), session.IP, session.UserAgent)
	return err
}

const sessionColumns = `s.id, s.user_id, s.created_at, s.last_seen_at, s.expires_at, s.ip, s.user_agent`

func scanSession(row scanner, extra ...any) (Session, error) {
	var session Session
	var created, seen, expires string
	dest := append([]any{&session.ID, &session.UserID, &created, &seen, &expires, &session.IP, &session.UserAgent}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, ErrNotFound
		}
		return Session{}, err
	}
	session.CreatedAt, session.LastSeenAt, session.ExpiresAt = parseTime(created), parseTime(seen), parseTime(expires)
	return session, nil
}

// SessionWithUser returns a session and the user it belongs to.
func (s *Store) SessionWithUser(ctx context.Context, id string) (Session, User, error) {
	var user User
	var role, created, updated string
	session, err := scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+`, u.id, u.username, u.display_name, u.role,
		u.disabled, u.must_change_password, u.created_at, u.updated_at
		FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.id = ?`, id),
		&user.ID, &user.Username, &user.DisplayName, &role, &user.Disabled, &user.MustChangePassword, &created, &updated)
	if err != nil {
		return Session{}, User{}, err
	}
	user.Role, user.CreatedAt, user.UpdatedAt = Role(role), parseTime(created), parseTime(updated)
	return session, user, nil
}

func (s *Store) TouchSession(ctx context.Context, id string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id = ?`, timestamp(now), id)
	return err
}

func (s *Store) ListSessions(ctx context.Context, userID string) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sessionColumns+` FROM sessions s WHERE s.user_id = ? ORDER BY s.last_seen_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []Session{}
	for rows.Next() {
		session, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

// DeleteSession ends one of userID's sessions.
func (s *Store) DeleteSession(ctx context.Context, userID, id string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PruneSessions deletes sessions past their absolute limit or idle longer
// than idle.
func (s *Store) PruneSessions(ctx context.Context, now time.Time, idle time.Duration) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ? OR last_seen_at <= ?`,
		timestamp(now), timestamp(now.Add(-idle)))
	return err
}
