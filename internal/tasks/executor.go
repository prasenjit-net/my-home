package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type stepResult struct {
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	Reconciled bool   `json:"reconciled,omitempty"`
}

type stepRequest struct {
	Service string         `json:"service"`
	Targets []string       `json:"targets"`
	Data    map[string]any `json:"data,omitempty"`
}

// startKey journals the trigger and gate entries recorded when a run starts.
const startKey = "$start"

// execution walks one run's steps. Every decision it makes is journaled with
// the trace entries it produced, so a run that resumes after a wait or a
// restart replays its journal instead of deciding again: a branch keeps its
// direction, a wait keeps its deadline, and a completed action is not sent
// twice.
type execution struct {
	r   *Runtime
	run Run
	ctx context.Context
	// start is the snapshot taken when the run started. snapshot is the one
	// conditions read, which wait_for, refresh, and repeat until replace.
	start    Snapshot
	snapshot Snapshot
	attempts map[string]StepAttempt
	journal  map[string]ProgressEntry
	trace    []TraceEntry
	// iter holds the iteration of each enclosing repeat, 1-based.
	iter []int
	// resumeNote is recorded once, when an interrupted run passes the end of
	// its journal.
	resumeNote string

	succeeded int
	failures  []string
	uncertain bool
	cancelled bool
	abandoned bool
	waiting   bool
	// stopped is set when a wait timed out with on_timeout stop.
	stopped string

	// dry walks the steps without dispatching, waiting, or writing anything,
	// and collects the calls a run would make.
	dry     bool
	planned []PlannedCall
	times   []int
}

func (e *execution) record(stepID, kind, result, detail string) {
	e.trace = append(e.trace, TraceEntry{StepID: stepID, Kind: kind, Result: result, Detail: detail, At: e.r.now()})
}

// key identifies a step within the repeat iterations it runs in.
func (e *execution) key(id string) string {
	if len(e.iter) == 0 {
		return id
	}
	parts := make([]string, len(e.iter))
	for i, n := range e.iter {
		parts[i] = strconv.Itoa(n)
	}
	return id + "#" + strings.Join(parts, ".")
}

// lookup replays a journaled entry: its trace entries rejoin the trace and its
// snapshot, if any, becomes current. A miss means execution is live again.
//
// The resume marker of an interrupted run is journaled at the step where the
// replay ended, so later replays keep it in place.
func (e *execution) lookup(key string) (ProgressEntry, bool) {
	if marker, ok := e.journal[resumePrefix+key]; ok {
		e.trace = append(e.trace, marker.Trace...)
	}
	if entry, ok := e.journal[key]; ok {
		e.trace = append(e.trace, entry.Trace...)
		if entry.Snapshot != nil {
			e.snapshot = entry.Snapshot
		}
		return entry, true
	}
	if e.resumeNote != "" {
		from := len(e.trace)
		e.record("", "resume", "interrupted", e.resumeNote)
		e.resumeNote = ""
		e.commit(resumePrefix+key, ProgressEntry{Kind: "resume"}, from)
	}
	return ProgressEntry{}, false
}

// resumePrefix keys the journaled resume marker of an interrupted run.
const resumePrefix = "resume:"

// commit journals a decision with the trace entries recorded since from. It
// reports false, having recorded a failure, if the journal cannot be written.
func (e *execution) commit(key string, entry ProgressEntry, from int) bool {
	if e.dry {
		return true
	}
	entry.Trace = slices.Clone(e.trace[from:])
	if err := e.r.opts.Store.Progress(context.WithoutCancel(e.ctx), e.run.ID, key, entry, e.r.now()); err != nil {
		e.r.opts.Logger.Error("record run progress", "run_id", e.run.ID, "step", key, "error", err)
		e.failures = append(e.failures, key+": could not record progress")
		return false
	}
	return true
}

func (e *execution) capture() Snapshot {
	return WithTrigger(Capture(e.r.opts.Home, e.run.Definition.Inputs, e.r.now()), e.run.TriggerID)
}

