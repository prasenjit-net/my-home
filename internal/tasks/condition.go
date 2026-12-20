package tasks

import (
	"encoding/json"
	"fmt"
	"math"
	"time"
)

type Truth string

const (
	True          Truth = "true"
	False         Truth = "false"
	Indeterminate Truth = "indeterminate"
)

// Snapshot holds typed values observed by an adapter. A missing input or one
// marked unavailable cannot satisfy an ordinary comparison.
type Snapshot map[string]Observation

type Observation struct {
	Available   bool       `json:"available"`
	Value       any        `json:"value"`
	Reason      string     `json:"reason,omitempty"`
	CapturedAt  *time.Time `json:"captured_at,omitempty"`
	LastChanged *time.Time `json:"last_changed,omitempty"`
	LastUpdated *time.Time `json:"last_updated,omitempty"`
}

// TriggerKey holds the ID of the trigger that started a run in a snapshot. It
// cannot collide with an input ID.
const TriggerKey = "$trigger"

type conditionScope struct {
	inputs   map[string]Input
	triggers map[string]bool
}

// WithTrigger returns a copy of a snapshot that records which trigger fired,
// for trigger conditions.
func WithTrigger(snapshot Snapshot, triggerID string) Snapshot {
	copied := make(Snapshot, len(snapshot)+1)
	for key, value := range snapshot {
		copied[key] = value
	}
	if triggerID != "" {
		copied[TriggerKey] = Observation{Available: true, Value: triggerID}
	}
	return copied
}

func validateCondition(condition *Condition, path string, scope conditionScope, depth int) error {
	if condition == nil {
		return nil
	}
	if depth >= maxDepth || len(condition.Conditions) > 32 {
		return invalid(path, "condition nesting or group size limit exceeded")
	}
	switch condition.Op {
	case "all", "any", "not":
		if condition.Input != "" || condition.Value != nil {
			return invalid(path, "group accepts only conditions")
		}
		if len(condition.Conditions) == 0 || (condition.Op == "not" && len(condition.Conditions) != 1) {
			return invalid(path+".conditions", "requires operands; not takes exactly one")
		}
		for i := range condition.Conditions {
			if err := validateCondition(&condition.Conditions[i], fmt.Sprintf("%s.conditions[%d]", path, i), scope, depth+1); err != nil {
				return err
			}
		}
		return nil
	case "trigger":
		if condition.Input != "" || len(condition.Conditions) != 0 {
			return invalid(path, "trigger accepts only value")
		}
		var ids []string
		var one string
		if json.Unmarshal(condition.Value, &one) == nil {
			ids = []string{one}
		} else if json.Unmarshal(condition.Value, &ids) != nil || len(ids) == 0 {
			return invalid(path+".value", "must be a trigger ID or a list of trigger IDs")
		}
		for _, id := range ids {
			if !scope.triggers[id] {
				return invalid(path+".value", "must name declared triggers")
			}
		}
		return nil
	case "available", "eq", "ne", "lt", "le", "gt", "ge", "in":
	default:
		return invalid(path+".op", "unsupported condition operator")
	}
	input, ok := scope.inputs[condition.Input]
	if !ok {
		return invalid(path+".input", "must name a declared input")
	}
	if len(condition.Conditions) != 0 {
		return invalid(path+".conditions", "only condition groups accept child conditions")
	}
	switch condition.Op {
	case "available":
		if condition.Value != nil {
			return invalid(path+".value", "available takes no value")
		}
	case "in":
		var values []any
		if json.Unmarshal(condition.Value, &values) != nil || len(values) == 0 || len(values) > 64 {
			return invalid(path+".value", "requires 1 to 64 values")
		}
		for _, value := range values {
			if kind(value) != input.ValueType {
				return invalid(path+".value", "each value must match the input type")
			}
		}
	default:
		if condition.Op != "eq" && condition.Op != "ne" && input.ValueType != "number" {
			return invalid(path+".op", "ordering requires a numeric input")
		}
		var value any
		if json.Unmarshal(condition.Value, &value) != nil || kind(value) != input.ValueType {
			return invalid(path+".value", "must match the input type")
		}
	}
	return nil
}

func kind(value any) string {
	switch value := value.(type) {
	case string:
		return "string"
	case float64:
		if !math.IsNaN(value) && !math.IsInf(value, 0) {
			return "number"
		}
	case bool:
		return "boolean"
	}
	return ""
}

// Evaluate uses three-valued logic: an unknown operand is not negated into
// true, but a definitive false in all or true in any still short-circuits.
func Evaluate(condition *Condition, snapshot Snapshot) Truth {
	if condition == nil {
		return True
	}
	switch condition.Op {
	case "all", "any":
		decisive, other := False, True
		if condition.Op == "any" {
			decisive, other = True, False
		}
		for i := range condition.Conditions {
			result := Evaluate(&condition.Conditions[i], snapshot)
			if result == decisive {
				return result
			}
			if result == Indeterminate {
				other = Indeterminate
			}
		}
		return other
	case "not":
		if len(condition.Conditions) != 1 {
			return Indeterminate
		}
		switch Evaluate(&condition.Conditions[0], snapshot) {
		case True:
			return False
		case False:
			return True
		default:
			return Indeterminate
		}
	}
	if condition.Op == "trigger" {
		fired, ok := snapshot[TriggerKey].Value.(string)
		if !ok {
			return Indeterminate
		}
		var ids []string
		var one string
		if json.Unmarshal(condition.Value, &one) == nil {
			ids = []string{one}
		} else if json.Unmarshal(condition.Value, &ids) != nil {
			return Indeterminate
		}
		for _, id := range ids {
			if id == fired {
				return True
			}
		}
		return False
	}
	value := snapshot[condition.Input]
	if condition.Op == "available" {
		return truth(value.Available)
	}
	if !value.Available || kind(value.Value) == "" {
		return Indeterminate
	}
	if condition.Op == "in" {
		var choices []any
		if json.Unmarshal(condition.Value, &choices) != nil || len(choices) == 0 ||
			kind(choices[0]) != kind(value.Value) {
			return Indeterminate
		}
		for _, choice := range choices {
			if value.Value == choice {
				return True
			}
		}
		return False
	}
	var expected any
	if json.Unmarshal(condition.Value, &expected) != nil || kind(expected) != kind(value.Value) {
		return Indeterminate
	}
	switch condition.Op {
	case "eq":
		return truth(value.Value == expected)
	case "ne":
		return truth(value.Value != expected)
	}
	left, ok := value.Value.(float64)
	right, numeric := expected.(float64)
	if !ok || !numeric {
		return Indeterminate
	}
	switch condition.Op {
	case "lt":
		return truth(left < right)
	case "le":
		return truth(left <= right)
	case "gt":
		return truth(left > right)
	case "ge":
		return truth(left >= right)
	default:
		return Indeterminate
	}
}

func truth(value bool) Truth {
	if value {
		return True
	}
	return False
}

// inputs lists the input IDs a condition reads.
func (c *Condition) inputs() []string {
	if c == nil {
		return nil
	}
	var ids []string
	if c.Input != "" {
		ids = append(ids, c.Input)
	}
	for i := range c.Conditions {
		ids = append(ids, c.Conditions[i].inputs()...)
	}
	return ids
}
