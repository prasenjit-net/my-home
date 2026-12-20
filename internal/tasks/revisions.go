package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// RevisionConflictError reports that a task changed since the caller read it.
type RevisionConflictError struct{ Current int }

func (e *RevisionConflictError) Error() string {
	return fmt.Sprintf("the task is now at revision %d; read it again and reapply the change", e.Current)
}

// revisable lists the task states a revision may change. Completed and
// cancelled tasks are terminal: copy them instead.
var revisable = []string{"draft", "active", "paused", "blocked", "draining"}

type Revision struct {
	TaskID           string
	ExpectedRevision int
	Definition       Definition
	OwnerID          string
	SessionID        string
	OperationKey     string
	Note             string
	// ReplaceQueued cancels admitted runs that have not started, instead of
	// letting them run the revision they were admitted under.
	ReplaceQueued bool
	// Template records the template the definition was instantiated from.
	Template *TemplateUse
}

type RevisionOutcome struct {
	Task Task
	// Pinned counts queued runs that will still execute an earlier revision.
	Pinned int
	// Replaced counts queued runs cancelled by ReplaceQueued.
	Replaced int
	// Replayed is set when the same operation already produced this revision.
	Replayed bool
}

// Revise saves a new revision of a task. It applies to future occurrences:
//   - planned occurrences of unchanged triggers move to the new revision and
//     keep their schedule;
//   - planned occurrences of changed or removed triggers are withdrawn, and
//     changed or added clock triggers are planned from now;
//   - admitted runs keep the revision they were admitted under unless
//     ReplaceQueued is set.
//
// The run limit counts runs admitted under every revision, so a limit must be
// above the number already admitted.
func (s *Store) Revise(ctx context.Context, request Revision, now time.Time, grace time.Duration, snapshot Snapshot) (RevisionOutcome, error) {
	if now.IsZero() || strings.TrimSpace(request.SessionID) == "" || strings.TrimSpace(request.OperationKey) == "" {
		return RevisionOutcome{}, errors.New("a revision requires time and authoring provenance")
	}
	if request.Definition.Execution.Overlap == "" {
		request.Definition.Execution.Overlap = "single"
	}
	if err := request.Definition.Validate(); err != nil {
		return RevisionOutcome{}, err
	}
	data, err := json.Marshal(request.Definition)
	if err != nil {
		return RevisionOutcome{}, err
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return RevisionOutcome{}, err
	}
	defer tx.Rollback()

	var replayTask, replayDefinition string
	err = tx.QueryRowContext(ctx, `SELECT task_id, definition FROM task_revisions WHERE author_session = ? AND operation_key = ?`,
		request.SessionID, request.OperationKey).Scan(&replayTask, &replayDefinition)
	if err == nil {
		if replayTask != request.TaskID || replayDefinition != string(data) {
			return RevisionOutcome{}, ErrOperationConflict
		}
		task, err := getTask(ctx, tx, request.TaskID)
		return RevisionOutcome{Task: task, Replayed: true}, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return RevisionOutcome{}, err
	}

	current, err := getTask(ctx, tx, request.TaskID)
	if err != nil {
		return RevisionOutcome{}, err
	}
	if current.Revision != request.ExpectedRevision {
		return RevisionOutcome{}, &RevisionConflictError{Current: current.Revision}
	}
	if !slices.Contains(revisable, current.State) {
		return RevisionOutcome{}, ErrTaskState
	}
	var activated sql.NullString
	var admitted int
	if err := tx.QueryRowContext(ctx, `
		SELECT activated_at, (SELECT COUNT(*) FROM occurrences WHERE task_id = tasks.id AND outcome = 'admitted')
		FROM tasks WHERE id = ?`, request.TaskID).Scan(&activated, &admitted); err != nil {
		return RevisionOutcome{}, err
	}
	activatedAt := parseNullable(activated)
	rule := request.Definition.StopRule(activatedAt)
	if current.State != "draft" {
		if err := checkRevisedStop(rule, admitted, now); err != nil {
			return RevisionOutcome{}, err
		}
	}

	next := current.Revision + 1
	templateID, templateVersion, templateParameters, err := request.Template.columns()
	if err != nil {
		return RevisionOutcome{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_revisions (task_id, revision, definition, author_session, operation_key, created_at, author_owner, note,
			template_id, template_version, template_parameters)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, request.TaskID, next, string(data), request.SessionID, request.OperationKey,
		timestamp(now), request.OwnerID, strings.TrimSpace(request.Note), templateID, templateVersion, templateParameters); err != nil {
		return RevisionOutcome{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET current_revision = ?, cutoff_at = ? WHERE id = ?`,
		next, nullableTimestamp(rule.Until), request.TaskID); err != nil {
		return RevisionOutcome{}, err
	}

	outcome := RevisionOutcome{}
	if current.State != "draft" {
		if outcome, err = reschedule(ctx, tx, request, current.Definition, next, now, grace, snapshot); err != nil {
			return RevisionOutcome{}, err
		}
	}
	if outcome.Task, err = getTask(ctx, tx, request.TaskID); err != nil {
		return RevisionOutcome{}, err
	}
	return outcome, tx.Commit()
}

func checkRevisedStop(rule StopRule, admitted int, now time.Time) error {
	if rule.MaxRuns != nil && admitted >= *rule.MaxRuns {
		path := "stop.max_runs"
		if rule.Once {
			path = "stop.once"
		}
		return &FieldError{Path: path, Message: fmt.Sprintf("the task has already admitted %d run(s); set a limit above that, or copy the task to start a new count", admitted)}
	}
	if rule.Until != nil && !rule.Until.After(now) {
		return &FieldError{Path: "stop", Message: "the cutoff has already passed"}
	}
	return nil
}

// reschedule applies a revision to a scheduled task's future occurrences.
func reschedule(ctx context.Context, tx *sql.Tx, request Revision, previous Definition, revision int, now time.Time, grace time.Duration, snapshot Snapshot) (RevisionOutcome, error) {
	var outcome RevisionOutcome
	old := make(map[string]Trigger, len(previous.Triggers))
	for _, trigger := range previous.Triggers {
		old[trigger.ID] = trigger
	}
	kept := map[string]bool{}
	for _, trigger := range request.Definition.Triggers {
		if before, ok := old[trigger.ID]; ok && reflect.DeepEqual(before, trigger) {
			kept[trigger.ID] = true
		}
	}

	rows, err := tx.QueryContext(ctx, `SELECT id, trigger_id FROM occurrences WHERE task_id = ? AND outcome = 'planned'`, request.TaskID)
	if err != nil {
		return outcome, err
	}
	var move, withdraw []int64
	for rows.Next() {
		var id int64
		var trigger string
		if err := rows.Scan(&id, &trigger); err != nil {
			rows.Close()
			return outcome, err
		}
		if kept[trigger] {
			move = append(move, id)
		} else {
			withdraw = append(withdraw, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return outcome, err
	}
	for _, id := range move {
		if _, err := tx.ExecContext(ctx, `UPDATE occurrences SET revision = ? WHERE id = ?`, revision, id); err != nil {
			return outcome, err
		}
	}
	// A planned occurrence is a schedule entry, not a decision: withdrawing
	// one leaves nothing to explain in the timeline.
	for _, id := range withdraw {
		if _, err := tx.ExecContext(ctx, `DELETE FROM occurrences WHERE id = ?`, id); err != nil {
			return outcome, err
		}
	}

	runState := `SELECT COUNT(*) FROM runs r JOIN occurrences o ON o.id = r.occurrence_id
		WHERE o.task_id = ? AND o.revision < ? AND r.state = 'queued'`
	if request.ReplaceQueued {
		result, err := tx.ExecContext(ctx, `
			UPDATE runs SET state = 'cancelled', outcome = 'superseded by revision '||?, completed_at = ?
			WHERE state = 'queued' AND occurrence_id IN (SELECT id FROM occurrences WHERE task_id = ? AND revision < ?)`,
			revision, timestamp(now), request.TaskID, revision)
		if err != nil {
			return outcome, err
		}
		replaced, _ := result.RowsAffected()
		outcome.Replaced = int(replaced)
	} else if err := tx.QueryRowContext(ctx, runState, request.TaskID, revision).Scan(&outcome.Pinned); err != nil {
		return outcome, err
	}

	plan, err := PlanClock(request.Definition, now, grace)
	if err != nil {
		return outcome, err
	}
	var immediate []int64
	for _, occurrence := range plan {
		if kept[occurrence.TriggerID] {
			continue
		}
		result, err := tx.ExecContext(ctx, `
			INSERT INTO occurrences (task_id, revision, trigger_id, occurrence_key, due_at, expires_at, outcome)
			VALUES (?, ?, ?, ?, ?, ?, 'planned') ON CONFLICT (task_id, trigger_id, occurrence_key) DO NOTHING`,
			request.TaskID, revision, occurrence.TriggerID, occurrence.Key(), timestamp(occurrence.DueAt), nullableTimestamp(occurrence.ExpiresAt))
		if err != nil {
			return outcome, err
		}
		if inserted, _ := result.RowsAffected(); inserted == 1 && occurrence.ExpiresAt == nil {
			id, err := result.LastInsertId()
			if err != nil {
				return outcome, err
			}
			immediate = append(immediate, id)
		}
	}

	// A revision is the fix for a blocked task, and can reopen a draining one
	// whose limit it raised. settleTask then applies the new stop policy.
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET state = 'active', state_reason = '', state_changed_at = ? WHERE id = ? AND state IN ('blocked', 'draining')`,
		timestamp(now), request.TaskID); err != nil {
		return outcome, err
	}
	var state string
	var cutoff sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT state, cutoff_at FROM tasks WHERE id = ?`, request.TaskID).Scan(&state, &cutoff); err != nil {
		return outcome, err
	}
	// A kept recurring trigger has nothing planned when the old stop policy
	// ended admission. Continue its cadence from its last occurrence.
	for _, trigger := range request.Definition.Triggers {
		if !kept[trigger.ID] || (trigger.Type != "interval" && trigger.Type != "calendar") {
			continue
		}
		var hasPlanned bool
		var last sql.NullString
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM occurrences WHERE task_id = ?1 AND trigger_id = ?2 AND outcome = 'planned'),
				(SELECT MAX(due_at) FROM occurrences WHERE task_id = ?1 AND trigger_id = ?2)`,
			request.TaskID, trigger.ID).Scan(&hasPlanned, &last); err != nil {
			return outcome, err
		}
		if !hasPlanned && last.Valid {
			if err := planNext(ctx, tx, request.TaskID, trigger, last.String, cutoff, now, grace); err != nil {
				return outcome, err
			}
		}
	}
	if state == "active" {
		for _, id := range immediate {
			if _, err := decide(ctx, tx, id, now, grace, snapshot); err != nil {
				return outcome, err
			}
		}
	}
	return outcome, settleTask(ctx, tx, request.TaskID, request.Definition, now, "")
}

