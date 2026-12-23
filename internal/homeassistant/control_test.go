package homeassistant

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
)

func controlServer(t *testing.T, client *Client) *httptest.Server {
	t.Helper()
	handler := NewControlHandler(client, quietLogger())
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

func TestControlCallsTheService(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("light.office_desk_light", "off", nil)
	fake.SetState("light.office_floor_light", "off", nil)
	fake.SetState("script.outdoor_lighting_control", "off", nil)
	fake.SetState("climate.upstairs_thermostat_t6_pro_thermostat", "heat", map[string]any{"temperature": 20})
	server := controlServer(t, NewClient(fake.URL, hatest.Token, quietLogger()))

	status, body := post(t, server, "light/turn_on", "application/json", `{"entity_id":"light.office_desk_light, light.office_floor_light","brightness_pct":40}`)
	if status != http.StatusOK || !strings.Contains(body, `"ok":true`) {
		t.Fatalf("status %d: %s", status, body)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Domain != "light" || calls[0].Service != "turn_on" {
		t.Fatalf("calls = %+v", calls)
	}
	want := map[string]any{"entity_id": []any{"light.office_desk_light", "light.office_floor_light"}, "brightness_pct": float64(40)}
	if !reflect.DeepEqual(calls[0].Data, want) {
		t.Fatalf("service data = %#v, want %#v", calls[0].Data, want)
	}
	if fake.State("light.office_desk_light") != "on" {
		t.Fatal("light did not turn on")
	}

	// Each kind of call the dashboards make goes through.
	for _, call := range []struct{ path, body string }{
		{"light/turn_on", `{"entity_id":"light.office_desk_light","color_temp_kelvin":3000}`},
		{"light/turn_on", `{"entity_id":"light.office_desk_light","rgb_color":[255,120,0]}`},
		{"light/turn_off", `{"entity_id":["light.office_desk_light","light.office_floor_light"]}`},
		{"script/turn_on", `{"entity_id":"script.outdoor_lighting_control","variables":{"turn_on":false}}`},
		{"climate/set_temperature", `{"entity_id":"climate.upstairs_thermostat_t6_pro_thermostat","temperature":21.5}`},
		{"climate/set_hvac_mode", `{"entity_id":"climate.upstairs_thermostat_t6_pro_thermostat","hvac_mode":"cool"}`},
	} {
		if status, body := post(t, server, call.path, "application/json", call.body); status != http.StatusOK {
			t.Errorf("%s %s: status %d: %s", call.path, call.body, status, body)
		}
	}
	if calls := fake.Calls(); len(calls) != 7 || calls[4].Domain != "script" || calls[4].Service != "turn_on" {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestControlRefusesBeforeCallingHomeAssistant(t *testing.T) {
	fake := hatest.New(t)
	server := controlServer(t, NewClient(fake.URL, hatest.Token, quietLogger()))
	for _, tc := range []struct {
		name, path, contentType, body string
		status                        int
	}{
		{"area target", "light/turn_on", "application/json", `{"entity_id":"light.office_desk_light","area_id":"kitchen"}`, http.StatusBadRequest},
		{"target object", "light/turn_on", "application/json", `{"target":{"entity_id":"light.office_desk_light"}}`, http.StatusBadRequest},
		{"no entity", "light/turn_on", "application/json", `{"brightness_pct":10}`, http.StatusBadRequest},
		{"all entities", "light/turn_off", "application/json", `{"entity_id":"all"}`, http.StatusBadRequest},
		{"not an object", "light/turn_on", "application/json", `["light.office_desk_light"]`, http.StatusBadRequest},
		{"form post", "light/turn_on", "text/plain", `{"entity_id":"light.office_desk_light"}`, http.StatusUnsupportedMediaType},
		{"bad service name", "light/turn-on", "application/json", `{"entity_id":"light.office_desk_light"}`, http.StatusNotFound},

		{"service no dashboard calls", "lock/unlock", "application/json", `{"entity_id":"lock.front_door"}`, http.StatusForbidden},
		{"listed entity, other service", "light/toggle", "application/json", `{"entity_id":"light.office_desk_light"}`, http.StatusForbidden},
		{"unlisted light", "light/turn_on", "application/json", `{"entity_id":"light.hall"}`, http.StatusForbidden},
		{"one unlisted light among listed", "light/turn_off", "application/json", `{"entity_id":["light.office_desk_light","light.hall"]}`, http.StatusForbidden},
		{"entity of another domain", "light/turn_on", "application/json", `{"entity_id":"switch.office_heater"}`, http.StatusForbidden},
		{"unlisted script", "script/turn_on", "application/json", `{"entity_id":"script.open_garage"}`, http.StatusForbidden},
		{"script by its own service", "script/wind_down", "application/json", `{"entity_id":"script.wind_down"}`, http.StatusForbidden},
		{"unlisted field", "light/turn_on", "application/json", `{"entity_id":"light.office_desk_light","flash":"long"}`, http.StatusForbidden},
		{"field out of range", "light/turn_on", "application/json", `{"entity_id":"light.office_desk_light","brightness_pct":500}`, http.StatusForbidden},
		{"field of the wrong type", "light/turn_on", "application/json", `{"entity_id":"light.office_desk_light","rgb_color":"red"}`, http.StatusForbidden},
		{"variables to a script that takes none", "script/turn_on", "application/json", `{"entity_id":"script.wind_down","variables":{"turn_on":true}}`, http.StatusForbidden},
		{"other variables", "script/turn_on", "application/json", `{"entity_id":"script.outdoor_lighting_control","variables":{"code":"1234"}}`, http.StatusForbidden},
		{"scripts with and without variables at once", "script/turn_on", "application/json", `{"entity_id":["script.wind_down","script.outdoor_lighting_control"]}`, http.StatusForbidden},
		{"unknown hvac mode", "climate/set_hvac_mode", "application/json", `{"entity_id":"climate.smart_space_heater","hvac_mode":"turbo"}`, http.StatusForbidden},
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
	if status, body := post(t, server, "light/turn_on", "application/json", `{"entity_id":"light.office_desk_light"}`); status != http.StatusBadGateway || !strings.Contains(body, "HTTP 400") {
		t.Fatalf("refused call: status %d: %s", status, body)
	}

	unconfigured := controlServer(t, NewClient("", "", quietLogger()))
	if status, body := post(t, unconfigured, "light/turn_on", "application/json", `{"entity_id":"light.office_desk_light"}`); status != http.StatusServiceUnavailable || !strings.Contains(body, "HOME_ASSISTANT_URL") {
		t.Fatalf("unconfigured: status %d: %s", status, body)
	}
}
