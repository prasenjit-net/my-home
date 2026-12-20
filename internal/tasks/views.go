package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Problem outcomes are counted in the navigation until acknowledged.
var problemRunStates = []string{"failed", "partial", "uncertain"}

type TaskSummary struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	State          string     `json:"state"`
	StateReason    string     `json:"state_reason,omitempty"`
	Revision       int        `json:"revision"`
	CreatedAt      time.Time  `json:"created_at"`
	OwnerID        string     `json:"-"`
	Triggers       []string   `json:"triggers"`
	NextDue        *time.Time `json:"next_due,omitempty"`
	AdmittedRuns   int        `json:"admitted_runs"`
	RunLimit       *int       `json:"run_limit,omitempty"`
	Cutoff         *time.Time `json:"cutoff,omitempty"`
	Outstanding    int        `json:"outstanding_runs"`
	LastOutcome    string     `json:"last_outcome,omitempty"`
	LastOutcomeAt  *time.Time `json:"last_outcome_at,omitempty"`
	Problem        bool       `json:"problem"`
	Definition     Definition `json:"-"`
	AuthorSession  string     `json:"-"`
	ActivatedAt    *time.Time `json:"activated_at,omitempty"`
	StateChangedAt *time.Time `json:"state_changed_at,omitempty"`
	CopiedFrom     string     `json:"copied_from,omitempty"`
}

type TaskFilter struct {
	State    string
	Problems bool
	Limit    int
	// Before pages backwards by creation time: pass the previous page's last
	// task ID.
	Before string
}

type OccurrenceView struct {
	ID        int64      `json:"id"`
	TriggerID string     `json:"trigger_id"`
	DueAt     time.Time  `json:"due_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Outcome   string     `json:"outcome"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
	Snapshot  Snapshot   `json:"snapshot,omitempty"`
	// TriggerData describes the event behind an ha_state_changed occurrence.
	TriggerData json.RawMessage `json:"trigger_data,omitempty"`
	RunID       string          `json:"run_id,omitempty"`
	RunState    string          `json:"run_state,omitempty"`
	RunOutcome  string          `json:"run_outcome,omitempty"`
}

