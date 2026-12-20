package tasks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	SchemaVersion    = 1
	DefaultLateGrace = 15 * time.Minute
	DefaultMaxQueued = 10
	maxDefinition    = 64 << 10
	maxDepth         = 12
)

var (
	identifier = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	entityID   = regexp.MustCompile(`^[a-z][a-z0-9_]*\.[a-z0-9_]+$`)
	notifyName = regexp.MustCompile(`^notify\.[a-z0-9_]{1,64}$`)
	clockTime  = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	weekdays   = map[string]time.Weekday{
		"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
		"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
	}
)

type Definition struct {
	SchemaVersion int        `json:"schema_version"`
	Name          string     `json:"name"`
	Description   string     `json:"description,omitempty"`
	Triggers      []Trigger  `json:"triggers"`
	Inputs        []Input    `json:"inputs,omitempty"`
	Condition     *Condition `json:"condition,omitempty"`
	Actions       []Step     `json:"actions"`
	Stop          *Stop      `json:"stop,omitempty"`
	Execution     Execution  `json:"execution"`
	// OnProblem notifies through Home Assistant when a run fails, only partly
	// completes, or is uncertain, when an occurrence is missed, or when the
	// task is blocked.
	OnProblem *ProblemNotice `json:"on_problem,omitempty"`
}

// ProblemNotice names the notify service that hears about a task's problems.
// The notification is sent outside the task's steps and run budget.
type ProblemNotice struct {
	Service string `json:"service"`
}

type Execution struct {
	Overlap   string `json:"overlap"`
	MaxQueued int    `json:"max_queued,omitempty"`
}

// Stop decides when a task stops admitting work. A run limit and a cutoff can
// be combined; the first one reached takes effect.
type Stop struct {
	Once          bool       `json:"once,omitempty"`
	Never         bool       `json:"never,omitempty"`
	MaxRuns       *int       `json:"max_runs,omitempty"`
	AfterDuration string     `json:"after_duration,omitempty"`
	Until         *time.Time `json:"until,omitempty"`
}

// StateMatch accepts one state or a list of states.
type StateMatch []string

func (m *StateMatch) UnmarshalJSON(data []byte) error {
	var one string
	if json.Unmarshal(data, &one) == nil {
		*m = StateMatch{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return errors.New("must be a state string or a list of state strings")
	}
	*m = many
	return nil
}

func (m StateMatch) matches(state string) bool {
	return len(m) == 0 || slices.Contains(m, state)
}

type Trigger struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"`
	At        *time.Time `json:"at,omitempty"`
	After     string     `json:"after,omitempty"`
	LateGrace *string    `json:"late_grace,omitempty"`
	// interval
	Every string     `json:"every,omitempty"`
	Start *time.Time `json:"start,omitempty"`
	// calendar
	Time     string   `json:"time,omitempty"`
	Days     []string `json:"days,omitempty"`
	TimeZone string   `json:"time_zone,omitempty"`
	// ha_state_changed
	EntityID string     `json:"entity_id,omitempty"`
	From     StateMatch `json:"from,omitempty"`
	To       StateMatch `json:"to,omitempty"`
	Cooldown string     `json:"cooldown,omitempty"`
}

// Finite triggers create a bounded number of occurrences.
func (t Trigger) Finite() bool { return t.Type == "immediate" || t.Type == "timed_once" }

