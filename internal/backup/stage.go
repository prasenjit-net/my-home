package backup

import (
	"archive/zip"
	"compress/flate"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/tasks"
)

// stagingPattern names staging databases, and uploadPattern zipped uploads
// copied to disk to be unzipped, so leftovers can be found.
const (
	stagingPattern = ".restore-*.db"
	uploadPattern  = ".restore-*.zip"
)

// Staged is a backup that passed every check and waits, as a staging
// database migrated to this version, to replace the live data.
type Staged struct {
	// Summary is the backup's header, with Counts taken from the staging
	// database.
	Summary Summary
	// Admins counts the backup's admins who are not disabled.
	Admins int
	path   string
}

// Discard deletes the staging database. It is safe to call more than once.
func (s *Staged) Discard() error {
	if s == nil || s.path == "" {
		return nil
	}
	err := os.Remove(s.path)
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		_ = os.Remove(s.path + suffix)
	}
	s.path = ""
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// header holds the fields that come before a backup's tables.
type header struct {
	Format        string    `json:"format"`
	FormatVersion int       `json:"format_version"`
	CreatedAt     time.Time `json:"created_at"`
	CreatedBy     string    `json:"created_by"`
	AppVersion    string    `json:"app_version"`
	Schema        Schema    `json:"schema"`
}

