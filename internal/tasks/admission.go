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
	// CopyOf records the task this one was copied from, if any.
	CopyOf string
	// Template records the template the definition was instantiated from.
	Template *TemplateUse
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
	var copyOf any
	if request.CopyOf != "" {
		copyOf = request.CopyOf
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO tasks (id, state, current_revision, created_at, owner_id, created_as_draft, state_changed_at, copied_from)
		VALUES (?, 'draft', 1, ?, ?, ?, ?, ?)`, id, timestamp(now), request.OwnerID, request.Draft, timestamp(now), copyOf); err != nil {
		return Task{}, err
	}
	templateID, templateVersion, templateParameters, err := request.Template.columns()
	if err != nil {
		return Task{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_revisions (task_id, revision, definition, author_session, operation_key, created_at, author_owner,
			template_id, template_version, template_parameters)
		VALUES (?, 1, ?, ?, ?, ?, ?, ?, ?, ?)`, id, string(definition), request.SessionID, request.OperationKey, timestamp(now), request.OwnerID,
		templateID, templateVersion, templateParameters); err != nil {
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
	cutoff := definition.StopRule(&now).Until
	result, err := tx.ExecContext(ctx, `
		UPDATE tasks SET state = 'active', activated_at = ?, state_changed_at = ?, cutoff_at = ? WHERE id = ? AND state = 'draft'`,
		timestamp(now), timestamp(now), nullableTimestamp(cutoff), id)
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
			SELECT id, current_revision, ?, ?, ?, ?, 'planned' FROM tasks WHERE id = ?`, occurrence.TriggerID, occurrence.Key(),
			timestamp(occurrence.DueAt), nullableTimestamp(occurrence.ExpiresAt), id)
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
		if _, err := decide(ctx, tx, occurrenceID, now, grace, snapshot); err != nil {
			return err
		}
	}
	// A task with nothing to wait for, such as a cutoff that already passed,
	// completes immediately.
	return settleTask(ctx, tx, id, definition, now, "")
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

// Admit decides a planned clock occurrence.
func (s *Store) Admit(ctx context.Context, occurrenceID int64, now time.Time, snapshot Snapshot) (Admission, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Admission{}, err
	}
	defer tx.Rollback()
	result, err := decide(ctx, tx, occurrenceID, now, DefaultLateGrace, snapshot)
	if err != nil {
		return Admission{}, err
	}
	return result, tx.Commit()
}

// AdmitClock decides a planned clock occurrence with the runtime's default
// grace window, which also bounds how far a recurring cursor skips ahead.
func (s *Store) AdmitClock(ctx context.Context, occurrenceID int64, now time.Time, grace time.Duration, snapshot Snapshot) (Admission, error) {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Admission{}, err
	}
	defer tx.Rollback()
	result, err := decide(ctx, tx, occurrenceID, now, grace, snapshot)
	if err != nil {
		return Admission{}, err
	}
	return result, tx.Commit()
}

// EventOccurrence is a Home Assistant event matched to a task trigger.
type EventOccurrence struct {
	TaskID    string
	Revision  int
	TriggerID string
	// Key identifies the event: the same key is admitted at most once.
	Key  string
	Data map[string]any
}

// AdmitEvent records an event occurrence and decides it in one transaction.
// A repeated key is reported as duplicate and not recorded again.
func (s *Store) AdmitEvent(ctx context.Context, event EventOccurrence, now time.Time, snapshot Snapshot) (Admission, error) {
	data, err := json.Marshal(event.Data)
	if err != nil {
		return Admission{}, err
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Admission{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO occurrences (task_id, revision, trigger_id, occurrence_key, due_at, outcome, trigger_data)
		SELECT id, ?, ?, ?, ?, 'planned', ? FROM tasks WHERE id = ? AND state = 'active' AND current_revision = ?
		ON CONFLICT (task_id, trigger_id, occurrence_key) DO NOTHING`,
		event.Revision, event.TriggerID, event.Key, timestamp(now), string(data), event.TaskID, event.Revision)
	if err != nil {
		return Admission{}, err
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		var exists bool
		_ = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM occurrences WHERE task_id = ? AND trigger_id = ? AND occurrence_key = ?)`,
			event.TaskID, event.TriggerID, event.Key).Scan(&exists)
		if exists {
			return Admission{Outcome: "duplicate"}, nil
		}
		return Admission{}, ErrTaskState
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Admission{}, err
	}
	admission, err := decide(ctx, tx, id, now, DefaultLateGrace, snapshot)
	if err != nil {
		return Admission{}, err
	}
	return admission, tx.Commit()
}

// decide applies, in order, the task state, the stop policy, the late grace
// window, the trigger cooldown, the task gate, and the overlap policy. Only an
// admitted occurrence creates a run and counts against the run limit.
func decide(ctx context.Context, tx *sql.Tx, occurrenceID int64, now time.Time, grace time.Duration, snapshot Snapshot) (Admission, error) {
	var result Admission
	var taskID, triggerID, state, dueAt, rawDefinition string
	var expiresAt, cutoff sql.NullString
	var revision int
	err := tx.QueryRowContext(ctx, `
		SELECT o.task_id, o.trigger_id, o.outcome, t.state, o.due_at, o.expires_at, t.cutoff_at,
			rev.definition, COALESCE(r.id, ''), o.revision
		FROM occurrences o JOIN tasks t ON t.id = o.task_id
		JOIN task_revisions rev ON rev.task_id = o.task_id AND rev.revision = o.revision
		LEFT JOIN runs r ON r.occurrence_id = o.id WHERE o.id = ?`, occurrenceID).
		Scan(&taskID, &triggerID, &result.Outcome, &state, &dueAt, &expiresAt, &cutoff, &rawDefinition, &result.RunID, &revision)
	if err != nil || result.Outcome != "planned" {
		return result, err
	}
	if state != "active" || timestamp(now) < dueAt {
		return Admission{}, ErrTaskState
	}
	var definition Definition
	if err := json.Unmarshal([]byte(rawDefinition), &definition); err != nil {
		return Admission{}, err
	}
	var trigger Trigger
	for _, candidate := range definition.Triggers {
		if candidate.ID == triggerID {
			trigger = candidate
		}
	}
	snapshot = WithTrigger(snapshot, triggerID)

	var evidence any
	switch {
	case cutoff.Valid && dueAt >= cutoff.String:
		result.Outcome = "after_stop"
	case expiresAt.Valid && timestamp(now) > expiresAt.String:
		result.Outcome = "missed"
	default:
		rawSnapshot, err := json.Marshal(snapshot)
		if err != nil {
			return Admission{}, err
		}
		evidence = string(rawSnapshot)
		cooling, err := inCooldown(ctx, tx, taskID, trigger, dueAt)
		if err != nil {
			return Admission{}, err
		}
		if cooling {
			result.Outcome = "cooldown"
			break
		}
		switch Evaluate(definition.Condition, snapshot) {
		case True:
			result.Outcome = "admitted"
		case False:
			result.Outcome = "gate_false"
		default:
			result.Outcome = "gate_indeterminate"
		}
		if result.Outcome == "admitted" {
			blocked, err := overlapBlocked(ctx, tx, taskID, definition.Execution)
			if err != nil {
				return Admission{}, err
			}
			if blocked {
				result.Outcome = "overlap"
			}
		}
	}
	if result.Outcome == "admitted" {
		result.RunID = rand.Text()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE occurrences SET outcome = ?, snapshot = ?, decided_at = ? WHERE id = ?`,
		result.Outcome, evidence, timestamp(now), occurrenceID); err != nil {
		return Admission{}, err
	}
	if result.Outcome == "missed" {
		detail := fmt.Sprintf("trigger %s was due at %s, past its late grace window", triggerID, dueAt)
		if err := queueNotice(ctx, tx, taskID, revision, "missed", fmt.Sprintf("occurrence:%d", occurrenceID), detail, now); err != nil {
			return Admission{}, err
		}
	}
	if result.RunID != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO runs (id, occurrence_id, state) VALUES (?, ?, 'queued')`,
			result.RunID, occurrenceID); err != nil {
			return Admission{}, err
		}
	}
	// Settle first: a task that just spent its run limit stops being active,
	// and planNext only plans for an active task. Only recurring triggers
	// plan, and settleTask consults planned occurrences only for finite sets.
	if err := settleTask(ctx, tx, taskID, definition, now, result.Outcome); err != nil {
		return Admission{}, err
	}
	if trigger.Type == "interval" || trigger.Type == "calendar" {
		if err := planNext(ctx, tx, taskID, trigger, dueAt, cutoff, now, grace); err != nil {
			return Admission{}, err
		}
	}
	return result, nil
}

func inCooldown(ctx context.Context, tx *sql.Tx, taskID string, trigger Trigger, dueAt string) (bool, error) {
	if trigger.Cooldown == "" {
		return false, nil
	}
	cooldown, err := time.ParseDuration(trigger.Cooldown)
	if err != nil {
		return false, nil
	}
	due, err := time.Parse(dbTime, dueAt)
	if err != nil {
		return false, err
	}
	var cooling bool
	err = tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM occurrences WHERE task_id = ? AND trigger_id = ? AND outcome = 'admitted' AND due_at > ?)`,
		taskID, trigger.ID, timestamp(due.Add(-cooldown))).Scan(&cooling)
	return cooling, err
}

