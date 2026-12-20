package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

type Run struct {
	ID           string     `json:"id"`
	TaskID       string     `json:"task_id"`
	Revision     int        `json:"revision"`
	State        string     `json:"state"`
	Definition   Definition `json:"-"`
	OccurrenceID int64      `json:"occurrence_id"`
	TriggerID    string     `json:"trigger_id"`
	Snapshot     Snapshot   `json:"-"`
	Gate         Truth      `json:"-"`
	// Resumed is set when a claim continues a run that was waiting.
	Resumed bool `json:"-"`
}

// TraceEntry records one decision or action inside a run.
type TraceEntry struct {
	StepID string    `json:"step_id,omitempty"`
	Kind   string    `json:"kind"`
	Result string    `json:"result"`
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at"`
}

type StepAttempt struct {
	StepID      string          `json:"step_id"`
	Number      int             `json:"number"`
	Request     json.RawMessage `json:"request"`
	Result      json.RawMessage `json:"result,omitempty"`
	Observed    json.RawMessage `json:"observed_state,omitempty"`
	StartedAt   *time.Time      `json:"started_at,omitempty"`
	CompletedAt *time.Time      `json:"completed_at,omitempty"`
}

func (s *Store) Run(ctx context.Context, id string) (Run, error) {
	return getRun(ctx, s.reader, id)
}

