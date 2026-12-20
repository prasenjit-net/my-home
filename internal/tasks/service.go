package tasks

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	previewTTL      = 15 * time.Minute
	maxPreviews     = 256
	duplicateWindow = 10 * time.Minute
)

var (
	ErrNotFound       = errors.New("task not found")
	ErrPreviewExpired = errors.New("the preview token is unknown or expired; preview the task again")
	ErrPreviewTarget  = errors.New("the preview token was made for a different operation; use it with the tool that matches its preview")
)

// HomeEntity is one entity in the state cache.
type HomeEntity struct {
	ID string
	EntityState
}

// EntityLister is implemented by Home adapters that can enumerate the cache.
type EntityLister interface {
	Entities() []HomeEntity
}

// ServiceLister is implemented by Home adapters that can list the services
// Home Assistant offers, by domain.
type ServiceLister interface {
	Services(ctx context.Context) (map[string][]string, error)
}

type ServiceOptions struct {
	Store     *Store
	Runtime   *Runtime
	Home      Home
	Allow     Allowlist
	Now       func() time.Time
	LateGrace time.Duration
	// SyncWait bounds how long creation of an immediate gated task waits for
	// the state cache to sync.
	SyncWait time.Duration
}

// Service is the task API used by agent tools and HTTP routes.
type Service struct {
	opts ServiceOptions

	mu       sync.Mutex
	previews map[string]preview
}

type preview struct {
	session    string
	definition Definition
	draft      bool
	expires    time.Time
	// taskID and revision are set for a preview of a revision.
	taskID   string
	revision int
	// template records the template a definition was instantiated from.
	template *TemplateUse
}