type RunDetail struct {
	ID          string     `json:"id"`
	TaskID      string     `json:"task_id"`
	TaskName    string     `json:"task_name"`
	Revision    int        `json:"revision"`
	TriggerID   string     `json:"trigger_id"`
	DueAt       time.Time  `json:"due_at"`
	AdmittedAt  *time.Time `json:"admitted_at,omitempty"`
	State       string     `json:"state"`
	Outcome     string     `json:"outcome,omitempty"`
	ClaimedAt   *time.Time `json:"claimed_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	// ResumeAt is when a waiting run next continues, at the latest.
	ResumeAt   *time.Time    `json:"resume_at,omitempty"`
	Admission  Snapshot      `json:"admission_snapshot,omitempty"`
	Snapshot   Snapshot      `json:"snapshot,omitempty"`
	Gate       string        `json:"gate_result,omitempty"`
	Trace      []TraceEntry  `json:"trace"`
	Attempts   []StepAttempt `json:"attempts"`
	Definition *Definition   `json:"definition,omitempty"`
}

type ProblemCount struct {
	Total     int `json:"total"`
	Failed    int `json:"failed"`
	Partial   int `json:"partial"`
	Uncertain int `json:"uncertain"`
	Missed    int `json:"missed"`
	Blocked   int `json:"blocked"`
}

// summaryQuery reads task summaries. Every filter is optional: an empty
// task ID, state or cursor matches every task, and the cursor pages backwards
// by creation time. It is one literal so no SQL is ever assembled at runtime.
const summaryQuery = `SELECT
	t.id, t.state, t.state_reason, t.current_revision, t.created_at, t.owner_id, t.activated_at, t.state_changed_at,
	COALESCE(t.copied_from, ''), r.definition, r.author_session,
	(SELECT MIN(o.due_at) FROM occurrences o WHERE o.task_id = t.id AND o.outcome = 'planned'),
	(SELECT COUNT(*) FROM occurrences o WHERE o.task_id = t.id AND o.outcome = 'admitted'),
	(SELECT COUNT(*) FROM occurrences o JOIN runs x ON x.occurrence_id = o.id
		WHERE o.task_id = t.id AND x.state IN ('queued', 'running', 'waiting', 'interrupted')),
	(SELECT COALESCE(x.state, o.outcome) || '|' || COALESCE(x.completed_at, o.decided_at, '')
		FROM occurrences o LEFT JOIN runs x ON x.occurrence_id = o.id
		WHERE o.task_id = t.id AND o.outcome NOT IN ('planned', 'after_stop')
		AND (x.id IS NULL OR x.state NOT IN ('queued', 'running', 'waiting', 'interrupted'))
		ORDER BY COALESCE(x.completed_at, o.decided_at) DESC LIMIT 1)
	FROM tasks t JOIN task_revisions r ON r.task_id = t.id AND r.revision = t.current_revision
	WHERE (?1 = '' OR t.id = ?1)
	AND (?2 = '' OR t.state = ?2)
	AND (?3 = '' OR (t.created_at, t.id) < (SELECT created_at, id FROM tasks WHERE id = ?3))
	ORDER BY t.created_at DESC, t.id DESC LIMIT ?4`

type rowScanner interface {
	Scan(...any) error
}

func scanSummary(row rowScanner) (TaskSummary, error) {
	var task TaskSummary
	var created, definition string
	var activated, changed, next, last sql.NullString
	if err := row.Scan(&task.ID, &task.State, &task.StateReason, &task.Revision, &created, &task.OwnerID,
		&activated, &changed, &task.CopiedFrom, &definition, &task.AuthorSession, &next, &task.AdmittedRuns, &task.Outstanding, &last); err != nil {
		return TaskSummary{}, err
	}
	var err error
	if task.CreatedAt, err = time.Parse(dbTime, created); err != nil {
		return TaskSummary{}, err
	}
	task.ActivatedAt, task.StateChangedAt, task.NextDue = parseNullable(activated), parseNullable(changed), parseNullable(next)
	if err := json.Unmarshal([]byte(definition), &task.Definition); err != nil {
		return TaskSummary{}, err
	}
	task.Name = task.Definition.Name
	task.Triggers = make([]string, 0, len(task.Definition.Triggers))
	for _, trigger := range task.Definition.Triggers {
		task.Triggers = append(task.Triggers, DescribeTrigger(trigger))
	}
	stop := task.Definition.StopRule(task.ActivatedAt)
	task.RunLimit = stop.MaxRuns
	task.Cutoff = stop.Until
	if outcome, at, ok := strings.Cut(last.String, "|"); ok {
		task.LastOutcome = outcome
		if parsed, err := time.Parse(dbTime, at); err == nil {
			task.LastOutcomeAt = &parsed
		}
	}
	task.Problem = task.State == "blocked" || task.LastOutcome == "missed"
	for _, state := range problemRunStates {
		task.Problem = task.Problem || task.LastOutcome == state
	}
	return task, nil
}

func (s *Store) TaskSummary(ctx context.Context, id string) (TaskSummary, error) {
	if id == "" {
		return TaskSummary{}, sql.ErrNoRows
	}
	row := s.reader.QueryRowContext(ctx, summaryQuery, id, "", "", 1)
	return scanSummary(row)
}

func (s *Store) ListTasks(ctx context.Context, filter TaskFilter) ([]TaskSummary, bool, error) {
	if filter.Limit < 1 || filter.Limit > 100 {
		filter.Limit = 50
	}
	// Problem filtering happens after scanning, so read ahead generously.
	fetch := filter.Limit + 1
	if filter.Problems {
		fetch = 500
	}
	rows, err := s.reader.QueryContext(ctx, summaryQuery, "", filter.State, filter.Before, fetch)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var tasks []TaskSummary
	for rows.Next() {
		task, err := scanSummary(rows)
		if err != nil {
			return nil, false, err
		}
		if filter.Problems && !task.Problem {
			continue
		}
		tasks = append(tasks, task)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(tasks) > filter.Limit
	if more {
		tasks = tasks[:filter.Limit]
	}
	return tasks, more, nil
}

func (s *Store) Occurrences(ctx context.Context, taskID string, limit int) ([]OccurrenceView, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := s.reader.QueryContext(ctx, `
		SELECT o.id, o.trigger_id, o.due_at, o.expires_at, o.outcome, o.decided_at, o.snapshot, o.trigger_data,
			COALESCE(r.id, ''), COALESCE(r.state, ''), COALESCE(r.outcome, '')
		FROM occurrences o LEFT JOIN runs r ON r.occurrence_id = o.id
		WHERE o.task_id = ? ORDER BY o.due_at DESC, o.id DESC LIMIT ?`, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := []OccurrenceView{}
	for rows.Next() {
		var view OccurrenceView
		var due string
		var expires, decided, snapshot, triggerData sql.NullString
		if err := rows.Scan(&view.ID, &view.TriggerID, &due, &expires, &view.Outcome, &decided, &snapshot, &triggerData,
			&view.RunID, &view.RunState, &view.RunOutcome); err != nil {
			return nil, err
		}
		if view.DueAt, err = time.Parse(dbTime, due); err != nil {
			return nil, err
		}
		view.ExpiresAt, view.DecidedAt = parseNullable(expires), parseNullable(decided)
		if snapshot.Valid {
			_ = json.Unmarshal([]byte(snapshot.String), &view.Snapshot)
		}
		if triggerData.Valid {
			view.TriggerData = json.RawMessage(triggerData.String)
		}
		views = append(views, view)
	}
	return views, rows.Err()
}

func (s *Store) RunDetail(ctx context.Context, id string) (RunDetail, error) {
	var detail RunDetail
	var due, definition string
	var decided, claimed, completed, admission, snapshot, gate, trace, outcome, resume sql.NullString
	err := s.reader.QueryRowContext(ctx, `
		SELECT r.id, o.task_id, o.revision, o.trigger_id, o.due_at, o.decided_at, r.state, r.outcome,
			r.claimed_at, r.completed_at, o.snapshot, r.snapshot, r.gate_result, r.trace, rev.definition, r.resume_at
		FROM runs r JOIN occurrences o ON o.id = r.occurrence_id
		JOIN task_revisions rev ON rev.task_id = o.task_id AND rev.revision = o.revision
		WHERE r.id = ?`, id).Scan(&detail.ID, &detail.TaskID, &detail.Revision, &detail.TriggerID, &due, &decided,
		&detail.State, &outcome, &claimed, &completed, &admission, &snapshot, &gate, &trace, &definition, &resume)
	if err != nil {
		return RunDetail{}, err
	}
	if detail.DueAt, err = time.Parse(dbTime, due); err != nil {
		return RunDetail{}, err
	}
	detail.Outcome, detail.Gate = outcome.String, gate.String
	detail.AdmittedAt, detail.ClaimedAt, detail.CompletedAt = parseNullable(decided), parseNullable(claimed), parseNullable(completed)
	detail.ResumeAt = parseNullable(resume)
	var parsed Definition
	if err := json.Unmarshal([]byte(definition), &parsed); err != nil {
		return RunDetail{}, err
	}
	detail.Definition, detail.TaskName = &parsed, parsed.Name
	for _, field := range []struct {
		raw    sql.NullString
		target any
	}{{admission, &detail.Admission}, {snapshot, &detail.Snapshot}, {trace, &detail.Trace}} {
		if field.raw.Valid && field.raw.String != "null" {
			if err := json.Unmarshal([]byte(field.raw.String), field.target); err != nil {
				return RunDetail{}, err
			}
		}
	}
	if detail.Trace == nil {
		detail.Trace = []TraceEntry{}
	}
	if detail.Attempts, err = s.Attempts(ctx, id); err != nil {
		return RunDetail{}, err
	}
	if detail.Attempts == nil {
		detail.Attempts = []StepAttempt{}
	}
	return detail, nil
}

// Pause stops admission and the start of queued runs. Elapsed durations keep
// advancing while paused.
func (s *Store) Pause(ctx context.Context, id string, now time.Time) error {
	result, err := s.writer.ExecContext(ctx, `
		UPDATE tasks SET state = 'paused', state_reason = 'paused', state_changed_at = ?
		WHERE id = ? AND state = 'active'`, timestamp(now), id)
	if err != nil {
		return err
	}
	return requireChanged(result)
}

// Resume returns a paused or blocked task to active. Queued runs and due
// occurrences then follow the late grace window.
func (s *Store) Resume(ctx context.Context, id string, now time.Time) error {
	result, err := s.writer.ExecContext(ctx, `
		UPDATE tasks SET state = 'active', state_reason = '', state_changed_at = ?
		WHERE id = ? AND state IN ('paused', 'blocked')`, timestamp(now), id)
	if err != nil {
		return err
	}
	return requireChanged(result)
}

func (s *Store) problemWatermark(ctx context.Context) (string, error) {
	var at string
	err := s.reader.QueryRowContext(ctx, `SELECT acknowledged_at FROM acknowledgements WHERE scope = 'problems'`).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return at, err
}

func (s *Store) Problems(ctx context.Context) (ProblemCount, error) {
	var count ProblemCount
	watermark, err := s.problemWatermark(ctx)
	if err != nil {
		return count, err
	}
	err = s.reader.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM runs WHERE state = 'failed' AND completed_at > ?),
			(SELECT COUNT(*) FROM runs WHERE state = 'partial' AND completed_at > ?),
			(SELECT COUNT(*) FROM runs WHERE state = 'uncertain' AND completed_at > ?),
			(SELECT COUNT(*) FROM occurrences WHERE outcome = 'missed' AND decided_at > ?),
			(SELECT COUNT(*) FROM tasks WHERE state = 'blocked' AND state_changed_at > ?)`,
		watermark, watermark, watermark, watermark, watermark).
		Scan(&count.Failed, &count.Partial, &count.Uncertain, &count.Missed, &count.Blocked)
	count.Total = count.Failed + count.Partial + count.Uncertain + count.Missed + count.Blocked
	return count, err
}