// Stage reads a backup from r, unzipping it first if it is a zip file, and loads it into a new staging database in
// dir. It builds the database at the backup's schema versions, loads the
// rows, where the schema's constraints refuse bad values, checks that
// references between rows hold, and then migrates the database to this
// version. A file that cannot be restored gives an error wrapping ErrInvalid.
func Stage(ctx context.Context, r io.Reader, dir string, now time.Time) (*Staged, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	backup, closeBackup, err := openBackup(r, dir)
	if err != nil {
		return nil, err
	}
	defer closeBackup()
	file, err := os.CreateTemp(dir, stagingPattern)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	staged := &Staged{path: file.Name()}
	ok := false
	defer func() {
		if !ok {
			staged.Discard()
		}
	}()
	db, err := openDB(staged.path, "foreign_keys(0)", "journal_mode(MEMORY)", "synchronous(OFF)", "busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	h, err := load(ctx, db, json.NewDecoder(backup))
	if err != nil {
		return nil, err
	}
	if err := tasks.MigrateTo(ctx, db, 0); err != nil {
		return nil, invalidf("The backup could not be brought up to this version of my-home: %v.", err)
	}
	if err := auth.MigrateTo(ctx, db, 0); err != nil {
		return nil, invalidf("The backup could not be brought up to this version of my-home: %v.", err)
	}
	if err := tasks.PrepareRestore(ctx, db, now); err != nil {
		return nil, err
	}
	rowCounts, err := counts(ctx, db, "main")
	if err != nil {
		return nil, err
	}
	admins, err := auth.CountActiveAdmins(ctx, db)
	if err != nil {
		return nil, err
	}
	staged.Summary = Summary{CreatedAt: h.CreatedAt, CreatedBy: h.CreatedBy, AppVersion: h.AppVersion, Schema: h.Schema, Counts: rowCounts}
	staged.Admins = admins
	ok = true
	return staged, nil
}

// load reads the document, building the database once the header is known
// and loading the tables into it.
func load(ctx context.Context, db *sql.DB, dec *json.Decoder) (header, error) {
	dec.UseNumber()
	var h header
	hasSchema := false
	if err := expectDelim(dec, '{'); err != nil {
		return h, err
	}
	loaded := false
	for dec.More() {
		key, err := readKey(dec)
		if err != nil {
			return h, err
		}
		var target any
		switch key {
		case "format":
			target = &h.Format
		case "format_version":
			target = &h.FormatVersion
		case "created_at":
			target = &h.CreatedAt
		case "created_by":
			target = &h.CreatedBy
		case "app_version":
			target = &h.AppVersion
		case "schema":
			target = &h.Schema
			hasSchema = true
		case "tables":
			if loaded {
				return h, invalidf("The backup lists its tables twice.")
			}
			if err := checkHeader(h, hasSchema); err != nil {
				return h, err
			}
			// Version 0 means none of that set's tables existed yet, and
			// MigrateTo takes 0 to mean all of them.
			if h.Schema.Tasks > 0 {
				if err := tasks.MigrateTo(ctx, db, h.Schema.Tasks); err != nil {
					return h, err
				}
			}
			if h.Schema.Auth > 0 {
				if err := auth.MigrateTo(ctx, db, h.Schema.Auth); err != nil {
					return h, err
				}
			}
			if err := loadTables(ctx, db, dec); err != nil {
				return h, err
			}
			loaded = true
			continue
		default:
			// Counts, and fields a later version may add, are not needed.
			target = new(json.RawMessage)
		}
		if err := dec.Decode(target); err != nil {
			return h, decodeError(err, "the "+key+" field")
		}
	}
	if err := expectDelim(dec, '}'); err != nil {
		return h, err
	}
	if _, err := dec.Token(); err == nil {
		return h, invalidf("The file has more after the backup ends.")
	} else if !errors.Is(err, io.EOF) {
		return h, decodeError(err, "the file")
	}
	if !loaded {
		if err := checkHeader(h, hasSchema); err != nil {
			return h, err
		}
		return h, invalidf("The backup has no tables.")
	}
	return h, nil
}

func checkHeader(h header, hasSchema bool) error {
	switch {
	case h.Format != Format:
		return invalidf("This file is not a my-home backup, or its header comes after its tables.")
	case h.FormatVersion > FormatVersion:
		return invalidf("This backup uses format version %d, which is newer than this version of my-home reads (%d). Update my-home, then restore.", h.FormatVersion, FormatVersion)
	case h.FormatVersion != FormatVersion:
		return invalidf("This backup has no format version this version of my-home reads.")
	case !hasSchema || h.Schema.Tasks < 0 || h.Schema.Auth < 0:
		return invalidf("The backup does not say which database version it was made from.")
	case h.Schema.Tasks > tasks.DatabaseVersion():
		return invalidf("This backup was made by a newer version of my-home (task database version %d; this version knows up to %d). Update my-home, then restore.", h.Schema.Tasks, tasks.DatabaseVersion())
	case h.Schema.Auth > auth.DatabaseVersion():
		return invalidf("This backup was made by a newer version of my-home (user database version %d; this version knows up to %d). Update my-home, then restore.", h.Schema.Auth, auth.DatabaseVersion())
	}
	return nil
}

// loadTables loads the tables object into db, which is at the backup's
// schema versions. Foreign keys are off while rows load in any order, and
// checked once they all have.
func loadTables(ctx context.Context, db *sql.DB, dec *json.Decoder) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// The migrations turn foreign keys back on when they finish.
	if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return err
	}
	names, err := tables(ctx, conn, "main")
	if err != nil {
		return err
	}
	known := make(map[string]map[string]bool, len(names))
	for _, name := range names {
		cols, err := columns(ctx, conn, "main", name)
		if err != nil {
			return err
		}
		known[name] = make(map[string]bool, len(cols))
		for _, col := range cols {
			known[name][col] = true
		}
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := expectDelim(dec, '{'); err != nil {
		return err
	}
	seen := map[string]bool{}
	for dec.More() {
		table, err := readKey(dec)
		if err != nil {
			return err
		}
		cols, ok := known[table]
		switch {
		case !ok && excluded[table]:
			return invalidf("The backup holds the %s table, which backups never hold.", table)
		case !ok:
			return invalidf("The backup holds a table this version of my-home does not know: %s.", table)
		case seen[table]:
			return invalidf("The backup lists the %s table twice.", table)
		}
		seen[table] = true
		if err := loadRows(ctx, tx, dec, table, cols); err != nil {
			return err
		}
	}
	if err := expectDelim(dec, '}'); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return checkReferences(ctx, conn)
}

