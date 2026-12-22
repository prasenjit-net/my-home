package tasks

import (
	"context"
	"database/sql"
	"time"
)

// PrepareRestore readies a database loaded from a backup, and migrated to
// this binary's schema, to replace the live one. It adds the built-in
// templates this binary ships, and suppresses problem notifications the
// backup had not sent yet, which describe problems long past.
func PrepareRestore(ctx context.Context, db *sql.DB, now time.Time) error {
	if err := syncBuiltinTemplates(ctx, db, now); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `
		UPDATE notifications SET state = 'suppressed', error = 'restored from a backup', completed_at = ?
		WHERE state IN ('pending', 'sending')`, timestamp(now))
	return err
}

// HasData reports whether db holds tasks or templates someone made, as
// opposed to only the built-in templates.
func HasData(ctx context.Context, db *sql.DB) (bool, error) {
	var found bool
	err := db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM tasks) OR EXISTS (SELECT 1 FROM task_templates WHERE builtin = 0)`).Scan(&found)
	return found, err
}
