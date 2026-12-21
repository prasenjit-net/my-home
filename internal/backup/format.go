// Package backup writes everything my-home stores to one JSON file, and
// replaces what it stores with such a file. See BACKUP_PLAN.md.
package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	// Format names the file, so a restore can tell a backup from other JSON.
	Format = "my-home-backup"
	// FormatVersion changes only when the file's layout changes. Changes to
	// the tables are covered by the schema versions the file records.
	FormatVersion = 1
)

// excluded names the tables a backup leaves out. Sessions are left out so a
// restore never brings old sign-ins back; the migration tables are replaced
// by the schema versions in the file. Every other table is backed up, so a
// table a migration adds is backed up unless it is listed here.
var excluded = map[string]bool{
	"sessions":               true,
	"schema_migrations":      true,
	"auth_schema_migrations": true,
}

// Schema holds the database versions a backup was made at, one for each set
// of migrations.
type Schema struct {
	Tasks int `json:"tasks"`
	Auth  int `json:"auth"`
}

// Summary describes a backup: its header, and the rows each table holds.
type Summary struct {
	CreatedAt  time.Time      `json:"created_at"`
	CreatedBy  string         `json:"created_by"`
	AppVersion string         `json:"app_version"`
	Schema     Schema         `json:"schema"`
	Counts     map[string]int `json:"counts"`
}

// ErrInvalid is wrapped by every error that says a file cannot be restored,
// as opposed to a failure to read or write it. Its message is meant for the
// person restoring.
var ErrInvalid = errors.New("not a backup this version can restore")

type invalidError struct{ message string }

func (e *invalidError) Error() string        { return e.message }
func (e *invalidError) Is(target error) bool { return target == ErrInvalid }

func invalidf(format string, args ...any) error {
	return &invalidError{message: fmt.Sprintf(format, args...)}
}

// ErrBusy refuses a backup or restore while a restore, or a backup during a
// restore, is under way.
var ErrBusy = errors.New("another backup or restore is under way; try again when it finishes")

// FileName is the name a backup made at t is saved under: a zip file
// holding the JSON backup.
func FileName(t time.Time) string {
	return "my-home-backup-" + t.UTC().Format("20060102-150405") + ".zip"
}

// Describe says what counts holds in a few words, such as "3 people, 12
// tasks and 4,210 runs".
func Describe(counts map[string]int) string {
	return fmt.Sprintf("%s, %s and %s",
		plural(counts["users"], "person", "people"), plural(counts["tasks"], "task", "tasks"), plural(counts["runs"], "run", "runs"))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return groupDigits(n) + " " + many
}

func groupDigits(n int) string {
	digits := fmt.Sprint(n)
	var out strings.Builder
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 && digits[0] != '-' {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	return out.String()
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// openDB opens the SQLite file at path with the given pragmas.
func openDB(path string, pragmas ...string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	if !strings.HasPrefix(uri.Path, "/") {
		uri.Path = "/" + uri.Path
	}
	uri.RawQuery = url.Values{"_pragma": pragmas}.Encode()
	return sql.Open("sqlite", uri.String())
}

// quote makes name safe to use as an SQL identifier.
func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// tables lists the tables a backup holds in the attached database schema,
// such as main, by name.
func tables(ctx context.Context, q queryer, schema string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM `+quote(schema)+`.sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if !excluded[name] {
			names = append(names, name)
		}
	}
	return names, rows.Err()
}

// columns lists a table's columns in their order.
func columns(ctx context.Context, q queryer, schema, table string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, ?) ORDER BY cid`, table, schema)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// counts returns the rows in each table a backup holds.
func counts(ctx context.Context, q queryer, schema string) (map[string]int, error) {
	names, err := tables(ctx, q, schema)
	if err != nil {
		return nil, err
	}
	result := make(map[string]int, len(names))
	for _, name := range names {
		var n int
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+quote(schema)+`.`+quote(name)).Scan(&n); err != nil {
			return nil, err
		}
		result[name] = n
	}
	return result, nil
}

// readSchema returns the database versions of the attached database schema,
// such as main. A set of migrations that never ran is at version 0: the
// user commands create only the user tables, so a server never started has
// no task tables yet. A database with neither is not a my-home database.
func readSchema(ctx context.Context, q queryer, schema string) (Schema, error) {
	var s Schema
	found := false
	for _, field := range []struct {
		table   string
		version *int
	}{{"schema_migrations", &s.Tasks}, {"auth_schema_migrations", &s.Auth}} {
		var exists bool
		if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM `+quote(schema)+`.sqlite_master WHERE type = 'table' AND name = ?)`,
			field.table).Scan(&exists); err != nil {
			return Schema{}, err
		}
		if !exists {
			continue
		}
		found = true
		if err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM `+quote(schema)+`.`+quote(field.table)).Scan(field.version); err != nil {
			return Schema{}, err
		}
	}
	if !found {
		return Schema{}, errors.New("the database is not a my-home database: it has no migration tables")
	}
	return s, nil
}

func sameNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := append([]string(nil), a...), append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}
