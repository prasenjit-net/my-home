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

This work is outside the five-phase stack and starts from `main` once the stack merges.

- Add revision and copy tools, reusable templates, dry runs, and persistent waits or bounded repeats. Deliver problem notifications through configured Home Assistant actions.
- Check pinned run revisions, wait recovery, template validation, and notification failure handling. Implement parallel or restart execution only after their conflict semantics are specified.

## Verification log

Record commands and results here as each phase is completed. Run all tests applicable to the changed layers before marking a phase done. Use localhost mocks and fake clocks for tests that could otherwise change a real Home Assistant device.

- Phase 0 · Parsed the revised YAML example with Ruby YAML and verified Markdown whitespace and the PR bases.
- Phase 1 · `go test -race ./internal/tasks`, `go vet ./internal/tasks`, and `make test` passed.
- Phase 2 · `make test`, `make lint`, and `go test -race ./internal/tasks ./internal/config` passed. Cross-compiled the task tests for Linux ARM64 with `CGO_ENABLED=0`. SQLite tests cover reopening the database, refusing a newer schema, deduplicating authoring and admission, preserving the once budget on suppression, cancellation, and recovering runs with or without a recorded step attempt.
- Phase 3 · `go test -race ./internal/...`, `make lint`, and `make test` passed, and the race-enabled task tests passed five consecutive runs. Cross-built the binary for Linux ARM64 and the task tests for Windows AMD64 with `CGO_ENABLED=0`. A fake Home Assistant server (`internal/homeassistant/hatest`) covers the shared subscription, resync after a dropped connection without synthesized transitions, rejected tokens, the Light Events feed, the office light toggle, and definite versus ambiguous service failures. Runtime tests with a controlled clock cover exactly one run across a restart, a timer missed beyond its grace window, the gate waiting for cache sync, gate recheck skips, rejected and ambiguous actions, an allowlist narrowed after creation blocking the task, cancellation between steps, and drain abandonment reconciled by the next process against device state. `my-home serve` started the runtime, served the status route, and shut down cleanly on SIGINT.
- Phase 4 · `go test -race ./internal/...`, `make test`, `npm run lint`, and `npm run build` passed, and the end-to-end server and agent tests passed three consecutive race-enabled runs. Cross-built for Linux ARM64 with `CGO_ENABLED=0`. With a mock OpenAI server and the fake Home Assistant, a chat turn found the desk light, previewed, and created a one-minute task. The test then closed the session, restarted the app with the clock advanced, observed exactly one succeeded run with its gate, dispatch, and observed-state trace through `/api/runs/{id}`, and confirmed a single Home Assistant call. The same test recorded a timer missed during downtime as a problem and acknowledged it. A turn that failed after `create_task` kept the committed exchange, named the task in the error, and a resend returned `possible_duplicate` instead of a second task. Cross-origin lifecycle requests were refused. Headless Chrome rendered the Tasks list and a task detail page against a seeded server.
- Phase 5 · `go test -race ./internal/...` passed three consecutive runs, and the end-to-end event test passed eight. `make lint`, `make test`, `npm run lint`, and `npm run build` passed. Cross-built the binary for Linux ARM64 and the task tests for Windows AMD64 with `CGO_ENABLED=0`. Clock tests in America/Los_Angeles skip 02:30 on 2026-03-08 and run 01:30 once, at its first instant, on 2026-11-01. With a controlled clock, an hourly task skipped the hours it was down instead of catching up, kept its cadence after a slow run, and completed at its run limit without planning past it. A gated event task counted only admitted runs toward `max_runs`, and the single overlap policy suppressed an event while a run was queued. Queued overlap filled `max_queued`, ran in FIFO order one run at a time, and applied the cooldown from the last admitted run; a repeated event key was recorded once. An exclusive `until` cutoff expired a queued run and did not plan the occurrence due at the cutoff, in a task with mixed immediate and interval triggers. A `choose` step selected the branch for the trigger that fired and converted 69.8 °F to 21 °C for a Celsius Home Assistant, verifying the result against device state; a temperature outside the device range, or an unknown Home Assistant unit, was not dispatched. A version-3 database migrated with its history intact and its foreign keys enforced. Through the fake Home Assistant and the shared client, a live transition admitted a run, a change made during a dropped connection was not admitted after the resync, and the next live transition completed the task at its run limit.