func (t Trigger) grace(fallback time.Duration) time.Duration {
	if t.LateGrace != nil {
		if grace, err := time.ParseDuration(*t.LateGrace); err == nil {
			return grace
		}
	}
	return fallback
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

type Choice struct {
	Condition *Condition `json:"condition"`
	Sequence  []Step     `json:"sequence"`
}

type Step struct {
	ID              string            `json:"id"`
	Type            string            `json:"type"`
	Condition       *Condition        `json:"condition,omitempty"`
	Service         string            `json:"service,omitempty"`
	Targets         []string          `json:"targets,omitempty"`
	Parameters      map[string]any    `json:"parameters,omitempty"`
	Units           map[string]string `json:"units,omitempty"`
	ContinueOnError bool              `json:"continue_on_error,omitempty"`
	Then            []Step            `json:"then,omitempty"`
	Else            []Step            `json:"else,omitempty"`
	Choices         []Choice          `json:"choices,omitempty"`
	Default         []Step            `json:"default,omitempty"`

	// Duration is a delay step's wait.
	Duration string `json:"duration,omitempty"`
	// Timeout and OnTimeout bound a wait_for step.
	Timeout   string `json:"timeout,omitempty"`
	OnTimeout string `json:"on_timeout,omitempty"`
	// Count, Sequence, and Until define a bounded repeat.
	Count    int        `json:"count,omitempty"`
	Sequence []Step     `json:"sequence,omitempty"`
	Until    *Condition `json:"until,omitempty"`
}

const (
	maxWait        = 24 * time.Hour
	maxRepeat      = 20
	maxExpanded    = 256
	defaultTimeout = "stop"
)

// children returns every nested sequence of a step.
func (s Step) children() [][]Step {
	nested := [][]Step{s.Then, s.Else, s.Default, s.Sequence}
	for _, choice := range s.Choices {
		nested = append(nested, choice.Sequence)
	}
	return nested
}

// services lists the registered service steps and their typed parameters.
var services = map[string]struct {
	domain     string
	parameters map[string]string // name → "number" or "string"
	required   [][]string        // at least one group must be fully present
}{
	"light.turn_on":           {domain: "light"},
	"light.turn_off":          {domain: "light"},
	"climate.set_temperature": {domain: "climate", parameters: map[string]string{"temperature": "number", "target_temp_low": "number", "target_temp_high": "number", "hvac_mode": "string"}, required: [][]string{{"temperature"}, {"target_temp_low", "target_temp_high"}}},
}

var temperatureUnits = []string{"°C", "°F"}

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
	definition.normalize()
	if err := definition.Validate(); err != nil {
		return Definition{}, err
	}
	return definition, nil
}

func (d *Definition) normalize() {
	if d.Execution.Overlap == "" {
		d.Execution.Overlap = "single"
	}
	if d.Execution.Overlap == "queued" && d.Execution.MaxQueued == 0 {
		d.Execution.MaxQueued = DefaultMaxQueued
	}
}

// Finite reports whether every trigger creates a bounded number of occurrences.
func (d Definition) Finite() bool {
	for _, trigger := range d.Triggers {
		if !trigger.Finite() {
			return false
		}
	}
	return true
}

