# Task system design

The Agent is the authoring interface for my-home tasks. A person describes an automation in chat, the model assembles a structured definition, and a Go tool validates and saves it. A separate Go runtime schedules and executes the saved definition. The Tasks page shows what was created, what is waiting or running, and what happened on each execution.

The runtime can run inside `my-home serve` initially. It has its own lifecycle, durable storage, scheduler, and workers. It does not need the chat session, browser, OpenAI API, or an MCP connection after the task is committed. Closing an Agent session does not affect its tasks.

## Home Assistant as the reference model

| Home Assistant concept | Design for my-home |
| --- | --- |
| Triggers with IDs and trigger data | Named triggers feed runs with a record of the originating schedule, event, and relevant values. Multiple triggers can start the same task. |
| Conditions | A task can gate all actions with a condition, and individual steps can check their own conditions. Conditions can combine current state and trigger context. |
| Ordered actions and script building blocks | Use an ordered sequence with nested branches. Add durable waits, bounded repeats, parallel branches, and reusable sequences in later versions using the same step model. |
| Execution modes and traces | Begin with single execution and bounded queuing. Record why a run started, why a branch was selected, and what each action returned. |
| Blueprints | Later, let the Agent instantiate a versioned template with typed inputs. A saved task keeps the definition produced at creation time. |

