package homeassistant

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
)

func TestToggleOfficeDeskLight(t *testing.T) {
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
			fake := hatest.New(t)
			fake.SetServiceStatus(test.upstreamCode)
			handler := NewHandler(NewClient(fake.URL, hatest.Token, quietLogger()), quietLogger())

			// Browser-supplied entities cannot override the configured target.
			request := httptest.NewRequest(http.MethodPost, "http://my-home.local/api/home-assistant/office-desk-light/toggle", strings.NewReader(`{"entity_id":"light.other_room"}`))
			request.Header.Set("Origin", test.origin)
			response := httptest.NewRecorder()
			handler.ToggleOfficeDeskLight(response, request)
			if response.Code != test.wantCode {
				t.Errorf("status = %d, want %d", response.Code, test.wantCode)
			}
			calls := fake.Calls()
			if len(calls) > 1 || (len(calls) == 1) != test.wantCall {
				t.Fatalf("Home Assistant calls = %+v, want call %t", calls, test.wantCall)
			}
			if len(calls) == 1 && (calls[0].Domain != "light" || calls[0].Service != "toggle" ||
				len(calls[0].Data) != 1 || calls[0].Data["entity_id"] != "light.office_desk_light") {
				t.Errorf("unexpected Home Assistant call: %+v", calls[0])
			}
		})
	}
}
