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
	fake.SetState("light.kitchen", "off", nil)
	fake.SetState("script.wind_down", "off", nil)
	fake.SetState("climate.upstairs", "heat", map[string]any{"temperature": 20})
	fake.SetState("cover.garage_door", "closed", map[string]any{"device_class": "garage"})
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

	// Whatever a dashboard calls goes through: the dashboards' code decides
	// what they call, such as the scripts behind the Lights shortcuts.
	for _, call := range []struct{ path, body string }{
		{"script/turn_on", `{"entity_id":"script.wind_down","variables":{"turn_on":false}}`},
		{"climate/set_temperature", `{"entity_id":"climate.upstairs","temperature":21}`},
		{"cover/open_cover", `{"entity_id":"cover.garage_door"}`},
	} {
		if status, body := post(t, server, call.path, "application/json", call.body); status != http.StatusOK {
			t.Errorf("%s: status %d: %s", call.path, status, body)
		}
	}
	if calls := fake.Calls(); len(calls) != 4 || calls[1].Domain != "script" || calls[1].Service != "turn_on" {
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