func (d Definition) Validate() error {
	if d.SchemaVersion != SchemaVersion {
		return invalid("schema_version", "must be 1")
	}
	if strings.TrimSpace(d.Name) == "" {
		return invalid("name", "is required")
	}
	switch d.Execution.Overlap {
	case "", "single":
		if d.Execution.MaxQueued != 0 {
			return invalid("execution.max_queued", "requires overlap queued")
		}
	case "queued":
		if d.Execution.MaxQueued < 1 || d.Execution.MaxQueued > 50 {
			return invalid("execution.max_queued", "must be between 1 and 50")
		}
	default:
		return invalid("execution.overlap", "must be single or queued")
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
	if err := d.validateStop(); err != nil {
		return err
	}
	if len(d.Inputs) > 32 {
		return invalid("inputs", "allows at most 32 inputs")
	}
	scope := conditionScope{inputs: make(map[string]Input), triggers: seen}
	for i, input := range d.Inputs {
		path := fmt.Sprintf("inputs[%d]", i)
		if _, ok := scope.inputs[input.ID]; ok || !identifier.MatchString(input.ID) {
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
		scope.inputs[input.ID] = input
	}
	if err := validateCondition(d.Condition, "condition", scope, 0); err != nil {
		return err
	}
	if len(d.Actions) == 0 {
		return invalid("actions", "requires at least one step")
	}
	if err := validateSteps(d.Actions, "actions", scope, make(map[string]bool), 0); err != nil {
		return err
	}
	if expanded(d.Actions) > maxExpanded {
		return invalid("actions", fmt.Sprintf("would run more than %d steps once repeats are expanded", maxExpanded))
	}
	return d.OnProblem.validate()
}

func (n *ProblemNotice) validate() error {
	if n != nil && !notifyName.MatchString(n.Service) {
		return invalid("on_problem.service", "must be a Home Assistant notify service such as notify.mobile_app_phone")
	}
	return nil
}

func (d Definition) validateStop() error {
	stop := d.Stop
	if stop == nil {
		if !d.Finite() {
			return invalid("stop", "is required for interval, calendar, and event triggers: set never, once, max_runs, after_duration, or until")
		}
		return nil
	}
	limits := stop.MaxRuns != nil || stop.AfterDuration != "" || stop.Until != nil
	switch {
	case stop.Never && (stop.Once || limits):
		return invalid("stop.never", "cannot be combined with another stop rule")
	case stop.Once && stop.MaxRuns != nil:
		return invalid("stop.once", "cannot be combined with max_runs")
	case !stop.Never && !stop.Once && !limits:
		return invalid("stop", "requires never, once, max_runs, after_duration, or until")
	case stop.Never && d.Finite():
		return invalid("stop.never", "applies only to recurring or event triggers")
	}
	if stop.MaxRuns != nil && (*stop.MaxRuns < 1 || *stop.MaxRuns > 10000) {
		return invalid("stop.max_runs", "must be between 1 and 10000")
	}
	if stop.AfterDuration != "" {
		if duration, err := time.ParseDuration(stop.AfterDuration); err != nil || duration <= 0 {
			return invalid("stop.after_duration", "must be a positive duration such as 240h")
		}
	}
	if stop.Until != nil && stop.Until.IsZero() {
		return invalid("stop.until", "must be a nonzero timestamp")
	}
	return nil
}

func validateID(path, id string, seen map[string]bool) error {
	if !identifier.MatchString(id) || seen[id] {
		return invalid(path, "must be a unique lowercase identifier")
	}
	seen[id] = true
	return nil
}

func positiveDuration(path, value string) error {
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return invalid(path, "must be a positive duration")
	}
	return nil
}

func (t Trigger) validate(path string) error {
	clockFields := t.At != nil || t.After != "" || t.Every != "" || t.Start != nil || t.Time != "" || len(t.Days) > 0 || t.TimeZone != ""
	eventFields := t.EntityID != "" || len(t.From) > 0 || len(t.To) > 0 || t.Cooldown != ""
	if t.LateGrace != nil {
		grace, err := time.ParseDuration(*t.LateGrace)
		if err != nil || grace < 0 {
			return invalid(path+".late_grace", "must be a nonnegative duration")
		}
	}
	switch t.Type {
	case "immediate":
		if clockFields || eventFields || t.LateGrace != nil {
			return invalid(path, "immediate accepts only id and type")
		}
	case "timed_once":
		if eventFields || t.Every != "" || t.Start != nil || t.Time != "" || len(t.Days) > 0 || t.TimeZone != "" {
			return invalid(path, "timed_once accepts at or after, and late_grace")
		}
		if (t.At == nil) == (t.After == "") {
			return invalid(path, "requires exactly one of at or after")
		}
		if t.At != nil && t.At.IsZero() {
			return invalid(path+".at", "must be a nonzero timestamp")
		}
		if t.After != "" {
			if err := positiveDuration(path+".after", t.After); err != nil {
				return err
			}
		}
	case "interval":
		if eventFields || t.At != nil || t.After != "" || t.Time != "" || len(t.Days) > 0 || t.TimeZone != "" {
			return invalid(path, "interval accepts every, start, and late_grace")
		}
		if err := positiveDuration(path+".every", t.Every); err != nil {
			return err
		}
		if every, _ := time.ParseDuration(t.Every); every < time.Minute {
			return invalid(path+".every", "must be at least 1m")
		}
		if t.Start != nil && t.Start.IsZero() {
			return invalid(path+".start", "must be a nonzero timestamp")
		}
	case "calendar":
		if eventFields || t.At != nil || t.After != "" || t.Every != "" || t.Start != nil {
			return invalid(path, "calendar accepts time, days, time_zone, and late_grace")
		}
		if !clockTime.MatchString(t.Time) {
			return invalid(path+".time", "must be a 24-hour local time such as 07:00")
		}
		if _, err := time.LoadLocation(t.TimeZone); err != nil || t.TimeZone == "" || t.TimeZone == "Local" {
			return invalid(path+".time_zone", "must be an IANA time zone such as America/Los_Angeles")
		}
		days := make(map[string]bool)
		for j, day := range t.Days {
			if _, ok := weekdays[day]; !ok || days[day] {
				return invalid(fmt.Sprintf("%s.days[%d]", path, j), "must be a unique day: mon, tue, wed, thu, fri, sat, or sun")
			}
			days[day] = true
		}
	case "ha_state_changed":
		if clockFields || t.LateGrace != nil {
			return invalid(path, "ha_state_changed accepts entity_id, from, to, and cooldown")
		}
		if !entityID.MatchString(t.EntityID) {
			return invalid(path+".entity_id", "must be a Home Assistant entity ID")
		}
		for name, match := range map[string]StateMatch{"from": t.From, "to": t.To} {
			if len(match) > 16 {
				return invalid(path+"."+name, "allows at most 16 states")
			}
			for _, state := range match {
				if strings.TrimSpace(state) == "" {
					return invalid(path+"."+name, "states must be nonempty")
				}
			}
		}
		if t.Cooldown != "" {
			if err := positiveDuration(path+".cooldown", t.Cooldown); err != nil {
				return err
			}
		}
	default:
		return invalid(path+".type", "must be immediate, timed_once, interval, calendar, or ha_state_changed")
	}
	return nil
}

func validateSteps(steps []Step, path string, scope conditionScope, seen map[string]bool, depth int) error {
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
		if err := validateCondition(step.Condition, field+".condition", scope, 0); err != nil {
			return err
		}
		branching := len(step.Then) != 0 || len(step.Else) != 0 || len(step.Choices) != 0 || len(step.Default) != 0
		service := step.Service != "" || len(step.Targets) != 0 || step.Parameters != nil || step.Units != nil
		timing := step.Duration != "" || step.Timeout != "" || step.OnTimeout != "" || step.Count != 0 || len(step.Sequence) != 0 || step.Until != nil
		if timing && step.Type != "delay" && step.Type != "wait_for" && step.Type != "repeat" {
			return invalid(field, step.Type+" does not accept duration, timeout, on_timeout, count, sequence, or until")
		}
		control := branching || service || step.ContinueOnError
		switch step.Type {
		case "delay":
			if control || step.Condition != nil || step.Timeout != "" || step.OnTimeout != "" || step.Count != 0 || len(step.Sequence) != 0 || step.Until != nil {
				return invalid(field, "delay accepts only duration")
			}
			if err := validateWait(step.Duration, field+".duration"); err != nil {
				return err
			}
		case "wait_for":
			if control || step.Duration != "" || step.Count != 0 || len(step.Sequence) != 0 || step.Until != nil {
				return invalid(field, "wait_for accepts condition, timeout, and on_timeout")
			}
			if step.Condition == nil || len(step.Condition.inputs()) == 0 {
				return invalid(field+".condition", "is required and must read at least one input, so it can change while waiting")
			}
			if err := validateWait(step.Timeout, field+".timeout"); err != nil {
				return err
			}
			switch step.OnTimeout {
			case "", "stop", "continue", "fail":
			default:
				return invalid(field+".on_timeout", "must be stop, continue, or fail")
			}
		case "refresh":
			if control || step.Condition != nil {
				return invalid(field, "refresh accepts no other fields")
			}
		case "repeat":
			if control || step.Condition != nil || step.Duration != "" || step.Timeout != "" || step.OnTimeout != "" {
				return invalid(field, "repeat accepts count, sequence, and until")
			}
			if step.Count < 1 || step.Count > maxRepeat {
				return invalid(field+".count", fmt.Sprintf("must be between 1 and %d", maxRepeat))
			}
			if len(step.Sequence) == 0 {
				return invalid(field+".sequence", "requires at least one step")
			}
			if err := validateCondition(step.Until, field+".until", scope, 0); err != nil {
				return err
			}
			if err := validateSteps(step.Sequence, field+".sequence", scope, seen, depth+1); err != nil {
				return err
			}
		case "ha_service":
			if branching {
				return invalid(field, "ha_service does not accept then, else, choices, or default")
			}
			if err := validateService(step, field); err != nil {
				return err
			}
		case "if":
			if step.Condition == nil || len(step.Then) == 0 {
				return invalid(field, "if requires a condition and at least one then step")
			}
			if service || step.ContinueOnError || len(step.Choices) != 0 || len(step.Default) != 0 {
				return invalid(field, "if accepts condition, then, and else")
			}
			if err := validateSteps(step.Then, field+".then", scope, seen, depth+1); err != nil {
				return err
			}
			if err := validateSteps(step.Else, field+".else", scope, seen, depth+1); err != nil {
				return err
			}
		case "choose":
			if step.Condition != nil || service || step.ContinueOnError || len(step.Then) != 0 || len(step.Else) != 0 {
				return invalid(field, "choose accepts choices and default")
			}
			if len(step.Choices) == 0 || len(step.Choices) > 16 {
				return invalid(field+".choices", "requires 1 to 16 choices")
			}
			for j, choice := range step.Choices {
				choicePath := fmt.Sprintf("%s.choices[%d]", field, j)
				if choice.Condition == nil || len(choice.Sequence) == 0 {
					return invalid(choicePath, "requires a condition and at least one sequence step")
				}
				if err := validateCondition(choice.Condition, choicePath+".condition", scope, 0); err != nil {
					return err
				}
				if err := validateSteps(choice.Sequence, choicePath+".sequence", scope, seen, depth+1); err != nil {
					return err
				}
			}
			if err := validateSteps(step.Default, field+".default", scope, seen, depth+1); err != nil {
				return err
			}
		default:
			return invalid(field+".type", "must be ha_service, if, choose, delay, wait_for, refresh, or repeat")
		}
	}
	return nil
}

