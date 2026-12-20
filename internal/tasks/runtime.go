package tasks

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"
)

type RuntimeOptions struct {
	Store     *Store
	Home      Home
	Allow     Allowlist
	Now       func() time.Time
	LateGrace time.Duration
	// Drain bounds how long Stop waits for running work before abandoning it
	// to the next process's recovery.
	Drain   time.Duration
	Workers int
	// Poll is the scheduler and idle worker interval.
	Poll time.Duration
	// SyncWait bounds how long gate checks and recovery wait for the Home
	// Assistant cache to sync before treating values as stale.
	SyncWait time.Duration
	// Settle bounds how long a step waits to observe its intended state.
	Settle time.Duration
	Logger *slog.Logger
}

// Runtime schedules due occurrences and executes admitted runs. It runs one
// instance per process and identifies its claims with a boot ID.
type Runtime struct {
	opts   RuntimeOptions
	bootID string
	wake   chan struct{}
	work   chan struct{}
	// refresh asks the event loop to reload which tasks watch which entities.
	refresh chan struct{}

	mu           sync.Mutex
	started      bool
	cancelClaims context.CancelFunc
	cancelWork   context.CancelFunc
	wg           sync.WaitGroup
}

func NewRuntime(opts RuntimeOptions) (*Runtime, error) {
	if opts.Store == nil || opts.Home == nil {
		return nil, errors.New("task runtime requires a store and a Home Assistant adapter")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.LateGrace <= 0 {
		opts.LateGrace = DefaultLateGrace
	}
	if opts.Drain <= 0 {
		opts.Drain = 10 * time.Second
	}
	if opts.Workers < 1 {
		opts.Workers = 2
	}
	if opts.Poll <= 0 {
		opts.Poll = time.Second
	}
	if opts.SyncWait <= 0 {
		opts.SyncWait = 15 * time.Second
	}
	if opts.Settle < 0 {
		opts.Settle = 0
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Runtime{
		opts: opts, bootID: rand.Text(),
		wake: make(chan struct{}, 1), work: make(chan struct{}, opts.Workers), refresh: make(chan struct{}, 1),
	}, nil
}

func (r *Runtime) BootID() string { return r.bootID }

func (r *Runtime) LateGrace() time.Duration { return r.opts.LateGrace }

func (r *Runtime) now() time.Time { return r.opts.Now().UTC() }

// Start recovers runs left by an earlier process, then starts the scheduler
// and workers. Interrupted runs are reconciled before anything is admitted.
func (r *Runtime) Start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return errors.New("task runtime already started")
	}
	pending, err := r.opts.Store.Recover(ctx, r.bootID, r.now())
	if err != nil {
		return fmt.Errorf("recover task runs: %w", err)
	}
	claimCtx, cancelClaims := context.WithCancel(context.Background())
	workCtx, cancelWork := context.WithCancel(context.Background())
	r.cancelClaims, r.cancelWork, r.started = cancelClaims, cancelWork, true
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.reconcile(workCtx, pending)
		if claimCtx.Err() != nil {
			return
		}
		for range r.opts.Workers {
			r.wg.Add(1)
			go r.worker(claimCtx, workCtx)
		}
		if source, ok := r.opts.Home.(EventSource); ok {
			r.wg.Add(1)
			go func() {
				defer r.wg.Done()
				r.events(claimCtx, source)
			}()
		}
		r.scheduler(claimCtx)
	}()
	r.opts.Logger.Info("task runtime started", "boot_id", r.bootID, "recovering", len(pending))
	return nil
}

// Stop stops claiming work and waits up to the drain period for running work.
// Work still running after that is abandoned in place: its run stays running
// under this boot ID and the next process reconciles it.
func (r *Runtime) Stop(ctx context.Context) error {
	r.mu.Lock()
	if !r.started {
		r.mu.Unlock()
		return nil
	}
	r.started = false
	r.cancelClaims()
	r.mu.Unlock()

	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	timer := time.NewTimer(r.opts.Drain)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
	case <-ctx.Done():
	}
	r.opts.Logger.Warn("task runtime drain period ended; abandoning running work to recovery")
	r.cancelWork()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Wake asks the scheduler and workers to look for work now, for example
// after a task is created.
func (r *Runtime) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
	select {
	case r.refresh <- struct{}{}:
	default:
	}
	r.signalWorkers()
}

