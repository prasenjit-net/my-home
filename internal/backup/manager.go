package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/tasks"
)

// safetyCopies is how many pre-restore copies are kept.
const safetyCopies = 3

type Options struct {
	// Path is the live database file.
	Path   string
	Logger *slog.Logger
	// Now replaces the clock in tests.
	Now        func() time.Time
	AppVersion string
	// Migrate brings the live database up to this version when it opens,
	// creating its tables if it is new. The command-line restore sets it;
	// the server has already migrated, and a command-line backup must not
	// migrate under a running server of another version.
	Migrate bool
	// Pause stops work that writes to the database in the background, such
	// as the task runtime, and returns a function that starts it again. It
	// is nil when nothing runs in the background, as on the command line.
	Pause func(context.Context) (resume func() error, err error)
}

// Manager backs up and restores the live database. One restore, or any
// number of backups, runs at a time.
type Manager struct {
	opts Options
	db   *sql.DB
	// dir holds staging databases and pre-restore copies.
	dir  string
	busy sync.RWMutex
}

// Open opens the live database, creating an empty file if there is none.
func Open(ctx context.Context, opts Options) (*Manager, error) {
	if strings.TrimSpace(opts.Path) == "" {
		return nil, errors.New("database path is required")
	}
	path, err := filepath.Abs(opts.Path)
	if err != nil {
		return nil, err
	}
	opts.Path = path
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.Now == nil {
		opts.Now = time.Now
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
	db, err := openDB(path, "foreign_keys(1)", "busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	if opts.Migrate {
		if err := tasks.MigrateTo(ctx, db, 0); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate task tables: %w", err)
		}
		if err := auth.MigrateTo(ctx, db, 0); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate user tables: %w", err)
		}
	}
	return &Manager{opts: opts, db: db, dir: filepath.Join(filepath.Dir(path), "backups")}, nil
}

func (m *Manager) Close() error { return m.db.Close() }

// Dir is the folder that holds pre-restore copies.
func (m *Manager) Dir() string { return m.dir }

// RemoveLeftovers deletes staging databases an earlier process left behind,
// such as one that stopped mid-upload. Only the server calls it, since it
// owns the staging databases while it runs.
func (m *Manager) RemoveLeftovers() {
	for _, path := range leftovers(m.dir) {
		if err := os.Remove(path); err != nil {
			m.opts.Logger.Warn("remove leftover restore file", "path", path, "error", err)
		}
	}
}

// Export writes a backup of the live database to w as a zip file, to be
// saved under the name FileName(at). The JSON backup inside is named the
// same, ending in .json.
func (m *Manager) Export(ctx context.Context, w io.Writer, createdBy string, at time.Time) (Summary, error) {
	if !m.busy.TryRLock() {
		return Summary{}, ErrBusy
	}
	defer m.busy.RUnlock()
	return ExportZip(ctx, m.db, w, Meta{CreatedBy: createdBy, AppVersion: m.opts.AppVersion, Now: at}, entryName(FileName(at)))
}

// Now is the manager's clock, for naming a backup passed to Export.
func (m *Manager) Now() time.Time { return m.opts.Now() }

// Stage checks a backup and loads it into a staging database. Discard the
// result when it is not applied.
func (m *Manager) Stage(ctx context.Context, r io.Reader) (*Staged, error) {
	if !m.busy.TryLock() {
		return nil, ErrBusy
	}
	defer m.busy.Unlock()
	return Stage(ctx, r, m.dir, m.opts.Now())
}

// State describes the live data, to compare with a backup before restoring.
type State struct {
	Counts map[string]int `json:"counts"`
	// Empty is true when the server holds no tasks and no templates anyone
	// made, and its only account is the one restoring.
	Empty bool `json:"empty"`
}

// Current describes the live data, as seen by the account userID.
func (m *Manager) Current(ctx context.Context, userID string) (State, error) {
	rowCounts, err := counts(ctx, m.db, "main")
	if err != nil {
		return State{}, err
	}
	hasTasks, err := tasks.HasData(ctx, m.db)
	if err != nil {
		return State{}, err
	}
	hasUsers, err := auth.HasOtherUsers(ctx, m.db, userID)
	if err != nil {
		return State{}, err
	}
	return State{Counts: rowCounts, Empty: !hasTasks && !hasUsers}, nil
}

// Result describes a restore.
type Result struct {
	// Restored is true once the backup replaced the live data. A restore
	// that fails before then changes nothing.
	Restored bool
	// SafetyCopy is the backup of the data the restore replaced.
	SafetyCopy string
	Counts     map[string]int
}

