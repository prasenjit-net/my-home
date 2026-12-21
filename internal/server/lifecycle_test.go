package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
	"github.com/prasenjit-net/my-home/internal/tasks"
	"github.com/prasenjit-net/my-home/internal/version"
)

const deskTask = `{
  "schema_version": 1,
  "name": "Turn off the office desk light",
  "triggers": [{"id":"now","type":"immediate"}],
  "inputs": [{"id":"desk","type":"ha_state","entity_id":"light.office_desk_light","value_type":"string"}],
  "condition": {"op":"eq","input":"desk","value":"on"},
  "actions": [{"id":"off","type":"ha_service","service":"light.turn_off","targets":["light.office_desk_light"]}]
}`

func TestAppRunsTasksThroughSharedHomeAssistantClient(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("light.office_desk_light", "on", map[string]any{"friendly_name": "Office desk light"})
	t.Setenv("HOME_ASSISTANT_URL", fake.URL)
	t.Setenv("HOME_ASSISTANT_TOKEN", hatest.Token)
	cfg := testConfig()
	cfg.Tasks.DatabasePath = filepath.Join(t.TempDir(), "my-home.db")
	app, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer app.Stop(ctx)
	for !app.home.Synced() {
		if ctx.Err() != nil {
			t.Fatal("Home Assistant cache did not sync")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// The shared client's status is served to the Light Events page.
	res := httptest.NewRecorder()
	handler := app.Handler()
	statusRequest := httptest.NewRequest(http.MethodGet, "/api/home-assistant/status", nil)
	statusRequest.AddCookie(signIn(t, app, handler))
	handler.ServeHTTP(res, statusRequest)
	var status struct{ Configured, Connected, Synced bool }
	if err := json.Unmarshal(res.Body.Bytes(), &status); err != nil || !status.Configured || !status.Connected || !status.Synced {
		t.Fatalf("status = %s, %v", res.Body.String(), err)
	}

	definition, err := tasks.ParseDefinition([]byte(deskTask))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	inputs := tasks.Capture(&homeAdapter{client: app.home}, definition.Inputs, now)
	task, err := app.store.Create(ctx, tasks.Creation{
		Definition: definition, OwnerID: "owner", SessionID: "session", OperationKey: "op",
	}, now, cfg.Tasks.LateGrace, inputs)
	if err != nil || task.State != "draining" {
		t.Fatalf("create = %+v, %v", task, err)
	}
	app.runtime.Wake()
	if !fake.WaitCalls(ctx, 1) {
		t.Fatal("runtime did not dispatch the light command")
	}
	for {
		current, err := app.store.Task(ctx, task.ID)
		if err == nil && current.State == "completed" {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("task did not complete: %+v, %v", current, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Service != "turn_off" || fake.State("light.office_desk_light") != "off" {
		t.Fatalf("calls = %+v", calls)
	}
	if err := app.Stop(ctx); err != nil {
		t.Fatal(err)
	}
}

const motionTask = `{
  "schema_version": 1,
  "name": "Light the desk on motion",
  "triggers": [{"id":"motion","type":"ha_state_changed","entity_id":"binary_sensor.office_motion","to":"on"}],
  "actions": [{"id":"on","type":"ha_service","service":"light.turn_on","targets":["light.office_desk_light"]}],
  "stop": {"max_runs": 2}
}`

func TestEventTaskIgnoresChangesDuringReconnectGap(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("light.office_desk_light", "off", nil)
	fake.SetState("binary_sensor.office_motion", "off", nil)
	t.Setenv("HOME_ASSISTANT_URL", fake.URL)
	t.Setenv("HOME_ASSISTANT_TOKEN", hatest.Token)
	cfg := testConfig()
	cfg.Tasks.DatabasePath = filepath.Join(t.TempDir(), "my-home.db")
	app, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	definition, err := tasks.ParseDefinition([]byte(motionTask))
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer app.Stop(ctx)
	task, err := app.store.Create(ctx, tasks.Creation{Definition: definition, OwnerID: "owner", SessionID: "session", OperationKey: "motion"},
		time.Now(), cfg.Tasks.LateGrace, nil)
	if err != nil || task.State != "active" {
		t.Fatalf("create = %+v, %v", task, err)
	}
	app.runtime.Wake()
	for !app.home.Synced() || app.home.TemperatureUnit() != "°C" {
		if ctx.Err() != nil {
			t.Fatal("Home Assistant cache and configuration did not load")
		}
		time.Sleep(5 * time.Millisecond)
	}
	admitted := func() (int, int) {
		views, err := app.store.Occurrences(ctx, task.ID, 100)
		if err != nil {
			t.Fatal(err)
		}
		count, succeeded := 0, 0
		for _, view := range views {
			if view.Outcome == "admitted" {
				count++
			}
			if view.RunState == "succeeded" {
				succeeded++
			}
		}
		return count, succeeded
	}
	// The runtime subscribes asynchronously: repeat the transition until the
	// first one is admitted, then wait for its run.
	for {
		fake.SetState("binary_sensor.office_motion", "on", nil)
		time.Sleep(20 * time.Millisecond)
		if count, _ := admitted(); count > 0 {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("event was not admitted")
		}
		fake.SetState("binary_sensor.office_motion", "off", nil)
	}
	for {
		if count, succeeded := admitted(); count == 1 && succeeded == 1 {
			break
		} else if count > 1 {
			t.Fatalf("admitted %d runs for one transition", count)
		}
		if ctx.Err() != nil {
			t.Fatal("event run did not succeed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	fake.SetState("binary_sensor.office_motion", "off", nil)

	// motion turns on while the connection is down. The resync applies the
	// new state without an event, so the change is not a trigger.
	connections := fake.Connections()
	fake.Drop()
	fake.SetStateQuietly("binary_sensor.office_motion", "on", nil)
	if !fake.WaitConnections(ctx, connections+1) {
		t.Fatal("client did not reconnect")
	}
	for !app.home.Synced() {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if count, _ := admitted(); count != 1 {
		t.Fatalf("a change during the gap was admitted: %d runs", count)
	}

	fake.SetState("binary_sensor.office_motion", "off", nil)
	fake.SetState("binary_sensor.office_motion", "on", nil)
	for {
		current, err := app.store.Task(ctx, task.ID)
		if err == nil && current.State == "completed" && current.StateReason == "max_runs" {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("task did not complete after its run limit: %+v, %v", current, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if count, succeeded := admitted(); count != 2 || succeeded != 2 {
		t.Fatalf("admitted %d, succeeded %d", count, succeeded)
	}
}
