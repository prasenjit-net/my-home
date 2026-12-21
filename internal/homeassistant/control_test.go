package homeassistant

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
)

func TestAllowlistPatterns(t *testing.T) {
	allow := Allowlist{
		Actions:  []string{"light.*", "scene.turn_on"},
		Entities: []string{"light.kitchen_*", "scene.*", "switch.kettle"},
	}
	for _, tc := range []struct {
		action   string
		entities []string
		ok       bool
	}{
		{"light.turn_on", []string{"light.kitchen_main"}, true},
		{"light.toggle", []string{"light.kitchen_main", "light.kitchen_island"}, true},
		{"light.turn_on", []string{"light.bedroom"}, false},
		{"light.turn_on", []string{"light.kitchen_main", "light.bedroom"}, false},
		{"scene.turn_on", []string{"scene.cooking"}, true},
		{"scene.apply", []string{"scene.cooking"}, false},
		{"switch.turn_on", []string{"switch.kettle"}, false},
		{"lock.unlock", []string{"lock.front_door"}, false},
	} {
		if err := allow.Check(tc.action, tc.entities); (err == nil) != tc.ok {
			t.Errorf("Check(%s, %v) = %v, want ok=%v", tc.action, tc.entities, err, tc.ok)
		}
	}
	everything := Allowlist{Actions: []string{"*"}, Entities: []string{"*"}}
	if err := everything.Check("lock.unlock", []string{"lock.front_door"}); err != nil {
		t.Errorf("* should allow everything: %v", err)
	}
}

func TestAllowlistNamesScriptsOneByOne(t *testing.T) {
	// Entities * must not reach every script: only the named ones run.
	allow := Allowlist{
		Actions:  []string{"light.*", "scene.turn_on"},
		Entities: []string{"*"},
		Scripts:  []string{"script.wind_down", "script.outdoor_*"},
	}
	for _, tc := range []struct {
		action   string
		entities []string
		ok       bool
	}{
		{"script.turn_on", []string{"script.wind_down"}, true},
		{"script.turn_off", []string{"script.wind_down"}, true},
		{"script.turn_on", []string{"script.outdoor_lighting_control"}, true},
		{"script.turn_on", []string{"script.wind_down", "script.outdoor_lighting_control"}, true},
		{"script.turn_on", []string{"script.away_mode"}, false},
		{"script.turn_on", []string{"script.wind_down", "script.away_mode"}, false},
		{"script.toggle", []string{"script.wind_down"}, false},
		{"script.reload", nil, false},
		{"script.turn_on", nil, false},
		// Only the script services start a listed script.
		{"homeassistant.turn_on", []string{"script.wind_down"}, false},
	} {
		if err := allow.Check(tc.action, tc.entities); (err == nil) != tc.ok {
			t.Errorf("Check(%s, %v) = %v, want ok=%v", tc.action, tc.entities, err, tc.ok)
		}
	}
	// Scripts already allowed through Actions and Entities keep working.
	everything := Allowlist{Actions: []string{"*"}, Entities: []string{"*"}}
	if err := everything.Check("lock.unlock", []string{"lock.front_door"}); err != nil {
		t.Errorf("* should allow everything: %v", err)
	}
}

