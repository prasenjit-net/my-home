package tasks

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrOperationConflict = errors.New("task operation key was used with a different definition")
	ErrTaskState         = errors.New("task state prevents this operation")
)

type Creation struct {
	Definition   Definition
	OwnerID      string
	SessionID    string
	OperationKey string
	Draft        bool
}

type Task struct {
	ID          string     `json:"id"`
	State       string     `json:"state"`
	StateReason string     `json:"state_reason"`
	Revision    int        `json:"revision"`
	Definition  Definition `json:"definition"`
	OwnerID     string     `json:"-"`
}

type DueOccurrence struct {
	ID         int64
	TaskID     string
	Definition Definition
	ClockOccurrence
}

type Admission struct {
	Outcome string
	RunID   string
}

func (s *Store) Create(ctx context.Context, request Creation, now time.Time, grace time.Duration, snapshot Snapshot) (Task, error) {
	if now.IsZero() || strings.TrimSpace(request.OwnerID) == "" || strings.TrimSpace(request.SessionID) == "" ||
		strings.TrimSpace(request.OperationKey) == "" {
		return Task{}, errors.New("creation requires time and authoring provenance")
	}
	if request.Definition.Execution.Overlap == "" {
		request.Definition.Execution.Overlap = "single"
	}
	if err := request.Definition.Validate(); err != nil {
		return Task{}, err
	}
	definition, err := json.Marshal(request.Definition)
	if err != nil {
		return Task{}, err
	}

	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	var existing, saved string
	var wasDraft bool
	err = tx.QueryRowContext(ctx, `
		SELECT r.task_id, r.definition, t.created_as_draft FROM task_revisions r
		JOIN tasks t ON t.id = r.task_id WHERE author_session = ? AND operation_key = ?`,
		request.SessionID, request.OperationKey).Scan(&existing, &saved, &wasDraft)
	if err == nil {
		task, readErr := getTask(ctx, tx, existing)
		if readErr != nil {
			return Task{}, readErr
		}
		if saved != string(definition) || task.OwnerID != request.OwnerID || wasDraft != request.Draft {
			return Task{}, ErrOperationConflict
		}
		return task, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, err
	}

	id := rand.Text()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO tasks (id, state, current_revision, created_at, owner_id, created_as_draft, state_changed_at)
		VALUES (?, 'draft', 1, ?, ?, ?, ?)`, id, timestamp(now), request.OwnerID, request.Draft, timestamp(now)); err != nil {
		return Task{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_revisions (task_id, revision, definition, author_session, operation_key)
		VALUES (?, 1, ?, ?, ?)`, id, string(definition), request.SessionID, request.OperationKey); err != nil {
		return Task{}, err
	}
	if !request.Draft {
		if err := activate(ctx, tx, id, request.Definition, now, grace, snapshot); err != nil {
			return Task{}, err
		}
	}
	task, err := getTask(ctx, tx, id)
	if err != nil {
		return Task{}, err
	}
	return task, tx.Commit()
}

func (s *Store) Activate(ctx context.Context, id string, now time.Time, grace time.Duration, snapshot Snapshot) (Task, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	task, err := getTask(ctx, tx, id)
	if err != nil {
		return Task{}, err
	}
	if err := activate(ctx, tx, id, task.Definition, now, grace, snapshot); err != nil {
		return Task{}, err
	}
	task, err = getTask(ctx, tx, id)
	if err != nil {
		return Task{}, err
	}
	return task, tx.Commit()
}