func validateWait(value, path string) error {
	duration, err := time.ParseDuration(value)
	if err != nil || duration < time.Second || duration > maxWait {
		return invalid(path, "must be a duration from 1s to 24h, such as \"10m\"")
	}
	return nil
}

// expanded counts the steps a run could walk, with repeats multiplied out.
func expanded(steps []Step) int {
	total := 0
	for _, step := range steps {
		total++
		if step.Type == "repeat" {
			total += step.Count * expanded(step.Sequence)
			continue
		}
		for _, nested := range step.children() {
			total += expanded(nested)
		}
	}
	return total
}

func validateService(step Step, field string) error {
	spec, ok := services[step.Service]
	if !ok {
		return invalid(field+".service", "must be light.turn_on, light.turn_off, or climate.set_temperature")
	}
	if len(step.Targets) == 0 || len(step.Targets) > 16 {
		return invalid(field+".targets", "requires 1 to 16 entities")
	}
	targets := make(map[string]bool)
	for j, target := range step.Targets {
		if !strings.HasPrefix(target, spec.domain+".") || !entityID.MatchString(target) || targets[target] {
			return invalid(fmt.Sprintf("%s.targets[%d]", field, j), "must be a unique "+spec.domain+" entity ID")
		}
		targets[target] = true
	}
	if spec.parameters == nil {
		if step.Parameters != nil || step.Units != nil {
			return invalid(field+".parameters", step.Service+" does not accept parameters or units")
		}
		return nil
	}
	for name, value := range step.Parameters {
		kindWanted, ok := spec.parameters[name]
		if !ok {
			return invalid(field+".parameters."+name, "is not a supported parameter of "+step.Service)
		}
		if got := kind(value); got != kindWanted {
			return invalid(field+".parameters."+name, "must be a "+kindWanted)
		}
		if number, ok := value.(float64); ok && (math.Abs(number) > 1000) {
			return invalid(field+".parameters."+name, "is out of range")
		}
	}
	complete := false
	for _, group := range spec.required {
		all := true
		for _, name := range group {
			_, present := step.Parameters[name]
			all = all && present
		}
		complete = complete || all
	}
	if !complete {
		return invalid(field+".parameters", "requires temperature, or target_temp_low and target_temp_high")
	}
	for name, unit := range step.Units {
		if spec.parameters[name] != "number" {
			return invalid(field+".units."+name, "must name a numeric parameter")
		}
		if _, present := step.Parameters[name]; !present {
			return invalid(field+".units."+name, "names a parameter that is not set")
		}
		if !slices.Contains(temperatureUnits, unit) {
			return invalid(field+".units."+name, "must be °C or °F")
		}
	}
	return nil
}

