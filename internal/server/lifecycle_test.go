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

	"github.com/prasenjit-net/my-home/internal/config"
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
	cfg := config.Default()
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
	app.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/home-assistant/status", nil))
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
