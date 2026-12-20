package tasks

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const blinkBody = `{
  "schema_version": 1,
  "name": "Blink {{light}} {{times}} times",
  "triggers": [{"id":"now","type":"immediate"}],
  "actions": [{"id":"blink","type":"repeat","count":"{{times}}","sequence":[
    {"id":"on","type":"ha_service","service":"light.turn_on","targets":["{{light}}"]},
    {"id":"off","type":"ha_service","service":"light.turn_off","targets":["{{light}}"]}
  ]}]
}`

func blinkTemplate() Template {
	return Template{
		ID: "blink", Name: "Blink a light", Body: json.RawMessage(blinkBody),
		Parameters: []Parameter{
			{Name: "light", Type: "entity", Domain: "light"},
			{Name: "times", Type: "integer", Default: 3.0, Min: 1.0, Max: 5.0},
		},
	}
}

func TestBuiltinTemplateInstantiatesThroughPreview(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	service, _ := newTestService(t, newFakeHome(map[string]string{"light.office_desk_light": "on", "light.hall": "on"}), clock)
	templates, err := service.Templates(ctx)
	if err != nil || len(templates) != 2 || templates[0].ID != "light_off_after" || !templates[0].Builtin || templates[1].ID != "nightly_light_off" {
		t.Fatalf("templates = %+v, %v", templates, err)
	}

	preview := service.PreviewTemplate(ctx, TemplateRequest{ID: "light_off_after", Parameters: map[string]any{"light": "light.office_desk_light"}}, "s")
	if !preview.OK || preview.Definition.Name != "Turn off light.office_desk_light after 10m" ||
		preview.Definition.Triggers[0].After != "10m" || preview.Definition.Actions[0].Targets[0] != "light.office_desk_light" ||
		preview.Template == nil || preview.Template.Version != 1 || preview.Template.Parameters["after"] != "10m" ||
		!preview.NextOccurrence.Equal(taskTestTime.Add(10*time.Minute)) {
		t.Fatalf("preview = %+v", preview)
	}
	created, err := service.Create(ctx, CreateRequest{PreviewToken: preview.PreviewToken, OwnerID: "o", SessionID: "s", OperationKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	detail, err := service.Get(ctx, created.Task.ID, 5)
	if err != nil || detail.Template == nil || detail.Template.ID != "light_off_after" || detail.Template.Parameters["light"] != "light.office_desk_light" {
		t.Fatalf("detail template = %+v, %v", detail.Template, err)
	}

	// A revision through the template records the new values.
	revised := service.PreviewTemplate(ctx, TemplateRequest{ID: "light_off_after", TaskID: created.Task.ID,
		Parameters: map[string]any{"light": "light.hall", "after": "20m"}}, "s")
	if !revised.OK || revised.RevisionOf == nil {
		t.Fatalf("revision preview = %+v", revised)
	}
	if _, err := service.Revise(ctx, ReviseRequest{TaskID: created.Task.ID, PreviewToken: revised.PreviewToken, OwnerID: "o", SessionID: "s", OperationKey: "r"}); err != nil {
		t.Fatal(err)
	}
	history, err := service.Revisions(ctx, created.Task.ID)
	if err != nil || len(history) != 2 || history[0].Template == nil || history[0].Template.Parameters["after"] != "20m" ||
		history[1].Template.Parameters["after"] != "10m" {
		t.Fatalf("history = %+v, %v", history, err)
	}

	for name, test := range map[string]struct {
		parameters map[string]any
		path, text string
	}{
		"missing":        {map[string]any{}, "parameters.light", "is required"},
		"wrong domain":   {map[string]any{"light": "climate.office"}, "parameters.light", "must be a light entity"},
		"below minimum":  {map[string]any{"light": "light.hall", "after": "30s"}, "parameters.after", "between 1m and 24h"},
		"unknown":        {map[string]any{"light": "light.hall", "colour": "red"}, "parameters.colour", "not a parameter"},
		"not a duration": {map[string]any{"light": "light.hall", "after": 10.0}, "parameters.after", "positive duration"},
	} {
		preview := service.PreviewTemplate(ctx, TemplateRequest{ID: "light_off_after", Parameters: test.parameters}, "s")
		if preview.OK || len(preview.Errors) != 1 || preview.Errors[0].Path != test.path || !strings.Contains(preview.Errors[0].Message, test.text) {
			t.Fatalf("%s: errors = %+v", name, preview.Errors)
		}
	}
	if preview := service.PreviewTemplate(ctx, TemplateRequest{ID: "missing"}, "s"); preview.OK || preview.Errors[0].Path != "template.id" {
		t.Fatalf("missing template: %+v", preview.Errors)
	}
}

func TestSavedTemplatesAreVersioned(t *testing.T) {
	ctx := t.Context()
	clock := &testClock{now: taskTestTime}
	service, _ := newTestService(t, newFakeHome(map[string]string{"light.hall": "off"}), clock)
	save := func(template Template, expected int, key string) (Template, error) {
		return service.SaveTemplate(ctx, SaveTemplateRequest{Template: template, ExpectedVersion: expected, OwnerID: "o", SessionID: "s", OperationKey: key})
	}
	first, err := save(blinkTemplate(), 0, "v1")
	if err != nil || first.Version != 1 {
		t.Fatalf("first = %+v, %v", first, err)
	}
	if replay, err := save(blinkTemplate(), 0, "v1"); err != nil || replay.Version != 1 {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	var conflict *TemplateConflictError
	if _, err := save(blinkTemplate(), 0, "again"); !errors.As(err, &conflict) || conflict.Current != 1 {
		t.Fatalf("stale save: %v", err)
	}
	second := blinkTemplate()
	second.Parameters[1].Default = 2.0
	if saved, err := save(second, 1, "v2"); err != nil || saved.Version != 2 {
		t.Fatalf("second = %+v, %v", saved, err)
	}

	// The latest version applies by default, and an earlier one on request.
	latest := service.PreviewTemplate(ctx, TemplateRequest{ID: "blink", Parameters: map[string]any{"light": "light.hall"}}, "s")
	pinned := service.PreviewTemplate(ctx, TemplateRequest{ID: "blink", Version: 1, Parameters: map[string]any{"light": "light.hall"}}, "s")
	if !latest.OK || latest.Definition.Actions[0].Count != 2 || latest.Definition.Name != "Blink light.hall 2 times" || latest.Template.Version != 2 {
		t.Fatalf("latest = %+v", latest)
	}
	if !pinned.OK || pinned.Definition.Actions[0].Count != 3 || pinned.Template.Version != 1 {
		t.Fatalf("pinned = %+v", pinned)
	}
	if preview := service.PreviewTemplate(ctx, TemplateRequest{ID: "blink", Parameters: map[string]any{"light": "light.hall", "times": 2.5}}, "s"); preview.OK || !strings.Contains(preview.Errors[0].Message, "whole number") {
		t.Fatalf("fractional count: %+v", preview.Errors)
	}

	builtin := blinkTemplate()
	builtin.ID = "light_off_after"
	if _, err := save(builtin, 1, "builtin"); !errors.Is(err, ErrTemplateReadOnly) {
		t.Fatalf("saving over a built-in: %v", err)
	}
	for name, change := range map[string]func(*Template){
		"undeclared placeholder": func(t *Template) {
			t.Body = json.RawMessage(strings.Replace(blinkBody, "{{light}} {{times}}", "{{room}}", 1))
		},
		"unused parameter":      func(t *Template) { t.Parameters = append(t.Parameters, Parameter{Name: "spare", Type: "boolean"}) },
		"invalid with defaults": func(t *Template) { t.Parameters[1] = Parameter{Name: "times", Type: "integer", Default: 30.0} },
		"bad type":              func(t *Template) { t.Parameters[0].Type = "room" },
		"bad id":                func(t *Template) { t.ID = "Blink!" },
	} {
		template := blinkTemplate()
		template.ID = "broken"
		change(&template)
		var validation *ValidationError
		if _, err := save(template, 0, name); !errors.As(err, &validation) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