// StopRule is the effective stop policy.
type StopRule struct {
	Once    bool       `json:"once,omitempty"`
	Never   bool       `json:"never,omitempty"`
	MaxRuns *int       `json:"max_runs,omitempty"`
	Until   *time.Time `json:"until,omitempty"`
	// After is the elapsed limit when the task has not been activated yet.
	After string `json:"after_duration,omitempty"`
}

// StopRule resolves the definition's stop policy. A finite trigger set with no
// explicit rule stops once. Durations anchor at activation.
func (d Definition) StopRule(activatedAt *time.Time) StopRule {
	stop := d.Stop
	if stop == nil {
		stop = &Stop{Once: true}
	}
	rule := StopRule{Once: stop.Once, Never: stop.Never, MaxRuns: stop.MaxRuns, Until: stop.Until}
	if rule.Once {
		one := 1
		rule.MaxRuns = &one
	}
	if stop.AfterDuration != "" {
		duration, _ := time.ParseDuration(stop.AfterDuration)
		if activatedAt == nil {
			rule.After = stop.AfterDuration
		} else if cutoff := activatedAt.Add(duration).UTC(); rule.Until == nil || cutoff.Before(*rule.Until) {
			rule.Until = &cutoff
		}
	}
	return rule
}

// Describe summarizes the stop rule for people.
func (s StopRule) Describe() string {
	if s.Once {
		text := "once: stops after the first admitted run"
		if s.Until != nil {
			text += ", or at " + s.Until.UTC().Format(time.RFC3339)
		}
		return text
	}
	if s.Never {
		return "never stops on its own"
	}
	var parts []string
	if s.MaxRuns != nil {
		parts = append(parts, fmt.Sprintf("after %d admitted runs", *s.MaxRuns))
	}
	if s.Until != nil {
		parts = append(parts, "at "+s.Until.UTC().Format(time.RFC3339)+" (exclusive)")
	}
	if s.After != "" {
		parts = append(parts, s.After+" after activation")
	}
	if len(parts) == 1 {
		return "stops " + parts[0]
	}
	return "stops " + strings.Join(parts, " or ") + ", whichever comes first"
}
