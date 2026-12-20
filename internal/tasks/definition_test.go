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
		{"unknown stop field", `"schema_version": 1`, `"schema_version": 1,"stop":{"max_run":2}`, `unknown field "max_run"`},
		{"never on finite triggers", `"schema_version": 1`, `"schema_version": 1,"stop":{"never":true}`, `stop.never`},
		{"once and max runs", `"schema_version": 1`, `"schema_version": 1,"stop":{"once":true,"max_runs":2}`, `stop.once`},
		{"light parameters", `"service":"light.turn_off"`, `"service":"light.turn_off","parameters":{"brightness":3}`, `actions[0].parameters`},
		{"bad delay", `"after":"1m"`, `"after":"-1m"`, `triggers[0].after`},
		{"mixed trigger fields", `"type":"timed_once"`, `"type":"ha_state_changed"`, `triggers[0]: ha_state_changed accepts`},
		{"unsupported trigger", `"type":"timed_once"`, `"type":"cron"`, `triggers[0].type`},
		{"recurring needs stop", `{"id":"timer","type":"timed_once","after":"1m"}`, `{"id":"timer","type":"interval","every":"1h"}`, `stop: is required`},
		{"short interval", `{"id":"timer","type":"timed_once","after":"1m"}`, `{"id":"timer","type":"interval","every":"10s"}`, `triggers[0].every`},
		{"calendar zone", `{"id":"timer","type":"timed_once","after":"1m"}`, `{"id":"timer","type":"calendar","time":"07:00","time_zone":"Mars/Base"}`, `triggers[0].time_zone`},
		{"calendar day", `{"id":"timer","type":"timed_once","after":"1m"}`, `{"id":"timer","type":"calendar","time":"07:00","days":["monday"],"time_zone":"UTC"}`, `triggers[0].days[0]`},
		{"calendar time", `{"id":"timer","type":"timed_once","after":"1m"}`, `{"id":"timer","type":"calendar","time":"7am","time_zone":"UTC"}`, `triggers[0].time`},
		{"event entity", `{"id":"timer","type":"timed_once","after":"1m"}`, `{"id":"timer","type":"ha_state_changed","entity_id":"motion"}`, `triggers[0].entity_id`},
		{"unknown trigger condition", `"op":"eq","input":"desk","value":"on"`, `"op":"trigger","value":"other"`, `condition.value`},
		{"queued limit", `"schema_version": 1`, `"schema_version": 1,"execution":{"overlap":"queued","max_queued":99}`, `execution.max_queued`},
		{"restart overlap", `"schema_version": 1`, `"schema_version": 1,"execution":{"overlap":"restart"}`, `execution.overlap`},
		{"climate on light", `"service":"light.turn_off"`, `"service":"climate.set_temperature"`, `actions[0].targets[0]`},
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

const climateSteps = `"actions":[{"id":"pick","type":"choose","choices":[
	{"condition":{"op":"trigger","value":"timer"},"sequence":[{"id":"warm","type":"ha_service","service":"climate.set_temperature","targets":["climate.office"],"parameters":{"temperature":70},"units":{"temperature":"°F"}}]}],
	"default":[{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}]}]`