func NewService(opts ServiceOptions) (*Service, error) {
	if opts.Store == nil || opts.Home == nil {
		return nil, errors.New("task service requires a store and a Home Assistant adapter")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.LateGrace <= 0 {
		opts.LateGrace = DefaultLateGrace
	}
	if opts.SyncWait <= 0 {
		opts.SyncWait = 3 * time.Second
	}
	return &Service{opts: opts, previews: make(map[string]preview)}, nil
}

func (s *Service) now() time.Time { return s.opts.Now().UTC() }

func (s *Service) HomeSynced() bool { return s.opts.Home.Synced() }

// Issue is a field-level validation error.
type Issue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ValidationError carries every issue found in a definition.
type ValidationError struct{ Issues []Issue }

func (e *ValidationError) Error() string {
	parts := make([]string, 0, len(e.Issues))
	for _, issue := range e.Issues {
		parts = append(parts, issue.Path+": "+issue.Message)
	}
	return "invalid task: " + strings.Join(parts, "; ")
}

type PreviewResult struct {
	OK             bool        `json:"ok"`
	Errors         []Issue     `json:"errors,omitempty"`
	Warnings       []string    `json:"warnings,omitempty"`
	Summary        string      `json:"summary,omitempty"`
	Definition     *Definition `json:"definition,omitempty"`
	NextOccurrence *time.Time  `json:"next_occurrence,omitempty"`
	Stop           string      `json:"stop,omitempty"`
	Draft          bool        `json:"draft,omitempty"`
	GateNow        Truth       `json:"gate_now,omitempty"`
	Inputs         Snapshot    `json:"inputs_now,omitempty"`
	PreviewToken   string      `json:"preview_token,omitempty"`
	// RevisionOf and Changes describe a preview of a revision.
	RevisionOf *RevisionTarget `json:"revision_of,omitempty"`
	Changes    []string        `json:"changes,omitempty"`
	DryRun     *DryRunResult   `json:"dry_run,omitempty"`
	// Template names the template and values the definition came from.
	Template *TemplateUse `json:"template,omitempty"`
}

// RevisionTarget identifies the task revision a revision preview replaces.
type RevisionTarget struct {
	TaskID       string `json:"task_id"`
	Revision     int    `json:"revision"`
	State        string `json:"state"`
	AdmittedRuns int    `json:"admitted_runs"`
	QueuedRuns   int    `json:"queued_runs"`
}

// check validates a parsed definition against the allowlist and the current
// Home Assistant cache, returning errors and warnings.
func (s *Service) check(definition Definition, now time.Time, draft bool) ([]Issue, []string) {
	return s.checkTriggers(definition, now, draft, nil)
}

// checkTriggers is check with unchanged triggers exempt from timing checks: a
// revision may keep a timed trigger that already fired.
func (s *Service) checkTriggers(definition Definition, now time.Time, draft bool, unchanged map[string]bool) ([]Issue, []string) {
	var issues []Issue
	var warnings []string
	if err := s.opts.Allow.CheckDefinition(definition); err != nil {
		issues = append(issues, Issue{Path: "actions", Message: err.Error()})
	}
	if notice := definition.OnProblem; notice != nil && !s.opts.Allow.NotificationAllowed(notice.Service) {
		issues = append(issues, Issue{Path: "on_problem.service", Message: notice.Service + " is not in tasks.allowed_notifications; allowed: " + strings.Join(s.opts.Allow.Notifications, ", ")})
	}
	synced := s.opts.Home.Synced()
	var walk func(string, []Step)
	walk = func(path string, steps []Step) {
		for i, step := range steps {
			field := fmt.Sprintf("%s[%d]", path, i)
			for j, target := range step.Targets {
				if _, ok := s.opts.Home.Entity(target); synced && !ok {
					issues = append(issues, Issue{Path: fmt.Sprintf("%s.targets[%d]", field, j), Message: target + " was not found in Home Assistant"})
				}
			}
			if step.Type == "ha_service" && len(step.Parameters) > 0 && synced {
				if _, err := serviceData(s.opts.Home, step); err != nil {
					issues = append(issues, Issue{Path: field + ".parameters", Message: err.Error()})
				}
			}
			walk(field+".then", step.Then)
			walk(field+".else", step.Else)
			for k, choice := range step.Choices {
				walk(fmt.Sprintf("%s.choices[%d].sequence", field, k), choice.Sequence)
			}
			walk(field+".default", step.Default)
			walk(field+".sequence", step.Sequence)
		}
	}
	walk("actions", definition.Actions)
	if !synced {
		warnings = append(warnings, "Home Assistant state is not synced, so targets and inputs could not be checked.")
	}
	for i, input := range definition.Inputs {
		if _, ok := s.opts.Home.Entity(input.EntityID); synced && !ok {
			warnings = append(warnings, fmt.Sprintf("inputs[%d]: %s was not found; conditions that need it will be indeterminate.", i, input.EntityID))
		}
	}
	for i, trigger := range definition.Triggers {
		if trigger.Type != "timed_once" || trigger.At == nil || draft || unchanged[trigger.ID] {
			continue
		}
		grace := s.opts.LateGrace
		if trigger.LateGrace != nil {
			grace, _ = time.ParseDuration(*trigger.LateGrace)
		}
		switch {
		case now.After(trigger.At.Add(grace)):
			issues = append(issues, Issue{Path: fmt.Sprintf("triggers[%d].at", i), Message: "is already past its late grace window and would be missed"})
		case now.After(*trigger.At):
			warnings = append(warnings, fmt.Sprintf("triggers[%d].at is in the past; it will run late, within its grace window.", i))
		}
	}
	if rule := definition.StopRule(nil); definition.Condition != nil && rule.MaxRuns != nil && !rule.Once {
		warnings = append(warnings, fmt.Sprintf("Only occurrences that pass the task gate count toward the limit of %d runs. Move the check into a step condition if every trigger should count.", *rule.MaxRuns))
	}
	for _, trigger := range definition.Triggers {
		if trigger.Type == "ha_state_changed" && trigger.Cooldown == "" && len(trigger.From) == 0 && len(trigger.To) == 0 {
			warnings = append(warnings, fmt.Sprintf("Trigger %s fires on every state change of %s. Add from, to, or a cooldown if only some transitions should count.", trigger.ID, trigger.EntityID))
		}
	}
	if waits(definition.Actions) && !definition.Finite() && definition.Execution.Overlap != "queued" {
		warnings = append(warnings, "A run that is waiting still counts as in progress, so with single overlap its triggers are suppressed until it finishes. Use queued execution if each trigger should get its own run.")
	}
	if definition.Condition != nil {
		warnings = append(warnings, "The top-level condition is a task gate: an occurrence where it is false or indeterminate is suppressed, does not count as a run, and with a once policy the task waits for its next trigger or completes if none remain. Use a step condition instead if every trigger should count.")
	}
	return issues, warnings
}

func asIssues(err error) []Issue {
	var field *FieldError
	if errors.As(err, &field) {
		return []Issue{{Path: field.Path, Message: field.Message}}
	}
	return []Issue{{Path: "definition", Message: err.Error()}}
}

// Preview validates a definition without saving it, and returns a token that
// create can use for exactly this definition within the session.
func (s *Service) Preview(ctx context.Context, raw []byte, sessionID string, draft bool) PreviewResult {
	definition, err := ParseDefinition(raw)
	if err != nil {
		return PreviewResult{Errors: asIssues(err)}
	}
	now := s.now()
	issues, warnings := s.check(definition, now, draft)
	issues, warnings = s.checkNotify(ctx, definition, issues, warnings)
	result := PreviewResult{
		OK: len(issues) == 0, Errors: issues, Warnings: warnings, Definition: &definition, Draft: draft,
	}
	if draft {
		result.Stop = definition.StopRule(nil).Describe()
	} else {
		result.Stop = definition.StopRule(&now).Describe()
		if plan, err := PlanClock(definition, now, s.opts.LateGrace); err == nil && len(plan) > 0 {
			result.NextOccurrence = &plan[0].DueAt
		}
	}
	result.Summary = Summarize(definition, result.NextOccurrence, draft)
	if len(definition.Inputs) > 0 {
		result.Inputs = Capture(s.opts.Home, definition.Inputs, now)
		result.GateNow = Evaluate(definition.Condition, result.Inputs)
	}
	if result.OK && sessionID != "" {
		result.PreviewToken = s.savePreview(sessionID, definition, draft, now)
	}
	return result
}

func (s *Service) savePreview(sessionID string, definition Definition, draft bool, now time.Time) string {
	return s.storePreview(preview{session: sessionID, definition: definition, draft: draft, expires: now.Add(previewTTL)}, now)
}

func (s *Service) storePreview(entry preview, now time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, entry := range s.previews {
		if now.After(entry.expires) {
			delete(s.previews, token)
		}
	}
	if len(s.previews) >= maxPreviews {
		var oldest string
		for token, entry := range s.previews {
			if oldest == "" || entry.expires.Before(s.previews[oldest].expires) {
				oldest = token
			}
		}
		delete(s.previews, oldest)
	}
	token := "pv_" + strings.ToLower(rand.Text())
	s.previews[token] = entry
	return token
}

type CreateRequest struct {
	Definition       []byte
	PreviewToken     string
	Draft            bool
	ConfirmDuplicate bool
	OwnerID          string
	SessionID        string
	OperationKey     string
	// CopyOf names the task this one copies, for provenance.
	CopyOf string
}

type CreateResult struct {
	Task           TaskSummary `json:"task"`
	Summary        string      `json:"summary"`
	Stop           string      `json:"stop"`
	Warnings       []string    `json:"warnings,omitempty"`
	Duplicate      bool        `json:"possible_duplicate,omitempty"`
	Immediate      string      `json:"immediate_outcome,omitempty"`
	MonitoringPath string      `json:"monitoring_path"`
}

func (s *Service) Create(ctx context.Context, request CreateRequest) (CreateResult, error) {
	now := s.now()
	var definition Definition
	var origin *TemplateUse
	draft := request.Draft
	if request.PreviewToken != "" {
		s.mu.Lock()
		entry, ok := s.previews[request.PreviewToken]
		s.mu.Unlock()
		if !ok || entry.session != request.SessionID || now.After(entry.expires) {
			return CreateResult{}, ErrPreviewExpired
		}
		if entry.taskID != "" {
			return CreateResult{}, ErrPreviewTarget
		}
		definition, draft, origin = entry.definition, entry.draft || request.Draft, entry.template
	} else {
		var err error
		if definition, err = ParseDefinition(request.Definition); err != nil {
			return CreateResult{}, &ValidationError{Issues: asIssues(err)}
		}
	}
	issues, warnings := s.check(definition, now, draft)
	if len(issues) > 0 {
		return CreateResult{}, &ValidationError{Issues: issues}
	}
	if request.CopyOf != "" {
		if _, err := s.opts.Store.Task(ctx, request.CopyOf); err != nil {
			return CreateResult{}, notFound(err)
		}
	}

	if !request.ConfirmDuplicate {
		existing, key, found, err := s.opts.Store.RecentEquivalent(ctx, request.SessionID, definition, now.Add(-duplicateWindow))
		if err != nil {
			return CreateResult{}, err
		}
		if found && key != request.OperationKey {
			result, err := s.createResult(ctx, existing.ID, definition, draft)
			if err != nil {
				return CreateResult{}, err
			}
			result.Duplicate = true
			result.Warnings = append(result.Warnings, "This session created an identical task a few minutes ago, so no new task was created. Ask the user before creating a deliberate second copy with confirm_duplicate.")
			return result, nil
		}
	}

	hasImmediate := slices.ContainsFunc(definition.Triggers, func(t Trigger) bool { return t.Type == "immediate" })
	if hasImmediate && !draft && definition.Condition != nil && !s.opts.Home.Synced() {
		s.waitSynced(ctx)
		now = s.now()
	}
	snapshot := Capture(s.opts.Home, definition.Inputs, now)
	task, err := s.opts.Store.Create(ctx, Creation{
		Definition: definition, OwnerID: request.OwnerID, SessionID: request.SessionID,
		OperationKey: request.OperationKey, Draft: draft, CopyOf: request.CopyOf, Template: origin,
	}, now, s.opts.LateGrace, snapshot)
	if err != nil {
		var field *FieldError
		if errors.As(err, &field) {
			return CreateResult{}, &ValidationError{Issues: asIssues(err)}
		}
		return CreateResult{}, err
	}
	s.wake()
	result, err := s.createResult(ctx, task.ID, definition, draft)
	if err != nil {
		return CreateResult{}, err
	}
	result.Warnings = append(result.Warnings, warnings...)
	return result, nil
}

func (s *Service) waitSynced(ctx context.Context) {
	deadline := time.Now().Add(s.opts.SyncWait)
	for !s.opts.Home.Synced() && time.Now().Before(deadline) && ctx.Err() == nil {
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *Service) wake() {
	if s.opts.Runtime != nil {
		s.opts.Runtime.Wake()
	}
}

func (s *Service) createResult(ctx context.Context, id string, definition Definition, draft bool) (CreateResult, error) {
	summary, err := s.opts.Store.TaskSummary(ctx, id)
	if err != nil {
		return CreateResult{}, err
	}
	result := CreateResult{
		Task: summary, Summary: Summarize(definition, summary.NextDue, draft || summary.State == "draft"),
		Stop: definition.StopRule(summary.ActivatedAt).Describe(), MonitoringPath: "/tasks/" + id,
	}
	occurrences, err := s.opts.Store.Occurrences(ctx, id, 20)
	if err != nil {
		return CreateResult{}, err
	}
	for _, occurrence := range occurrences {
		for _, trigger := range definition.Triggers {
			if trigger.ID != occurrence.TriggerID || trigger.Type != "immediate" {
				continue
			}
			switch {
			case occurrence.RunState != "":
				result.Immediate = "run " + occurrence.RunState
			case occurrence.Outcome == "gate_false":
				result.Immediate = "suppressed: the task gate was false"
			case occurrence.Outcome == "gate_indeterminate":
				result.Immediate = "suppressed: the task gate could not be evaluated"
			default:
				result.Immediate = occurrence.Outcome
			}
		}
	}
	return result, nil
}

// Activate starts a draft. Relative times and durations anchor now.
func (s *Service) Activate(ctx context.Context, id string) (CreateResult, error) {
	task, err := s.opts.Store.Task(ctx, id)
	if err != nil {
		return CreateResult{}, notFound(err)
	}
	now := s.now()
	if issues, _ := s.check(task.Definition, now, false); len(issues) > 0 {
		return CreateResult{}, &ValidationError{Issues: issues}
	}
	if _, err := s.opts.Store.Activate(ctx, id, now, s.opts.LateGrace, Capture(s.opts.Home, task.Definition.Inputs, now)); err != nil {
		return CreateResult{}, err
	}
	s.wake()
	return s.createResult(ctx, id, task.Definition, false)
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Service) List(ctx context.Context, filter TaskFilter) ([]TaskSummary, bool, error) {
	return s.opts.Store.ListTasks(ctx, filter)
}

type TaskDetail struct {
	TaskSummary
	Definition  Definition       `json:"definition"`
	Stop        string           `json:"stop"`
	Summary     string           `json:"summary"`
	Occurrences []OccurrenceView `json:"occurrences"`
	// Template is the template the current revision was instantiated from.
	Template *TemplateUse `json:"template,omitempty"`
	// Notifications are the task's recent problem notifications.
	Notifications []Notice `json:"notifications"`
}

func (s *Service) Get(ctx context.Context, id string, occurrences int) (TaskDetail, error) {
	summary, err := s.opts.Store.TaskSummary(ctx, id)
	if err != nil {
		return TaskDetail{}, notFound(err)
	}
	views, err := s.opts.Store.Occurrences(ctx, id, occurrences)
	if err != nil {
		return TaskDetail{}, err
	}
	origin, err := s.opts.Store.RevisionTemplate(ctx, id, summary.Revision)
	if err != nil {
		return TaskDetail{}, err
	}
	notices, err := s.opts.Store.Notices(ctx, id, 20)
	if err != nil {
		return TaskDetail{}, err
	}
	return TaskDetail{
		TaskSummary: summary, Definition: summary.Definition, Stop: summary.Definition.StopRule(summary.ActivatedAt).Describe(),
		Summary: Summarize(summary.Definition, summary.NextDue, summary.State == "draft"), Occurrences: views,
		Template: origin, Notifications: notices,
	}, nil
}

func (s *Service) Run(ctx context.Context, id string) (RunDetail, error) {
	detail, err := s.opts.Store.RunDetail(ctx, id)
	return detail, notFound(err)
}

func (s *Service) Pause(ctx context.Context, id string) error {
	if _, err := s.opts.Store.Task(ctx, id); err != nil {
		return notFound(err)
	}
	return s.opts.Store.Pause(ctx, id, s.now())
}

// Resume reactivates a paused task, or a blocked one whose definition passes
// validation again.
func (s *Service) Resume(ctx context.Context, id string) error {
	task, err := s.opts.Store.Task(ctx, id)
	if err != nil {
		return notFound(err)
	}
	if task.State == "blocked" {
		if issues, _ := s.check(task.Definition, s.now(), true); len(issues) > 0 {
			return &ValidationError{Issues: issues}
		}
	}
	if err := s.opts.Store.Resume(ctx, id, s.now()); err != nil {
		return err
	}
	s.wake()
	return nil
}

func (s *Service) Cancel(ctx context.Context, id string) error {
	if _, err := s.opts.Store.Task(ctx, id); err != nil {
		return notFound(err)
	}
	return s.opts.Store.Cancel(ctx, id, s.now())
}

func (s *Service) Problems(ctx context.Context) (ProblemCount, error) {
	return s.opts.Store.Problems(ctx)
}

func (s *Service) AcknowledgeProblems(ctx context.Context) error {
	return s.opts.Store.AcknowledgeProblems(ctx, s.now())
}

// EntityMatch describes an entity for authoring: what it is, what tasks may
// do with it, and the parameter limits it reports.
type EntityMatch struct {
	EntityID string         `json:"entity_id"`
	Name     string         `json:"name,omitempty"`
	State    string         `json:"state"`
	Actions  []string       `json:"actions,omitempty"`
	Details  map[string]any `json:"details,omitempty"`
}

var entityDetails = []string{"unit_of_measurement", "device_class", "min_temp", "max_temp", "target_temp_step", "temperature_unit", "supported_color_modes", "hvac_modes"}

// FindEntities searches the state cache by entity ID or friendly name. Every
// word of the query must match.
func (s *Service) FindEntities(query, domain string, limit int) ([]EntityMatch, bool, error) {
	lister, ok := s.opts.Home.(EntityLister)
	if !ok {
		return nil, false, errors.New("entity search is unavailable")
	}
	if !s.opts.Home.Synced() {
		return nil, false, errors.New("Home Assistant state is not synced yet; try again shortly")
	}
	if limit < 1 || limit > 25 {
		limit = 10
	}
	words := strings.Fields(strings.ToLower(query))
	var matches []EntityMatch
	truncated := false
	entities := lister.Entities()
	slices.SortFunc(entities, func(a, b HomeEntity) int { return strings.Compare(a.ID, b.ID) })
	for _, entity := range entities {
		name, _ := entity.Attributes["friendly_name"].(string)
		if domain != "" && !strings.HasPrefix(entity.ID, domain+".") {
			continue
		}
		haystack := strings.ToLower(entity.ID + " " + strings.ReplaceAll(entity.ID, "_", " ") + " " + name)
		if !allWords(haystack, words) {
			continue
		}
		if len(matches) == limit {
			truncated = true
			break
		}
		match := EntityMatch{EntityID: entity.ID, Name: name, State: entity.State}
		for _, action := range s.opts.Allow.Actions {
			if strings.HasPrefix(action, strings.SplitN(entity.ID, ".", 2)[0]+".") && s.opts.Allow.Check(action, []string{entity.ID}) == nil {
				match.Actions = append(match.Actions, action)
			}
		}
		for _, key := range entityDetails {
			if value, ok := entity.Attributes[key]; ok {
				if match.Details == nil {
					match.Details = map[string]any{}
				}
				match.Details[key] = value
			}
		}
		matches = append(matches, match)
	}
	return matches, truncated, nil
}

func allWords(haystack string, words []string) bool {
	for _, word := range words {
		if !strings.Contains(haystack, word) {
			return false
		}
	}
	return true
}

// Capabilities describes the schema and step registry for authoring.
type Capabilities struct {
	SchemaVersion   int      `json:"schema_version"`
	Triggers        []string `json:"triggers"`
	Inputs          []string `json:"inputs"`
	Conditions      []string `json:"conditions"`
	Steps           []string `json:"steps"`
	AllowedActions  []string `json:"allowed_actions"`
	AllowedEntities []string `json:"allowed_entities"`
	// OnProblem describes problem notifications and the services allowed.
	OnProblem            string   `json:"on_problem"`
	AllowedNotifications []string `json:"allowed_notifications"`
	NotifyServices       []string `json:"notify_services,omitempty"`
	Templates            string   `json:"templates"`
	Stop                 string   `json:"stop"`
	Execution            string   `json:"execution"`
	LateGrace            string   `json:"default_late_grace"`
	Limits               string   `json:"limits"`
}

func (s *Service) Capabilities(ctx context.Context) Capabilities {
	return Capabilities{
		OnProblem:            `"on_problem": {"service":"notify.<name>"} sends one Home Assistant notification when a run fails, partly completes, or is uncertain, an occurrence is missed, or the task is blocked. It is outside the steps and run budget, is never retried, and further problems within an hour are recorded but not sent`,
		AllowedNotifications: s.opts.Allow.Notifications,
		NotifyServices:       s.allowedNotifyServices(ctx),
		Templates:            "list_task_templates lists reusable definitions with typed parameters; preview_task with template instantiates one",
		SchemaVersion:        SchemaVersion,
		Triggers: []string{
			`immediate: {"id","type":"immediate"} runs once on activation`,
			`timed_once: {"id","type":"timed_once","at":RFC3339 timestamp} or {"after":Go duration like "20m"}; optional "late_grace"`,
			`interval: {"id","type":"interval","every":"30m","start"?:RFC3339} fixed cadence from start, or from activation; optional "late_grace"`,
			`calendar: {"id","type":"calendar","time":"07:00","days"?:["mon".."sun"],"time_zone":IANA zone} daily when days is omitted; a time skipped by daylight saving does not run that day`,
			`ha_state_changed: {"id","type":"ha_state_changed","entity_id","from"?:state or [states],"to"?:state or [states],"cooldown"?:"5m"} only a change of the state value matches`,
		},
		Inputs: []string{
			`ha_state: {"id","type":"ha_state","entity_id","value_type":"string|number|boolean","unit"?}`,
			`ha_attribute: {"id","type":"ha_attribute","entity_id","attribute","value_type","unit"?}`,
		},
		Conditions: []string{
			`comparison: {"op":"eq|ne|lt|le|gt|ge","input","value"} (ordering needs a number input)`,
			`{"op":"in","input","value":[...]}, {"op":"available","input"}, {"op":"trigger","value":trigger ID or [IDs]}`,
			`groups: {"op":"all|any","conditions":[...]}, {"op":"not","conditions":[one]}`,
		},
		Steps: []string{
			`ha_service: {"id","type":"ha_service","service":"light.turn_on|light.turn_off","targets":[light IDs],"condition"?,"continue_on_error"?}`,
			`ha_service climate: {"id","type":"ha_service","service":"climate.set_temperature","targets":[climate IDs],"parameters":{"temperature":21} or {"target_temp_low","target_temp_high"}, "hvac_mode"?,"units"?:{"temperature":"°C|°F"}}`,
			`if: {"id","type":"if","condition","then":[steps],"else"?:[steps]}`,
			`choose: {"id","type":"choose","choices":[{"condition","sequence":[steps]}],"default"?:[steps]} runs the first matching choice`,
			`delay: {"id","type":"delay","duration":"10m"} waits 1s to 24h; the wait survives restarts`,
			`wait_for: {"id","type":"wait_for","condition","timeout":"30m","on_timeout"?:"stop|continue|fail"} waits until the condition is true on current state; stop (default) ends the run as succeeded, fail ends it as failed. Later conditions read the state that satisfied it`,
			`refresh: {"id","type":"refresh"} rereads every input, for conditions after a delay`,
			`repeat: {"id","type":"repeat","count":1-20,"sequence":[steps],"until"?:condition} runs the sequence count times, stopping early once until is true after an iteration`,
		},
		AllowedActions: s.opts.Allow.Actions, AllowedEntities: s.opts.Allow.Entities,
		Stop:      `"stop": {"once":true} | {"never":true} | {"max_runs":N, "after_duration":"240h", "until":RFC3339 exclusive cutoff} (combine a limit and a cutoff); required for interval, calendar, and event triggers, and derived as once when every trigger is immediate or timed_once`,
		Execution: `{"overlap":"single"} (default: suppress while work is outstanding) or {"overlap":"queued","max_queued":1-50}`,
		LateGrace: s.opts.LateGrace.String(),
		Limits:    "16 triggers, 32 inputs, 64 steps (256 once repeats are expanded), nesting depth 12, 64 KiB",
	}
}

// Summarize describes a definition in one paragraph for people.
func Summarize(definition Definition, next *time.Time, draft bool) string {
	var parts []string
	triggers := make([]string, 0, len(definition.Triggers))
	for _, trigger := range definition.Triggers {
		triggers = append(triggers, DescribeTrigger(trigger))
	}
	parts = append(parts, "Runs "+strings.Join(triggers, " or ")+".")
	if draft {
		parts = append(parts, "Saved as a draft: nothing is scheduled until it is activated.")
	} else if next == nil && !definition.Finite() {
		parts = append(parts, "Waits for its trigger.")
	} else if next != nil {
		parts = append(parts, "Next occurrence: "+next.UTC().Format(time.RFC3339)+".")
	}
	if definition.Condition != nil {
		parts = append(parts, "Only when "+describeCondition(*definition.Condition)+".")
	}
	parts = append(parts, "Then "+describeSteps(definition.Actions)+".")
	return strings.Join(parts, " ")
}

func describeCondition(condition Condition) string {
	switch condition.Op {
	case "all", "any":
		parts := make([]string, 0, len(condition.Conditions))
		for _, child := range condition.Conditions {
			parts = append(parts, describeCondition(child))
		}
		joiner := " and "
		if condition.Op == "any" {
			joiner = " or "
		}
		return "(" + strings.Join(parts, joiner) + ")"
	case "not":
		if len(condition.Conditions) == 1 {
			return "not " + describeCondition(condition.Conditions[0])
		}
	case "available":
		return condition.Input + " is available"
	case "trigger":
		return "the trigger is " + string(condition.Value)
	}
	return fmt.Sprintf("%s %s %s", condition.Input, condition.Op, string(condition.Value))
}

func describeSteps(steps []Step) string {
	parts := make([]string, 0, len(steps))
	for _, step := range steps {
		switch step.Type {
		case "ha_service":
			text := step.Service + " on " + strings.Join(step.Targets, ", ")
			names := make([]string, 0, len(step.Parameters))
			for name := range step.Parameters {
				names = append(names, name)
			}
			slices.Sort(names)
			for _, name := range names {
				text += fmt.Sprintf(" %s=%v%s", name, step.Parameters[name], step.Units[name])
			}
			if step.Condition != nil {
				text += " if " + describeCondition(*step.Condition)
			}
			parts = append(parts, text)
		case "if":
			text := "if " + describeCondition(*step.Condition) + ": " + describeSteps(step.Then)
			if len(step.Else) > 0 {
				text += "; otherwise " + describeSteps(step.Else)
			}
			parts = append(parts, text)
		case "choose":
			var choices []string
			for _, choice := range step.Choices {
				choices = append(choices, "if "+describeCondition(*choice.Condition)+": "+describeSteps(choice.Sequence))
			}
			text := "the first of (" + strings.Join(choices, "; ") + ")"
			if len(step.Default) > 0 {
				text += ", otherwise " + describeSteps(step.Default)
			}
			parts = append(parts, text)
		case "delay":
			parts = append(parts, "wait "+step.Duration)
		case "wait_for":
			timeout := step.OnTimeout
			if timeout == "" {
				timeout = defaultTimeout
			}
			parts = append(parts, fmt.Sprintf("wait until %s (up to %s, then %s)", describeCondition(*step.Condition), step.Timeout, timeout))
		case "refresh":
			parts = append(parts, "reread inputs")
		case "repeat":
			text := fmt.Sprintf("%d times: %s", step.Count, describeSteps(step.Sequence))
			if step.Until != nil {
				text += " (stopping once " + describeCondition(*step.Until) + ")"
			}
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, ", then ")
}

// waits reports whether a sequence contains a delay or wait_for step.
func waits(steps []Step) bool {
	for _, step := range steps {
		if step.Type == "delay" || step.Type == "wait_for" {
			return true
		}
		for _, nested := range step.children() {
			if waits(nested) {
				return true
			}
		}
	}
	return false
}
