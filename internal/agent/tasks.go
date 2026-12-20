package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/prasenjit-net/my-home/internal/tasks"
)

// Task tool output stays under this budget so the loop never truncates it
// into malformed JSON.
const maxTaskOutput = 10 << 10

const taskInstructions = ` You can also create my-home tasks: saved automations that the my-home runtime executes later, even after this chat closes.
To author a task: resolve entity IDs with find_home_entities and never guess one; call get_current_time when a request involves clock times, and write absolute timestamps with the user's UTC offset; use a timed_once trigger with "after" for relative delays such as "in 20 minutes"; call preview_task, fix any errors it reports, then call create_task with the preview_token.
Ask only about genuinely ambiguous intent, such as which of several matching lights. State clear defaults in your reply instead.
The top-level condition is a task gate: when it is false the occurrence is suppressed and is not counted as a run. A condition on a step is checked inside a run that already counts. For "turn X off if it is on", add X as an input and gate on it. Use explicit light.turn_on or light.turn_off, never a toggle.
For repeating work use an interval trigger ("every") or a calendar trigger (local "time", optional "days", and the user's IANA "time_zone"); for "when X changes" use ha_state_changed with from or to. Recurring and event tasks need an explicit stop: ask how long or how many times if the user did not say, or use {"never":true} only when the user asked for an indefinite automation. Remember that a run limit counts only occurrences that pass the gate. Use choose for "if A do this, else if B do that", and the trigger condition when steps depend on which trigger fired. For thermostats use climate.set_temperature with "parameters" and state the unit in "units". For "turn it off 10 minutes later" inside one run, use a delay step; for "once the door closes", wait_for with a timeout and say what happens on timeout; to blink or retry a fixed number of times, repeat with a count. Add a refresh step after a delay when a later condition should read current state.
After creating a task, report its name, when it runs, its stop rule, and its monitoring link. If create_task reports possible_duplicate, tell the user that a matching task already exists and ask before creating a copy with confirm_duplicate.
Use list_tasks and get_task to find tasks and report outcomes. Cancel or activate only the task the user identified.
To change a task ("move it to 8 a.m.", "stop after five more runs"), get_task for its definition and revision, edit the definition, call preview_task with task_id, then revise_task with the preview_token. A run limit counts runs admitted under every revision, so "five more" means admitted_runs + 5. Admitted runs that have not started keep their revision; pass replace_queued only if the user wants them replaced. A completed or cancelled task cannot be revised: copy it instead. To copy a task ("the same for the living room"), preview the edited definition without task_id and call create_task with copy_of. To show what a task would do right now without running it, call preview_task with dry_run, and task_id for a saved task.`

type turnKey struct{}

// turn identifies the user message being answered. Mutating task tools derive
// operation keys from it, so the model never sees or supplies them.
type turn struct {
	owner, session string
	sequence       int
}

func withTurn(ctx context.Context, t turn) context.Context {
	return context.WithValue(ctx, turnKey{}, t)
}

func turnFrom(ctx context.Context) (turn, bool) {
	t, ok := ctx.Value(turnKey{}).(turn)
	return t, ok && t.owner != "" && t.session != ""
}

func operationKey(t turn, name string, args map[string]any) string {
	canonical, _ := json.Marshal(args)
	digest := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%s\x00%s", t.session, t.sequence, name, canonical))
	return hex.EncodeToString(digest[:16])
}