func TestPhaseFiveBlocks(t *testing.T) {
	source := strings.Replace(officeDefinition, `"actions": [{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}]`, climateSteps, 1)
	definition, err := ParseDefinition([]byte(source))
	if err != nil || len(definition.Actions[0].Choices) != 1 || definition.Actions[0].Choices[0].Sequence[0].Parameters["temperature"] != 70.0 {
		t.Fatalf("choose with climate: %+v, %v", definition.Actions, err)
	}
	for name, test := range map[string]struct{ old, new, want string }{
		"missing temperature": {`"parameters":{"temperature":70}`, `"parameters":{"hvac_mode":"heat"}`, "requires temperature"},
		"unknown parameter":   {`"parameters":{"temperature":70}`, `"parameters":{"temperature":70,"fan":"on"}`, "parameters.fan"},
		"bad unit":            {`"units":{"temperature":"°F"}`, `"units":{"temperature":"K"}`, "units.temperature"},
		"choice condition":    {`{"condition":{"op":"trigger","value":"timer"},`, `{`, "choices[0]"},
	} {
		if _, err := ParseDefinition([]byte(strings.Replace(source, test.old, test.new, 1))); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error = %v, want %q", name, err, test.want)
		}
	}
	stop := strings.Replace(officeDefinition, `{"id":"timer","type":"timed_once","after":"1m"}`,
		`{"id":"timer","type":"ha_state_changed","entity_id":"binary_sensor.motion","from":"off","to":["on"]}`, 1)
	stop = strings.Replace(stop, `"schema_version": 1`, `"schema_version": 1,"stop":{"max_runs":10,"after_duration":"240h"}`, 1)
	definition, err = ParseDefinition([]byte(stop))
	if err != nil || len(definition.Triggers[0].From) != 1 || definition.Triggers[0].To[0] != "on" {
		t.Fatalf("event definition: %+v, %v", definition, err)
	}
	activated := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rule := definition.StopRule(&activated)
	if *rule.MaxRuns != 10 || !rule.Until.Equal(activated.Add(240*time.Hour)) || !strings.Contains(rule.Describe(), "whichever comes first") {
		t.Fatalf("stop rule = %+v %q", rule, rule.Describe())
	}
	if plan, err := PlanClock(definition, activated, DefaultLateGrace); err != nil || len(plan) != 0 {
		t.Fatalf("event triggers planned clock occurrences: %+v, %v", plan, err)
	}
}

func TestRecurringClockOccurrences(t *testing.T) {
	activated := time.Date(2026, 12, 1, 10, 15, 0, 0, time.UTC)
	interval := Trigger{ID: "every", Type: "interval", Every: "1h"}
	next, _ := NextOccurrence(interval, activated, activated.Add(-time.Nanosecond))
	later, _ := NextOccurrence(interval, activated, activated.Add(5*time.Hour+30*time.Minute))
	if !next.Equal(activated.Add(time.Hour)) || !later.Equal(activated.Add(6*time.Hour)) {
		t.Fatalf("interval = %v, %v", next, later)
	}
	start := activated.Add(-25 * time.Minute)
	anchored := Trigger{ID: "every", Type: "interval", Every: "1h", Start: &start}
	if next, _ := NextOccurrence(anchored, activated, activated); !next.Equal(start.Add(time.Hour)) {
		t.Fatalf("anchored interval = %v", next)
	}

	weekdays := Trigger{ID: "work", Type: "calendar", Time: "07:00", Days: []string{"mon", "tue", "wed", "thu", "fri"}, TimeZone: "America/Los_Angeles"}
	friday := time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC) // 08:00 Friday in Los Angeles
	if next, _ := NextOccurrence(weekdays, friday, friday); !next.Equal(time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("weekday calendar = %v", next)
	}

	// Spring forward: 02:30 does not exist on 2026-03-08 in Los Angeles.
	gap := Trigger{ID: "gap", Type: "calendar", Time: "02:30", TimeZone: "America/Los_Angeles"}
	before := time.Date(2026, 3, 7, 12, 0, 0, 0, time.UTC)
	if next, _ := NextOccurrence(gap, before, before); !next.Equal(time.Date(2026, 3, 9, 9, 30, 0, 0, time.UTC)) {
		t.Fatalf("skipped local time = %v", next)
	}
	// Fall back: 01:30 occurs twice on 2026-11-01; run at the first, PDT.
	repeat := Trigger{ID: "repeat", Type: "calendar", Time: "01:30", TimeZone: "America/Los_Angeles"}
	before = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	first, _ := NextOccurrence(repeat, before, before)
	second, _ := NextOccurrence(repeat, before, first)
	if !first.Equal(time.Date(2026, 11, 1, 8, 30, 0, 0, time.UTC)) || !second.Equal(time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)) {
		t.Fatalf("repeated local time = %v then %v", first, second)
	}
}
