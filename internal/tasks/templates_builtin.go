package tasks

import "encoding/json"

// builtinTemplates ship with my-home. Raise a template's version to change
// it: earlier versions stay stored so tasks keep their provenance.
var builtinTemplates = []Template{
	{
		ID:          "light_off_after",
		Version:     1,
		Name:        "Turn a light off after a delay",
		Description: "Once, after the delay, turns the light off if it is still on.",
		Parameters: []Parameter{
			{Name: "light", Type: "entity", Domain: "light", Description: "The light to turn off"},
			{Name: "after", Type: "duration", Default: "10m", Min: "1m", Max: "24h", Description: "How long to wait from creation"},
		},
		Body: json.RawMessage(`{
			"schema_version": 1,
			"name": "Turn off {{light}} after {{after}}",
			"triggers": [{"id": "timer", "type": "timed_once", "after": "{{after}}"}],
			"inputs": [{"id": "light", "type": "ha_state", "entity_id": "{{light}}", "value_type": "string"}],
			"condition": {"op": "eq", "input": "light", "value": "on"},
			"actions": [{"id": "off", "type": "ha_service", "service": "light.turn_off", "targets": ["{{light}}"]}]
		}`),
	},
	{
		ID:          "nightly_light_off",
		Version:     1,
		Name:        "Turn a light off every night",
		Description: "Every night at the given local time, turns the light off if it is on, until the task is cancelled.",
		Parameters: []Parameter{
			{Name: "light", Type: "entity", Domain: "light", Description: "The light to turn off"},
			{Name: "time", Type: "time", Default: "23:00", Description: "Local time, HH:MM"},
			{Name: "time_zone", Type: "string", Default: "UTC", Description: "The user's IANA time zone, such as America/New_York"},
		},
		Body: json.RawMessage(`{
			"schema_version": 1,
			"name": "Turn off {{light}} nightly at {{time}}",
			"triggers": [{"id": "nightly", "type": "calendar", "time": "{{time}}", "time_zone": "{{time_zone}}"}],
			"inputs": [{"id": "light", "type": "ha_state", "entity_id": "{{light}}", "value_type": "string"}],
			"condition": {"op": "eq", "input": "light", "value": "on"},
			"actions": [{"id": "off", "type": "ha_service", "service": "light.turn_off", "targets": ["{{light}}"]}],
			"stop": {"never": true}
		}`),
	},
}