func controlServer(t *testing.T, client *Client) *httptest.Server {
	t.Helper()
	handler := NewControlHandler(client, Allowlist{Actions: []string{"light.*"}, Entities: []string{"light.*"}}, quietLogger())
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/home/services/{domain}/{service}", handler.CallService)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func post(t *testing.T, server *httptest.Server, path, contentType, body string) (int, string) {
	t.Helper()
	response, err := server.Client().Post(server.URL+"/api/home/services/"+path, contentType, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var text strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := response.Body.Read(buf)
		text.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return response.StatusCode, text.String()
}

func TestControlCallsAllowedService(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("light.kitchen", "off", nil)
	server := controlServer(t, NewClient(fake.URL, hatest.Token, quietLogger()))

	status, body := post(t, server, "light/turn_on", "application/json", `{"entity_id":"light.kitchen, light.hall","brightness_pct":40}`)
	if status != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("status %d: %s", status, body)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Domain != "light" || calls[0].Service != "turn_on" {
		t.Fatalf("calls = %+v", calls)
	}
	want := map[string]any{"entity_id": []any{"light.kitchen", "light.hall"}, "brightness_pct": float64(40)}
	if !reflect.DeepEqual(calls[0].Data, want) {
		t.Fatalf("service data = %#v, want %#v", calls[0].Data, want)
	}
	if fake.State("light.kitchen") != "on" {
		t.Fatal("light did not turn on")
	}
}

func TestControlRefusesBeforeCallingHomeAssistant(t *testing.T) {
	fake := hatest.New(t)
	server := controlServer(t, NewClient(fake.URL, hatest.Token, quietLogger()))
	for _, tc := range []struct {
		name, path, contentType, body string
		status                        int
	}{
		{"service not allowed", "lock/unlock", "application/json", `{"entity_id":"lock.front_door"}`, http.StatusForbidden},
		{"entity not allowed", "light/turn_on", "application/json", `{"entity_id":["light.hall","lock.front_door"]}`, http.StatusForbidden},
		{"area target", "light/turn_on", "application/json", `{"entity_id":"light.hall","area_id":"kitchen"}`, http.StatusBadRequest},
		{"target object", "light/turn_on", "application/json", `{"target":{"entity_id":"light.hall"}}`, http.StatusBadRequest},
		{"no entity", "light/turn_on", "application/json", `{"brightness":10}`, http.StatusBadRequest},
		{"all entities", "light/turn_off", "application/json", `{"entity_id":"all"}`, http.StatusBadRequest},
		{"not an object", "light/turn_on", "application/json", `["light.hall"]`, http.StatusBadRequest},
		{"form post", "light/turn_on", "text/plain", `{"entity_id":"light.hall"}`, http.StatusUnsupportedMediaType},
		{"bad service name", "light/turn-on", "application/json", `{"entity_id":"light.hall"}`, http.StatusNotFound},
	} {
		if status, body := post(t, server, tc.path, tc.contentType, tc.body); status != tc.status {
			t.Errorf("%s: status %d, want %d: %s", tc.name, status, tc.status, body)
		}
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Fatalf("refused requests reached Home Assistant: %+v", calls)
	}
}

func TestControlReportsHomeAssistantFailures(t *testing.T) {
	fake := hatest.New(t)
	fake.SetServiceStatus(http.StatusBadRequest)
	server := controlServer(t, NewClient(fake.URL, hatest.Token, quietLogger()))
	if status, body := post(t, server, "light/turn_on", "application/json", `{"entity_id":"light.hall"}`); status != http.StatusBadGateway || !strings.Contains(body, "HTTP 400") {
		t.Fatalf("refused call: status %d: %s", status, body)
	}

	unconfigured := controlServer(t, NewClient("", "", quietLogger()))
	if status, body := post(t, unconfigured, "light/turn_on", "application/json", `{"entity_id":"light.hall"}`); status != http.StatusServiceUnavailable || !strings.Contains(body, "HOME_ASSISTANT_URL") {
		t.Fatalf("unconfigured: status %d: %s", status, body)
	}
}

func TestControlRefusesBlockedDeviceClasses(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("cover.garage_garage_door_garage_door", "closed", map[string]any{"device_class": "garage"})
	fake.SetState("cover.living_room_blinds", "open", map[string]any{"device_class": "blind"})
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	handler := NewControlHandler(client, Allowlist{
		Actions: []string{"cover.*"}, Entities: []string{"*"}, BlockedDeviceClasses: []string{"garage", "gate", "door"},
	}, quietLogger())
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/home/services/{domain}/{service}", handler.CallService)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	// Before the cache syncs, a device class cannot be checked.
	if status, _ := post(t, server, "cover/close_cover", "application/json", `{"entity_id":"cover.living_room_blinds"}`); status != http.StatusServiceUnavailable {
		t.Errorf("before sync = %d, want 503", status)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go client.Run(ctx)
	waitFor(t, "sync", client.Synced)

	for _, tt := range []struct {
		body string
		want int
	}{
		{`{"entity_id":"cover.living_room_blinds"}`, http.StatusOK},
		{`{"entity_id":"cover.garage_garage_door_garage_door"}`, http.StatusForbidden},
		{`{"entity_id":["cover.living_room_blinds","cover.garage_garage_door_garage_door"]}`, http.StatusForbidden},
	} {
		if status, body := post(t, server, "cover/open_cover", "application/json", tt.body); status != tt.want {
			t.Errorf("%s = %d %s, want %d", tt.body, status, body, tt.want)
		}
	}
	if fake.State("cover.garage_garage_door_garage_door") != "closed" {
		t.Error("the garage door moved")
	}
}
