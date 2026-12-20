package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	// noticeQuiet is how long after one notification a task's further
	// problems are recorded as suppressed instead of sent.
	noticeQuiet = time.Hour
	// noticeTimeout bounds one notify call.
	noticeTimeout = 10 * time.Second
	// noticeRecheck is the notifier's fallback interval.
	noticeRecheck = 30 * time.Second
)

// Notice is one problem notification and what became of it.
type Notice struct {
	ID          int64      `json:"id"`
	TaskID      string     `json:"task_id"`
	Revision    int        `json:"revision"`
	Kind        string     `json:"kind"`
	Detail      string     `json:"detail,omitempty"`
	Service     string     `json:"service"`
	State       string     `json:"state"`
	Error       string     `json:"error,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	taskName    string
}

// queueNotice records a problem for the task's notify service, in the
// transaction that records the problem itself. A revision without on_problem
// records nothing; a problem soon after the last notification is recorded as
// suppressed; a source is recorded at most once.
func queueNotice(ctx context.Context, tx *sql.Tx, taskID string, revision int, kind, source, detail string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO notifications (task_id, revision, source, kind, detail, service, state, created_at)
		SELECT r.task_id, r.revision, ?1, ?2, ?3, json_extract(r.definition, '$.on_problem.service'),
			CASE WHEN EXISTS (
				SELECT 1 FROM notifications n WHERE n.task_id = r.task_id AND n.state <> 'suppressed' AND n.created_at > ?4
			) THEN 'suppressed' ELSE 'pending' END, ?5
		FROM task_revisions r
		WHERE r.task_id = ?6 AND r.revision = ?7 AND json_extract(r.definition, '$.on_problem.service') IS NOT NULL
		ON CONFLICT (source) DO NOTHING`,
		source, kind, detail, timestamp(now.Add(-noticeQuiet)), timestamp(now), taskID, revision)
	return err
}

// queueRunNotice records a problem notification for a run that ended failed,
// partial, or uncertain.
func queueRunNotice(ctx context.Context, tx *sql.Tx, runID, state, outcome string, now time.Time) error {
	if state != "failed" && state != "partial" && state != "uncertain" {
		return nil
	}
	var taskID string
	var revision int
	if err := tx.QueryRowContext(ctx, `
		SELECT o.task_id, o.revision FROM runs x JOIN occurrences o ON o.id = x.occurrence_id WHERE x.id = ?`,
		runID).Scan(&taskID, &revision); err != nil {
		return err
	}
	return queueNotice(ctx, tx, taskID, revision, state, "run:"+runID, outcome, now)
}

// ClaimNotice marks the oldest pending notification as sending and returns it.
func (s *Store) ClaimNotice(ctx context.Context, now time.Time) (Notice, bool, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Notice{}, false, err
	}
	defer tx.Rollback()
	var notice Notice
	var created, definition string
	err = tx.QueryRowContext(ctx, `
		SELECT n.id, n.task_id, n.revision, n.kind, n.detail, n.service, n.created_at, r.definition
		FROM notifications n JOIN task_revisions r ON r.task_id = n.task_id AND r.revision = n.revision
		WHERE n.state = 'pending' ORDER BY n.id LIMIT 1`).
		Scan(&notice.ID, &notice.TaskID, &notice.Revision, &notice.Kind, &notice.Detail, &notice.Service, &created, &definition)
	if errors.Is(err, sql.ErrNoRows) {
		return Notice{}, false, nil
	}
	if err != nil {
		return Notice{}, false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE notifications SET state = 'sending', attempted_at = ? WHERE id = ?`,
		timestamp(now), notice.ID); err != nil {
		return Notice{}, false, err
	}
	var parsed Definition
	if json.Unmarshal([]byte(definition), &parsed) == nil {
		notice.taskName = parsed.Name
	}
	notice.State = "sending"
	if notice.CreatedAt, err = time.Parse(dbTime, created); err != nil {
		return Notice{}, false, err
	}
	return notice, true, tx.Commit()
}

// CompleteNotice records the result of the one attempt a notification gets.
func (s *Store) CompleteNotice(ctx context.Context, id int64, state, failure string, now time.Time) error {
	switch state {
	case "sent", "failed", "refused":
	default:
		return fmt.Errorf("invalid notification state %q", state)
	}
	result, err := s.writer.ExecContext(ctx, `
		UPDATE notifications SET state = ?, error = ?, completed_at = ? WHERE id = ? AND state = 'sending'`,
		state, failure, timestamp(now), id)
	if err != nil {
		return err
	}
	return requireChanged(result)
}

// recoverNotices fails notifications a previous process was sending: Home
// Assistant may or may not have delivered them, and they are never retried.
func recoverNotices(ctx context.Context, tx *sql.Tx, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE notifications SET state = 'failed', error = 'interrupted before Home Assistant answered; not retried', completed_at = ?
		WHERE state = 'sending'`, timestamp(now))
	return err
}

