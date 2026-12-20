package tasks

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"
)

// unchangedTriggers returns the trigger IDs whose definition a revision keeps.
func unchangedTriggers(before, after Definition) map[string]bool {
	old := make(map[string]Trigger, len(before.Triggers))
	for _, trigger := range before.Triggers {
		old[trigger.ID] = trigger
	}
	kept := map[string]bool{}
	for _, trigger := range after.Triggers {
		if previous, ok := old[trigger.ID]; ok && reflect.DeepEqual(previous, trigger) {
			kept[trigger.ID] = true
		}
	}
	return kept
}

// PreviewRevision validates a definition as the next revision of a task and
// describes what would change. With raw empty it previews the current
// definition, which is useful with a dry run; no token is issued then.
func (s *Service) PreviewRevision(ctx context.Context, taskID string, raw []byte, sessionID string) PreviewResult {
	summary, err := s.opts.Store.TaskSummary(ctx, taskID)
	if err != nil {
		return PreviewResult{Errors: []Issue{{Path: "task_id", Message: notFound(err).Error()}}}
	}
	definition := summary.Definition
	unchanged := len(raw) == 0
	if !unchanged {
		if definition, err = ParseDefinition(raw); err != nil {
			return PreviewResult{Errors: asIssues(err)}
		}
	}
	now := s.now()
	kept := unchangedTriggers(summary.Definition, definition)
	issues, warnings := s.checkTriggers(definition, now, summary.State == "draft", kept)
	issues, warnings = s.checkNotify(ctx, definition, issues, warnings)
	queued, err := s.opts.Store.QueuedRuns(ctx, taskID)
	if err != nil {
		return PreviewResult{Errors: []Issue{{Path: "task_id", Message: err.Error()}}}
	}
	target := &RevisionTarget{TaskID: taskID, Revision: summary.Revision, State: summary.State, AdmittedRuns: summary.AdmittedRuns, QueuedRuns: queued}
	if !slices.Contains(revisable, summary.State) {
		issues = append(issues, Issue{Path: "task_id", Message: fmt.Sprintf("the task is %s and cannot be revised; copy it to a new task instead", summary.State)})
	} else if summary.State != "draft" {
		if err := checkRevisedStop(definition.StopRule(summary.ActivatedAt), summary.AdmittedRuns, now); err != nil {
			issues = append(issues, asIssues(err)...)
		}
	}
	result := PreviewResult{
		OK: len(issues) == 0, Errors: issues, Warnings: warnings, Definition: &definition, Draft: summary.State == "draft",
		RevisionOf: target, Changes: DescribeChanges(summary.Definition, definition),
		Stop: definition.StopRule(summary.ActivatedAt).Describe(),
	}
	if queued > 0 && !unchanged {
		result.Warnings = append(result.Warnings, fmt.Sprintf("%d queued run(s) were admitted under revision %d and will run it unless revise_task sets replace_queued, which cancels them.", queued, summary.Revision))
	}
	if summary.State != "draft" {
		result.NextOccurrence = s.revisedNext(ctx, taskID, definition, kept, now)
	}
	result.Summary = Summarize(definition, result.NextOccurrence, result.Draft)
	if len(definition.Inputs) > 0 {
		result.Inputs = Capture(s.opts.Home, definition.Inputs, now)
		result.GateNow = Evaluate(definition.Condition, result.Inputs)
	}
	if result.OK && sessionID != "" && !unchanged {
		result.PreviewToken = s.storePreview(preview{
			session: sessionID, definition: definition, expires: now.Add(previewTTL), taskID: taskID, revision: summary.Revision,
		}, now)
	}
	return result
}

// revisedNext is the earliest occurrence after a revision: kept triggers keep
// their planned occurrences, and changed ones are planned from now.
func (s *Service) revisedNext(ctx context.Context, taskID string, definition Definition, kept map[string]bool, now time.Time) *time.Time {
	var next *time.Time
	consider := func(at time.Time) {
		if next == nil || at.Before(*next) {
			next = &at
		}
	}
	if views, err := s.opts.Store.Occurrences(ctx, taskID, 100); err == nil {
		for _, view := range views {
			if view.Outcome == "planned" && kept[view.TriggerID] {
				consider(view.DueAt)
			}
		}
	}
	if plan, err := PlanClock(definition, now, s.opts.LateGrace); err == nil {
		for _, occurrence := range plan {
			if !kept[occurrence.TriggerID] {
				consider(occurrence.DueAt)
			}
		}
	}
	return next
}

type ReviseRequest struct {
	TaskID string
	// ExpectedRevision is required with Definition. A preview token carries
	// the revision it was made against.
	ExpectedRevision int
	Definition       []byte
	PreviewToken     string
	ReplaceQueued    bool
	Note             string
	OwnerID          string
	SessionID        string
	OperationKey     string
}

