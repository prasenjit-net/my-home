package tasks

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxTemplateParameters = 16
	maxParameterText      = 200
)

var (
	ErrTemplateNotFound = errors.New("template not found")
	ErrTemplateReadOnly = errors.New("built-in templates cannot be changed; save a copy under a new id")

	templateID  = regexp.MustCompile(`^[a-z][a-z0-9_]{2,63}$`)
	placeholder = regexp.MustCompile(`\{\{\s*([a-z][a-z0-9_]{0,63})\s*\}\}`)
	wholeHolder = regexp.MustCompile(`^\{\{\s*([a-z][a-z0-9_]{0,63})\s*\}\}$`)
)

// TemplateConflictError reports that a template changed since it was read.
type TemplateConflictError struct{ Current int }

func (e *TemplateConflictError) Error() string {
	return fmt.Sprintf("the template is now at version %d", e.Current)
}

// Parameter is one typed input of a template.
type Parameter struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
	// Default makes the parameter optional.
	Default any `json:"default,omitempty"`
	// Domain restricts an entity parameter, such as light.
	Domain string `json:"domain,omitempty"`
	// Min and Max bound a number, an integer, or a duration (as a Go duration).
	Min any `json:"min,omitempty"`
	Max any `json:"max,omitempty"`
	// Options restricts a string parameter to a fixed set.
	Options []string `json:"options,omitempty"`
}

var parameterTypes = []string{"entity", "number", "integer", "duration", "time", "string", "boolean"}

