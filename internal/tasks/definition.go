package tasks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const (
	SchemaVersion    = 1
	DefaultLateGrace = 15 * time.Minute
	maxDefinition    = 64 << 10
	maxDepth         = 12
)

var (
	identifier = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	entityID   = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z0-9_]+$`)
)

type Definition struct {
	SchemaVersion int        `json:"schema_version"`
	Name          string     `json:"name"`
	Description   string     `json:"description,omitempty"`
	Triggers      []Trigger  `json:"triggers"`
	Inputs        []Input    `json:"inputs,omitempty"`
	Condition     *Condition `json:"condition,omitempty"`
	Actions       []Step     `json:"actions"`
	Execution     Execution  `json:"execution"`
}

type Execution struct {
	Overlap string `json:"overlap"`
}

type Trigger struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"`
	At        *time.Time `json:"at,omitempty"`
	After     string     `json:"after,omitempty"`
	LateGrace *string    `json:"late_grace,omitempty"`
}

type Input struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	EntityID  string `json:"entity_id"`
	Attribute string `json:"attribute,omitempty"`
	ValueType string `json:"value_type"`
	Unit      string `json:"unit,omitempty"`
}

type Condition struct {
	Op         string          `json:"op"`
	Input      string          `json:"input,omitempty"`
	Value      json.RawMessage `json:"value,omitempty"`
	Conditions []Condition     `json:"conditions,omitempty"`
}

type Step struct {
	ID              string     `json:"id"`
	Type            string     `json:"type"`
	Condition       *Condition `json:"condition,omitempty"`
	Service         string     `json:"service,omitempty"`
	Targets         []string   `json:"targets,omitempty"`
	ContinueOnError bool       `json:"continue_on_error,omitempty"`
	Then            []Step     `json:"then,omitempty"`
	Else            []Step     `json:"else,omitempty"`
}

type FieldError struct {
	Path    string
	Message string
}

func (e *FieldError) Error() string { return e.Path + ": " + e.Message }

func invalid(path, message string) error {
	return &FieldError{Path: path, Message: message}
}

