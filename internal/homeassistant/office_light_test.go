package homeassistant

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestToggleOfficeDeskLight(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, test := range []struct {
		name, origin           string
		upstreamCode, wantCode int
		wantCall               bool
	}{
		{"same origin", "http://my-home.local", http.StatusOK, http.StatusNoContent, true},
		{"rejected token", "http://my-home.local", http.StatusUnauthorized, http.StatusBadGateway, true},
		{"cross origin", "http://other.local", http.StatusOK, http.StatusForbidden, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := New("wss://ha.example/internal/ha/api/websocket", "test-token", logger)
			var calls int
			handler.client.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				calls++
				if request.Method != http.MethodPost || request.URL.String() != "https://ha.example/internal/ha/api/services/light/toggle" {
					t.Errorf("unexpected Home Assistant request: %s %s", request.Method, request.URL)
				}
				if request.Header.Get("Authorization") != "Bearer test-token" || request.Header.Get("Content-Type") != "application/json" {
					t.Error("unexpected Home Assistant request headers")
				}
				var payload map[string]string
				if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
					t.Errorf("decode Home Assistant request: %v", err)
				}
				if len(payload) != 1 || payload["entity_id"] != "light.office_desk_light" {
					t.Errorf("unexpected Home Assistant target: %#v", payload)
				}
				return &http.Response{StatusCode: test.upstreamCode, Body: io.NopCloser(strings.NewReader("[]"))}, nil
			})

			// Browser-supplied entities cannot override the configured target.
			request := httptest.NewRequest(http.MethodPost, "http://my-home.local/api/home-assistant/office-desk-light/toggle", strings.NewReader(`{"entity_id":"light.other_room"}`))
			request.Header.Set("Origin", test.origin)
			response := httptest.NewRecorder()
			handler.ToggleOfficeDeskLight(response, request)
			if response.Code != test.wantCode {
				t.Errorf("status = %d, want %d", response.Code, test.wantCode)
			}
			if calls > 1 || (calls == 1) != test.wantCall {
				t.Errorf("Home Assistant calls = %d, want call %t", calls, test.wantCall)
			}
		})
	}
}