// Template is one version of a reusable task definition. Its body is a task
// definition in which a string may name a parameter as {{name}}: a string that
// is only a placeholder takes the parameter's typed value, and a placeholder
// inside longer text is replaced by the value's text.
type Template struct {
	ID          string          `json:"id"`
	Version     int             `json:"version"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  []Parameter     `json:"parameters"`
	Body        json.RawMessage `json:"definition"`
	Builtin     bool            `json:"builtin,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

// TemplateUse records the template and parameter values a definition was
// instantiated from.
type TemplateUse struct {
	ID         string         `json:"id"`
	Version    int            `json:"version"`
	Parameters map[string]any `json:"parameters"`
}

// columns returns the provenance columns stored with a revision.
func (u *TemplateUse) columns() (id, version, parameters any, err error) {
	if u == nil {
		return nil, nil, nil, nil
	}
	data, err := json.Marshal(u.Parameters)
	if err != nil {
		return nil, nil, nil, err
	}
	return u.ID, u.Version, string(data), nil
}

func scanTemplateUse(id, parameters sql.NullString, version sql.NullInt64) *TemplateUse {
	if !id.Valid {
		return nil
	}
	use := &TemplateUse{ID: id.String, Version: int(version.Int64)}
	if json.Unmarshal([]byte(parameters.String), &use.Parameters) != nil {
		use.Parameters = nil
	}
	return use
}

// Validate checks the template's parameters and placeholders, and that its
// body instantiates into a valid definition with sample values.
func (t Template) Validate() error {
	if !templateID.MatchString(t.ID) {
		return invalid("id", "must be 3 to 64 lowercase letters, digits, or underscores, starting with a letter")
	}
	if strings.TrimSpace(t.Name) == "" || len(t.Name) > maxParameterText {
		return invalid("name", "is required and at most 200 characters")
	}
	if len(t.Description) > 1000 {
		return invalid("description", "must be at most 1000 characters")
	}
	if len(t.Parameters) > maxTemplateParameters {
		return invalid("parameters", fmt.Sprintf("allows at most %d parameters", maxTemplateParameters))
	}
	declared := make(map[string]Parameter, len(t.Parameters))
	samples := make(map[string]any, len(t.Parameters))
	for i, parameter := range t.Parameters {
		path := fmt.Sprintf("parameters[%d]", i)
		if _, ok := declared[parameter.Name]; ok || !identifier.MatchString(parameter.Name) {
			return invalid(path+".name", "must be a unique lowercase identifier")
		}
		sample, err := parameter.validate(path)
		if err != nil {
			return err
		}
		declared[parameter.Name] = parameter
		samples[parameter.Name] = sample
	}
	if len(t.Body) > maxDefinition {
		return invalid("definition", "must be no larger than 64 KiB")
	}
	used := make(map[string]bool)
	for _, match := range placeholder.FindAllSubmatch(t.Body, -1) {
		name := string(match[1])
		if _, ok := declared[name]; !ok {
			return invalid("definition", fmt.Sprintf("uses {{%s}}, which is not a declared parameter", name))
		}
		used[name] = true
	}
	for _, parameter := range t.Parameters {
		if !used[parameter.Name] {
			return invalid("parameters", fmt.Sprintf("%s is declared but never used in the definition", parameter.Name))
		}
	}
	if _, err := t.substitute(samples); err != nil {
		var field *FieldError
		if errors.As(err, &field) {
			return invalid("definition."+field.Path, field.Message+" (checked with sample parameter values)")
		}
		return err
	}
	return nil
}

// validate checks a parameter declaration and returns a sample value for it:
// its default, or a value of its type within its bounds.
func (p Parameter) validate(path string) (any, error) {
	if !slices.Contains(parameterTypes, p.Type) {
		return nil, invalid(path+".type", "must be one of "+strings.Join(parameterTypes, ", "))
	}
	if len(p.Description) > maxParameterText {
		return nil, invalid(path+".description", "must be at most 200 characters")
	}
	if p.Domain != "" && (p.Type != "entity" || !identifier.MatchString(p.Domain)) {
		return nil, invalid(path+".domain", "is a Home Assistant domain and only applies to an entity parameter")
	}
	if (p.Min != nil || p.Max != nil) && p.Type != "number" && p.Type != "integer" && p.Type != "duration" {
		return nil, invalid(path, "min and max apply only to number, integer, and duration parameters")
	}
	if len(p.Options) > 0 && p.Type != "string" {
		return nil, invalid(path+".options", "only applies to a string parameter")
	}
	probe := p
	probe.Min, probe.Max = nil, nil
	for _, bound := range []struct {
		name  string
		value any
	}{{"min", p.Min}, {"max", p.Max}} {
		if bound.value == nil {
			continue
		}
		if _, err := probe.coerce(bound.value); err != nil {
			return nil, invalid(path+"."+bound.name, err.Error())
		}
	}
	if p.Default != nil {
		value, err := p.coerce(p.Default)
		if err != nil {
			return nil, invalid(path+".default", err.Error())
		}
		return value, nil
	}
	return p.sample(), nil
}

func (p Parameter) sample() any {
	switch p.Type {
	case "entity":
		if p.Domain == "" {
			return "light.template_sample"
		}
		return p.Domain + ".template_sample"
	case "number", "integer", "duration":
		if p.Min != nil {
			value, _ := p.coerce(p.Min)
			return value
		}
		if p.Max != nil {
			value, _ := p.coerce(p.Max)
			return value
		}
		return map[string]any{"number": 0.0, "integer": int64(0), "duration": "1m"}[p.Type]
	case "time":
		return "08:00"
	case "string":
		return firstOr(p.Options, "sample")
	default:
		return false
	}
}

// coerce converts a supplied value to the parameter's type and checks it.
func (p Parameter) coerce(value any) (any, error) {
	switch p.Type {
	case "entity":
		text, ok := value.(string)
		if !ok || !entityID.MatchString(text) {
			return nil, errors.New("must be a Home Assistant entity ID")
		}
		if p.Domain != "" && !strings.HasPrefix(text, p.Domain+".") {
			return nil, fmt.Errorf("must be a %s entity", p.Domain)
		}
		return text, nil
	case "number", "integer":
		return p.coerceNumber(value)
	case "duration":
		return p.coerceDuration(value)
	case "time":
		text, ok := value.(string)
		if !ok || !clockTime.MatchString(text) {
			return nil, errors.New("must be a local time as HH:MM")
		}
		return text, nil
	case "string":
		text, ok := value.(string)
		if !ok || len(text) > maxParameterText || strings.ContainsAny(text, "{}") {
			return nil, errors.New("must be text of at most 200 characters without braces")
		}
		if len(p.Options) > 0 && !slices.Contains(p.Options, text) {
			return nil, errors.New("must be one of " + strings.Join(p.Options, ", "))
		}
		return text, nil
	default:
		flag, ok := value.(bool)
		if !ok {
			return nil, errors.New("must be true or false")
		}
		return flag, nil
	}
}

func (p Parameter) coerceNumber(value any) (any, error) {
	var number float64
	switch typed := value.(type) {
	case float64:
		number = typed
	case int:
		number = float64(typed)
	case int64:
		number = float64(typed)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return nil, errors.New("must be a number")
		}
		number = parsed
	default:
		return nil, errors.New("must be a number")
	}
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return nil, errors.New("must be a finite number")
	}
	if p.Type == "integer" && number != math.Trunc(number) {
		return nil, errors.New("must be a whole number")
	}
	for _, bound := range []struct {
		value any
		below bool
	}{{p.Min, true}, {p.Max, false}} {
		if bound.value == nil {
			continue
		}
		limit, err := Parameter{Type: "number"}.coerceNumber(bound.value)
		if err != nil {
			return nil, err
		}
		if bound.below && number < limit.(float64) || !bound.below && number > limit.(float64) {
			return nil, fmt.Errorf("must be between %v and %v", orAny(p.Min), orAny(p.Max))
		}
	}
	if p.Type == "integer" {
		return int64(number), nil
	}
	return number, nil
}

