package tasks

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

type Store struct {
	writer *sql.DB
	reader *sql.DB
}

func OpenStore(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("task database path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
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
	params := url.Values{"_pragma": {"foreign_keys(1)", "busy_timeout(5000)"}}
	uri.RawQuery = params.Encode()
	writer, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	writer.SetMaxOpenConns(1)
	if err := migrate(ctx, writer); err != nil {
		writer.Close()
		return nil, err
	}
	if err := syncBuiltinTemplates(ctx, writer, time.Now()); err != nil {
		writer.Close()
		return nil, err
	}
	if _, err := writer.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		writer.Close()
		return nil, fmt.Errorf("enable task database WAL: %w", err)
	}

	params.Set("mode", "ro")
	uri.RawQuery = params.Encode()
	reader, err := sql.Open("sqlite", uri.String())
	if err != nil {
		writer.Close()
		return nil, err
	}
	reader.SetMaxOpenConns(4)
	return &Store{writer: writer, reader: reader}, nil
}

func (s *Store) Close() error {
	readErr := s.reader.Close()
	writeErr := s.writer.Close()
	if readErr != nil {
		return readErr
	}
	return writeErr
}

// migrate applies embedded migrations in one transaction. Foreign keys are
// disabled for the duration, as SQLite requires for table rebuilds, and
// checked before commit.
func migrate(ctx context.Context, db *sql.DB) error { return migrateTo(ctx, db, 0) }

// DatabaseVersion is the task database schema version this binary migrates to.
func DatabaseVersion() int {
	files, _ := migrations.ReadDir("migrations")
	return len(files)
}

// MigrateTo applies the task migrations to db up to version target, or all
// of them when target is 0. Restoring a backup builds its database at the
// backup's version, loads it, and then migrates it the rest of the way.
func MigrateTo(ctx context.Context, db *sql.DB, target int) error { return migrateTo(ctx, db, target) }

// migrateTo applies migrations up to version target, or all of them when
// target is 0. Tests use a target to build databases of an older version.
func migrateTo(ctx context.Context, db *sql.DB, target int) error {
	files, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
	latest := len(files)
	if target > 0 && target < len(files) {
		files = files[:target]
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys = ON")
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY)`); err != nil {
		return err
	}
	var version int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return err
	}
	if version > latest {
		return fmt.Errorf("task database version %d is newer than this binary (%d)", version, latest)
	}
	if version > len(files) {
		return nil
	}
	for i, file := range files[version:] {
		sqlText, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(sqlText)); err != nil {
			return fmt.Errorf("task migration %s: %w", file.Name(), err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, version+i+1); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	violation := rows.Next()
	rows.Close()
	if violation {
		return errors.New("task migration left foreign key violations")
	}
	return tx.Commit()
}

func timestamp(value time.Time) string { return value.UTC().Format(dbTime) }

func nullableTimestamp(value *time.Time) any {
	if value == nil {
		return nil
	}
	return timestamp(*value)
}

func parseNullable(value sql.NullString) *time.Time {
	if !value.Valid {
		return nil
	}
	parsed, err := time.Parse(dbTime, value.String)
	if err != nil {
		return nil
	}
	return &parsed
}