func taskTools(service *tasks.Service) []tool {
	schema := func(s string) json.RawMessage { return json.RawMessage(s) }
	definitionSchema := `{"type":"object","description":"A my-home task definition, schema_version 1. Call list_task_capabilities for the block reference."}`
	return []tool{
		{
			definition: toolDefinition{
				name:        "find_home_entities",
				description: "Search Home Assistant entities by words in their entity ID or friendly name. Returns each match's state, the task actions allowed on it, and parameter limits it reports.",
				schema:      schema(`{"type":"object","properties":{"query":{"type":"string"},"domain":{"type":"string","description":"Optional domain such as light"},"limit":{"type":"integer","minimum":1,"maximum":25}},"required":["query"],"additionalProperties":false}`),
			},
			source: "Native · Tasks",
			run: func(_ context.Context, args map[string]any) (string, error) {
				query, _ := args["query"].(string)
				domain, _ := args["domain"].(string)
				matches, truncated, err := service.FindEntities(query, domain, intArg(args, "limit"))
				if err != nil {
					return "", err
				}
				if matches == nil {
					matches = []tasks.EntityMatch{}
				}
				return compact(map[string]any{"matches": matches, "truncated": truncated})
			},
		},
		{
			definition: toolDefinition{
				name:        "list_task_capabilities",
				description: "Describe the task definition schema: trigger, input, condition, and step blocks, the action allowlist, and limits.",
				schema:      schema(`{"type":"object","properties":{},"additionalProperties":false}`),
			},
			source: "Native · Tasks",
			run: func(context.Context, map[string]any) (string, error) {
				return compact(service.Capabilities())
			},
		},
		{
			definition: toolDefinition{
				name:        "preview_task",
				description: "Validate a task definition without saving it. Returns field-level errors, warnings, a summary, the next occurrence, current input values, and a preview_token for create_task, or for revise_task when task_id is given. With dry_run it also reports what a run would do now, from current state, without calling any service. Never runs an action.",
				schema:      schema(`{"type":"object","properties":{"definition":` + definitionSchema + `,"task_id":{"type":"string","description":"Preview the definition as the next revision of this task. Omit the definition to preview the task as it is."},"draft":{"type":"boolean","description":"Save disabled for later activation"},"dry_run":{"type":"boolean"},"trigger_id":{"type":"string","description":"The trigger a dry run simulates; defaults to the first"}},"additionalProperties":false}`),
			},
			source: "Native · Tasks",
			run: func(ctx context.Context, args map[string]any) (string, error) {
				t, _ := turnFrom(ctx)
				taskID, _ := args["task_id"].(string)
				raw, err := definitionArg(args)
				if err != nil && (taskID == "" || args["definition"] != nil) {
					return "", err
				}
				var result tasks.PreviewResult
				if taskID != "" {
					result = service.PreviewRevision(ctx, taskID, raw, t.session)
				} else {
					result = service.Preview(ctx, raw, t.session, boolArg(args, "draft"))
				}
				if boolArg(args, "dry_run") && result.Definition != nil {
					trigger, _ := args["trigger_id"].(string)
					dry, err := service.DryRun(*result.Definition, trigger)
					if err != nil {
						return taskError(err)
					}
					result.DryRun = &dry
				}
				output, err := compact(result)
				if err == nil && len(output) > maxTaskOutput {
					result.Definition, result.Inputs = nil, nil
					if result.DryRun != nil {
						result.DryRun.Inputs = nil
					}
					output, err = compact(struct {
						tasks.PreviewResult
						Truncated bool `json:"truncated"`
					}{result, true})
				}
				return output, err
			},
		},
		{
			definition: toolDefinition{
				name:        "create_task",
				description: "Save a task. Pass the preview_token from a successful preview_task, or a definition. Returns the task ID, state, when it runs, its stop rule, and its monitoring link.",
				schema:      schema(`{"type":"object","properties":{"preview_token":{"type":"string"},"definition":` + definitionSchema + `,"draft":{"type":"boolean"},"copy_of":{"type":"string","description":"The task ID this task copies, recorded as provenance"},"confirm_duplicate":{"type":"boolean","description":"Create even though this session made an identical task recently. Only after the user confirms."}},"additionalProperties":false}`),
			},
			source:   "Native · Tasks",
			mutating: true,
			run: func(ctx context.Context, args map[string]any) (string, error) {
				t, ok := turnFrom(ctx)
				if !ok {
					return "", errors.New("Tasks can only be created from an agent session.")
				}
				request := tasks.CreateRequest{
					Draft: boolArg(args, "draft"), ConfirmDuplicate: boolArg(args, "confirm_duplicate"),
					OwnerID: t.owner, SessionID: t.session, OperationKey: operationKey(t, "create_task", args),
				}
				request.PreviewToken, _ = args["preview_token"].(string)
				request.CopyOf, _ = args["copy_of"].(string)
				if request.PreviewToken == "" {
					raw, err := definitionArg(args)
					if err != nil {
						return "", errors.New("Pass a preview_token or a definition.")
					}
					request.Definition = raw
				}
				result, err := service.Create(ctx, request)
				if err != nil {
					return taskError(err)
				}
				note := fmt.Sprintf("created task %q (%s)", result.Task.Name, result.Task.ID)
				if request.CopyOf != "" {
					note += " as a copy of " + request.CopyOf
				}
				if result.Duplicate {
					note = ""
				}
				return compact(taskResult(result, note))
			},
		},
		{
			definition: toolDefinition{
				name:        "revise_task",
				description: "Save a new revision of a task. Pass the preview_token from preview_task with task_id, or a definition with expected_revision from get_task. The change applies to future occurrences; admitted runs keep their revision unless replace_queued is set. Returns what changed.",
				schema:      schema(`{"type":"object","properties":{"task_id":{"type":"string"},"preview_token":{"type":"string"},"definition":` + definitionSchema + `,"expected_revision":{"type":"integer","minimum":1},"replace_queued":{"type":"boolean","description":"Cancel admitted runs that have not started. Only when the user asks."},"note":{"type":"string","description":"A short reason for the change, in the user's words"}},"required":["task_id"],"additionalProperties":false}`),
			},
			source:   "Native · Tasks",
			mutating: true,
			run: func(ctx context.Context, args map[string]any) (string, error) {
				t, ok := turnFrom(ctx)
				if !ok {
					return "", errors.New("Tasks can only be revised from an agent session.")
				}
				request := tasks.ReviseRequest{
					ExpectedRevision: intArg(args, "expected_revision"), ReplaceQueued: boolArg(args, "replace_queued"),
					OwnerID: t.owner, SessionID: t.session, OperationKey: operationKey(t, "revise_task", args),
				}
				request.TaskID, _ = args["task_id"].(string)
				request.PreviewToken, _ = args["preview_token"].(string)
				request.Note, _ = args["note"].(string)
				if request.PreviewToken == "" {
					raw, err := definitionArg(args)
					if err != nil {
						return "", errors.New("Pass a preview_token or a definition with expected_revision.")
					}
					request.Definition = raw
				}
				result, err := service.Revise(ctx, request)
				if err != nil {
					return taskError(err)
				}
				output := taskResult(result.CreateResult, fmt.Sprintf("revised task %q (%s) to revision %d", result.Task.Name, result.Task.ID, result.Task.Revision))
				output["changes"] = result.Changes
				if result.PinnedRuns > 0 {
					output["pinned_runs"] = result.PinnedRuns
				}
				if result.ReplacedRuns > 0 {
					output["replaced_runs"] = result.ReplacedRuns
				}
				if result.Replayed {
					delete(output, "note")
				}
				return compact(output)
			},
		},
		{
			definition: toolDefinition{
				name:        "activate_task",
				description: "Activate a draft task by ID. Relative delays start counting now.",
				schema:      schema(`{"type":"object","properties":{"task_id":{"type":"string"}},"required":["task_id"],"additionalProperties":false}`),
			},
			source:   "Native · Tasks",
			mutating: true,
			run: func(ctx context.Context, args map[string]any) (string, error) {
				id, _ := args["task_id"].(string)
				result, err := service.Activate(ctx, id)
				if err != nil {
					return taskError(err)
				}
				return compact(taskResult(result, fmt.Sprintf("activated task %q (%s)", result.Task.Name, result.Task.ID)))
			},
		},
		{
			definition: toolDefinition{
				name:        "list_tasks",
				description: "List saved tasks, newest first. Filter by state (draft, active, paused, blocked, draining, completed, cancelled) or to tasks with problems. Pass next_before from a previous page to continue.",
				schema:      schema(`{"type":"object","properties":{"state":{"type":"string"},"problems":{"type":"boolean"},"before":{"type":"string"}},"additionalProperties":false}`),
			},
			source: "Native · Tasks",
			run: func(ctx context.Context, args map[string]any) (string, error) {
				state, _ := args["state"].(string)
				before, _ := args["before"].(string)
				list, more, err := service.List(ctx, tasks.TaskFilter{State: state, Problems: boolArg(args, "problems"), Before: before, Limit: 20})
				if err != nil {
					return "", err
				}
				type entry struct {
					ID          string     `json:"id"`
					Name        string     `json:"name"`
					State       string     `json:"state"`
					Triggers    []string   `json:"triggers"`
					NextDue     *time.Time `json:"next_due,omitempty"`
					Admitted    int        `json:"admitted_runs"`
					LastOutcome string     `json:"last_outcome,omitempty"`
				}
				entries := make([]entry, 0, len(list))
				for _, task := range list {
					entries = append(entries, entry{task.ID, task.Name, task.State, task.Triggers, task.NextDue, task.AdmittedRuns, task.LastOutcome})
				}
				output := map[string]any{"tasks": entries, "more": more}
				if more && len(list) > 0 {
					output["next_before"] = list[len(list)-1].ID
				}
				return compact(output)
			},
		},
		{
			definition: toolDefinition{
				name:        "get_task",
				description: "Get one task by ID: its definition, state, stop rule, and recent occurrences with run outcomes.",
				schema:      schema(`{"type":"object","properties":{"task_id":{"type":"string"}},"required":["task_id"],"additionalProperties":false}`),
			},
			source: "Native · Tasks",
			run: func(ctx context.Context, args map[string]any) (string, error) {
				id, _ := args["task_id"].(string)
				detail, err := service.Get(ctx, id, 10)
				if err != nil {
					return taskError(err)
				}
				for i := range detail.Occurrences {
					detail.Occurrences[i].Snapshot = nil
				}
				output, err := compact(detail)
				if err == nil && len(output) > maxTaskOutput {
					detail.Occurrences = detail.Occurrences[:min(3, len(detail.Occurrences))]
					output, err = compact(struct {
						tasks.TaskDetail
						Truncated bool `json:"truncated"`
					}{detail, true})
				}
				return output, err
			},
		},
		{
			definition: toolDefinition{
				name:        "cancel_task",
				description: "Cancel a task by ID. Queued runs are cancelled; a running run stops before its next step.",
				schema:      schema(`{"type":"object","properties":{"task_id":{"type":"string"}},"required":["task_id"],"additionalProperties":false}`),
			},
			source:   "Native · Tasks",
			mutating: true,
			run: func(ctx context.Context, args map[string]any) (string, error) {
				id, _ := args["task_id"].(string)
				if err := service.Cancel(ctx, id); err != nil {
					return taskError(err)
				}
				return compact(map[string]any{"task_id": id, "state": "cancelled", "note": "cancelled task " + id})
			},
		},
	}
}