// overlapBlocked applies the execution mode: single admits nothing while
// work is outstanding; queued admits up to max_queued waiting runs.
func overlapBlocked(ctx context.Context, tx *sql.Tx, taskID string, execution Execution) (bool, error) {
	var queued, active int
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(r.state = 'queued'), 0), COALESCE(SUM(r.state IN ('running', 'waiting', 'interrupted')), 0)
		FROM occurrences o JOIN runs r ON r.occurrence_id = o.id
		WHERE o.task_id = ? AND r.state IN ('queued', 'running', 'waiting', 'interrupted')`, taskID).Scan(&queued, &active)
	if err != nil {
		return false, err
	}
	if execution.Overlap == "queued" {
		return queued >= max(execution.MaxQueued, 1), nil
	}
	return queued+active > 0, nil
}

// planNext advances a recurring trigger's cursor in the admission
// transaction. After downtime it skips occurrences already beyond the grace
// window instead of catching them up. The cadence continues from the decided
// occurrence, so a trigger added by a revision keeps the cadence it started
// with and an unchanged trigger keeps its original one.
func planNext(ctx context.Context, tx *sql.Tx, taskID string, trigger Trigger, dueAt string, cutoff sql.NullString, now time.Time, grace time.Duration) error {
	due, err := time.Parse(dbTime, dueAt)
	if err != nil {
		return err
	}
	anchor := due
	if every, err := time.ParseDuration(trigger.Every); err == nil && trigger.Type == "interval" {
		anchor = due.Add(-every)
	}
	activatedAt := anchor
	after := due
	if earliest := now.Add(-trigger.grace(grace)).Add(-time.Nanosecond); earliest.After(after) {
		after = earliest
	}
	next, ok := NextOccurrence(trigger, activatedAt, after)
	if !ok || (cutoff.Valid && timestamp(next) >= cutoff.String) {
		return nil
	}
	occurrence := clockOccurrence(trigger, next, grace)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO occurrences (task_id, revision, trigger_id, occurrence_key, due_at, expires_at, outcome)
		SELECT id, current_revision, ?, ?, ?, ?, 'planned' FROM tasks WHERE id = ? AND state = 'active'
		ON CONFLICT (task_id, trigger_id, occurrence_key) DO NOTHING`,
		trigger.ID, occurrence.Key(), timestamp(occurrence.DueAt), nullableTimestamp(occurrence.ExpiresAt), taskID)
	return err
}