func activate(ctx context.Context, tx *sql.Tx, id string, definition Definition, now time.Time, grace time.Duration, snapshot Snapshot) error {
	plan, err := PlanClock(definition, now, grace)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE tasks SET state = 'active', activated_at = ?, state_changed_at = ? WHERE id = ? AND state = 'draft'`,
		timestamp(now), timestamp(now), id)
	if err != nil {
		return err
	}
	if err := requireChanged(result); err != nil {
		return err
	}
	var immediate []int64
	for _, occurrence := range plan {
		result, err := tx.ExecContext(ctx, `
			INSERT INTO occurrences (task_id, revision, trigger_id, occurrence_key, due_at, expires_at, outcome)
			VALUES (?, 1, ?, ?, ?, ?, 'planned')`, id, occurrence.TriggerID, occurrence.Key(),
			timestamp(occurrence.DueAt), nullableTimestamp(occurrence.ExpiresAt))
		if err != nil {
			return err
		}
		if occurrence.ExpiresAt == nil {
			occurrenceID, err := result.LastInsertId()
			if err != nil {
				return err
			}
			immediate = append(immediate, occurrenceID)
		}
	}
	for _, occurrenceID := range immediate {
		if _, err := admit(ctx, tx, occurrenceID, now, snapshot); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Task(ctx context.Context, id string) (Task, error) {
	return getTask(ctx, s.reader, id)
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func getTask(ctx context.Context, db queryer, id string) (Task, error) {
	var task Task
	var definition string
	err := db.QueryRowContext(ctx, `
		SELECT t.id, t.state, t.state_reason, t.current_revision, t.owner_id, r.definition
		FROM tasks t JOIN task_revisions r ON r.task_id = t.id AND r.revision = t.current_revision
		WHERE t.id = ?`, id).Scan(&task.ID, &task.State, &task.StateReason, &task.Revision, &task.OwnerID, &definition)
	if err != nil {
		return Task{}, err
	}
	err = json.Unmarshal([]byte(definition), &task.Definition)
	return task, err
}

func (s *Store) Due(ctx context.Context, now time.Time, limit int) ([]DueOccurrence, error) {
	if limit < 1 || limit > 256 {
		return nil, fmt.Errorf("due occurrence limit must be between 1 and 256")
	}
	rows, err := s.reader.QueryContext(ctx, `
		SELECT o.id, o.task_id, o.trigger_id, o.due_at, o.expires_at, rev.definition
		FROM occurrences o JOIN tasks t ON t.id = o.task_id
		JOIN task_revisions rev ON rev.task_id = o.task_id AND rev.revision = o.revision
		WHERE o.outcome = 'planned' AND t.state = 'active' AND o.due_at <= ?
		ORDER BY o.due_at, o.id LIMIT ?`, timestamp(now), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var due []DueOccurrence
	for rows.Next() {
		var occurrence DueOccurrence
		var at, definition string
		var expiry sql.NullString
		if err := rows.Scan(&occurrence.ID, &occurrence.TaskID, &occurrence.TriggerID, &at, &expiry, &definition); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(definition), &occurrence.Definition); err != nil {
			return nil, err
		}
		occurrence.DueAt, err = time.Parse(dbTime, at)
		if err != nil {
			return nil, err
		}
		if expiry.Valid {
			deadline, err := time.Parse(dbTime, expiry.String)
			if err != nil {
				return nil, err
			}
			occurrence.ExpiresAt = &deadline
		}
		due = append(due, occurrence)
	}
	return due, rows.Err()
}

func (s *Store) Admit(ctx context.Context, occurrenceID int64, now time.Time, snapshot Snapshot) (Admission, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Admission{}, err
	}
	defer tx.Rollback()
	result, err := admit(ctx, tx, occurrenceID, now, snapshot)
	if err != nil {
		return Admission{}, err
	}
	return result, tx.Commit()
}

func admit(ctx context.Context, tx *sql.Tx, occurrenceID int64, now time.Time, snapshot Snapshot) (Admission, error) {
	var result Admission
	var taskID, state, dueAt, rawDefinition string
	var expiresAt sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT o.task_id, o.outcome, t.state, o.due_at, o.expires_at, rev.definition, COALESCE(r.id, '')
		FROM occurrences o JOIN tasks t ON t.id = o.task_id
		JOIN task_revisions rev ON rev.task_id = o.task_id AND rev.revision = o.revision
		LEFT JOIN runs r ON r.occurrence_id = o.id WHERE o.id = ?`, occurrenceID).
		Scan(&taskID, &result.Outcome, &state, &dueAt, &expiresAt, &rawDefinition, &result.RunID)
	if err != nil || result.Outcome != "planned" {
		return result, err
	}
	if state != "active" || timestamp(now) < dueAt {
		return Admission{}, ErrTaskState
	}

	var evidence any
	if expiresAt.Valid && timestamp(now) > expiresAt.String {
		result.Outcome = "missed"
	} else {
		var definition Definition
		if err := json.Unmarshal([]byte(rawDefinition), &definition); err != nil {
			return Admission{}, err
		}
		rawSnapshot, err := json.Marshal(snapshot)
		if err != nil {
			return Admission{}, err
		}
		evidence = string(rawSnapshot)
		switch Evaluate(definition.Condition, snapshot) {
		case True:
			result.Outcome, result.RunID = "admitted", rand.Text()
		case False:
			result.Outcome = "gate_false"
		default:
			result.Outcome = "gate_indeterminate"
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE occurrences SET outcome = ?, snapshot = ?, decided_at = ? WHERE id = ?`,
		result.Outcome, evidence, timestamp(now), occurrenceID); err != nil {
		return Admission{}, err
	}
	if result.RunID != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO runs (id, occurrence_id, state) VALUES (?, ?, 'queued')`,
			result.RunID, occurrenceID); err != nil {
			return Admission{}, err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE occurrences SET outcome = 'after_stop', decided_at = ? WHERE task_id = ? AND outcome = 'planned'`,
			timestamp(now), taskID); err != nil {
			return Admission{}, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE tasks SET state = 'draining', state_reason = 'once', state_changed_at = ? WHERE id = ?`,
			timestamp(now), taskID)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE tasks SET state = 'completed', state_reason = ?, state_changed_at = ?
			WHERE id = ? AND NOT EXISTS (
				SELECT 1 FROM occurrences WHERE task_id = ? AND outcome = 'planned'
			)`, result.Outcome, timestamp(now), taskID, taskID)
	}
	return result, err
}

func requireChanged(result sql.Result) error {
	rows, err := result.RowsAffected()
	if err == nil && rows == 0 {
		return ErrTaskState
	}
	return err
}