func taskResult(result tasks.CreateResult, note string) map[string]any {
	output := map[string]any{
		"task_id": result.Task.ID, "name": result.Task.Name, "state": result.Task.State, "revision": result.Task.Revision,
		"summary": result.Summary, "stop": result.Stop, "monitoring_link": result.MonitoringPath,
	}
	if result.Task.NextDue != nil {
		output["next_run"] = result.Task.NextDue
	}
	if result.Immediate != "" {
		output["immediate_outcome"] = result.Immediate
	}
	if result.Duplicate {
		output["possible_duplicate"] = true
	}
	if len(result.Warnings) > 0 {
		output["warnings"] = result.Warnings
	}
	if note != "" {
		output["note"] = note
	}
	return output
}

// taskError returns validation issues as structured output so the model can
// fix specific fields.
func taskError(err error) (string, error) {
	var validation *tasks.ValidationError
	var conflict *tasks.RevisionConflictError
	switch {
	case errors.As(err, &conflict):
		return "", fmt.Errorf("The task changed since it was read: it is now at revision %d. Call get_task, reapply the change, and preview again.", conflict.Current)
	case errors.Is(err, tasks.ErrPreviewTarget):
		return "", err
	case errors.As(err, &validation):
		output, _ := compact(map[string]any{"ok": false, "message": "The task definition is invalid. Fix these fields and preview again.", "errors": validation.Issues})
		return output, errors.New("The task definition is invalid.")
	case errors.Is(err, tasks.ErrNotFound):
		return "", errors.New("No task has that ID. Use list_tasks to find it.")
	case errors.Is(err, tasks.ErrTaskState):
		return "", errors.New("The task's current state does not allow that operation.")
	case errors.Is(err, tasks.ErrPreviewExpired):
		return "", err
	default:
		return "", errors.New("The task operation failed.")
	}
}

func compact(value any) (string, error) {
	data, err := json.Marshal(value)
	return string(data), err
}

func definitionArg(args map[string]any) ([]byte, error) {
	switch value := args["definition"].(type) {
	case map[string]any:
		return json.Marshal(value)
	case string:
		return []byte(value), nil
	default:
		return nil, errors.New("Pass the definition as a JSON object.")
	}
}

func boolArg(args map[string]any, name string) bool {
	value, _ := args[name].(bool)
	return value
}

func intArg(args map[string]any, name string) int {
	switch value := args[name].(type) {
	case json.Number:
		n, _ := strconv.Atoi(value.String())
		return n
	case float64:
		return int(value)
	}
	return 0
}
