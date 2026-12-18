package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type Run struct {
	ID           string     `json:"id"`
	TaskID       string     `json:"task_id"`
	Revision     int        `json:"revision"`
	State        string     `json:"state"`
	Definition   Definition `json:"-"`
	OccurrenceID int64      `json:"occurrence_id"`
}

type StepAttempt struct {
	StepID   string          `json:"step_id"`
	Number   int             `json:"number"`
	Request  json.RawMessage `json:"request"`
	Result   json.RawMessage `json:"result,omitempty"`
	Observed json.RawMessage `json:"observed_state,omitempty"`
}

func (s *Store) Run(ctx context.Context, id string) (Run, error) {
	return getRun(ctx, s.reader, id)
}

func getRun(ctx context.Context, db queryer, id string) (Run, error) {
	var run Run
	var raw string
	err := db.QueryRowContext(ctx, `
		SELECT r.id, o.task_id, o.revision, r.state, r.occurrence_id, rev.definition
		FROM runs r JOIN occurrences o ON o.id = r.occurrence_id
		JOIN task_revisions rev ON rev.task_id = o.task_id AND rev.revision = o.revision
		WHERE r.id = ?`, id).Scan(&run.ID, &run.TaskID, &run.Revision, &run.State, &run.OccurrenceID, &raw)
	if err != nil {
		return Run{}, err
	}
	err = json.Unmarshal([]byte(raw), &run.Definition)
	return run, err
}

func (s *Store) Claim(ctx context.Context, bootID string, now time.Time) (Run, error) {
	if bootID == "" || now.IsZero() {
		return Run{}, errors.New("claim requires boot ID and clock time")
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	if err := expireQueued(ctx, tx, now); err != nil {
		return Run{}, err
	}
	var id string
	err = tx.QueryRowContext(ctx, `
		SELECT r.id FROM runs r JOIN occurrences o ON o.id = r.occurrence_id
		JOIN tasks t ON t.id = o.task_id
		WHERE r.state = 'queued' AND t.state IN ('active', 'draining')
		ORDER BY o.due_at, o.id LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if err := tx.Commit(); err != nil {
			return Run{}, err
		}
		return Run{}, sql.ErrNoRows
	}
	if err != nil {
		return Run{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'running', claimed_by = ?, claimed_at = ? WHERE id = ?`,
		bootID, timestamp(now), id); err != nil {
		return Run{}, err
	}
	run, err := getRun(ctx, tx, id)
	if err != nil {
		return Run{}, err
	}
	return run, tx.Commit()
}

// Recover runs at process startup. Runs with recorded dispatch attempts are
// returned for adapter-specific reconciliation before a worker resumes them.
func (s *Store) Recover(ctx context.Context, bootID string, now time.Time) ([]string, error) {
	if bootID == "" || now.IsZero() {
		return nil, errors.New("recovery requires boot ID and clock time")
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'interrupted' WHERE state = 'running' AND claimed_by <> ?`, bootID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'cancelled', completed_at = ?
		WHERE state = 'interrupted' AND NOT EXISTS (SELECT 1 FROM step_attempts WHERE run_id = runs.id)
		AND occurrence_id IN (SELECT o.id FROM occurrences o JOIN tasks t ON t.id = o.task_id WHERE t.state = 'cancelled')`,
		timestamp(now)); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'queued', claimed_by = NULL, claimed_at = NULL
		WHERE state = 'interrupted' AND NOT EXISTS (SELECT 1 FROM step_attempts WHERE run_id = runs.id)`); err != nil {
		return nil, err
	}
	if err := expireQueued(ctx, tx, now); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM runs WHERE state = 'interrupted' ORDER BY claimed_at, id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

func expireQueued(ctx context.Context, tx *sql.Tx, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'expired', outcome = 'late_grace', completed_at = ?
		WHERE state = 'queued' AND occurrence_id IN (
			SELECT id FROM occurrences WHERE expires_at < ?
		)`, timestamp(now), timestamp(now)); err != nil {
		return err
	}
	return finishDraining(ctx, tx)
}