// Notices returns a task's most recent notifications, newest first.
func (s *Store) Notices(ctx context.Context, taskID string, limit int) ([]Notice, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT id, task_id, revision, kind, detail, service, state, error, created_at, completed_at
		FROM notifications WHERE task_id = ? ORDER BY id DESC LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notices := []Notice{}
	for rows.Next() {
		var notice Notice
		var created string
		var completed sql.NullString
		if err := rows.Scan(&notice.ID, &notice.TaskID, &notice.Revision, &notice.Kind, &notice.Detail, &notice.Service,
			&notice.State, &notice.Error, &created, &completed); err != nil {
			return nil, err
		}
		if notice.CreatedAt, err = time.Parse(dbTime, created); err != nil {
			return nil, err
		}
		notice.CompletedAt = parseNullable(completed)
		notices = append(notices, notice)
	}
	return notices, rows.Err()
}

var noticePhrases = map[string]string{
	"failed":    "A run failed",
	"partial":   "A run only partly completed",
	"uncertain": "A run's result is uncertain",
	"missed":    "An occurrence was missed",
	"blocked":   "The task is blocked",
}

// message is the notification text: what happened, and where to look.
func (n Notice) message(link string) map[string]any {
	text := noticePhrases[n.Kind]
	if n.Detail != "" {
		text += ": " + n.Detail
	}
	text += "."
	if link != "" {
		text += " " + link
	}
	name := n.taskName
	if name == "" {
		name = n.TaskID
	}
	return map[string]any{"title": "my-home task: " + name, "message": text}
}

// deliverNotices sends every pending notification once. A notification whose
// service the allowlist no longer permits is refused, and a failed call is
// recorded and not retried.
func (r *Runtime) deliverNotices(ctx context.Context) {
	for ctx.Err() == nil {
		notice, ok, err := r.opts.Store.ClaimNotice(ctx, r.now())
		if err != nil {
			r.opts.Logger.Error("claim task notification", "error", err)
			return
		}
		if !ok {
			return
		}
		state, failure := "sent", ""
		if !r.opts.Allow.NotificationAllowed(notice.Service) {
			state, failure = "refused", fmt.Sprintf("%s is not in tasks.allowed_notifications", notice.Service)
		} else {
			link := ""
			if r.opts.AppURL != "" {
				link = r.opts.AppURL + "/tasks/" + notice.TaskID
			}
			// A call under way finishes during shutdown, within its timeout.
			callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), noticeTimeout)
			if err := r.opts.Home.CallService(callCtx, notice.Service, nil, notice.message(link)); err != nil {
				state, failure = "failed", err.Error()
			}
			cancel()
		}
		// Record the result even when the runtime is stopping.
		if err := r.opts.Store.CompleteNotice(context.WithoutCancel(ctx), notice.ID, state, failure, r.now()); err != nil {
			r.opts.Logger.Error("record task notification", "notification", notice.ID, "error", err)
			return
		}
		if state != "sent" {
			r.opts.Logger.Warn("task notification not sent", "task", notice.TaskID, "state", state, "error", failure)
		}
	}
}

// notifier delivers notifications whenever the runtime records a problem, and
// on each scheduler tick in case a signal was missed.
func (r *Runtime) notifier(ctx context.Context) {
	ticker := time.NewTicker(noticeRecheck)
	defer ticker.Stop()
	for {
		r.deliverNotices(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.notices:
		case <-ticker.C:
		}
	}
}

func (r *Runtime) signalNotices() {
	select {
	case r.notices <- struct{}{}:
	default:
	}
}