func (r *Runtime) signalWorkers() {
	for range r.opts.Workers {
		select {
		case r.work <- struct{}{}:
		default:
			return
		}
	}
}

func (r *Runtime) scheduler(ctx context.Context) {
	ticker := time.NewTicker(r.opts.Poll)
	defer ticker.Stop()
	for {
		r.schedule(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-r.wake:
		}
	}
}

// schedule admits due clock occurrences. An occurrence with a task gate waits
// for the state cache to sync, until its grace window would expire.
func (r *Runtime) schedule(ctx context.Context) {
	now := r.now()
	if err := r.opts.Store.ApplyCutoffs(ctx, now); err != nil && ctx.Err() == nil {
		r.opts.Logger.Error("apply task cutoffs", "error", err)
	}
	due, err := r.opts.Store.Due(ctx, now, 64)
	if err != nil {
		if ctx.Err() == nil {
			r.opts.Logger.Error("list due task occurrences", "error", err)
		}
		return
	}
	admitted := false
	for _, occurrence := range due {
		if occurrence.Definition.Condition != nil && !r.opts.Home.Synced() && !occurrence.Missed(now) {
			continue
		}
		snapshot := Capture(r.opts.Home, occurrence.Definition.Inputs, now)
		result, err := r.opts.Store.AdmitClock(ctx, occurrence.ID, now, r.opts.LateGrace, snapshot)
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, ErrTaskState) {
				r.opts.Logger.Error("admit task occurrence", "task_id", occurrence.TaskID, "error", err)
			}
			continue
		}
		r.opts.Logger.Info("task occurrence", "task_id", occurrence.TaskID, "trigger_id", occurrence.TriggerID,
			"outcome", result.Outcome, "run_id", result.RunID)
		admitted = admitted || result.RunID != ""
	}
	if admitted {
		r.signalWorkers()
	}
}

func (r *Runtime) worker(claimCtx, workCtx context.Context) {
	defer r.wg.Done()
	idle := time.NewTicker(r.opts.Poll)
	defer idle.Stop()
	for claimCtx.Err() == nil {
		run, err := r.opts.Store.Claim(claimCtx, r.bootID, r.now())
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) && claimCtx.Err() == nil {
				r.opts.Logger.Error("claim task run", "error", err)
			}
			select {
			case <-claimCtx.Done():
				return
			case <-r.work:
			case <-idle.C:
			}
			continue
		}
		r.execute(workCtx, run, false)
	}
}

func (r *Runtime) waitSynced(ctx context.Context) bool {
	deadline := time.NewTimer(r.opts.SyncWait)
	defer deadline.Stop()
	poll := time.NewTicker(50 * time.Millisecond)
	defer poll.Stop()
	for !r.opts.Home.Synced() {
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-poll.C:
		}
	}
	return true
}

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

type execution struct {
	r        *Runtime
	run      Run
	ctx      context.Context
	snapshot Snapshot
	attempts map[string]StepAttempt
	trace    []TraceEntry

	succeeded int
	failures  []string
	uncertain bool
	cancelled bool
	abandoned bool

	// dry walks the steps without dispatching or writing anything, and
	// collects the calls a run would make.
	dry     bool
	planned []PlannedCall
}

func (e *execution) record(stepID, kind, result, detail string) {
	e.trace = append(e.trace, TraceEntry{StepID: stepID, Kind: kind, Result: result, Detail: detail, At: e.r.now()})
}