func (s *Store) AcknowledgeProblems(ctx context.Context, now time.Time) error {
	_, err := s.writer.ExecContext(ctx, `
		INSERT INTO acknowledgements (scope, acknowledged_at) VALUES ('problems', ?)
		ON CONFLICT (scope) DO UPDATE SET acknowledged_at = excluded.acknowledged_at`, timestamp(now))
	return err
}

// RecentEquivalent finds a task created by the same session with the same
// normalized definition since a time, with the operation key that created it.
func (s *Store) RecentEquivalent(ctx context.Context, sessionID string, definition Definition, since time.Time) (Task, string, bool, error) {
	data, err := json.Marshal(definition)
	if err != nil {
		return Task{}, "", false, err
	}
	var id, key string
	err = s.reader.QueryRowContext(ctx, `
		SELECT t.id, r.operation_key FROM task_revisions r JOIN tasks t ON t.id = r.task_id
		WHERE r.author_session = ? AND r.definition = ? AND t.created_at >= ?
		ORDER BY t.created_at DESC LIMIT 1`, sessionID, string(data), timestamp(since)).Scan(&id, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, "", false, nil
	}
	if err != nil {
		return Task{}, "", false, err
	}
	task, err := s.Task(ctx, id)
	return task, key, err == nil, err
}
