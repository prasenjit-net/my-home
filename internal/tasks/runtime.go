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
	// WaitRecheck is how often a wait_for step rechecks its condition when no
	// state change has woken it.
	WaitRecheck time.Duration
	// AppURL, when set, links problem notifications to the task page.
	AppURL string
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
	// notices asks the notifier to deliver pending problem notifications.
	notices chan struct{}

	mu           sync.Mutex
	started      bool
	everStarted  bool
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
	if opts.WaitRecheck <= 0 {
		opts.WaitRecheck = 30 * time.Second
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
		notices: make(chan struct{}, 1),
	}, nil
}

func (r *Runtime) BootID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bootID
}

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
	// A restart, such as after a restore, claims under a new boot ID, so
	// recovery treats runs abandoned by the previous start as interrupted.
	if r.everStarted {
		r.bootID = rand.Text()
	}
	pending, err := r.opts.Store.Recover(ctx, r.bootID, r.now())
	if err != nil {
		return fmt.Errorf("recover task runs: %w", err)
	}
	claimCtx, cancelClaims := context.WithCancel(context.Background())
	workCtx, cancelWork := context.WithCancel(context.Background())
	r.cancelClaims, r.cancelWork, r.started, r.everStarted = cancelClaims, cancelWork, true, true
	r.wg.Add(2)
	go func() {
		defer r.wg.Done()
		r.notifier(claimCtx)
	}()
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
	admitted, missed := false, false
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
		missed = missed || result.Outcome == "missed"
	}
	if admitted {
		r.signalWorkers()
	}
	if missed {
		r.signalNotices()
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
		r.execute(workCtx, run, run.Resumed)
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

// refreshEvents asks the event loop to reload its indexes, such as after a
// run starts waiting on an entity.
func (r *Runtime) refreshEvents() {
	select {
	case r.refresh <- struct{}{}:
	default:
	}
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