// execute runs one claimed run to an outcome. Store writes do not use ctx, so
// a shutdown that cancels ctx abandons the run without recording an outcome.
func (r *Runtime) execute(ctx context.Context, run Run, resumed bool) {
	store := context.WithoutCancel(ctx)
	e := &execution{r: r, run: run, ctx: ctx, snapshot: run.Snapshot, attempts: map[string]StepAttempt{}}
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
		e.record("", "resume", "interrupted", "resumed after restart with the original input snapshot")
	} else {
		if len(run.Definition.Inputs) > 0 {
			r.waitSynced(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		e.snapshot = WithTrigger(Capture(r.opts.Home, run.Definition.Inputs, r.now()), run.TriggerID)
		gate = Evaluate(run.Definition.Condition, e.snapshot)
		if err := r.opts.Store.Begin(store, run.ID, e.snapshot, gate); err != nil {
			r.opts.Logger.Error("begin task run", "run_id", run.ID, "error", err)
			return
		}
		e.record("", "trigger", run.TriggerID, "")
		if run.Definition.Condition != nil {
			e.record("", "gate", string(gate), "task gate rechecked at run start")
		}
		if gate != True {
			r.finish(store, run, "skipped", "gate_recheck_"+string(gate), e.snapshot, gate, e.trace)
			return
		}
	}

	e.steps(run.Definition.Actions)
	if e.abandoned {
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
	default:
		state, outcome = "succeeded", fmt.Sprintf("%d action(s) acknowledged", e.succeeded)
	}
	r.finish(store, run, state, outcome, e.snapshot, gate, e.trace)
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
	r.opts.Logger.Info("task run finished", "task_id", run.TaskID, "run_id", run.ID, "state", state, "outcome", outcome)
}

// steps walks a sequence and reports whether execution must stop.
func (e *execution) steps(steps []Step) bool {
	for _, step := range steps {
		if e.ctx.Err() != nil {
			e.abandoned = true
			return true
		}
		switch step.Type {
		case "if":
			truth := Evaluate(step.Condition, e.snapshot)
			if truth == Indeterminate {
				e.record(step.ID, "condition", string(truth), "input error; no branch was run")
				e.failures = append(e.failures, step.ID+": input error")
				return true
			}
			branch, body := "then", step.Then
			if truth == False {
				branch, body = "else", step.Else
			}
			e.record(step.ID, "branch", branch, "")
			if e.steps(body) {
				return true
			}
		case "choose":
			chosen, body := "default", step.Default
			for i, choice := range step.Choices {
				truth := Evaluate(choice.Condition, e.snapshot)
				if truth == Indeterminate {
					e.record(step.ID, "condition", string(truth), fmt.Sprintf("choice %d: input error; no branch was run", i))
					e.failures = append(e.failures, step.ID+": input error")
					return true
				}
				if truth == True {
					chosen, body = fmt.Sprintf("choice %d", i), choice.Sequence
					break
				}
			}
			e.record(step.ID, "branch", chosen, "")
			if e.steps(body) {
				return true
			}
		case "ha_service":
			if e.service(step) {
				return true
			}
		}
	}
	return false
}

func (e *execution) service(step Step) bool {
	r, store := e.r, context.WithoutCancel(e.ctx)
	if step.Condition != nil {
		switch truth := Evaluate(step.Condition, e.snapshot); truth {
		case False:
			e.record(step.ID, "condition", string(truth), "step skipped")
			return false
		case Indeterminate:
			e.record(step.ID, "condition", string(truth), "input error; step not dispatched")
			e.failures = append(e.failures, step.ID+": input error")
			return !step.ContinueOnError
		default:
			e.record(step.ID, "condition", string(truth), "")
		}
	}
	if previous, ok := e.attempts[step.ID]; ok {
		var result stepResult
		_ = json.Unmarshal(previous.Result, &result)
		detail := "recorded before restart"
		if result.Reconciled {
			detail = "verified from device state after restart"
		}
		e.record(step.ID, "dispatch", result.Status, detail)
		return e.apply(step, result)
	}
	if err := r.opts.Allow.Check(step.Service, step.Targets); err != nil {
		e.record(step.ID, "dispatch", "blocked", err.Error())
		e.failures = append(e.failures, step.ID+": "+err.Error())
		if e.dry {
			return true
		}
		if blockErr := r.opts.Store.Block(store, e.run.TaskID, err.Error(), r.now()); blockErr != nil && !errors.Is(blockErr, ErrTaskState) {
			r.opts.Logger.Error("block task", "task_id", e.run.TaskID, "error", blockErr)
		}
		return true
	}

	data, err := r.serviceData(step)
	if err != nil {
		e.record(step.ID, "dispatch", "failed", "not dispatched: "+err.Error())
		e.failures = append(e.failures, step.ID+": "+err.Error())
		return !step.ContinueOnError
	}
	call := stepRequest{Service: step.Service, Targets: step.Targets, Data: data}
	if e.dry {
		return e.plan(step, call)
	}
	request, _ := json.Marshal(call)
	attempt := StepAttempt{StepID: step.ID, Number: 1, Request: request}
	if err := r.opts.Store.StartStep(store, e.run.ID, attempt, r.now()); err != nil {
		if errors.Is(err, ErrTaskState) {
			e.cancelled = true
			e.record(step.ID, "dispatch", "cancelled", "the task was cancelled before this step")
			return true
		}
		r.opts.Logger.Error("record step attempt", "run_id", e.run.ID, "error", err)
		e.failures = append(e.failures, step.ID+": could not record the attempt")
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
	e.record(step.ID, "dispatch", result.Status, result.Error)
	return e.apply(step, result)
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
}

func (e *execution) plan(step Step, call stepRequest) bool {
	planned := PlannedCall{StepID: step.ID, Service: call.Service, Targets: call.Targets, Data: call.Data}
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
	e.record(step.ID, "dispatch", "would_dispatch", detail)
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
// would make without dispatching any of them or writing to the store.
func DryRun(home Home, allow Allowlist, definition Definition, triggerID string, now func() time.Time) DryRunResult {
	if triggerID == "" && len(definition.Triggers) > 0 {
		triggerID = definition.Triggers[0].ID
	}
	r := &Runtime{opts: RuntimeOptions{Home: home, Allow: allow, Now: now}}
	e := &execution{r: r, ctx: context.Background(), dry: true, attempts: map[string]StepAttempt{}}
	e.snapshot = WithTrigger(Capture(home, definition.Inputs, r.now()), triggerID)
	result := DryRunResult{TriggerID: triggerID, Synced: home.Synced(), Calls: []PlannedCall{}}
	e.record("", "trigger", triggerID, "dry run: nothing is dispatched")
	result.Gate = Evaluate(definition.Condition, e.snapshot)
	if definition.Condition != nil {
		e.record("", "gate", string(result.Gate), "task gate")
	}
	switch {
	case result.Gate != True:
		result.Outcome = "suppressed: the task gate is " + string(result.Gate)
	default:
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

func (e *execution) apply(step Step, result stepResult) bool {
	switch result.Status {
	case "succeeded":
		e.succeeded++
		return false
	case "failed":
		e.failures = append(e.failures, step.ID+": "+result.Error)
	default:
		e.uncertain = true
		e.failures = append(e.failures, step.ID+": outcome uncertain: "+result.Error)
	}
	return !step.ContinueOnError
}

type observedTarget struct {
	State      string    `json:"state"`
	Matches    bool      `json:"matches"`
	ObservedAt time.Time `json:"observed_at"`
}

// observe waits briefly for the targets to report the step's intended state,
// so a trace distinguishes acknowledgement from observed device state.
func (r *Runtime) observe(ctx context.Context, request stepRequest) json.RawMessage {
	deadline := time.Now().Add(r.opts.Settle)
	for {
		observed := make(map[string]observedTarget, len(request.Targets))
		all, known := true, true
		for _, target := range request.Targets {
			entity, ok := r.opts.Home.Entity(target)
			matches, comparable := reached(request, entity)
			matches = ok && matches
			all, known = all && matches, known && comparable
			observed[target] = observedTarget{State: entity.State, Matches: matches, ObservedAt: r.now()}
		}
		if all || !known || !time.Now().Before(deadline) || ctx.Err() != nil {
			data, _ := json.Marshal(observed)
			return data
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// reconcile settles runs interrupted by an earlier process. An unresolved
// dispatch is compared with current device state: a match records the step as
// succeeded and the run resumes; anything else ends the run as uncertain.
func (r *Runtime) reconcile(ctx context.Context, pending []string) {
	for _, id := range pending {
		if ctx.Err() != nil {
			return
		}
		if r.settleAttempts(ctx, id) {
			run, err := r.opts.Store.ResumeRun(context.WithoutCancel(ctx), id, r.bootID, r.now())
			if err != nil {
				r.opts.Logger.Error("resume interrupted run", "run_id", id, "error", err)
				continue
			}
			r.execute(ctx, run, true)
		}
	}
}

// settleAttempts resolves an interrupted run's unresolved attempts and reports
// whether the run can resume.
func (r *Runtime) settleAttempts(ctx context.Context, id string) bool {
	store := context.WithoutCancel(ctx)
	run, err := r.opts.Store.Run(store, id)
	if err != nil {
		r.opts.Logger.Error("load interrupted run", "run_id", id, "error", err)
		return false
	}
	attempts, err := r.opts.Store.Attempts(store, id)
	if err != nil {
		r.opts.Logger.Error("load interrupted attempts", "run_id", id, "error", err)
		return false
	}
	for _, attempt := range attempts {
		if len(attempt.Result) > 0 {
			continue
		}
		observed, detail := r.verify(ctx, attempt)
		if observed == nil {
			trace := []TraceEntry{{StepID: attempt.StepID, Kind: "reconcile", Result: "uncertain", Detail: detail, At: r.now()}}
			r.finish(store, run, "uncertain", attempt.StepID+": "+detail, run.Snapshot, run.Gate, trace)
			return false
		}
		attempt.Result, _ = json.Marshal(stepResult{Status: "succeeded", Reconciled: true})
		attempt.Observed = observed
		if err := r.opts.Store.FinishStep(store, id, attempt, r.now()); err != nil {
			r.opts.Logger.Error("record reconciled step", "run_id", id, "error", err)
			return false
		}
	}
	return true
}

// verify returns the observed target states when every target is in the
// step's intended state, or nil with the reason it could not be confirmed.
func (r *Runtime) verify(ctx context.Context, attempt StepAttempt) (json.RawMessage, string) {
	var request stepRequest
	if json.Unmarshal(attempt.Request, &request) != nil || len(request.Targets) == 0 {
		return nil, "interrupted during dispatch; the request could not be read"
	}
	if _, known := reached(request, EntityState{}); !known {
		return nil, "interrupted during dispatch; this action cannot be verified"
	}
	if !r.waitSynced(ctx) {
		return nil, "interrupted during dispatch; Home Assistant state was unavailable to verify it"
	}
	observed := make(map[string]observedTarget, len(request.Targets))
	for _, target := range request.Targets {
		entity, ok := r.opts.Home.Entity(target)
		if matches, _ := reached(request, entity); !ok || !matches {
			return nil, "interrupted during dispatch; device state does not match the step"
		}
		observed[target] = observedTarget{State: entity.State, Matches: true, ObservedAt: r.now()}
	}
	data, _ := json.Marshal(observed)
	return data, ""
}

// UnitSystem is implemented by Home adapters that know the temperature unit
// Home Assistant uses for climate entities.
type UnitSystem interface {
	TemperatureUnit() string
}

// serviceData converts step parameters to what Home Assistant expects for the
// targets and checks them against the limits each target reports.
func (r *Runtime) serviceData(step Step) (map[string]any, error) {
	return serviceData(r.opts.Home, step)
}

func serviceData(home Home, step Step) (map[string]any, error) {
	if len(step.Parameters) == 0 {
		return nil, nil
	}
	data := make(map[string]any, len(step.Parameters))
	for name, value := range step.Parameters {
		data[name] = value
	}
	if len(step.Units) > 0 {
		system, _ := home.(UnitSystem)
		unit := ""
		if system != nil {
			unit = system.TemperatureUnit()
		}
		if unit == "" {
			return nil, errors.New("the Home Assistant temperature unit is unknown")
		}
		for name, from := range step.Units {
			if value, ok := data[name].(float64); ok {
				data[name] = convertTemperature(value, from, unit)
			}
		}
	}
	for _, target := range step.Targets {
		entity, ok := home.Entity(target)
		if !ok {
			continue
		}
		low, hasLow := entity.Attributes["min_temp"].(float64)
		high, hasHigh := entity.Attributes["max_temp"].(float64)
		for _, name := range []string{"temperature", "target_temp_low", "target_temp_high"} {
			value, ok := data[name].(float64)
			if ok && ((hasLow && value < low) || (hasHigh && value > high)) {
				return nil, fmt.Errorf("%s %g is outside %s's range %g–%g", name, value, target, low, high)
			}
		}
	}
	return data, nil
}

func convertTemperature(value float64, from, to string) float64 {
	switch {
	case from == to:
		return value
	case from == "°F" && to == "°C":
		value = (value - 32) * 5 / 9
	case from == "°C" && to == "°F":
		value = value*9/5 + 32
	}
	return math.Round(value*10) / 10
}

// reached reports whether an entity shows the effect of a request, and
// whether that can be determined at all.
func reached(request stepRequest, entity EntityState) (bool, bool) {
	if intended, ok := intendedState(request.Service); ok {
		return entity.State == intended, true
	}
	if request.Service != "climate.set_temperature" {
		return false, false
	}
	matches := true
	for _, name := range []string{"temperature", "target_temp_low", "target_temp_high"} {
		want, ok := request.Data[name].(float64)
		if !ok {
			continue
		}
		got, ok := entity.Attributes[name].(float64)
		matches = matches && ok && math.Abs(got-want) < 0.05
	}
	if mode, ok := request.Data["hvac_mode"].(string); ok {
		matches = matches && entity.State == mode
	}
	return matches, true
}