func (p Parameter) coerceDuration(value any) (any, error) {
	text, ok := value.(string)
	duration, err := time.ParseDuration(text)
	if !ok || err != nil || duration <= 0 {
		return nil, errors.New("must be a positive duration such as 10m")
	}
	for _, bound := range []struct {
		value any
		below bool
	}{{p.Min, true}, {p.Max, false}} {
		limit, ok := bound.value.(string)
		if !ok {
			continue
		}
		parsed, err := time.ParseDuration(limit)
		if err != nil {
			return nil, errors.New("bounds must be durations such as 10m")
		}
		if bound.below && duration < parsed || !bound.below && duration > parsed {
			return nil, fmt.Errorf("must be between %v and %v", orAny(p.Min), orAny(p.Max))
		}
	}
	return text, nil
}

func orAny(value any) any {
	if value == nil {
		return "any"
	}
	return value
}

// Instantiate checks supplied parameter values against the template, fills in
// defaults, and returns the definition the template produces.
func (t Template) Instantiate(values map[string]any) ([]byte, map[string]any, error) {
	resolved := make(map[string]any, len(t.Parameters))
	for name := range values {
		if !slices.ContainsFunc(t.Parameters, func(p Parameter) bool { return p.Name == name }) {
			return nil, nil, invalid("parameters."+name, "is not a parameter of this template")
		}
	}
	for _, parameter := range t.Parameters {
		value, ok := values[parameter.Name]
		if !ok || value == nil {
			if parameter.Default == nil {
				return nil, nil, invalid("parameters."+parameter.Name, "is required")
			}
			value = parameter.Default
		}
		coerced, err := parameter.coerce(value)
		if err != nil {
			return nil, nil, invalid("parameters."+parameter.Name, err.Error())
		}
		resolved[parameter.Name] = coerced
	}
	definition, err := t.substitute(resolved)
	if err != nil {
		return nil, nil, err
	}
	return definition, resolved, nil
}

// substitute replaces placeholders with values and validates the result.
func (t Template) substitute(values map[string]any) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(t.Body))
	decoder.UseNumber()
	var body any
	if err := decoder.Decode(&body); err != nil {
		return nil, invalid("definition", "must be a JSON object: "+err.Error())
	}
	if _, ok := body.(map[string]any); !ok {
		return nil, invalid("definition", "must be a JSON object")
	}
	data, err := json.Marshal(fill(body, values))
	if err != nil {
		return nil, err
	}
	if _, err := ParseDefinition(data); err != nil {
		return nil, err
	}
	return data, nil
}

func fill(node any, values map[string]any) any {
	switch typed := node.(type) {
	case map[string]any:
		for key, value := range typed {
			typed[key] = fill(value, values)
		}
		return typed
	case []any:
		for i, value := range typed {
			typed[i] = fill(value, values)
		}
		return typed
	case string:
		if match := wholeHolder.FindStringSubmatch(typed); match != nil {
			return values[match[1]]
		}
		return placeholder.ReplaceAllStringFunc(typed, func(text string) string {
			return parameterText(values[placeholder.FindStringSubmatch(text)[1]])
		})
	default:
		return node
	}
}

