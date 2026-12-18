package tasks

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const officeDefinition = `{
  "schema_version": 1,
  "name": "Turn off the office desk light in one minute",
  "triggers": [{"id":"timer","type":"timed_once","after":"1m"}],
  "inputs": [{"id":"desk","type":"ha_state","entity_id":"light.office_desk_light","value_type":"string"}],
  "condition": {"op":"eq","input":"desk","value":"on"},
  "actions": [{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}]
}`

func TestDefinitionAndClockPlan(t *testing.T) {
	definition, err := ParseDefinition([]byte(officeDefinition))
	if err != nil {
		t.Fatal(err)
	}
	if definition.Execution.Overlap != "single" {
		t.Fatalf("overlap = %q", definition.Execution.Overlap)
	}
	activation := time.Date(2026, 12, 17, 12, 0, 0, 0, time.FixedZone("Office", -8*60*60))
	plan, err := PlanClock(definition, activation, DefaultLateGrace)
	if err != nil {
		t.Fatal(err)
	}
	due := activation.Add(time.Minute).UTC()
	deadline := due.Add(DefaultLateGrace)
	if len(plan) != 1 || plan[0].DueAt != due || plan[0].Key() != "2026-12-17T20:01:00Z" ||
		plan[0].Missed(deadline) || !plan[0].Missed(deadline.Add(time.Nanosecond)) {
		t.Fatalf("unexpected clock plan: %+v", plan)
	}
	reopened, err := PlanClock(definition, activation.Add(24*time.Hour), DefaultLateGrace)
	if err != nil || len(reopened) != 1 || !reopened[0].DueAt.Equal(due.Add(24*time.Hour)) {
		t.Fatalf("relative definition must resolve against supplied activation: %+v %v", reopened, err)
	}
}

func TestImmediateAndAbsoluteTriggers(t *testing.T) {
	absolute := "2026-12-18T05:00:00-08:00"
	source := strings.Replace(officeDefinition, `{"id":"timer","type":"timed_once","after":"1m"}`,
		`{"id":"timer","type":"timed_once","at":"`+absolute+`","late_grace":"0s"},{"id":"now","type":"immediate"}`, 1)
	definition, err := ParseDefinition([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	activation := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	plan, err := PlanClock(definition, activation, DefaultLateGrace)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 2 || plan[0].TriggerID != "now" || plan[0].DueAt != activation ||
		plan[0].ExpiresAt != nil || plan[1].Key() != "2026-12-18T13:00:00Z" ||
		plan[1].ExpiresAt == nil || *plan[1].ExpiresAt != plan[1].DueAt {
		t.Fatalf("unexpected clock plan: %+v", plan)
	}
}

func TestDefinitionValidation(t *testing.T) {
	for _, tt := range []struct{ name, old, replacement, want string }{
		{"unsupported field", `"after":"1m"`, `"after":"1m","cron":"* * * * *"`, `unknown field "cron"`},
		{"unknown top-level stop", `"schema_version": 1`, `"schema_version": 1,"stop":{"max_runs":2}`, `unknown field "stop"`},
		{"unsupported service parameters", `"service":"light.turn_off"`, `"service":"light.turn_off","parameters":{}`, `unknown field "parameters"`},
		{"bad delay", `"after":"1m"`, `"after":"-1m"`, `triggers[0].after`},
		{"unsupported trigger", `"type":"timed_once"`, `"type":"ha_state_changed"`, `triggers[0].type`},
		{"unknown input", `"input":"desk"`, `"input":"other"`, `condition.input`},
		{"wrong literal type", `"value":"on"`, `"value":12`, `condition.value`},
		{"bad domain", `"targets":["light.office_desk_light"]`, `"targets":["switch.office"]`, `actions[0].targets[0]`},
		{"toggle action", `"service":"light.turn_off"`, `"service":"light.toggle"`, `actions[0].service`},
		{"bad condition group", `"op":"eq"`, `"op":"all"`, `condition`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseDefinition([]byte(strings.Replace(officeDefinition, tt.old, tt.replacement, 1)))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestNestedStepsAndThreeValuedConditions(t *testing.T) {
	source := strings.Replace(officeDefinition, `"actions": [{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}]`,
		`"actions":[{"id":"branch","type":"if","condition":{"op":"available","input":"desk"},
		"then":[{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}],
		"else":[{"id":"on","type":"ha_service","service":"light.turn_on","targets":["light.office_desk_light"]}]}]`, 1)
	definition, err := ParseDefinition([]byte(source))
	if err != nil || len(definition.Actions[0].Else) != 1 {
		t.Fatalf("nested steps not retained: %+v %v", definition.Actions, err)
	}
	missing := Condition{Op: "eq", Input: "missing", Value: json.RawMessage(`true`)}
	no := Condition{Op: "eq", Input: "desk", Value: json.RawMessage(`"off"`)}
	yes := Condition{Op: "in", Input: "desk", Value: json.RawMessage(`["on","dimmed"]`)}
	snapshot := Snapshot{"desk": {Available: true, Value: "on"}}
	for _, tt := range []struct {
		condition Condition
		want      Truth
	}{
		{Condition{Op: "not", Conditions: []Condition{missing}}, Indeterminate},
		{Condition{Op: "all", Conditions: []Condition{missing, no}}, False},
		{Condition{Op: "any", Conditions: []Condition{missing, yes}}, True},
		{Condition{Op: "all", Conditions: []Condition{missing, yes}}, Indeterminate},
		{Condition{Op: "available", Input: "missing"}, False},
		{Condition{Op: "lt", Input: "desk", Value: json.RawMessage(`12`)}, Indeterminate},
	} {
		if got := Evaluate(&tt.condition, snapshot); got != tt.want {
			t.Errorf("evaluate %+v = %q, want %q", tt.condition, got, tt.want)
		}
	}
}