func ParseDefinition(data []byte) (Definition, error) {
	var definition Definition
	if len(data) > maxDefinition {
		return definition, invalid("definition", "must be no larger than 64 KiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&definition); err != nil {
		var typeError *json.UnmarshalTypeError
		if errors.As(err, &typeError) && typeError.Field != "" {
			return Definition{}, invalid(typeError.Field, err.Error())
		}
		return Definition{}, invalid("definition", err.Error())
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Definition{}, invalid("definition", "must contain exactly one JSON object")
	}
	if definition.Execution.Overlap == "" {
		definition.Execution.Overlap = "single"
	}
	if err := definition.Validate(); err != nil {
		return Definition{}, err
	}
	return definition, nil
}

func (d Definition) Validate() error {
	if d.SchemaVersion != SchemaVersion {
		return invalid("schema_version", "must be 1")
	}
	if strings.TrimSpace(d.Name) == "" {
		return invalid("name", "is required")
	}
	if d.Execution.Overlap != "" && d.Execution.Overlap != "single" {
		return invalid("execution.overlap", "must be single")
	}
	if len(d.Triggers) == 0 || len(d.Triggers) > 16 {
		return invalid("triggers", "requires 1 to 16 triggers")
	}
	seen := make(map[string]bool)
	for i, trigger := range d.Triggers {
		path := fmt.Sprintf("triggers[%d]", i)
		if err := validateID(path+".id", trigger.ID, seen); err != nil {
			return err
		}
		if err := trigger.validate(path); err != nil {
			return err
		}
	}
	if len(d.Inputs) > 32 {
		return invalid("inputs", "allows at most 32 inputs")
	}
	inputs := make(map[string]Input)
	for i, input := range d.Inputs {
		path := fmt.Sprintf("inputs[%d]", i)
		if _, ok := inputs[input.ID]; ok || !identifier.MatchString(input.ID) {
			return invalid(path+".id", "must be a unique lowercase identifier")
		}
		if !entityID.MatchString(input.EntityID) {
			return invalid(path+".entity_id", "must be a Home Assistant entity ID")
		}
		switch input.Type {
		case "ha_state":
			if input.Attribute != "" {
				return invalid(path+".attribute", "requires ha_attribute")
			}
		case "ha_attribute":
			if strings.TrimSpace(input.Attribute) == "" {
				return invalid(path+".attribute", "is required")
			}
		default:
			return invalid(path+".type", "must be ha_state or ha_attribute")
		}
		switch input.ValueType {
		case "string", "number", "boolean":
		default:
			return invalid(path+".value_type", "must be string, number, or boolean")
		}
		if input.Unit != "" && input.ValueType != "number" {
			return invalid(path+".unit", "requires a number input")
		}
		inputs[input.ID] = input
	}
	if err := validateCondition(d.Condition, "condition", inputs, 0); err != nil {
		return err
	}
	if len(d.Actions) == 0 {
		return invalid("actions", "requires at least one step")
	}
	return validateSteps(d.Actions, "actions", inputs, make(map[string]bool), 0)
}

func validateID(path, id string, seen map[string]bool) error {
	if !identifier.MatchString(id) || seen[id] {
		return invalid(path, "must be a unique lowercase identifier")
	}
	seen[id] = true
	return nil
}

func (t Trigger) validate(path string) error {
	switch t.Type {
	case "immediate":
		if t.At != nil || t.After != "" || t.LateGrace != nil {
			return invalid(path, "immediate does not accept at, after, or late_grace")
		}
	case "timed_once":
		if (t.At == nil) == (t.After == "") {
			return invalid(path, "requires exactly one of at or after")
		}
		if t.At != nil && t.At.IsZero() {
			return invalid(path+".at", "must be a nonzero timestamp")
		}
		if t.After != "" {
			delay, err := time.ParseDuration(t.After)
			if err != nil || delay <= 0 {
				return invalid(path+".after", "must be a positive duration")
			}
		}
		if t.LateGrace != nil {
			grace, err := time.ParseDuration(*t.LateGrace)
			if err != nil || grace < 0 {
				return invalid(path+".late_grace", "must be a nonnegative duration")
			}
		}
	default:
		return invalid(path+".type", "must be immediate or timed_once")
	}
	return nil
}

func validateSteps(steps []Step, path string, inputs map[string]Input, seen map[string]bool, depth int) error {
	if depth >= maxDepth || len(steps)+len(seen) > 64 {
		return invalid(path, "step nesting or count limit exceeded")
	}
	for i, step := range steps {
		field := fmt.Sprintf("%s[%d]", path, i)
		if len(seen) >= 64 {
			return invalid(field, "step count limit exceeded")
		}
		if err := validateID(field+".id", step.ID, seen); err != nil {
			return err
		}
		if err := validateCondition(step.Condition, field+".condition", inputs, 0); err != nil {
			return err
		}
		switch step.Type {
		case "ha_service":
			if step.Service != "light.turn_on" && step.Service != "light.turn_off" {
				return invalid(field+".service", "must be light.turn_on or light.turn_off")
			}
			if len(step.Then) != 0 || len(step.Else) != 0 {
				return invalid(field, "ha_service does not accept then or else")
			}
			if len(step.Targets) == 0 || len(step.Targets) > 16 {
				return invalid(field+".targets", "requires 1 to 16 light entities")
			}
			targets := make(map[string]bool)
			for j, target := range step.Targets {
				if !strings.HasPrefix(target, "light.") || !entityID.MatchString(target) || targets[target] {
					return invalid(fmt.Sprintf("%s.targets[%d]", field, j), "must be a unique light entity ID")
				}
				targets[target] = true
			}
		case "if":
			if step.Condition == nil || len(step.Then) == 0 {
				return invalid(field, "if requires a condition and at least one then step")
			}
			if step.Service != "" || len(step.Targets) != 0 || step.ContinueOnError {
				return invalid(field, "if does not accept service, targets, or continue_on_error")
			}
			if err := validateSteps(step.Then, field+".then", inputs, seen, depth+1); err != nil {
				return err
			}
			if len(step.Else) > 0 {
				if err := validateSteps(step.Else, field+".else", inputs, seen, depth+1); err != nil {
					return err
				}
			}
		default:
			return invalid(field+".type", "must be ha_service or if")
		}
	}
	return nil
}

// StopRule is the effective stop policy. Every v1 trigger set accepted so far
// is finite, so the derived rule is once.
type StopRule struct {
	Once    bool       `json:"once,omitempty"`
	MaxRuns *int       `json:"max_runs,omitempty"`
	Until   *time.Time `json:"until,omitempty"`
}

func (d Definition) StopRule() StopRule {
	one := 1
	return StopRule{Once: true, MaxRuns: &one}
}

// Describe summarizes the stop rule for people.
func (s StopRule) Describe() string {
	if s.Once {
		return "once: stops after the first admitted run"
	}
	var parts []string
	if s.MaxRuns != nil {
		parts = append(parts, fmt.Sprintf("after %d admitted runs", *s.MaxRuns))
	}
	if s.Until != nil {
		parts = append(parts, "before "+s.Until.UTC().Format(time.RFC3339))
	}
	if len(parts) == 0 {
		return "never stops on its own"
	}
	return "stops " + strings.Join(parts, " or ")
}
