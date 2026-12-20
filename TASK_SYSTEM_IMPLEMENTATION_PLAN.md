# Task system implementation plan

[TASK_SYSTEM_DESIGN.md](TASK_SYSTEM_DESIGN.md) defines the task behavior. This plan splits the work into stacked pull requests. Each PR targets the preceding branch. Review and merge from the bottom of the stack upward. A phase is **Done** when its acceptance checks pass and its completion evidence is recorded here. Review and merge status are tracked in GitHub.

The stack is limited to five implementation phases. Phase 0 only adds documents. Revisions and extended composition, design delivery step 3, are follow-up work after the stack merges. They are listed under [Follow-up](#follow-up-revisions-and-extended-composition).

| Phase | Branch | Base | Status |
| --- | --- | --- | --- |
| 0 · Design and delivery plan | `tasks/00-design` | `main` | **Done** |
| 1 · Definitions and planning rules | `tasks/01-definitions` | `tasks/00-design` | **Done** |
| 2 · Durable store and admission | `tasks/02-storage` | `tasks/01-definitions` | **Done** |
| 3 · Shared Home Assistant client and worker | `tasks/03-runtime` | `tasks/02-storage` | **Done** |
| 4 · Agent authoring and monitoring | `tasks/04-first-slice` | `tasks/03-runtime` | **Done** |
| 5 · Recurring and event-driven tasks | `tasks/05-recurrence` | `tasks/04-first-slice` | **Done** |

## Phase 0 · Design and delivery plan

- Commit the revised design and this implementation plan.
- Check the YAML example, phase dependency order, and Markdown whitespace.

## Phase 1 · Definitions and planning rules

- Add the v1 definition decoder and field-level validation for immediate and timed-once triggers, typed Home Assistant inputs, conditions, light service steps, and nested `if` steps.
- Implement deterministic three-valued condition evaluation and activation-time clock planning. Use the task gate to decide eligibility separately from step conditions. Keep the draft definition's relative delay intact until activation.
- Verify strict decoding, invalid action targets, invalid input references, unavailable values, the late grace boundary, and relative trigger resolution with fixed timestamps.

## Phase 2 · Durable store and admission

- Implement numbered embedded migrations and a SQLite store with foreign keys, WAL, busy timeout, and serialized writes. Add task configuration defaults.
- Persist task revisions and provenance, occurrences, run claims, step attempts, and execution summaries. Add atomic creation, admission, and cancellation operations. Keep immediate creation and its occurrence in one transaction. Validate admission against the task gate snapshot and store suppression evidence without consuming a run.
- Verify migrations on clean and existing files, refusal to open a newer schema, restart recovery, duplicate operations, concurrency, and count budget behavior. Cross-build with CGO disabled.

## Phase 3 · Shared Home Assistant client and worker

- Extract the Home Assistant client and bootstrap one WebSocket subscription. Keep its cache unsynced until the initial state snapshot and buffered events have been reconciled. Fan out light events to the existing page.
- Add scheduler and worker lifecycle under `server.App`. Evaluate the gate again at claim time, record guarded steps, and dispatch registered light commands through the adapter. Recheck allowlists and handle interruption and ambiguous dispatch.
- Use a fake Home Assistant server and a controlled clock for reconnect, missed timers, gate rechecks, cancellation, and recovery. Keep existing light event and toggle behavior covered.

## Phase 4 · Agent authoring and monitoring

- Add entity discovery, preview tokens, create, list, get, and cancel tools. Carry owner/session provenance and turn operation keys from Go. Preserve committed tool results across a failed LLM follow-up, and qualify equivalent recent creations as possible duplicates.
- Add the Tasks list, task and run detail views, lifecycle controls, connectivity, and failure acknowledgement. Apply origin protection to mutations. Keep authoring in the Agent page.
- Verify the full first slice with mock OpenAI and Home Assistant. Create a delayed task in chat, close the chat, restart the runtime, observe exactly one run, and check its trace. Also verify failed-turn resubmission, missed timed work, frontend lint, build, and browser flows.

## Phase 5 · Recurring and event-driven tasks

- Add intervals, daily and weekly calendar schedules, typed Home Assistant transition triggers, cooldowns, queued execution, stop limits, thermostat actions, and the remaining conditional blocks.
- Check reconnect gaps, event deduplication, daylight-saving boundaries, gate suppression with a count limit, exclusive cutoffs, and mixed trigger sets.

## Follow-up · Revisions and extended composition

This work is outside the five-phase stack. It is delivered as its own stack of pull requests on top of phase 5, so it can be reviewed before the phases merge. Retarget the first follow-up to `main` once phase 5 merges.

| Follow-up | Branch | Base | Status |
| --- | --- | --- | --- |
| 1 · Revisions, copies, and dry runs | `tasks/followup-01-revisions` | `tasks/05-recurrence` | **Done** |
| 2 · Persistent waits and bounded repeats | `tasks/followup-02-waits` | `tasks/followup-01-revisions` | **Done** |
| 3 · Templates and problem notifications | `tasks/followup-03-templates` | `tasks/followup-02-waits` | **Done** |

### Follow-up 1 · Revisions, copies, and dry runs

- A revision names the revision it replaces, and a stale one is refused with the current number. The same operation replays its result. Draft, active, paused, blocked, and draining tasks can be revised. Revising a blocked task reactivates it, and raising the limit of a draining task reopens it. Completed and cancelled tasks are copied instead.
- A revision applies to future occurrences. Planned occurrences of unchanged triggers move to the new revision and keep their schedule. Those of changed or removed triggers are withdrawn, and changed or added clock triggers are planned from the revision time, so a relative delay counts from the change. Admitted runs keep the revision they were admitted under unless the revision replaces queued runs, which cancels them without refunding the budget.
- The run limit counts runs admitted under every revision, so “five more runs” is the admitted count plus five, and a limit at or below the admitted count is refused. `after_duration` still counts from activation.
- Interval cadence continues from each decided occurrence instead of the activation time, so a revised interval keeps the cadence it started with.
- A copy records the task it came from. A dry run samples current inputs, checks the gate, and walks the steps with the runtime's own executor, recording the calls a run would make and whether each target is already in the intended state. It calls no service and writes nothing.

### Follow-up 2 · Persistent waits and bounded repeats

- `delay` waits 1s to 24h. `wait_for` waits, up to a timeout, until a condition over current state is true. Its `on_timeout` is `stop` (the default; the run ends as succeeded and says where it stopped), `continue`, or `fail`. `refresh` rereads every input. `repeat` runs a sequence up to 20 times and stops early once `until` is true after an iteration. Repeats may expand a definition to at most 256 steps.
- A run journals each decision with the trace entries it produced: the start, each branch, each service result, the start and end of each wait, refreshed snapshots, and repeat iterations. A resumed run replays its journal instead of deciding again, so a branch keeps its direction, a wait keeps its deadline, and a completed action is never sent twice. Steps inside a repeat are keyed by iteration, such as `off#2`.
- A run that reaches a wait checkpoints as **waiting** and releases its worker. It continues at its deadline. A `wait_for` also continues when a state change to an entity its condition reads arrives on the shared subscription, and rechecks every 30 seconds as a fallback for changes made while disconnected. A restart leaves waiting runs in place. A run interrupted while claimed for a recheck resumes from its journal instead of starting over.
- A waiting run counts as outstanding work, so the single overlap policy suppresses new occurrences while it waits; preview warns about this for recurring and event tasks. Pausing or blocking the task holds a waiting run, cancelling the task cancels it at once, and a run already under way when a cutoff passes may finish.
- Dry runs report each wait and assume it ends, and walk one iteration of a repeat, reporting how many times each call could be made.

### Follow-up 3 · Templates and problem notifications

- A template is a task definition in which a string may be a `{{name}}` placeholder. A string that is only a placeholder takes the parameter's typed value, and a placeholder inside longer text takes its text. Parameters are typed: entity (optionally limited to a domain), number, integer, duration (with bounds), local time, string (optionally from a fixed set), and boolean. A default makes a parameter optional. Saving checks that every placeholder is declared and every parameter used, and validates the body with sample values.
- Templates are versioned in SQLite. A new ID starts at version 1, a change names the version it replaces, a stale one is refused with the current version, and the same operation replays its result. Two built-in templates ship read-only and are stored at startup. A raised built-in version is added beside the earlier ones.
- `preview_task` with a template instantiates it, defaulting to the latest version, and previews the result through the same validator, for a new task or the next revision of one. The preview token carries the template ID, version, and resolved values, and the revision it creates records them.
- `on_problem.service` names a `notify.*` service, which must match `tasks.allowed_notifications` (exact names or a prefix ending in `*`). Preview also checks that Home Assistant offers it. The transaction that records a failed, partial, or uncertain run, a missed occurrence, or a block also queues a notification for the revision's service. A problem within an hour of the task's last notification is recorded as suppressed, and each source is queued once.
- A notifier in the runtime sends each pending notification once, outside the task's steps and run budget, with the task name, the problem, and a link to the task page. A failed call is recorded as failed, a service the allowlist no longer permits is recorded as refused, and a notification interrupted mid-call by a restart is recorded as failed. None is retried.

Implement parallel or restart execution only after their conflict semantics are specified.

## Verification log

Record commands and results here as each phase is completed. Run all tests applicable to the changed layers before marking a phase done. Use localhost mocks and fake clocks for tests that could otherwise change a real Home Assistant device.

- Phase 0 · Parsed the revised YAML example with Ruby YAML and verified Markdown whitespace and the PR bases.
- Phase 1 · `go test -race ./internal/tasks`, `go vet ./internal/tasks`, and `make test` passed.
- Phase 2 · `make test`, `make lint`, and `go test -race ./internal/tasks ./internal/config` passed. Cross-compiled the task tests for Linux ARM64 with `CGO_ENABLED=0`. SQLite tests cover reopening the database, refusing a newer schema, deduplicating authoring and admission, preserving the once budget on suppression, cancellation, and recovering runs with or without a recorded step attempt.
- Phase 3 · `go test -race ./internal/...`, `make lint`, and `make test` passed, and the race-enabled task tests passed five consecutive runs. Cross-built the binary for Linux ARM64 and the task tests for Windows AMD64 with `CGO_ENABLED=0`. A fake Home Assistant server (`internal/homeassistant/hatest`) covers the shared subscription, resync after a dropped connection without synthesized transitions, rejected tokens, the Light Events feed, the office light toggle, and definite versus ambiguous service failures. Runtime tests with a controlled clock cover exactly one run across a restart, a timer missed beyond its grace window, the gate waiting for cache sync, gate recheck skips, rejected and ambiguous actions, an allowlist narrowed after creation blocking the task, cancellation between steps, and drain abandonment reconciled by the next process against device state. `my-home serve` started the runtime, served the status route, and shut down cleanly on SIGINT.
- Phase 4 · `go test -race ./internal/...`, `make test`, `npm run lint`, and `npm run build` passed, and the end-to-end server and agent tests passed three consecutive race-enabled runs. Cross-built for Linux ARM64 with `CGO_ENABLED=0`. With a mock OpenAI server and the fake Home Assistant, a chat turn found the desk light, previewed, and created a one-minute task. The test then closed the session, restarted the app with the clock advanced, observed exactly one succeeded run with its gate, dispatch, and observed-state trace through `/api/runs/{id}`, and confirmed a single Home Assistant call. The same test recorded a timer missed during downtime as a problem and acknowledged it. A turn that failed after `create_task` kept the committed exchange, named the task in the error, and a resend returned `possible_duplicate` instead of a second task. Cross-origin lifecycle requests were refused. Headless Chrome rendered the Tasks list and a task detail page against a seeded server.
- Phase 5 · `go test -race ./internal/...` passed three consecutive runs, and the end-to-end event test passed eight. `make lint`, `make test`, `npm run lint`, and `npm run build` passed. Cross-built the binary for Linux ARM64 and the task tests for Windows AMD64 with `CGO_ENABLED=0`. Clock tests in America/Los_Angeles skip 02:30 on 2026-03-08 and run 01:30 once, at its first instant, on 2026-11-01. With a controlled clock, an hourly task skipped the hours it was down instead of catching up, kept its cadence after a slow run, and completed at its run limit without planning past it. A gated event task counted only admitted runs toward `max_runs`, and the single overlap policy suppressed an event while a run was queued. Queued overlap filled `max_queued`, ran in FIFO order one run at a time, and applied the cooldown from the last admitted run; a repeated event key was recorded once. An exclusive `until` cutoff expired a queued run and did not plan the occurrence due at the cutoff, in a task with mixed immediate and interval triggers. A `choose` step selected the branch for the trigger that fired and converted 69.8 °F to 21 °C for a Celsius Home Assistant, verifying the result against device state; a temperature outside the device range, or an unknown Home Assistant unit, was not dispatched. A version-3 database migrated with its history intact and its foreign keys enforced. Through the fake Home Assistant and the shared client, a live transition admitted a run, a change made during a dropped connection was not admitted after the resync, and the next live transition completed the task at its run limit.
- Follow-up 1 · `go test -race ./internal/...` passed three consecutive runs. `make lint`, `make test`, `npm run lint`, and `npm run build` passed. Cross-built the binary for Linux ARM64 and the task tests for Windows AMD64 with `CGO_ENABLED=0`. Store tests cover: a queued run executing the revision it was admitted under after a revision; an unchanged interval keeping its planned occurrence while a changed timed trigger is replanned; replay, stale-revision, and reused-key handling; replacing queued runs without refunding the budget; refusing a limit at the admitted count; reopening a draining task with its cadence intact; reactivating a blocked task; and refusing to revise a cancelled task. A version-3 database migrated with its revision history backfilled. Service tests cover revision preview tokens bound to the task and revision, copies with provenance, and dry runs that report gate suppression and planned calls without calling Home Assistant. With a mock OpenAI server and the fake Home Assistant, a chat turn read a task, previewed a later time with a dry run, and saved revision 2. Across two restarts the withdrawn occurrence did not run, and the revised occurrence ran revision 2. Headless Chrome rendered the revision history and dry-run panel on the task detail page.
- Follow-up 2 · `go test -race ./internal/...` passed three consecutive runs, and the end-to-end wait test passed three. `make lint`, `make test`, `npm run lint`, and `npm run build` passed. Cross-built the binary for Linux ARM64 and the task tests for Windows AMD64 with `CGO_ENABLED=0`. Runtime tests with a controlled clock cover: a delay that kept its deadline across a restart without resending the action before it; a `wait_for` woken by a state change with the clock stopped; the stop, continue, and fail timeout policies after rechecks that found the condition still false; a repeat that resumed in its second iteration after a restart and stopped early on `until`, with per-iteration attempt keys and no repeated call; a paused task holding its waiting run past the deadline and continuing on resume; cancellation ending a waiting run; and a process that died while a run was claimed for a recheck, whose replacement resumed the run with its original deadline. Validation tests cover each new block's bounds and the expanded-step limit. A dry run reported waits and a repeat's call count without calling Home Assistant. Through the fake Home Assistant and the shared client, a delay survived an app restart and a `state_changed` event woke the following `wait_for`; each action reached Home Assistant once. Headless Chrome rendered a waiting run on the task page.
- Follow-up 3 · `go test -race ./internal/...` passed three consecutive runs. `make lint`, `make test`, `npm run lint`, and `npm run build` passed. Cross-built the binary for Linux ARM64 and the task tests for Windows AMD64 with `CGO_ENABLED=0`. Template tests cover: a built-in template instantiated with a default and created through its preview token, with its provenance on the task and its revision history; a revision through the template recording new values; required, unknown, out-of-range, wrong-domain, and wrongly typed parameters; saving, replaying, refusing a stale version, and instantiating the latest or a pinned version; integer substitution into a repeat count and into text; and refusing undeclared placeholders, unused parameters, bodies that are invalid with their defaults, and changes to built-in templates. Notification tests cover: preview refusing a service outside the allowlist, one Home Assistant does not offer, or a non-notify service; a failed run notifying once with a link while the next failure in the hour is suppressed; a missed occurrence whose failed notify call was recorded and not retried; a blocked task's notification refused after the allowlist narrowed; a notification interrupted by a restart recorded as failed; and a task without `on_problem` recording nothing. With a mock OpenAI server and the fake Home Assistant, a chat turn saved a template with `on_problem`, instantiated it, and created a task. Its refused action sent exactly one notification without an `entity_id`, and a restart did not resend it. Headless Chrome rendered the templates list, a task's template provenance, and its notifications.