func loadRows(ctx context.Context, tx *sql.Tx, dec *json.Decoder, table string, known map[string]bool) error {
	if err := expectDelim(dec, '['); err != nil {
		return err
	}
	statements := map[string]*sql.Stmt{}
	defer func() {
		for _, stmt := range statements {
			stmt.Close()
		}
	}()
	for n := 1; dec.More(); n++ {
		var row map[string]any
		if err := dec.Decode(&row); err != nil {
			return decodeError(err, fmt.Sprintf("row %d of the %s table", n, table))
		}
		names := make([]string, 0, len(row))
		for name := range row {
			if !known[name] {
				return invalidf("Row %d of the %s table has a column this version of my-home does not know: %s.", n, table, name)
			}
			names = append(names, name)
		}
		if len(names) == 0 {
			return invalidf("Row %d of the %s table is empty.", n, table)
		}
		sort.Strings(names)
		values := make([]any, len(names))
		for i, name := range names {
			value, ok := sqlValue(row[name])
			if !ok {
				return invalidf("Row %d of the %s table holds %s in its %s column, where text, a number, or null belongs.", n, table, kind(row[name]), name)
			}
			values[i] = value
		}
		key := strings.Join(names, ",")
		stmt := statements[key]
		if stmt == nil {
			quoted := make([]string, len(names))
			for i, name := range names {
				quoted[i] = quote(name)
			}
			var err error
			stmt, err = tx.PrepareContext(ctx, `INSERT INTO main.`+quote(table)+` (`+strings.Join(quoted, ", ")+
				`) VALUES (`+strings.TrimSuffix(strings.Repeat("?, ", len(names)), ", ")+`)`)
			if err != nil {
				return err
			}
			statements[key] = stmt
		}
		if _, err := stmt.ExecContext(ctx, values...); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return invalidf("Row %d of the %s table cannot be loaded: %s.", n, table, sqliteMessage(err))
		}
	}
	return expectDelim(dec, ']')
}

// checkReferences refuses rows that refer to rows the backup does not have.
func checkReferences(ctx context.Context, conn *sql.Conn) error {
	rows, err := conn.QueryContext(ctx, "PRAGMA main.foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var index int
		if err := rows.Scan(&table, &rowid, &parent, &index); err != nil {
			return err
		}
		return invalidf("A row of the %s table refers to a row of the %s table that the backup does not have.", table, parent)
	}
	return rows.Err()
}

func sqlValue(value any) (any, bool) {
	switch v := value.(type) {
	case nil, string:
		return v, true
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i, true
		}
		if f, err := v.Float64(); err == nil {
			return f, true
		}
	}
	return nil, false
}

func kind(value any) string {
	switch value.(type) {
	case bool:
		return "true or false"
	case map[string]any:
		return "an object"
	case []any:
		return "a list"
	case json.Number:
		return "a number out of range"
	}
	return "a value"
}

// sqliteMessage keeps the part of an SQLite error a person can act on, such
// as "CHECK constraint failed: role IN ('admin', 'user')", without the
// driver's prefix and result code.
func sqliteMessage(err error) string {
	message := strings.TrimPrefix(err.Error(), "constraint failed: ")
	if i := strings.LastIndex(message, " ("); i >= 0 && strings.HasSuffix(message, ")") {
		if _, convErr := strconv.Atoi(message[i+2 : len(message)-1]); convErr == nil {
			message = message[:i]
		}
	}
	return message
}

func readKey(dec *json.Decoder) (string, error) {
	token, err := dec.Token()
	if err != nil {
		return "", decodeError(err, "the file")
	}
	key, ok := token.(string)
	if !ok {
		return "", invalidf("The file is not a my-home backup: it has %v where a name belongs.", token)
	}
	return key, nil
}

func expectDelim(dec *json.Decoder, want json.Delim) error {
	token, err := dec.Token()
	if err != nil {
		return decodeError(err, "the file")
	}
	if delim, ok := token.(json.Delim); !ok || delim != want {
		return invalidf("The file is not a my-home backup: it has %v where %q belongs.", token, want)
	}
	return nil
}

// decodeError tells a file that is not valid JSON from a failure to read it,
// such as an upload over the size limit.
func decodeError(err error, where string) error {
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		return invalidf("The file is not valid JSON: %v (at byte %d).", syntax, syntax.Offset)
	case errors.As(err, &typeErr):
		return invalidf("The file is not a my-home backup: %s holds %s where %s belongs.", where, typeErr.Value, typeErr.Type)
	case errors.Is(err, zip.ErrChecksum), errors.Is(err, zip.ErrFormat), errors.As(err, new(flate.CorruptInputError)):
		return invalidf("The zip file is damaged: %v.", err)
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return invalidf("The file ends before the backup does. It may have been cut short.")
	}
	return err
}

// leftovers lists staging databases in dir that an earlier process left.
func leftovers(dir string) []string {
	matches, _ := filepath.Glob(filepath.Join(dir, ".restore-*"))
	return matches
}