// RevisionView is one entry in a task's revision history.
type RevisionView struct {
	Revision   int        `json:"revision"`
	CreatedAt  *time.Time `json:"created_at,omitempty"`
	Note       string     `json:"note,omitempty"`
	Changes    []string   `json:"changes"`
	Definition Definition `json:"definition"`
	Runs       int        `json:"admitted_runs"`
	OwnerID    string     `json:"-"`
	// Template is the template the revision was instantiated from.
	Template *TemplateUse `json:"template,omitempty"`
}

// Revisions lists a task's revisions, newest first, with what changed from
// the revision before and how many runs each admitted.
func (s *Store) Revisions(ctx context.Context, taskID string) ([]RevisionView, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT r.revision, r.created_at, r.note, r.definition, COALESCE(r.author_owner, ''),
			(SELECT COUNT(*) FROM occurrences o WHERE o.task_id = r.task_id AND o.revision = r.revision AND o.outcome = 'admitted'),
			r.template_id, r.template_version, r.template_parameters
		FROM task_revisions r WHERE r.task_id = ? ORDER BY r.revision`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var views []RevisionView
	for rows.Next() {
		var view RevisionView
		var created, templateID, templateParameters sql.NullString
		var templateVersion sql.NullInt64
		var definition string
		if err := rows.Scan(&view.Revision, &created, &view.Note, &definition, &view.OwnerID, &view.Runs,
			&templateID, &templateVersion, &templateParameters); err != nil {
			return nil, err
		}
		view.Template = scanTemplateUse(templateID, templateParameters, templateVersion)
		view.CreatedAt = parseNullable(created)
		if err := json.Unmarshal([]byte(definition), &view.Definition); err != nil {
			return nil, err
		}
		if len(views) == 0 {
			view.Changes = []string{"created"}
		} else {
			view.Changes = DescribeChanges(views[len(views)-1].Definition, view.Definition)
		}
		views = append(views, view)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(views) == 0 {
		return nil, sql.ErrNoRows
	}
	slices.Reverse(views)
	return views, nil
}

// DescribeChanges lists, for people, what differs between two definitions.
func DescribeChanges(before, after Definition) []string {
	var changes []string
	if before.Name != after.Name {
		changes = append(changes, fmt.Sprintf("renamed to %q", after.Name))
	}
	if before.Description != after.Description {
		changes = append(changes, "description changed")
	}
	old := map[string]Trigger{}
	for _, trigger := range before.Triggers {
		old[trigger.ID] = trigger
	}
	seen := map[string]bool{}
	for _, trigger := range after.Triggers {
		seen[trigger.ID] = true
		previous, ok := old[trigger.ID]
		switch {
		case !ok:
			changes = append(changes, "added trigger "+trigger.ID+": "+DescribeTrigger(trigger))
		case !reflect.DeepEqual(previous, trigger):
			changes = append(changes, "trigger "+trigger.ID+" now "+DescribeTrigger(trigger))
		}
	}
	for _, trigger := range before.Triggers {
		if !seen[trigger.ID] {
			changes = append(changes, "removed trigger "+trigger.ID)
		}
	}
	if !reflect.DeepEqual(before.Inputs, after.Inputs) {
		changes = append(changes, "inputs changed")
	}
	if !reflect.DeepEqual(before.Condition, after.Condition) {
		switch {
		case after.Condition == nil:
			changes = append(changes, "task gate removed")
		default:
			changes = append(changes, "task gate now "+describeCondition(*after.Condition))
		}
	}
	if !reflect.DeepEqual(before.Actions, after.Actions) {
		changes = append(changes, "actions now "+describeSteps(after.Actions))
	}
	if beforeStop, afterStop := before.StopRule(nil).Describe(), after.StopRule(nil).Describe(); beforeStop != afterStop {
		changes = append(changes, "stop rule now "+afterStop)
	}
	if !reflect.DeepEqual(before.Execution, after.Execution) {
		changes = append(changes, "execution now "+after.Execution.Overlap)
	}
	if len(changes) == 0 {
		changes = []string{"no changes"}
	}
	return changes
}

// QueuedRuns counts a task's admitted runs that have not started.
func (s *Store) QueuedRuns(ctx context.Context, taskID string) (int, error) {
	var queued int
	err := s.reader.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM runs r JOIN occurrences o ON o.id = r.occurrence_id WHERE o.task_id = ? AND r.state = 'queued'`,
		taskID).Scan(&queued)
	return queued, err
}