// Apply replaces the live data with a staged backup, for the account named
// actor. It first saves a backup of the live data, then pauses background
// work, replaces every table in one transaction, and signs everyone out.
// Any failure before the transaction commits leaves the live data as it
// was. It discards the staging database when it is done.
func (m *Manager) Apply(ctx context.Context, staged *Staged, actor string) (Result, error) {
	if !m.busy.TryLock() {
		return Result{}, ErrBusy
	}
	defer m.busy.Unlock()
	if staged == nil || staged.path == "" {
		return Result{}, errors.New("the backup was already restored or discarded")
	}
	defer staged.Discard()

	safety, err := m.saveSafetyCopy(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("save the current data before restoring: %w", err)
	}
	result := Result{SafetyCopy: safety, Counts: staged.Summary.Counts}
	resume := func() error { return nil }
	if m.opts.Pause != nil {
		if resume, err = m.opts.Pause(ctx); err != nil {
			return result, fmt.Errorf("pause tasks: %w", err)
		}
	}
	replaceErr := m.replace(ctx, staged.path)
	result.Restored = replaceErr == nil
	resumeErr := resume()
	if replaceErr != nil {
		m.opts.Logger.Error("restore failed; nothing was changed", "by", actor, "error", replaceErr)
		return result, errors.Join(replaceErr, resumeErr)
	}
	m.opts.Logger.Info("backup restored", "by", actor, "backup_created", staged.Summary.CreatedAt,
		"backup_by", staged.Summary.CreatedBy, "backup_version", staged.Summary.AppVersion,
		"contents", Describe(staged.Summary.Counts), "safety_copy", safety)
	if resumeErr != nil {
		return result, fmt.Errorf("the backup was restored, but tasks did not start again: %w", resumeErr)
	}
	return result, nil
}

// replace copies every table from the staging database at path into the
// live one in one transaction, and ends every session.
func (m *Manager) replace(ctx context.Context, path string) error {
	conn, err := m.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "ATTACH DATABASE ? AS staging", path); err != nil {
		return err
	}
	defer conn.ExecContext(context.WithoutCancel(ctx), "DETACH DATABASE staging")

	live, err := readSchema(ctx, conn, "main")
	if err != nil {
		return err
	}
	incoming, err := readSchema(ctx, conn, "staging")
	if err != nil {
		return err
	}
	if live != incoming {
		return fmt.Errorf("the live database is at version %+v but the backup was prepared for %+v", live, incoming)
	}
	names, err := tables(ctx, conn, "main")
	if err != nil {
		return err
	}
	stagingNames, err := tables(ctx, conn, "staging")
	if err != nil {
		return err
	}
	if !sameNames(names, stagingNames) {
		return fmt.Errorf("the live database has tables %v but the backup has %v", names, stagingNames)
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
		return err
	}
	for _, name := range names {
		cols, err := columns(ctx, tx, "main", name)
		if err != nil {
			return err
		}
		stagingCols, err := columns(ctx, tx, "staging", name)
		if err != nil {
			return err
		}
		if !sameNames(cols, stagingCols) {
			return fmt.Errorf("table %s has columns %v live but %v in the backup", name, cols, stagingCols)
		}
		quoted := make([]string, len(cols))
		for i, col := range cols {
			quoted[i] = quote(col)
		}
		list := strings.Join(quoted, ", ")
		if _, err := tx.ExecContext(ctx, `DELETE FROM main.`+quote(name)); err != nil {
			return fmt.Errorf("clear %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO main.`+quote(name)+` (`+list+`) SELECT `+list+` FROM staging.`+quote(name)); err != nil {
			return fmt.Errorf("restore %s: %w", name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM main.sessions`); err != nil {
		return fmt.Errorf("end sessions: %w", err)
	}
	rows, err := tx.QueryContext(ctx, "PRAGMA main.foreign_key_check")
	if err != nil {
		return err
	}
	violation := rows.Next()
	var table, parent string
	if violation {
		var rowid sql.NullInt64
		var index int
		_ = rows.Scan(&table, &rowid, &parent, &index)
	}
	rows.Close()
	if violation {
		return fmt.Errorf("a row of %s refers to a missing row of %s", table, parent)
	}
	return tx.Commit()
}

// saveSafetyCopy backs up the live data into dir before a restore replaces
// it, keeping the latest few copies.
func (m *Manager) saveSafetyCopy(ctx context.Context) (string, error) {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return "", err
	}
	now := m.opts.Now()
	base := "pre-restore-" + now.UTC().Format("20060102-150405")
	var file *os.File
	var path string
	for i := 1; ; i++ {
		path = filepath.Join(m.dir, base+".zip")
		if i > 1 {
			path = filepath.Join(m.dir, fmt.Sprintf("%s-%d.zip", base, i))
		}
		var err error
		file, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) || i > 100 {
			return "", err
		}
	}
	_, err := ExportZip(ctx, m.db, file, Meta{CreatedBy: "restore safety copy", AppVersion: m.opts.AppVersion, Now: now},
		entryName(filepath.Base(path)))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	copies, _ := filepath.Glob(filepath.Join(m.dir, "pre-restore-*.zip"))
	sort.Strings(copies)
	for len(copies) > safetyCopies {
		if err := os.Remove(copies[0]); err != nil {
			m.opts.Logger.Warn("remove old safety copy", "path", copies[0], "error", err)
		}
		copies = copies[1:]
	}
	return path, nil
}