// settleTask applies the stop policy after an occurrence is decided. Reaching
// the run limit, or exhausting a finite trigger set, stops admission; the task
// drains while admitted work remains. outcome becomes the completion reason
// when nothing was admitted.
func settleTask(ctx context.Context, tx *sql.Tx, taskID string, definition Definition, now time.Time, outcome string) error {
	var state string
	var activated sql.NullString
	var admitted, planned, outstanding int
	err := tx.QueryRowContext(ctx, `
		SELECT t.state, t.activated_at,
			(SELECT COUNT(*) FROM occurrences WHERE task_id = t.id AND outcome = 'admitted'),
			(SELECT COUNT(*) FROM occurrences WHERE task_id = t.id AND outcome = 'planned'),
			(SELECT COUNT(*) FROM occurrences o JOIN runs r ON r.occurrence_id = o.id
				WHERE o.task_id = t.id AND r.state IN ('queued', 'running', 'waiting', 'interrupted'))
		FROM tasks t WHERE t.id = ?`, taskID).Scan(&state, &activated, &admitted, &planned, &outstanding)
	if err != nil || state != "active" {
		return err
	}
	rule := definition.StopRule(parseNullable(activated))
	reason := ""
	switch {
	case rule.MaxRuns != nil && admitted >= *rule.MaxRuns:
		reason = "max_runs"
		if rule.Once {
			reason = "once"
		}
	case planned == 0 && definition.Finite():
		reason = "triggers_exhausted"
		if outstanding == 0 && admitted == 0 && outcome != "" {
			reason = outcome
		}
	default:
		return nil
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE occurrences SET outcome = 'after_stop', decided_at = ? WHERE task_id = ? AND outcome = 'planned'`,
		timestamp(now), taskID); err != nil {
		return err
	}
	next := "completed"
	if outstanding > 0 {
		next = "draining"
	}
	_, err = tx.ExecContext(ctx, `UPDATE tasks SET state = ?, state_reason = ?, state_changed_at = ? WHERE id = ?`,
		next, reason, timestamp(now), taskID)
	return err
}

// applyCutoffs completes tasks whose exclusive cutoff has passed. Queued runs
// that have not started expire; running work may finish.
func applyCutoffs(ctx context.Context, tx *sql.Tx, now time.Time) error {
	at := timestamp(now)
	for _, statement := range []string{
		`UPDATE occurrences SET outcome = 'after_stop', decided_at = ? WHERE outcome = 'planned' AND task_id IN (
			SELECT id FROM tasks WHERE cutoff_at <= ? AND state IN ('active', 'paused', 'draining'))`,
		`UPDATE runs SET state = 'expired', outcome = 'cutoff', completed_at = ? WHERE state = 'queued' AND occurrence_id IN (
			SELECT o.id FROM occurrences o JOIN tasks t ON t.id = o.task_id WHERE t.cutoff_at <= ?)`,
		`UPDATE tasks SET state = 'completed', state_reason = 'cutoff', state_changed_at = ?
			WHERE cutoff_at <= ? AND state IN ('active', 'paused', 'draining')`,
	} {
		if _, err := tx.ExecContext(ctx, statement, at, at); err != nil {
			return err
		}
	}
	return nil
}

// ApplyCutoffs runs the cutoff sweep on its own.
func (s *Store) ApplyCutoffs(ctx context.Context, now time.Time) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := applyCutoffs(ctx, tx, now); err != nil {
		return err
	}
	return tx.Commit()
}

// EventTask is an active task with at least one Home Assistant event trigger.
type EventTask struct {
	TaskID     string
	Revision   int
	Definition Definition
}

func (s *Store) EventTasks(ctx context.Context) ([]EventTask, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT t.id, t.current_revision, r.definition FROM tasks t
		JOIN task_revisions r ON r.task_id = t.id AND r.revision = t.current_revision
		WHERE t.state = 'active' AND EXISTS (
			SELECT 1 FROM json_each(r.definition, '$.triggers') j WHERE json_extract(j.value, '$.type') = 'ha_state_changed'
		)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []EventTask
	for rows.Next() {
		var task EventTask
		var definition string
		if err := rows.Scan(&task.TaskID, &task.Revision, &definition); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(definition), &task.Definition); err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func requireChanged(result sql.Result) error {
	rows, err := result.RowsAffected()
	if err == nil && rows == 0 {
		return ErrTaskState
	}
	return err
}