func getRun(ctx context.Context, db queryer, id string) (Run, error) {
	var run Run
	var raw string
	var snapshot, gate sql.NullString
	err := db.QueryRowContext(ctx, `
		SELECT r.id, o.task_id, o.revision, o.trigger_id, r.state, r.occurrence_id, rev.definition, r.snapshot, r.gate_result
		FROM runs r JOIN occurrences o ON o.id = r.occurrence_id
		JOIN task_revisions rev ON rev.task_id = o.task_id AND rev.revision = o.revision
		WHERE r.id = ?`, id).Scan(&run.ID, &run.TaskID, &run.Revision, &run.TriggerID, &run.State, &run.OccurrenceID, &raw, &snapshot, &gate)
	if err != nil {
		return Run{}, err
	}
	if err := json.Unmarshal([]byte(raw), &run.Definition); err != nil {
		return Run{}, err
	}
	run.Gate = Truth(gate.String)
	if snapshot.Valid {
		err = json.Unmarshal([]byte(snapshot.String), &run.Snapshot)
	}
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
	// A waiting run whose deadline or wake-up has arrived continues first. A
	// paused, blocked, or cancelled task holds its waiting run. A run started
	// before a cutoff completed the task may finish, as a running run would.
	var id string
	resumed := true
	err = tx.QueryRowContext(ctx, `
		SELECT r.id FROM runs r JOIN occurrences o ON o.id = r.occurrence_id
		JOIN tasks t ON t.id = o.task_id
		WHERE r.state = 'waiting' AND r.resume_at <= ? AND t.state IN ('active', 'draining', 'completed')
		ORDER BY r.resume_at, r.id LIMIT 1`, timestamp(now)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		// A task runs one run at a time; queued runs start in admission order.
		resumed = false
		err = tx.QueryRowContext(ctx, `
			SELECT r.id FROM runs r JOIN occurrences o ON o.id = r.occurrence_id
			JOIN tasks t ON t.id = o.task_id
			WHERE r.state = 'queued' AND t.state IN ('active', 'draining')
			AND NOT EXISTS (
				SELECT 1 FROM occurrences o2 JOIN runs r2 ON r2.occurrence_id = o2.id
				WHERE o2.task_id = t.id AND r2.state IN ('running', 'waiting', 'interrupted')
			)
			ORDER BY o.decided_at, o.id LIMIT 1`).Scan(&id)
	}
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
		UPDATE runs SET state = 'running', claimed_by = ?, claimed_at = COALESCE(CASE WHEN ? THEN claimed_at END, ?),
			resume_at = NULL, wait_entities = NULL WHERE id = ?`,
		bootID, resumed, timestamp(now), id); err != nil {
		return Run{}, err
	}
	run, err := getRun(ctx, tx, id)
	if err != nil {
		return Run{}, err
	}
	run.Resumed = resumed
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
	// A run with no attempt and no recorded progress has done nothing yet, so
	// it can start over. One with progress, such as a wait already under way,
	// resumes from its journal so the wait keeps its deadline. Each statement
	// spells out that "fresh" test so the SQL stays a plain literal.
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'cancelled', completed_at = ?
		WHERE state = 'interrupted'
		AND NOT EXISTS (SELECT 1 FROM step_attempts WHERE run_id = runs.id)
		AND NOT EXISTS (SELECT 1 FROM run_progress WHERE run_id = runs.id AND step_key <> '$start')
		AND occurrence_id IN (SELECT o.id FROM occurrences o JOIN tasks t ON t.id = o.task_id WHERE t.state = 'cancelled')`,
		timestamp(now)); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM run_progress WHERE run_id IN (
			SELECT id FROM runs WHERE state = 'interrupted'
			AND NOT EXISTS (SELECT 1 FROM step_attempts WHERE run_id = runs.id)
			AND NOT EXISTS (SELECT 1 FROM run_progress p WHERE p.run_id = runs.id AND p.step_key <> '$start'))`); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'queued', claimed_by = NULL, claimed_at = NULL
		WHERE state = 'interrupted'
		AND NOT EXISTS (SELECT 1 FROM step_attempts WHERE run_id = runs.id)
		AND NOT EXISTS (SELECT 1 FROM run_progress WHERE run_id = runs.id AND step_key <> '$start')`); err != nil {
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
	if err := recoverNotices(ctx, tx, now); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

func expireQueued(ctx context.Context, tx *sql.Tx, now time.Time) error {
	if err := applyCutoffs(ctx, tx, now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'expired', outcome = 'late_grace', completed_at = ?
		WHERE state = 'queued' AND occurrence_id IN (
			SELECT id FROM occurrences WHERE expires_at < ?
		)`, timestamp(now), timestamp(now)); err != nil {
		return err
	}
	return finishDraining(ctx, tx, now)
}

func finishDraining(ctx context.Context, tx *sql.Tx, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE tasks SET state = 'completed', state_changed_at = ? WHERE state = 'draining' AND NOT EXISTS (
			SELECT 1 FROM occurrences o JOIN runs r ON r.occurrence_id = o.id
			WHERE o.task_id = tasks.id AND r.state IN ('queued', 'running', 'waiting', 'interrupted')
		)`, timestamp(now))
	return err
}

func (s *Store) Cancel(ctx context.Context, id string, now time.Time) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		UPDATE tasks SET state = 'cancelled', state_reason = 'cancelled', state_changed_at = ?
		WHERE id = ? AND state NOT IN ('completed', 'cancelled')`, timestamp(now), id)
	if err != nil {
		return err
	}
	if err := requireChanged(result); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE occurrences SET outcome = 'after_stop', decided_at = ? WHERE task_id = ? AND outcome = 'planned'`, timestamp(now), id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'cancelled', completed_at = ?
		WHERE state = 'queued' AND occurrence_id IN (SELECT id FROM occurrences WHERE task_id = ?)`, timestamp(now), id); err != nil {
		return err
	}
	// A waiting run holds no worker, so it ends now rather than at its next step.
	if _, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'cancelled', outcome = 'cancelled while waiting', completed_at = ?, resume_at = NULL
		WHERE state = 'waiting' AND occurrence_id IN (SELECT id FROM occurrences WHERE task_id = ?)`, timestamp(now), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Finish(ctx context.Context, runID, state, outcome string, snapshot Snapshot, gate Truth, trace []TraceEntry, now time.Time) error {
	switch state {
	case "succeeded", "skipped", "failed", "partial", "cancelled", "uncertain":
	default:
		return fmt.Errorf("invalid run outcome %q", state)
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if trace == nil {
		trace = []TraceEntry{}
	}
	steps, err := json.Marshal(trace)
	if err != nil {
		return err
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = ?, outcome = ?, snapshot = ?, gate_result = ?, trace = ?, completed_at = ?
		WHERE id = ? AND state IN ('running', 'interrupted')`,
		state, outcome, string(data), gate, string(steps), timestamp(now), runID)
	if err != nil {
		return err
	}
	if err := requireChanged(result); err != nil {
		return err
	}
	if err := queueRunNotice(ctx, tx, runID, state, outcome, now); err != nil {
		return err
	}
	if err := finishDraining(ctx, tx, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) StartStep(ctx context.Context, runID string, step StepAttempt, now time.Time) error {
	if step.Number < 1 || !stepKey.MatchString(step.StepID) || !json.Valid(step.Request) {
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
		SELECT step_id, attempt, request, result, observed_state, started_at, completed_at FROM step_attempts
		WHERE run_id = ? ORDER BY started_at, rowid`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var attempts []StepAttempt
	for rows.Next() {
		var step StepAttempt
		var request string
		var result, observed, started, completed sql.NullString
		if err := rows.Scan(&step.StepID, &step.Number, &request, &result, &observed, &started, &completed); err != nil {
			return nil, err
		}
		step.StartedAt, step.CompletedAt = parseNullable(started), parseNullable(completed)
		step.Request, step.Result, step.Observed = json.RawMessage(request), json.RawMessage(result.String), json.RawMessage(observed.String)
		attempts = append(attempts, step)
	}
	return attempts, rows.Err()
}

// Begin records the input snapshot and gate recheck taken when a worker starts
// a run, so an interrupted run resumes against the same values.
func (s *Store) Begin(ctx context.Context, runID string, snapshot Snapshot, gate Truth) error {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	result, err := s.writer.ExecContext(ctx, `
		UPDATE runs SET snapshot = ?, gate_result = ? WHERE id = ? AND state = 'running'`,
		string(data), gate, runID)
	if err != nil {
		return err
	}
	return requireChanged(result)
}

// ResumeRun claims an interrupted run for this process after reconciliation.
func (s *Store) ResumeRun(ctx context.Context, runID, bootID string, now time.Time) (Run, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		UPDATE runs SET state = 'running', claimed_by = ?, claimed_at = ? WHERE id = ? AND state = 'interrupted'`,
		bootID, timestamp(now), runID)
	if err != nil {
		return Run{}, err
	}
	if err := requireChanged(result); err != nil {
		return Run{}, err
	}
	run, err := getRun(ctx, tx, runID)
	if err != nil {
		return Run{}, err
	}
	return run, tx.Commit()
}

// Block stops a task from admitting or starting work until it is revised or
// resumed after a recheck.
func (s *Store) Block(ctx context.Context, taskID, reason string, now time.Time) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		UPDATE tasks SET state = 'blocked', state_reason = ?, state_changed_at = ?
		WHERE id = ? AND state IN ('active', 'paused', 'draining')`, reason, timestamp(now), taskID)
	if err != nil {
		return err
	}
	if err := requireChanged(result); err != nil {
		return err
	}
	var revision int
	if err := tx.QueryRowContext(ctx, `SELECT current_revision FROM tasks WHERE id = ?`, taskID).Scan(&revision); err != nil {
		return err
	}
	if err := queueNotice(ctx, tx, taskID, revision, "blocked", "blocked:"+taskID+":"+timestamp(now), reason, now); err != nil {
		return err
	}
	return tx.Commit()
}

// stepKey is a step ID, with the repeat iterations it runs in.
var stepKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}(#[0-9]+(\.[0-9]+)*)?$`)

// ProgressEntry is one journaled decision of a run: the branch it took, a
// step's result, a wait's start or end, or a refreshed snapshot, with the
// trace entries it produced. A resumed run replays its journal instead of
// deciding again.
type ProgressEntry struct {
	Kind     string       `json:"kind"`
	Value    string       `json:"value,omitempty"`
	Error    string       `json:"error,omitempty"`
	Until    *time.Time   `json:"until,omitempty"`
	Snapshot Snapshot     `json:"snapshot,omitempty"`
	Trace    []TraceEntry `json:"trace,omitempty"`
}

// Progress journals an entry for a running run.
func (s *Store) Progress(ctx context.Context, runID, key string, entry ProgressEntry, now time.Time) error {
	data, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	result, err := s.writer.ExecContext(ctx, `
		INSERT INTO run_progress (run_id, step_key, entry, recorded_at)
		SELECT id, ?, ?, ? FROM runs WHERE id = ? AND state = 'running'`, key, string(data), timestamp(now), runID)
	if err != nil {
		return err
	}
	return requireChanged(result)
}

// Journal returns a run's progress entries by step key.
func (s *Store) Journal(ctx context.Context, runID string) (map[string]ProgressEntry, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT step_key, entry FROM run_progress WHERE run_id = ?`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	journal := map[string]ProgressEntry{}
	for rows.Next() {
		var key, data string
		if err := rows.Scan(&key, &data); err != nil {
			return nil, err
		}
		var entry ProgressEntry
		if err := json.Unmarshal([]byte(data), &entry); err != nil {
			return nil, err
		}
		journal[key] = entry
	}
	return journal, rows.Err()
}

// Wait checkpoints a running run and releases it until resumeAt, or until a
// change to one of entities wakes it. The trace so far is saved for display.
func (s *Store) Wait(ctx context.Context, runID string, resumeAt time.Time, entities []string, trace []TraceEntry) error {
	steps, err := json.Marshal(trace)
	if err != nil {
		return err
	}
	if entities == nil {
		entities = []string{}
	}
	watch, err := json.Marshal(entities)
	if err != nil {
		return err
	}
	result, err := s.writer.ExecContext(ctx, `
		UPDATE runs SET state = 'waiting', resume_at = ?, wait_entities = ?, trace = ?, claimed_by = NULL
		WHERE id = ? AND state = 'running' AND occurrence_id IN (
			SELECT o.id FROM occurrences o JOIN tasks t ON t.id = o.task_id WHERE t.state <> 'cancelled')`,
		timestamp(resumeAt), string(watch), string(steps), runID)
	if err != nil {
		return err
	}
	return requireChanged(result)
}

// WakeWaiting makes runs waiting on entityID claimable now, and reports
// whether any were.
func (s *Store) WakeWaiting(ctx context.Context, entityID string, now time.Time) (bool, error) {
	result, err := s.writer.ExecContext(ctx, `
		UPDATE runs SET resume_at = ? WHERE state = 'waiting' AND resume_at > ?
		AND EXISTS (SELECT 1 FROM json_each(runs.wait_entities) WHERE value = ?)`,
		timestamp(now), timestamp(now), entityID)
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

// WaitingEntities lists the entities that waiting runs watch.
func (s *Store) WaitingEntities(ctx context.Context) (map[string]bool, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT DISTINCT j.value FROM runs r, json_each(r.wait_entities) j WHERE r.state = 'waiting'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entities := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		entities[id] = true
	}
	return entities, rows.Err()
}