type ReviseResult struct {
	CreateResult
	Changes []string `json:"changes"`
	// PinnedRuns still run the revision they were admitted under.
	PinnedRuns   int  `json:"pinned_runs,omitempty"`
	ReplacedRuns int  `json:"replaced_runs,omitempty"`
	Replayed     bool `json:"replayed,omitempty"`
}

// Revise saves a new revision of a task. See Store.Revise for how it applies
// to scheduled, queued, and running work.
func (s *Service) Revise(ctx context.Context, request ReviseRequest) (ReviseResult, error) {
	now := s.now()
	current, err := s.opts.Store.Task(ctx, request.TaskID)
	if err != nil {
		return ReviseResult{}, notFound(err)
	}
	var definition Definition
	var origin *TemplateUse
	expected := request.ExpectedRevision
	if request.PreviewToken != "" {
		s.mu.Lock()
		entry, ok := s.previews[request.PreviewToken]
		s.mu.Unlock()
		if !ok || entry.session != request.SessionID || now.After(entry.expires) {
			return ReviseResult{}, ErrPreviewExpired
		}
		if entry.taskID != request.TaskID {
			return ReviseResult{}, ErrPreviewTarget
		}
		if expected != 0 && expected != entry.revision {
			return ReviseResult{}, &RevisionConflictError{Current: current.Revision}
		}
		definition, expected, origin = entry.definition, entry.revision, entry.template
	} else {
		if expected < 1 {
			return ReviseResult{}, &ValidationError{Issues: []Issue{{Path: "expected_revision", Message: "is required with a definition: pass the revision from get_task"}}}
		}
		if definition, err = ParseDefinition(request.Definition); err != nil {
			return ReviseResult{}, &ValidationError{Issues: asIssues(err)}
		}
	}
	if current.Revision != expected {
		return ReviseResult{}, &RevisionConflictError{Current: current.Revision}
	}
	kept := unchangedTriggers(current.Definition, definition)
	issues, warnings := s.checkTriggers(definition, now, current.State == "draft", kept)
	if len(issues) > 0 {
		return ReviseResult{}, &ValidationError{Issues: issues}
	}
	outcome, err := s.opts.Store.Revise(ctx, Revision{
		TaskID: request.TaskID, ExpectedRevision: expected, Definition: definition, OwnerID: request.OwnerID,
		SessionID: request.SessionID, OperationKey: request.OperationKey, Note: request.Note, ReplaceQueued: request.ReplaceQueued,
		Template: origin,
	}, now, s.opts.LateGrace, Capture(s.opts.Home, definition.Inputs, now))
	if err != nil {
		var field *FieldError
		if errors.As(err, &field) {
			return ReviseResult{}, &ValidationError{Issues: asIssues(err)}
		}
		return ReviseResult{}, notFound(err)
	}
	s.wake()
	created, err := s.createResult(ctx, request.TaskID, definition, outcome.Task.State == "draft")
	if err != nil {
		return ReviseResult{}, err
	}
	created.Warnings = append(created.Warnings, warnings...)
	result := ReviseResult{CreateResult: created, PinnedRuns: outcome.Pinned, ReplacedRuns: outcome.Replaced, Replayed: outcome.Replayed}
	result.Changes = DescribeChanges(current.Definition, definition)
	if outcome.Replayed {
		result.Changes = []string{"this revision was already saved by the same request"}
	}
	return result, nil
}

// Revisions returns a task's revision history, newest first.
func (s *Service) Revisions(ctx context.Context, id string) ([]RevisionView, error) {
	views, err := s.opts.Store.Revisions(ctx, id)
	return views, notFound(err)
}

// DryRun evaluates a definition as if triggerID fired now. It never calls a
// service or writes to the store.
func (s *Service) DryRun(definition Definition, triggerID string) (DryRunResult, error) {
	if triggerID != "" && !slices.ContainsFunc(definition.Triggers, func(t Trigger) bool { return t.ID == triggerID }) {
		return DryRunResult{}, &ValidationError{Issues: []Issue{{Path: "trigger_id", Message: "is not one of the task's triggers"}}}
	}
	return DryRun(s.opts.Home, s.opts.Allow, definition, triggerID, s.now), nil
}

// TaskDryRun dry-runs a saved task's current revision.
func (s *Service) TaskDryRun(ctx context.Context, id, triggerID string) (DryRunResult, error) {
	task, err := s.opts.Store.Task(ctx, id)
	if err != nil {
		return DryRunResult{}, notFound(err)
	}
	return s.DryRun(task.Definition, triggerID)
}