func parameterText(value any) string {
	switch typed := value.(type) {
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case string:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}

// TemplateSave is a request to store a new version of a template.
type TemplateSave struct {
	Template        Template
	ExpectedVersion int
	OwnerID         string
	SessionID       string
	OperationKey    string
}

// SaveTemplate stores the next version of a template. A new template starts at
// version 1; an existing one requires the version it replaces. The same
// operation key replays its result.
func (s *Store) SaveTemplate(ctx context.Context, request TemplateSave, now time.Time) (Template, error) {
	if err := request.Template.Validate(); err != nil {
		return Template{}, err
	}
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return Template{}, err
	}
	defer tx.Rollback()
	if request.OperationKey != "" {
		var id string
		var version int
		err := tx.QueryRowContext(ctx, `SELECT id, version FROM task_templates WHERE author_session = ? AND operation_key = ?`,
			request.SessionID, request.OperationKey).Scan(&id, &version)
		if err == nil {
			return getTemplate(ctx, tx, id, version)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Template{}, err
		}
	}
	var current int
	var builtin bool
	err = tx.QueryRowContext(ctx, `SELECT version, builtin FROM task_templates WHERE id = ? ORDER BY version DESC LIMIT 1`,
		request.Template.ID).Scan(&current, &builtin)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Template{}, err
	}
	if builtin {
		return Template{}, ErrTemplateReadOnly
	}
	if current != request.ExpectedVersion {
		return Template{}, &TemplateConflictError{Current: current}
	}
	parameters, err := json.Marshal(request.Template.Parameters)
	if err != nil {
		return Template{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_templates (id, version, name, description, parameters, body, author_owner, author_session, operation_key, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, request.Template.ID, current+1, strings.TrimSpace(request.Template.Name),
		strings.TrimSpace(request.Template.Description), string(parameters), compactJSON(request.Template.Body),
		request.OwnerID, request.SessionID, request.OperationKey, timestamp(now)); err != nil {
		return Template{}, err
	}
	saved, err := getTemplate(ctx, tx, request.Template.ID, current+1)
	if err != nil {
		return Template{}, err
	}
	return saved, tx.Commit()
}

func compactJSON(data []byte) string {
	var buffer bytes.Buffer
	if json.Compact(&buffer, data) != nil {
		return string(data)
	}
	return buffer.String()
}

// Template returns one version of a template, or its latest when version is 0.
func (s *Store) Template(ctx context.Context, id string, version int) (Template, error) {
	return getTemplate(ctx, s.reader, id, version)
}

func getTemplate(ctx context.Context, db queryer, id string, version int) (Template, error) {
	row := db.QueryRowContext(ctx, `
		SELECT id, version, name, description, parameters, body, builtin, created_at FROM task_templates
		WHERE id = ?1 AND (?2 = 0 OR version = ?2) ORDER BY version DESC LIMIT 1`, id, version)
	template, err := scanTemplate(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Template{}, ErrTemplateNotFound
	}
	return template, err
}

func scanTemplate(row rowScanner) (Template, error) {
	var template Template
	var parameters, body, created string
	if err := row.Scan(&template.ID, &template.Version, &template.Name, &template.Description, &parameters, &body,
		&template.Builtin, &created); err != nil {
		return Template{}, err
	}
	if err := json.Unmarshal([]byte(parameters), &template.Parameters); err != nil {
		return Template{}, err
	}
	template.Body = json.RawMessage(body)
	var err error
	template.CreatedAt, err = time.Parse(dbTime, created)
	return template, err
}

// Templates lists the latest version of every template, built-in ones first.
func (s *Store) Templates(ctx context.Context) ([]Template, error) {
	rows, err := s.reader.QueryContext(ctx, `
		SELECT id, version, name, description, parameters, body, builtin, created_at FROM task_templates t
		WHERE version = (SELECT MAX(version) FROM task_templates WHERE id = t.id)
		ORDER BY builtin DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	templates := []Template{}
	for rows.Next() {
		template, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		templates = append(templates, template)
	}
	return templates, rows.Err()
}

// syncBuiltinTemplates stores any built-in template version the database does
// not have yet. Earlier versions stay, so tasks keep their provenance.
func syncBuiltinTemplates(ctx context.Context, db *sql.DB, now time.Time) error {
	for _, template := range builtinTemplates {
		if err := template.Validate(); err != nil {
			return fmt.Errorf("built-in template %s: %w", template.ID, err)
		}
		parameters, err := json.Marshal(template.Parameters)
		if err != nil {
			return err
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO task_templates (id, version, name, description, parameters, body, builtin, created_at)
			VALUES (?, ?, ?, ?, ?, ?, 1, ?) ON CONFLICT (id, version) DO NOTHING`, template.ID, template.Version, template.Name,
			template.Description, string(parameters), compactJSON(template.Body), timestamp(now)); err != nil {
			return err
		}
	}
	return nil
}