func finishDraining(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE tasks SET state = 'completed' WHERE state = 'draining' AND NOT EXISTS (
			SELECT 1 FROM occurrences o JOIN runs r ON r.occurrence_id = o.id
			WHERE o.task_id = tasks.id AND r.state IN ('queued', 'running', 'interrupted')
		)`)
	return err
}

func (s *Store) Cancel(ctx context.Context, id string, now time.Time) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		UPDATE tasks SET state = 'cancelled', state_reason = 'cancelled'
		WHERE id = ? AND state NOT IN ('completed', 'cancelled')`, id)
	if err != nil {
		return err
	}
	if err := requireChanged(result); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE occurrences SET outcome = 'after_stop' WHERE task_id = ? AND outcome = 'planned'`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'cancelled', completed_at = ?
		WHERE state = 'queued' AND occurrence_id IN (SELECT id FROM occurrences WHERE task_id = ?)`, timestamp(now), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Finish(ctx context.Context, runID, state, outcome string, snapshot Snapshot, gate Truth, now time.Time) error {
	switch state {
	case "succeeded", "skipped", "failed", "partial", "cancelled", "uncertain":
	default:
		return fmt.Errorf("invalid run outcome %q", state)
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = ?, outcome = ?, snapshot = ?, gate_result = ?, completed_at = ?
		WHERE id = ? AND state IN ('running', 'interrupted')`,
		state, outcome, string(data), gate, timestamp(now), runID)
	if err != nil {
		return err
	}
	if err := requireChanged(result); err != nil {
		return err
	}
	if err := finishDraining(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) StartStep(ctx context.Context, runID string, step StepAttempt, now time.Time) error {
	if step.Number < 1 || !identifier.MatchString(step.StepID) || !json.Valid(step.Request) {
		return errors.New("step attempt requires a step ID, positive attempt number, and JSON request")
	}
	result, err := s.writer.ExecContext(ctx, `
		INSERT INTO step_attempts (run_id, step_id, attempt, request, started_at)
		SELECT r.id, ?, ?, ?, ? FROM runs r JOIN occurrences o ON o.id = r.occurrence_id
		JOIN tasks t ON t.id = o.task_id WHERE r.id = ? AND r.state = 'running' AND t.state <> 'cancelled'
		AND NOT EXISTS (SELECT 1 FROM step_attempts WHERE run_id = r.id AND completed_at IS NULL)`,
		step.StepID, step.Number, string(step.Request), timestamp(now), runID)
	if err != nil {
		return err
	}
	return requireChanged(result)
}

func (s *Store) FinishStep(ctx context.Context, runID string, step StepAttempt, now time.Time) error {
	var observed any
	if len(step.Observed) > 0 {
		observed = string(step.Observed)
	}
	result, err := s.writer.ExecContext(ctx, `
		UPDATE step_attempts SET result = ?, observed_state = ?, completed_at = ?
		WHERE run_id = ? AND step_id = ? AND attempt = ? AND completed_at IS NULL`,
		string(step.Result), observed, timestamp(now), runID, step.StepID, step.Number)
	if err != nil {
		return err
	}
	return requireChanged(result)
}

func (s *Store) Attempts(ctx context.Context, runID string) ([]StepAttempt, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT step_id, attempt, request, result, observed_state FROM step_attempts
		WHERE run_id = ? ORDER BY started_at, rowid`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var attempts []StepAttempt
	for rows.Next() {
		var step StepAttempt
		var request string
		var result, observed sql.NullString
		if err := rows.Scan(&step.StepID, &step.Number, &request, &result, &observed); err != nil {
			return nil, err
		}
		step.Request, step.Result, step.Observed = json.RawMessage(request), json.RawMessage(result.String), json.RawMessage(observed.String)
		attempts = append(attempts, step)
	}
	return attempts, rows.Err()
}
