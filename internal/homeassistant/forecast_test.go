package homeassistant

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
)

func forecastServer(t *testing.T, client *Client, now *time.Time) *httptest.Server {
	t.Helper()
	handler := NewMediaHandler(client, nil, quietLogger())
	handler.now = func() time.Time { return *now }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/home/entities/{entity_id}/forecast", handler.Forecast)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func forecastCalls(fake *hatest.Server) int {
	count := 0
	for _, call := range fake.Calls() {
		if call.Domain == "weather" && call.Service == "get_forecasts" {
			count++
		}
	}
	return count
}

func TestForecastReturnsTheServiceResponse(t *testing.T) {
	fake := hatest.New(t)
	fake.SetForecast("weather.home", "daily", []map[string]any{
		{"datetime": "2026-12-21T12:00:00+00:00", "condition": "snowy", "temperature": 3.5, "templow": -2.0, "precipitation_probability": 80, "extra": "dropped"},
		{"datetime": "2026-12-22T12:00:00+00:00", "condition": "sunny", "temperature": 6.0, "templow": -4.0},
	})
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	server := forecastServer(t, client, &now)

	response, body := get(t, server, "/api/home/entities/weather.home/forecast?type=daily")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	var result struct {
		Forecast []map[string]any `json:"forecast"`
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Forecast) != 2 {
		t.Fatalf("forecast = %v", result.Forecast)
	}
	first := result.Forecast[0]
	if first["condition"] != "snowy" || first["temperature"] != 3.5 || first["templow"] != -2.0 || first["precipitation_probability"] != 80.0 {
		t.Errorf("first day = %v", first)
	}
	if _, ok := first["extra"]; ok {
		t.Errorf("unknown fields passed through: %v", first)
	}
	if _, ok := result.Forecast[1]["precipitation_probability"]; ok {
		t.Errorf("a missing field was filled in: %v", result.Forecast[1])
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Data["entity_id"] != "weather.home" || calls[0].Data["type"] != "daily" {
		t.Errorf("calls = %+v", calls)
	}
}

func TestForecastIsCachedForTenMinutes(t *testing.T) {
	fake := hatest.New(t)
	fake.SetForecast("weather.home", "hourly", []map[string]any{{"datetime": "2026-12-21T10:00:00+00:00", "temperature": 1.0}})
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	server := forecastServer(t, client, &now)

	for range 3 {
		if response, body := get(t, server, "/api/home/entities/weather.home/forecast?type=hourly"); response.StatusCode != http.StatusOK {
			t.Fatalf("status %d: %s", response.StatusCode, body)
		}
	}
	if got := forecastCalls(fake); got != 1 {
		t.Errorf("forecast asked %d times within ten minutes, want 1", got)
	}
	// Another kind of forecast is its own entry.
	get(t, server, "/api/home/entities/weather.home/forecast?type=daily")
	if got := forecastCalls(fake); got != 2 {
		t.Errorf("daily after hourly: %d calls, want 2", got)
	}
	now = now.Add(forecastFresh)
	get(t, server, "/api/home/entities/weather.home/forecast?type=hourly")
	if got := forecastCalls(fake); got != 3 {
		t.Errorf("after ten minutes: %d calls, want 3", got)
	}
}

func TestForecastRefusesOtherEntitiesAndKinds(t *testing.T) {
	fake := hatest.New(t)
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	now := time.Now()
	server := forecastServer(t, client, &now)
	for path, status := range map[string]int{
		"/api/home/entities/light.kitchen/forecast":             http.StatusNotFound,
		"/api/home/entities/not-an-id/forecast":                 http.StatusNotFound,
		"/api/home/entities/weather.home/forecast?type=weekly":  http.StatusBadRequest,
		"/api/home/entities/weather.home/forecast?type=hourly1": http.StatusBadRequest,
	} {
		if response, body := get(t, server, path); response.StatusCode != status {
			t.Errorf("%s: status %d, want %d: %s", path, response.StatusCode, status, body)
		}
	}
	if got := forecastCalls(fake); got != 0 {
		t.Errorf("refused requests reached Home Assistant %d times", got)
	}
}

func TestForecastReportsHomeAssistantFailures(t *testing.T) {
	fake := hatest.New(t)
	fake.SetDomainStatus("weather", http.StatusInternalServerError)
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	now := time.Now()
	server := forecastServer(t, client, &now)
	if response, body := get(t, server, "/api/home/entities/weather.home/forecast"); response.StatusCode != http.StatusBadGateway {
		t.Errorf("status %d, want 502: %s", response.StatusCode, body)
	}
	// A failure is not cached.
	fake.SetDomainStatus("weather", http.StatusOK)
	if response, body := get(t, server, "/api/home/entities/weather.home/forecast"); response.StatusCode != http.StatusOK {
		t.Errorf("after recovery: status %d: %s", response.StatusCode, body)
	}
}