Home Assistant documents triggers, conditions, and action building blocks separately. It also provides execution modes and traces to explain overlapping runs and skipped actions. These are the concepts to carry into my-home. [Triggers](https://www.home-assistant.io/docs/automation/trigger/) · [Conditions](https://www.home-assistant.io/docs/automation/condition/) · [Building blocks](https://www.home-assistant.io/docs/automation/building-blocks/) · [Execution modes](https://www.home-assistant.io/docs/automation/modes/) · [Troubleshooting and traces](https://www.home-assistant.io/docs/automation/troubleshooting/) · [Blueprints](https://www.home-assistant.io/docs/blueprint/schema/)

Two first-class capabilities are central to this design. An **immediate task** creates exactly one occurrence when activated. A **stop policy** belongs to the task and decides when it stops accepting work, independent of any condition that decides whether a particular run should act. The saved definitions use a my-home schema. An Agent may translate a Home Assistant automation into that schema, with unsupported steps called out before it saves anything.

## Components and ownership

```mermaid
flowchart LR
  Chat[Agent chat] --> Tools[Go task tools]
  Tools --> Service[Task service and validator]
  Service --> Store[(SQLite)]
  Clock[Clock and calendar scheduler] --> Admission[Run admission]
  HA[Home Assistant] --> Events[WebSocket event source]
  Events --> Admission
  Events --> Feed[Light Events page]
  Admission --> Store
  Store --> Workers[Go workers]
  Workers --> Adapter[Home Assistant state and action adapter]
  Adapter --> HA
  Workers --> Store
  Store --> Monitor[Tasks and run history UI]
```

| Component | Owns |
| --- | --- |
| **Task service** | Validation, definition revisions, activation and cancellation, action allowlist checks, mutation deduplication, and read models for the UI and agent. |
| **Scheduler** | Computes the next clock occurrence, restores schedules after restart, and submits due occurrences. Event subscriptions submit through the same admission path. |
| **Run admission** | Atomically checks the task state, stop policy, duplicate occurrence, task gate, and overlap policy, then records a run and reserves any run budget, or records why the occurrence was suppressed. |
| **Workers** | Claim jobs, take the input snapshot, recheck the task gate, evaluate step conditions, execute typed steps, and write outcomes and traces. |
| **Home Assistant adapter** | Resolves entities, maintains the state cache, subscribes to events, and sends registered service calls using credentials configured in Go. |
| **Tasks UI** | Shows definitions, status, next run, upcoming stop, execution history, and health. Pause, resume, and cancel call the task service. Creation and definition edits go through Agent chat. |

In this repo, put the domain and runtime in `internal/tasks`, expose monitoring and lifecycle routes through `internal/api`, and register authoring tools with `internal/agent`. The wiring work is larger than adding packages:

- **Split a client from the handler.** `internal/homeassistant` is currently an HTTP handler that opens one upstream WebSocket per browser stream and calls the REST API from a single hard-coded toggle route. Move connection, authentication, subscription, the state cache, and service calls into a `Client` with no HTTP handler dependencies. The Light Events page then consumes a filtered feed from the server-owned subscription.
- **Construct long-lived components once.** `api.NewRouter` currently builds each handler from `os.Getenv` on every router construction. Build the Home Assistant client, task store, task service, and runtime in `server.App`, and pass them into the router and the agent.
- **Give the server a lifecycle.** Add `Start(ctx)` and `Stop(ctx)` to `server.App`, called from `cmd/app/serve.go` around the HTTP server, so the runtime starts before requests are served and drains after the HTTP server shuts down.
- **Inject task tools into the agent.** `nativeTools(appName, buildVersion)` becomes a constructor that also receives the task service and the session's owner ID, so tools can record provenance.

## Definition, trigger, and stop policy

A task has a stable ID and one current revision. A revision contains its schema version, name and optional description, triggers, typed inputs, an optional task gate, action sequence with step conditions, stop policy, and execution policy. Store the creator and originating tool operation as provenance. Go assigns the task ID, revision, timestamps, and initial state. Creation can also save a draft when the user explicitly asks to prepare a task for later. Relative times and duration limits anchor when the draft is activated.

### Trigger blocks

| Trigger | Semantics |
| --- | --- |
| **Immediate** | Activation and creation of the single occurrence happen in one transaction. A worker claims it as soon as capacity allows. |
| **Timed once** | An absolute timestamp runs once. A relative delay, such as “in 20 minutes,” resolves to an absolute timestamp when the task is activated. Retries and restarts keep that timestamp. |
| **Recurring interval** | A fixed elapsed-time cadence anchored at activation or at a specified start. A slow run does not move the cadence. |
| **Recurring calendar** | A local-time rule such as weekdays at 7:00 a.m., with an IANA time zone. Store the rule and the next UTC occurrence. Start with daily and weekly rules. Add monthly rules and validated cron syntax when needed. |
| **Home Assistant event** | Match a named event type and typed fields. Start with `state_changed`, entity IDs, and optional old/new state filters. Attribute comparisons and numeric threshold crossings can use the same event model. A threshold crossing compares the previous and current values. |

Triggers in a list are **OR**. Each admitted occurrence creates one run, with its trigger ID available to conditions and branches. “Run now and then every weekday” has an immediate trigger and a calendar trigger. “When motion starts and the room is dark” has a motion trigger and a task gate that checks current light level. A true multi-event rule such as “motion in both rooms within two minutes” needs explicit correlation and a time window. Add it as a separate trigger block once the simpler model is working.

A state transition can constrain both ends, such as `off → on`, so an attribute-only update does not accidentally trigger motion logic. Debounce and cooldown are optional trigger settings. A requirement such as “no occupancy for ten minutes” is a persistent timer tied to a known state. It is cancelled on a contrary transition, and the state is checked again when it fires.

### Stop rules

| Rule | When no more work is admitted |
| --- | --- |
| **Once** | The first occurrence is admitted. Derived automatically when every trigger is finite (immediate or timed once), so the author does not state it. Set explicitly for “the next time motion starts.” |
| **Never** | There is no automatic stop. Use it for recurring or event-driven tasks. |
| **After N runs** | The Nth occurrence is admitted. For example, “check every morning for ten runs.” |
| **After a duration** | The activation timestamp plus an elapsed duration. “For ten days” means ten 24-hour periods unless the user requests a calendar end. |
| **Until a date or time** | An exclusive cutoff. Resolve a local date in the task’s time zone and show the exact cutoff. “Through Friday” ends at the start of Saturday in that zone. |

Allow combining a run limit and a cutoff, with the first limit reached taking effect. A finite trigger set can also exhaust naturally.

### Task gate and budget

Conditions come in two kinds, and only one of them consumes budget:

- The **task gate** is the top-level `condition`. It decides whether an occurrence becomes a run at all. Admission evaluates it against a fresh snapshot. A false gate records the occurrence as **suppressed (gate)** with the evaluated values, and consumes no budget. An indeterminate gate is also suppressed, with the reason recorded. The worker evaluates the gate again when it starts the run, because a queued run can start later than it was admitted. A false recheck ends the run as **skipped (gate recheck)**, and that run has consumed budget.
- **Step conditions** guard individual steps and branches inside a run that has already been admitted and counted.

Count **admitted runs**, including runs that later skip a step, fail, or are cancelled. Retries of an existing run, duplicate events, gate suppressions, and overlap suppressions do not consume budget. A separate success-count rule can be added if requested later.

This is what makes “the next time motion starts while the room is occupied” work with a once policy. Motion in an empty room is suppressed by the gate, and the task stays active until motion starts in an occupied room. For “on every motion, for ten runs, if occupied,” the same rule keeps empty-room motion from using up the ten runs. A user who wants every trigger to count, whether or not it acts, writes the check as a step condition instead of a gate, and the Agent explains the difference whenever a request has both a run limit and a condition.

The final admitted run can finish after a run limit is reached. A **time cutoff** prevents queued work from starting at or after the cutoff. Already-running work can finish unless the user cancels the task. The UI shows both why admission stopped and whether any work is still running.

## Inputs, conditions, and actions

**Inputs** are named Home Assistant reads. Each selects an entity state or an attribute, declares its type, and specifies units when needed. Deduplicate reads within a snapshot. Capture values and read times at run start.

Inputs read from a **state cache** in the Home Assistant client, not from one REST call per input. The cache is filled by `get_states` after each successful connect and kept current by the shared `state_changed` subscription. A snapshot copies the cached values for the task's inputs along with the cache's sync status. An unchanged state is valid however long ago it last changed: a motion sensor that has been `off` for three days is not stale. **Stale** means only that the cache cannot vouch for the value: the connection is down, or a reconnect has not yet finished its resync. Record both when a value was captured and the entity's own `last_changed` and `last_updated`, so a trace can show each. Trigger values remain available separately, so a task can both identify the event and verify what is true now. An explicit refresh step can take a new snapshot after a wait or action.

A task can also use a typed state guard on its action target. A direct request such as “turn off the office desk light now” can read the light first and skip if it is already off. Conditions support equality, numeric comparisons, membership, presence, time windows, trigger IDs, and nested `all`, `any`, and `not`. Numeric comparisons convert values explicitly and check compatible units. Treat missing, stale, `unknown`, or `unavailable` required values as indeterminate. An indeterminate task gate suppresses the occurrence, as described under [Task gate and budget](#task-gate-and-budget). A step or branch that needs an indeterminate value produces an input error without dispatching its actions. A branch can explicitly test availability when it needs a fallback. Home Assistant distinguishes a trigger that reacts at a point in time from a condition that checks what is true when evaluated. [Home Assistant automation conditions](https://www.home-assistant.io/docs/automation/condition/)

**Actions** are typed steps backed by Go handlers. The first registry should support `light.turn_on`, `light.turn_off`, and `climate.set_temperature`. A step has a stable ID, a typed target and parameters, and optional condition and error behavior. Targets resolve to entity IDs. Resolve rooms or friendly names during authoring, show the selected entities, and persist those IDs so a later room change does not silently expand the target. Validate thermostat units, supported parameters, and device limits. Prefer explicit on/off commands for automated steps because an ambiguous retry of a toggle can reverse the intended result. Home Assistant exposes device control through action calls, and climate devices may support different capabilities. [Home Assistant REST actions](https://contributors.home-assistant.io/core/internals/rest-api/#post-apiservicesdomainservice) · [Climate actions](https://www.home-assistant.io/integrations/climate/#list-of-actions)

Start with sequential service calls, per-step guards, and nested `if/else` or ordered `choose` branches. In `choose`, run the first matching branch, or the optional default if each condition is false. Use separate guarded steps when multiple matching branches should run. The default on confirmed action failure is to stop the sequence. Explicit continue-on-error records the error and allows later steps. A run that already changed one device keeps that partial outcome visible.

Extend the step registry with scene activation, calling an existing Home Assistant script, explicitly authorized other actions, persisted delays or waits with timeouts, and bounded repeats. Delay and wait steps should checkpoint before releasing the worker. Restarting Go must not silently reset the wait or resend a completed action. Parallel branches and reusable sub-sequences need explicit ordering, conflict, and failure semantics before they are enabled. Agent-generated definitions are declarative data. Go compiles them to known blocks, with finite depth and step counts.

### Example definition

This is a proposed my-home YAML representation of the same data the tool accepts as JSON. YAML is a display format in the UI and the doc. Users who paste YAML go through the import path in [Agent authoring](#agent-authoring-and-task-operations), which translates it and previews the result; the runtime stores and validates only JSON. The occupancy and climate entity IDs are illustrative. It runs after motion only when the office is occupied, turns on the desk light, and additionally sets the thermostat when the office is below the specified temperature.

```yaml
schema_version: 1
name: Light and warm the occupied office
triggers:
  - id: office_motion
    type: ha_state_changed
    entity_id: binary_sensor.office_motion
    from: "off"
    to: "on"
inputs:
  - id: occupied
    type: ha_state
    entity_id: binary_sensor.office_occupancy
    value_type: string
  - id: temperature
    type: ha_attribute
    entity_id: climate.office
    attribute: current_temperature
    value_type: number
    unit: "°C"
condition:
  op: eq
  input: occupied
  value: "on"
actions:
  - id: turn_on_desk_light
    type: ha_service
    service: light.turn_on
    targets: [light.office_desk_light]
  - id: warm_office_if_cold
    type: if
    condition:
      op: lt
      input: temperature
      value: 19
    then:
      - id: set_office_temperature
        type: ha_service
        service: climate.set_temperature
        targets: [climate.office]
        units:
          temperature: "°C"
        parameters:
          temperature: 21
stop:
  max_runs: 10
  after_duration: 240h
execution:
  overlap: single
```

`parameters` maps one-to-one to the Home Assistant service data. `climate.set_temperature` has no unit field, so the unit sits alongside as `units`, keyed by parameter name. The adapter converts each value to the unit Home Assistant expects for that entity and sends only service parameters the target supports. The top-level `condition` is the task gate: motion in an unoccupied office is suppressed and does not count toward `max_runs`. The gate and the heating branch read from the run snapshot. If the heating decision cannot be evaluated after the light has already turned on, the trace records the partial execution.

## Agent authoring and task operations

The Agent first resolves entity IDs, time zones, units, and stop rules using typed tools. “Office light” may map to several entities, and “Friday” may need a time or end-of-day interpretation. Ask about genuinely ambiguous intent. Where there is a clear default, include it in the task summary. A clear request such as “turn the desk light off in 20 minutes” can go directly through validated creation. A request to explore possibilities can return a preview without committing a task.

| User path | What the authoring tools produce |
| --- | --- |
| “Turn off the desk light now” | One immediate occurrence with a target-state guard and a once policy. |
| “In 20 minutes” or “at 10 p.m.” | One timed occurrence with the resolved timestamp and time zone in the response. |
| “Every weekday for ten runs” | A recurring calendar trigger and a run limit. |
| “The next time motion starts, if the room is occupied” | A state-transition trigger, a live occupancy check as the task gate, and a once policy. Motion in an empty room is suppressed, so the task waits for motion in an occupied room. |
| “Whenever the office is occupied, through Friday” | An event trigger, the appropriate transition or duration semantics, and a resolved exclusive cutoff. |
| “If it’s cold, heat the room, otherwise just turn on the desk light” | An ordered conditional sequence with the specified targets and units. |
| “Prepare the evening routine and leave it disabled” | A validated draft with no scheduled occurrence. Agent activation starts its schedule or queues its immediate run. |
| “Move that task to 8 a.m.,” “copy it for the living room,” or “stop after five more runs” | A revision of a selected task or a new copy. A change framed as “five more” resolves against the current admitted count. |
| User supplies YAML, a blueprint, or an existing Home Assistant automation | The Agent translates the supported portion into a preview. Unsupported behavior is surfaced before creation. Templates can later substitute typed parameters and use the same validator. |

Expose `find_home_entities`, `list_task_capabilities`, `preview_task`, `create_task`, `revise_task`, `list_tasks`, `get_task`, and lifecycle operations such as `activate_task` and `cancel_task`. Preview checks structure, target capabilities, timing, policy, and optional read-only input evaluation. Return the normalized definition, next eligible occurrence when calculable, and warnings or field-level errors. Preview never reserves a run or calls a device action.

**Fit the agent loop's limits.** The current loop allows 5 model rounds and 8 tool calls per turn, 10 seconds per tool call, 12 KiB of tool output, and 75 seconds per turn (`internal/agent/agent.go`, `internal/agent/http.go`). Resolving entities, previewing, and creating takes at least three rounds, and a revision adds a lookup. Design the tools to fit:

- `find_home_entities` returns each match's supported actions, parameter ranges, and units, so authoring does not need a separate capability call per entity. `list_task_capabilities` describes the schema and step registry, not individual entities.
- Every task tool returns compact JSON under a fixed byte budget, with pagination or a `truncated` flag. The loop's `limitText` cuts output mid-document, which would hand the model malformed JSON.
- `create_task` accepts `preview_token` from a successful preview, so a reviewed definition is created without being sent and validated twice.
- Raise `maxToolRounds` to 6 if authoring traces show it is needed. Do not raise the per-tool timeout: task tools only touch SQLite and the state cache.

On successful creation, return the durable task ID, revision, status, next run or trigger summary, stop rule, and a link to its monitoring page. An immediate task reports **queued** until execution completes. The Agent can use the run query to report a later outcome.

**Prevent duplicate tasks when a turn fails after commit.** Today a turn that fails, including one that times out after a tool has run, returns no history, and the session keeps no record of the tool call. The user sees an error and sends the message again, the model has no memory of the first `create_task`, and a model-generated call ID would not match. Three changes close this:

1. **Key on the user's turn.** The agent passes an operation key derived from the session ID and the user-message sequence number into mutating task tools, alongside the tool's content hash. A repeat call with the same key and content returns the existing task. The model never sees or supplies the key.
2. **Keep committed results.** When a turn fails after a mutating tool has committed, the session still appends the user message, the tool call, and its result, and the error reply names the created task. The next turn's model then knows the task exists.
3. **Check recent provenance.** Before creating, `create_task` looks for a task from the same session with an equivalent normalized definition created in the last few minutes, and returns it with a `possible_duplicate` warning instead of creating another. The Agent asks the user before creating a deliberate second copy.

Two deliberately separate requests can still create two tasks.

Use revisions or an expected version to keep edits from overwriting concurrent changes. Attach each admitted run to the revision it will execute. Apply edits to future occurrences, and make any replacement of queued runs explicit. Cancellation identifies the task by ID after name resolution. The UI may pause, resume, or cancel an existing task. It can link to Agent chat for authoring or editing.

## Runtime behavior and recovery

- **Persistence.** Use SQLite for task definitions and revisions, next occurrences, admission records, runs, and step attempts. Atomically persist admission and cursor advancement. A uniqueness key on task, trigger, and occurrence prevents scheduler races and retry duplicates. Clock occurrence IDs come from the intended scheduled instant.
- **Event occurrence keys.** Home Assistant `state_changed` events have no unique event ID, and `context.id` is shared by every event in one context: a light group turning on four bulbs produces four events with the same context. Key an event occurrence on `(context.id, entity_id, new_state.last_updated)`. For other event types, use `(event_type, context.id, time_fired)` plus a hash of the matched fields.
- **SQLite driver and file.** Release builds cross-compile to five OS and architecture targets through GoReleaser with no per-target C toolchain, which leaves CGO off, so use a pure-Go driver: `modernc.org/sqlite`. Open one database at `data/my-home.db` by default, configurable as `tasks.database_path`. The `data/` directory is already created by `my-home init` and ignored by git. Enable WAL mode, `foreign_keys`, and a `busy_timeout`. Allow one writer connection, used by admission and run updates, and a small read pool for the UI. Apply numbered, embedded SQL migrations at startup inside a transaction, and refuse to start when the database is newer than the binary.
- **Event connection.** Keep one server-owned Home Assistant WebSocket subscription for the instance. Route matching events by source, event type, and entity. Track connection health and reconnect with backoff. After a reconnect, subscribe before calling `get_states`, and mark the state cache synced only when that snapshot has been applied. Gates and inputs read as stale until then. Treat changes while disconnected as unobserved. Do not synthesize a transition from the resync snapshot. A task that depends on a held state needs a policy for restarting its hold timer after a gap. [Home Assistant WebSocket subscriptions](https://contributors.home-assistant.io/core/internals/websocket-api/#subscribe-to-events)
- **Time and missed runs.** Persist absolute instants in UTC and retain the schedule’s time zone. For a calendar time skipped by daylight saving, skip that occurrence. For a time that repeats, use the first occurrence once. Default to skipping missed recurring occurrences after downtime. Every clock trigger has a **late grace window**, 15 minutes by default and adjustable per trigger. An occurrence found due within the window after a restart or a stall runs late. Beyond the window it is recorded as **missed** and does not run. This applies to timed-once triggers too: “turn off the desk light at 10 p.m.” does not fire at 3 a.m. after an outage. A missed timed-once occurrence completes the task with that outcome, and the Tasks list shows it as a recent failure. Immediate occurrences have no window, because they are admitted at activation. Record lateness and missed occurrences for diagnosis.
- **Concurrency.** Default to `single` so a new occurrence is suppressed while the task already has queued or running work. Offer a bounded FIFO `queued` mode for tasks that need to honor each admitted event. Recheck the task gate when the worker starts. Add restart and parallel modes only after their behavior for active device calls is defined. Separate tasks can target the same device. Serialize conflicting writes in the adapter and record their order. Suppress duplicate events and use transition filters or cooldowns to limit feedback when an action changes a watched entity.
- **State and cancellation.** Task state is distinct from run state. Both are defined in [Task and run state machines](#task-and-run-state-machines). Device calls already sent before a cancellation may still take effect.
- **Crash recovery and retries.** The first release runs one runtime inside the server process, so it does not need renewable leases. A claimed run records `state = running` and the process's boot ID. At startup, before admitting anything, every run still `running` under an earlier boot ID becomes **interrupted** and is reconciled as described in the run state table. Keep `claimed_by` and `claimed_at` columns so leases can be added when a separate runtime process is introduced. Workers recheck task state before dispatching each step. Write an attempt record before a device call and record the result afterward. A crash between those writes can leave the device outcome uncertain. Reconcile with device state where possible and replay only steps whose policy permits it. For non-idempotent operations, avoid automatic retry after an ambiguous dispatch. Retry attempts record their own status and stay on the same run ID. Multiple successful device calls are not a transaction and cannot be rolled back automatically.
- **Startup and shutdown.** Reconcile interrupted runs and apply the late grace window to queued work before admitting new occurrences. On shutdown, stop taking work and give current workers a bounded drain period. Persist unresolved attempts so the next process can explain or reconcile them. Run a single local runtime in the first release. The storage and claim boundary leave room for a separate process later without changing the task format.
- **Access and audit.** my-home has no user accounts and no server authentication, and it holds one Home Assistant token. The first release does not pretend otherwise:
  - **Action allowlist instead of per-user permissions.** Configuration lists the allowed services (`tasks.allowed_actions`, default `light.turn_on`, `light.turn_off`, `climate.set_temperature`) and the allowed entities (`tasks.allowed_entities`, entity IDs or `domain.*`, default `light.*` and `climate.*`). The task service checks both when validating a definition, and the runtime checks again at dispatch, so narrowing the allowlist takes effect for existing tasks. A task whose targets fall outside it becomes **blocked**.
  - **Pseudonymous provenance.** Record the creator as the agent owner-cookie ID and the session ID. The UI shows “this browser” or “another browser,” not a person's name.
  - **Same-origin mutations.** Pause, resume, cancel, and any other mutating task route uses `http.CrossOriginProtection`, as the agent routes already do.
  - **Trusted network only.** Anyone who can reach the server can create tasks through the Agent. Adding authentication is a prerequisite for exposing my-home beyond a trusted network, and is outside this design.

  The runtime uses server-managed Home Assistant credentials. Keep credentials out of task definitions and traces. Validate imported content as data. Record the actor, source operation, revision, and lifecycle changes. Keep configurable retention for run traces and redact sensitive inputs in the UI.

## Task and run state machines

```mermaid
stateDiagram-v2
  [*] --> draft: create (draft requested)
  [*] --> active: create
  draft --> active: activate
  active --> paused: pause
  paused --> active: resume
  active --> blocked: target or action no longer valid
  blocked --> active: revise or resume after recheck
  active --> draining: stop policy reached, work outstanding
  active --> completed: stop policy reached, nothing outstanding
  draining --> completed: last outstanding run ends
  paused --> completed: time cutoff passes
  draft --> cancelled: cancel
  active --> cancelled: cancel
  paused --> cancelled: cancel
  blocked --> cancelled: cancel
  draining --> cancelled: cancel
  completed --> [*]
  cancelled --> [*]
```

| Task state | Admits occurrences | Starts queued runs | Notes |
| --- | --- | --- | --- |
| **draft** | No | — | Has no schedule. Relative times and durations anchor at activation. |
| **active** | Yes | Yes | Activating a task with an immediate trigger admits that occurrence in the same transaction. |
| **paused** | No | No | Queued runs are kept. Elapsed stop durations keep advancing. On resume, queued runs and due clock occurrences follow the late grace window and the cutoff. |
| **blocked** | No | No | Records a reason: a target entity missing from Home Assistant, a target or action outside the allowlist, or a revision that no longer validates. The UI shows the reason and the fix. |
| **draining** | No | Yes | The run limit was reached or the trigger set is exhausted, and admitted work is still queued or running. A time cutoff does not drain: queued runs that have not started by the cutoff become **expired**. |
| **completed** | No | No | Terminal. Records which stop rule ended the task. |
| **cancelled** | No | No | Terminal. Queued runs become **cancelled**. A running run is asked to stop before its next step and keeps its own outcome. |

Occurrences that do not become runs are recorded on the occurrence, not as runs: **suppressed (gate)**, **suppressed (overlap)**, **duplicate**, **missed** (outside the grace window), and **after stop**.

| Run state | Meaning | Next |
| --- | --- | --- |
| **queued** | Admitted and counted against the budget. | **running** when claimed; **cancelled** if the task is cancelled; **expired** if a cutoff passes first. |
| **running** | Claimed by a worker under the current boot ID. | One of the outcomes below; **interrupted** if the process stops. |
| **interrupted** | Transient, set at startup for a run left running under an earlier boot ID. | No step dispatched: back to **queued** if within the late grace window, otherwise **expired**. A step attempt without a recorded result: compare the device state with the step's intended state. A match records the step as succeeded and the run continues or finishes. No match, or no way to compare, ends the run as **uncertain**. |
| **succeeded** | Every step that ran succeeded. Skipped step conditions are part of a successful run. | Terminal. |
| **skipped** | The task gate rechecked false when the worker started. | Terminal. |
| **failed** | An input error or action failure before any device changed. | Terminal. |
| **partial** | A failure after at least one device call succeeded. | Terminal. |
| **cancelled** | Removed from the queue, or stopped between steps by cancellation. | Terminal. |
| **expired** | Never started before the cutoff or grace window. | Terminal. |
| **uncertain** | A device call may or may not have taken effect. Never retried automatically for non-idempotent steps. | Terminal. |

## Monitoring UI

The **Tasks** list shows the title, creator, trigger summary, next run or waiting event, admitted-run count and limit, cutoff, and last outcome. Filter by task state and recent failures. Show Home Assistant connectivity separately so a disconnected event source is visible even when a task has no recent runs.

A task detail page shows the normalized definition, revision history, pause/resume/cancel controls, and a timeline of occurrences and runs. A run trace shows the trigger, observed inputs and read times, condition results, chosen branch, step attempts, and errors. For actions, distinguish the service acknowledging the call from the device state subsequently being observed. Show suppressed, missed, and duplicate occurrences separately from admitted run counts. A dry-run trace shows which actions would be attempted with the sampled inputs. Live updates can begin with polling and later use a shared stream if needed.

**Failure visibility.** A failed task is otherwise visible only to someone who opens the Tasks page. In the first release, show a count of unacknowledged **failed**, **partial**, **uncertain**, **missed**, and **blocked** outcomes on the Tasks entry in the navigation, and let the user acknowledge them. Later, add an optional task-level `on_problem` setting that calls an allowlisted Home Assistant `notify.*` service through the same adapter. It runs outside the task's own step sequence and budget, and a failure to notify is recorded but never retried in a loop.

## Delivery and acceptance

1. **First end-to-end slice.** The scope is fixed below. Prove that “turn off the office desk light in one minute if it’s on” survives an app restart and completes exactly one logical run after the Agent session is closed. Also prove that resending a message after a turn timed out following `create_task` does not create a second task, and that a timed-once occurrence found due beyond its grace window is recorded as missed and not run.
2. **Recurring and event-driven tasks.** Add event triggers on the shared subscription, calendar and interval triggers, the remaining stop policies, the `queued` overlap mode, cooldown rules, thermostat actions, and nested conditional sequences. Exercise a mixed schedule/event definition, a gated event task with a count limit, a cutoff, and cancellation during an active run.
3. **Authoring and composition.** Add revisions, copies, template instantiation, dry run, richer entity resolution, persistent waits or bounded repeats, and problem notifications. Add parallel execution and broader Home Assistant action coverage only as typed handlers are implemented.

### First-slice scope

| Area | Included in the first slice |
| --- | --- |
| **Schema v1 subset** | Triggers: `immediate`, `timed_once`. Inputs: `ha_state`, `ha_attribute`. Task gate and step conditions: `eq`, `ne`, `lt`, `le`, `gt`, `ge`, `in`, `available`, `all`, `any`, `not`. Actions: `ha_service` with `light.turn_on` and `light.turn_off`, and `if` with `else`. Stop: derived `once`. Execution: `single`. The validator rejects any other field with a field-level error naming it, so later versions add blocks without reinterpreting saved definitions. |
| **Home Assistant** | The extracted client, one shared subscription, the state cache with sync status, and the Light Events page on the shared feed. Event triggers are not exposed yet. |
| **Tables** | `schema_migrations`, `tasks` (ID, state, state reason, current revision, created at and by), `task_revisions` (task, revision, definition JSON, provenance, operation key), `occurrences` (task, trigger, occurrence key, due or fired at, outcome, run ID; unique on task, trigger, and key), `runs` (task, revision, state, boot ID, claimed at, input snapshot, gate result, outcome), `step_attempts` (run, step ID, attempt, started at, request, result, observed state). |
| **Agent tools** | `find_home_entities`, `preview_task`, `create_task`, `list_tasks`, `get_task`, `cancel_task`. Preview ships in this slice because ambiguous requests depend on it. |
| **HTTP routes** | `GET /api/tasks`, `GET /api/tasks/{id}`, `GET /api/tasks/{id}/runs`, `GET /api/runs/{id}`, and `POST /api/tasks/{id}/pause`, `/resume`, and `/cancel`, with origin protection on the `POST` routes. |
| **UI** | The Tasks list, a task detail page with run traces, pause/resume/cancel, Home Assistant connectivity, and the problem count in the navigation. |
| **Configuration** | `tasks.database_path`, `tasks.allowed_actions`, `tasks.allowed_entities`, `tasks.late_grace` (default `15m`), and `tasks.shutdown_drain` (default `10s`). |

### Non-goals

- User accounts, authentication, and per-user permissions.
- More than one runtime process or more than one Home Assistant instance.
- Creating or editing definitions in the Tasks UI. Authoring stays in Agent chat.
- Catching up missed recurring occurrences after downtime.
- Rolling back device changes after a partial run.
- Writing tasks back into Home Assistant as automations, or keeping the two in sync.
- `restart` and `parallel` overlap modes, and parallel step branches, until their semantics are defined.

### Testing

Use an injectable clock and a mock Home Assistant adapter to cover timezone boundaries, late grace windows, rate bursts, reconnect gaps and cache resync, interrupted-run reconciliation, gate suppression and budget counting, duplicate tool calls and failed-turn retries, uncertain action outcomes, and condition evaluation with unavailable inputs. Add integration tests that create through the Agent tool, inspect the trace through the monitoring API, and execute with OpenAI and MCP unavailable. Use a dedicated test entity for an optional live Home Assistant check.