// execute runs one claimed run until it finishes or waits. Store writes do not
// use ctx, so a shutdown that cancels ctx abandons the run without recording
// an outcome.
func (r *Runtime) execute(ctx context.Context, run Run, resumed bool) {
	store := context.WithoutCancel(ctx)
	e := &execution{r: r, run: run, ctx: ctx, start: run.Snapshot, snapshot: run.Snapshot, attempts: map[string]StepAttempt{}}
	gate := run.Gate
	if resumed {
		attempts, err := r.opts.Store.Attempts(store, run.ID)
		if err != nil {
			r.opts.Logger.Error("load step attempts", "run_id", run.ID, "error", err)
			return
		}
		for _, attempt := range attempts {
			if len(attempt.Result) > 0 {
				e.attempts[attempt.StepID] = attempt
			}
		}
		if e.journal, err = r.opts.Store.Journal(store, run.ID); err != nil {
			r.opts.Logger.Error("load run progress", "run_id", run.ID, "error", err)
			return
		}
		note := "resumed after restart with the original input snapshot"
		start, journaled := e.journal[startKey]
		switch {
		case !journaled:
			// A run started before the journal existed.
			e.record("", "resume", "interrupted", note)
		case run.Resumed:
			e.trace = append(e.trace, start.Trace...)
		default:
			e.trace = append(e.trace, start.Trace...)
			e.resumeNote = note
		}
		e.snapshot = WithTrigger(e.snapshot, run.TriggerID)
	} else {
		if len(run.Definition.Inputs) > 0 {
			r.waitSynced(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		e.start = WithTrigger(Capture(r.opts.Home, run.Definition.Inputs, r.now()), run.TriggerID)
		e.snapshot = e.start
		gate = Evaluate(run.Definition.Condition, e.snapshot)
		if err := r.opts.Store.Begin(store, run.ID, e.start, gate); err != nil {
			r.opts.Logger.Error("begin task run", "run_id", run.ID, "error", err)
			return
		}
		e.record("", "trigger", run.TriggerID, "")
		if run.Definition.Condition != nil {
			e.record("", "gate", string(gate), "task gate rechecked at run start")
		}
		if gate != True {
			r.finish(store, run, "skipped", "gate_recheck_"+string(gate), e.start, gate, e.trace)
			return
		}
		e.commit(startKey, ProgressEntry{Kind: "start"}, 0)
	}

	if len(e.failures) == 0 {
		e.steps(run.Definition.Actions)
	}
	if e.abandoned || e.waiting {
		return
	}
	var state, outcome string
	switch {
	case e.cancelled:
		state, outcome = "cancelled", fmt.Sprintf("cancelled after %d action(s)", e.succeeded)
	case e.uncertain:
		state, outcome = "uncertain", firstOr(e.failures, "an action may not have taken effect")
	case len(e.failures) > 0 && e.succeeded > 0:
		state, outcome = "partial", e.failures[0]
	case len(e.failures) > 0:
		state, outcome = "failed", e.failures[0]
	case e.stopped != "":
		state, outcome = "succeeded", fmt.Sprintf("stopped at %s after %d action(s)", e.stopped, e.succeeded)
	default:
		state, outcome = "succeeded", fmt.Sprintf("%d action(s) acknowledged", e.succeeded)
	}
	r.finish(store, run, state, outcome, e.start, gate, e.trace)
}

func firstOr(values []string, fallback string) string {
	if len(values) > 0 {
		return values[0]
	}
	return fallback
}

func (r *Runtime) finish(ctx context.Context, run Run, state, outcome string, snapshot Snapshot, gate Truth, trace []TraceEntry) {
	if err := r.opts.Store.Finish(ctx, run.ID, state, outcome, snapshot, gate, trace, r.now()); err != nil {
		r.opts.Logger.Error("finish task run", "run_id", run.ID, "error", err)
		return
	}
	r.signalNotices()
	r.opts.Logger.Info("task run finished", "task_id", run.TaskID, "run_id", run.ID, "state", state, "outcome", outcome)
}

// steps walks a sequence and reports whether execution must stop.
func (e *execution) steps(steps []Step) bool {
	for _, step := range steps {
		if e.ctx.Err() != nil {
			e.abandoned = true
			return true
		}
		var stop bool
		switch step.Type {
		case "if":
			stop = e.branch(step)
		case "choose":
			stop = e.choose(step)
		case "ha_service":
			stop = e.service(step)
		case "delay":
			stop = e.delay(step)
		case "wait_for":
			stop = e.waitFor(step)
		case "refresh":
			stop = e.refresh(step)
		case "repeat":
			stop = e.repeat(step)
		}
		if stop {
			return true
		}
	}
	return false
}

func (e *execution) branch(step Step) bool {
	key := e.key(step.ID)
	entry, ok := e.lookup(key)
	if !ok {
		from := len(e.trace)
		switch truth := Evaluate(step.Condition, e.snapshot); truth {
		case Indeterminate:
			entry.Value = "indeterminate"
			e.record(key, "condition", string(truth), "input error; no branch was run")
		case True:
			entry.Value = "then"
		default:
			entry.Value = "else"
		}
		if entry.Value != "indeterminate" {
			e.record(key, "branch", entry.Value, "")
		}
		entry.Kind = "branch"
		if !e.commit(key, entry, from) {
			return true
		}
	}
	switch entry.Value {
	case "indeterminate":
		e.failures = append(e.failures, key+": input error")
		return true
	case "then":
		return e.steps(step.Then)
	default:
		return e.steps(step.Else)
	}
}

func (e *execution) choose(step Step) bool {
	key := e.key(step.ID)
	entry, ok := e.lookup(key)
	if !ok {
		from := len(e.trace)
		entry = ProgressEntry{Kind: "branch", Value: "default"}
		for i, choice := range step.Choices {
			truth := Evaluate(choice.Condition, e.snapshot)
			if truth == Indeterminate {
				e.record(key, "condition", string(truth), fmt.Sprintf("choice %d: input error; no branch was run", i))
				entry.Value = "indeterminate"
				break
			}
			if truth == True {
				entry.Value = fmt.Sprintf("choice %d", i)
				break
			}
		}
		if entry.Value != "indeterminate" {
			e.record(key, "branch", entry.Value, "")
		}
		if !e.commit(key, entry, from) {
			return true
		}
	}
	if entry.Value == "indeterminate" {
		e.failures = append(e.failures, key+": input error")
		return true
	}
	var index int
	if _, err := fmt.Sscanf(entry.Value, "choice %d", &index); err == nil && index < len(step.Choices) {
		return e.steps(step.Choices[index].Sequence)
	}
	return e.steps(step.Default)
}

func (e *execution) service(step Step) bool {
	r, store, key := e.r, context.WithoutCancel(e.ctx), e.key(step.ID)
	if entry, ok := e.lookup(key); ok {
		switch entry.Value {
		case "skipped":
			return false
		case "indeterminate", "not_dispatched":
			e.failures = append(e.failures, key+": "+entry.Error)
			return !step.ContinueOnError
		default:
			return e.apply(key, step, stepResult{Status: entry.Value, Error: entry.Error})
		}
	}
	from := len(e.trace)
	if step.Condition != nil {
		switch truth := Evaluate(step.Condition, e.snapshot); truth {
		case False:
			e.record(key, "condition", string(truth), "step skipped")
			return !e.commit(key, ProgressEntry{Kind: "service", Value: "skipped"}, from)
		case Indeterminate:
			e.record(key, "condition", string(truth), "input error; step not dispatched")
			if !e.commit(key, ProgressEntry{Kind: "service", Value: "indeterminate", Error: "input error"}, from) {
				return true
			}
			e.failures = append(e.failures, key+": input error")
			return !step.ContinueOnError
		default:
			e.record(key, "condition", string(truth), "")
		}
	}
	if previous, ok := e.attempts[key]; ok {
		var result stepResult
		_ = json.Unmarshal(previous.Result, &result)
		detail := "recorded before restart"
		if result.Reconciled {
			detail = "verified from device state after restart"
		}
		e.record(key, "dispatch", result.Status, detail)
		if !e.commit(key, ProgressEntry{Kind: "service", Value: result.Status, Error: result.Error}, from) {
			return true
		}
		return e.apply(key, step, result)
	}
	if err := r.opts.Allow.Check(step.Service, step.Targets); err != nil {
		e.record(key, "dispatch", "blocked", err.Error())
		e.failures = append(e.failures, key+": "+err.Error())
		if e.dry {
			return true
		}
		if blockErr := r.opts.Store.Block(store, e.run.TaskID, err.Error(), r.now()); blockErr != nil && !errors.Is(blockErr, ErrTaskState) {
			r.opts.Logger.Error("block task", "task_id", e.run.TaskID, "error", blockErr)
		}
		r.signalNotices()
		return true
	}

	data, err := serviceData(r.opts.Home, step)
	if err != nil {
		e.record(key, "dispatch", "failed", "not dispatched: "+err.Error())
		if !e.commit(key, ProgressEntry{Kind: "service", Value: "not_dispatched", Error: err.Error()}, from) {
			return true
		}
		e.failures = append(e.failures, key+": "+err.Error())
		return !step.ContinueOnError
	}
	call := stepRequest{Service: step.Service, Targets: step.Targets, Data: data}
	if e.dry {
		return e.plan(key, call)
	}
	request, _ := json.Marshal(call)
	attempt := StepAttempt{StepID: key, Number: 1, Request: request}
	if err := r.opts.Store.StartStep(store, e.run.ID, attempt, r.now()); err != nil {
		if errors.Is(err, ErrTaskState) {
			e.cancelled = true
			e.record(key, "dispatch", "cancelled", "the task was cancelled before this step")
			return true
		}
		r.opts.Logger.Error("record step attempt", "run_id", e.run.ID, "error", err)
		e.failures = append(e.failures, key+": could not record the attempt")
		return true
	}
	err = r.opts.Home.CallService(e.ctx, step.Service, step.Targets, data)
	if err != nil && e.ctx.Err() != nil {
		// Shutdown interrupted the call. Leave the attempt unresolved for the
		// next process to reconcile.
		e.abandoned = true
		return true
	}
	result := stepResult{Status: "succeeded"}
	switch {
	case err == nil:
	case errors.Is(err, ErrActionRejected):
		result = stepResult{Status: "failed", Error: err.Error()}
	default:
		result = stepResult{Status: "uncertain", Error: err.Error()}
	}
	attempt.Result, _ = json.Marshal(result)
	if result.Status == "succeeded" {
		attempt.Observed = r.observe(e.ctx, call)
	}
	if err := r.opts.Store.FinishStep(store, e.run.ID, attempt, r.now()); err != nil {
		r.opts.Logger.Error("record step result", "run_id", e.run.ID, "error", err)
	}
	e.record(key, "dispatch", result.Status, result.Error)
	if !e.commit(key, ProgressEntry{Kind: "service", Value: result.Status, Error: result.Error}, from) {
		return true
	}
	return e.apply(key, step, result)
}

func (e *execution) apply(key string, step Step, result stepResult) bool {
	switch result.Status {
	case "succeeded":
		e.succeeded++
		return false
	case "failed":
		e.failures = append(e.failures, key+": "+result.Error)
	default:
		e.uncertain = true
		e.failures = append(e.failures, key+": outcome uncertain: "+result.Error)
	}
	return !step.ContinueOnError
}

// begin journals the start of a wait with its deadline, or replays it.
func (e *execution) begin(key, kind string, until time.Time, detail string) (time.Time, bool) {
	if entry, ok := e.lookup(key); ok && entry.Until != nil {
		return *entry.Until, true
	}
	from := len(e.trace)
	e.record(key, kind, "waiting", detail+" until "+until.UTC().Format(time.RFC3339))
	return until, e.commit(key, ProgressEntry{Kind: kind, Until: &until}, from)
}

// suspend checkpoints the run and releases the worker until resumeAt, or
// until a change to one of entities wakes it.
func (e *execution) suspend(resumeAt time.Time, entities []string) bool {
	err := e.r.opts.Store.Wait(context.WithoutCancel(e.ctx), e.run.ID, resumeAt, entities, e.trace)
	switch {
	case errors.Is(err, ErrTaskState):
		e.cancelled = true
		e.record("", "wait", "cancelled", "the task was cancelled while waiting")
	case err != nil:
		e.r.opts.Logger.Error("checkpoint task run", "run_id", e.run.ID, "error", err)
		e.failures = append(e.failures, "could not save the wait")
	default:
		e.waiting = true
		e.r.refreshEvents()
	}
	return true
}

func (e *execution) delay(step Step) bool {
	key := e.key(step.ID)
	duration, _ := time.ParseDuration(step.Duration)
	if e.dry {
		e.record(key, "delay", "would_wait", step.Duration)
		return false
	}
	until, ok := e.begin(key, "delay", e.r.now().Add(duration), "for "+step.Duration)
	if !ok {
		return true
	}
	if _, ok := e.lookup(key + "/done"); ok {
		return false
	}
	if now := e.r.now(); now.Before(until) {
		return e.suspend(until, nil)
	}
	from := len(e.trace)
	e.record(key, "delay", "elapsed", "")
	return !e.commit(key+"/done", ProgressEntry{Kind: "delay", Value: "elapsed"}, from)
}

func (e *execution) waitFor(step Step) bool {
	key := e.key(step.ID)
	onTimeout := step.OnTimeout
	if onTimeout == "" {
		onTimeout = defaultTimeout
	}
	condition := describeCondition(*step.Condition)
	if e.dry {
		if Evaluate(step.Condition, e.capture()) == True {
			e.record(key, "wait", "satisfied", condition+" is already true")
		} else {
			e.record(key, "wait", "would_wait", fmt.Sprintf("up to %s for %s; the dry run continues as if it became true", step.Timeout, condition))
		}
		return false
	}
	timeout, _ := time.ParseDuration(step.Timeout)
	until, ok := e.begin(key, "wait", e.r.now().Add(timeout), "for "+condition)
	if !ok {
		return true
	}
	if entry, ok := e.lookup(key + "/done"); ok {
		return e.waited(key, entry.Value, onTimeout)
	}
	fresh, now := e.capture(), e.r.now()
	from := len(e.trace)
	switch {
	case Evaluate(step.Condition, fresh) == True:
		e.snapshot = fresh
		e.record(key, "wait", "satisfied", describeInputs(fresh, step.Condition.inputs()))
		return !e.commit(key+"/done", ProgressEntry{Kind: "wait", Value: "satisfied", Snapshot: fresh}, from)
	case !now.Before(until):
		e.record(key, "wait", "timeout", "on_timeout "+onTimeout)
		if !e.commit(key+"/done", ProgressEntry{Kind: "wait", Value: "timeout"}, from) {
			return true
		}
		return e.waited(key, "timeout", onTimeout)
	default:
		// Changes to the condition's entities wake the run; the recheck is a
		// fallback for changes made while Home Assistant was disconnected.
		resume := now.Add(e.r.opts.WaitRecheck)
		if resume.After(until) {
			resume = until
		}
		return e.suspend(resume, e.entities(step.Condition))
	}
}

func (e *execution) waited(key, value, onTimeout string) bool {
	if value != "timeout" {
		return false
	}
	switch onTimeout {
	case "continue":
		return false
	case "fail":
		e.failures = append(e.failures, key+": wait timed out")
	default:
		e.stopped = key + ": wait timed out"
	}
	return true
}

func (e *execution) entities(condition *Condition) []string {
	var ids []string
	for _, input := range condition.inputs() {
		for _, declared := range e.run.Definition.Inputs {
			if declared.ID == input && !slices.Contains(ids, declared.EntityID) {
				ids = append(ids, declared.EntityID)
			}
		}
	}
	return ids
}

func (e *execution) refresh(step Step) bool {
	key := e.key(step.ID)
	if _, ok := e.lookup(key); ok {
		return false
	}
	from := len(e.trace)
	e.snapshot = e.capture()
	e.record(key, "refresh", "captured", describeInputs(e.snapshot, nil))
	return !e.commit(key, ProgressEntry{Kind: "refresh", Snapshot: e.snapshot}, from)
}

func (e *execution) repeat(step Step) bool {
	key := e.key(step.ID)
	if e.dry {
		e.record(key, "repeat", fmt.Sprintf("×%d", step.Count), "the dry run walks one iteration")
		e.times = append(e.times, step.Count)
		e.iter = append(e.iter, 1)
		stop := e.steps(step.Sequence)
		e.iter, e.times = e.iter[:len(e.iter)-1], e.times[:len(e.times)-1]
		return stop
	}
	for i := 1; i <= step.Count; i++ {
		iteration := fmt.Sprintf("%s/%d", key, i)
		if _, ok := e.lookup(iteration); !ok {
			from := len(e.trace)
			e.record(key, "repeat", fmt.Sprintf("iteration %d of %d", i, step.Count), "")
			if !e.commit(iteration, ProgressEntry{Kind: "repeat"}, from) {
				return true
			}
		}
		e.iter = append(e.iter, i)
		stop := e.steps(step.Sequence)
		e.iter = e.iter[:len(e.iter)-1]
		if stop {
			return true
		}
		if step.Until == nil || i == step.Count {
			continue
		}
		check := iteration + "/until"
		entry, ok := e.lookup(check)
		if !ok {
			from := len(e.trace)
			fresh := e.capture()
			e.snapshot = fresh
			entry = ProgressEntry{Kind: "until", Value: string(Evaluate(step.Until, fresh)), Snapshot: fresh}
			e.record(key, "until", entry.Value, describeInputs(fresh, step.Until.inputs()))
			if !e.commit(check, entry, from) {
				return true
			}
		}
		switch Truth(entry.Value) {
		case True:
			return false
		case Indeterminate:
			e.failures = append(e.failures, key+": input error in until")
			return true
		}
	}
	return false
}

// describeInputs summarizes the observed values of some inputs, or all.
func describeInputs(snapshot Snapshot, ids []string) string {
	if ids == nil {
		for id := range snapshot {
			if id != TriggerKey {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		observation, ok := snapshot[id]
		switch {
		case !ok:
		case observation.Available:
			parts = append(parts, fmt.Sprintf("%s=%v", id, observation.Value))
		default:
			parts = append(parts, id+" "+observation.Reason)
		}
	}
	return strings.Join(parts, ", ")
}

// PlannedCall is a service call a dry run would make, with whether each
// target already shows its effect.
type PlannedCall struct {
	StepID   string          `json:"step_id"`
	Service  string          `json:"service"`
	Targets  []string        `json:"targets"`
	Data     map[string]any  `json:"data,omitempty"`
	Already  map[string]bool `json:"already_in_state,omitempty"`
	Verified bool            `json:"verifiable"`
	// Times is how often enclosing repeats would make the call, at most.
	Times int `json:"times,omitempty"`
}

func (e *execution) plan(key string, call stepRequest) bool {
	planned := PlannedCall{StepID: key, Service: call.Service, Targets: call.Targets, Data: call.Data}
	if len(e.times) > 0 {
		planned.Times = 1
		for _, n := range e.times {
			planned.Times *= n
		}
	}
	var already []string
	for _, target := range call.Targets {
		entity, ok := e.r.opts.Home.Entity(target)
		matches, comparable := reached(call, entity)
		planned.Verified = comparable
		if comparable {
			if planned.Already == nil {
				planned.Already = map[string]bool{}
			}
			planned.Already[target] = ok && matches
			if ok && matches {
				already = append(already, target)
			}
		}
	}
	detail := ""
	if len(already) > 0 {
		detail = "already in the intended state: " + strings.Join(already, ", ")
	}
	e.record(key, "dispatch", "would_dispatch", detail)
	e.planned = append(e.planned, planned)
	e.succeeded++
	return false
}

// DryRunResult is what a run would do now, from the current state cache.
type DryRunResult struct {
	TriggerID string        `json:"trigger_id"`
	Inputs    Snapshot      `json:"inputs,omitempty"`
	Gate      Truth         `json:"gate,omitempty"`
	Outcome   string        `json:"outcome"`
	Trace     []TraceEntry  `json:"trace"`
	Calls     []PlannedCall `json:"calls"`
	Synced    bool          `json:"home_assistant_synced"`
}

// DryRun evaluates a definition as if triggerID fired now: it samples the
// inputs, checks the gate, and walks the steps, recording the calls a run
// would make without dispatching any of them, waiting, or writing to the
// store. Waits are reported and assumed to end.
func DryRun(home Home, allow Allowlist, definition Definition, triggerID string, now func() time.Time) DryRunResult {
	if triggerID == "" && len(definition.Triggers) > 0 {
		triggerID = definition.Triggers[0].ID
	}
	r := &Runtime{opts: RuntimeOptions{Home: home, Allow: allow, Now: now}}
	e := &execution{r: r, run: Run{Definition: definition, TriggerID: triggerID}, ctx: context.Background(), dry: true, attempts: map[string]StepAttempt{}}
	e.snapshot = e.capture()
	result := DryRunResult{TriggerID: triggerID, Synced: home.Synced(), Calls: []PlannedCall{}}
	e.record("", "trigger", triggerID, "dry run: nothing is dispatched")
	result.Gate = Evaluate(definition.Condition, e.snapshot)
	if definition.Condition != nil {
		e.record("", "gate", string(result.Gate), "task gate")
	}
	if result.Gate != True {
		result.Outcome = "suppressed: the task gate is " + string(result.Gate)
	} else {
		e.steps(definition.Actions)
		switch {
		case len(e.failures) > 0:
			result.Outcome = "would fail: " + e.failures[0]
		case len(e.planned) == 0:
			result.Outcome = "would succeed without calling any service"
		default:
			result.Outcome = fmt.Sprintf("would call %d service(s)", len(e.planned))
		}
		result.Calls = append(result.Calls, e.planned...)
	}
	result.Trace = e.trace
	result.Inputs = e.snapshot
	delete(result.Inputs, TriggerKey)
	return result
}
