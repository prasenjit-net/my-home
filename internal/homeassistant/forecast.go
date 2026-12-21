package homeassistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	forecastTimeout   = 10 * time.Second
	maxForecastBytes  = 4 << 20
	maxForecastPoints = 48
	// Forecasts change a few times an hour at most, and every open dashboard
	// asks for the same one.
	forecastFresh = 10 * time.Minute
)

// ForecastKinds are the forecasts weather.get_forecasts can give.
var forecastKinds = map[string]bool{"daily": true, "hourly": true, "twice_daily": true}

// Forecast is one stretch of a weather forecast, as Home Assistant gives it.
// Fields a weather integration does not provide are left out.
type Forecast struct {
	Time                     time.Time `json:"datetime"`
	Condition                string    `json:"condition,omitempty"`
	Temperature              *float64  `json:"temperature,omitempty"`
	TempLow                  *float64  `json:"templow,omitempty"`
	ApparentTemperature      *float64  `json:"apparent_temperature,omitempty"`
	Precipitation            *float64  `json:"precipitation,omitempty"`
	PrecipitationProbability *float64  `json:"precipitation_probability,omitempty"`
	Humidity                 *float64  `json:"humidity,omitempty"`
	WindSpeed                *float64  `json:"wind_speed,omitempty"`
	WindGustSpeed            *float64  `json:"wind_gust_speed,omitempty"`
	WindBearing              *float64  `json:"wind_bearing,omitempty"`
	CloudCoverage            *float64  `json:"cloud_coverage,omitempty"`
	IsDaytime                *bool     `json:"is_daytime,omitempty"`
}

// Forecast asks Home Assistant for a weather entity's forecast: daily,
// hourly, or twice_daily. Weather entities no longer carry it as an
// attribute; weather.get_forecasts returns it in the service's response.
func (c *Client) Forecast(ctx context.Context, entityID, kind string) ([]Forecast, error) {
	if c.setupError != "" {
		return nil, errors.New(c.setupError)
	}
	if !entityIDPattern.MatchString(entityID) || !strings.HasPrefix(entityID, "weather.") {
		return nil, fmt.Errorf("%q is not a weather entity", entityID)
	}
	if !forecastKinds[kind] {
		return nil, fmt.Errorf("%q is not a kind of forecast", kind)
	}
	body, err := json.Marshal(map[string]string{"entity_id": entityID, "type": kind})
	if err != nil {
		return nil, err
	}
	target := c.restBase.JoinPath("services", "weather", "get_forecasts")
	// A flag without a value, as Home Assistant expects it.
	target.RawQuery = "return_response"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.accessToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("home assistant returned HTTP %d for the forecast", response.StatusCode)
	}
	var result struct {
		ServiceResponse map[string]struct {
			Forecast []Forecast `json:"forecast"`
		} `json:"service_response"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxForecastBytes)).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Home Assistant forecast: %w", err)
	}
	forecast, ok := result.ServiceResponse[entityID]
	if !ok {
		return nil, fmt.Errorf("home assistant sent no forecast for %s", entityID)
	}
	return forecast.Forecast, nil
}

type cachedForecast struct {
	at       time.Time
	forecast []Forecast
}

// forecastCache keeps each forecast for forecastFresh, so dashboards that
// ask every few minutes do not each reach the weather service.
type forecastCache struct {
	mu      sync.Mutex
	entries map[string]cachedForecast
}

func (c *forecastCache) get(key string, now time.Time) ([]Forecast, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || now.Sub(entry.at) >= forecastFresh {
		return nil, false
	}
	return entry.forecast, true
}

func (c *forecastCache) put(key string, now time.Time, forecast []Forecast) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]cachedForecast{}
	}
	c.entries[key] = cachedForecast{at: now, forecast: forecast}
}

// Forecast handles GET .../entities/{entity_id}/forecast?type=daily with a
// weather entity's forecast, at most 48 stretches of it, as
// {"forecast": [{"datetime": ..., "temperature": ..., ...}, ...]}.
func (h *MediaHandler) Forecast(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("entity_id")
	if !entityIDPattern.MatchString(id) {
		writeError(w, http.StatusNotFound, "unknown entity")
		return
	}
	if !strings.HasPrefix(id, "weather.") {
		writeError(w, http.StatusNotFound, "only weather entities have a forecast")
		return
	}
	kind := r.URL.Query().Get("type")
	if kind == "" {
		kind = "daily"
	}
	if !forecastKinds[kind] {
		writeError(w, http.StatusBadRequest, "type must be daily, hourly, or twice_daily")
		return
	}
	key := id + " " + kind
	forecast, ok := h.forecasts.get(key, h.now())
	if !ok {
		ctx, cancel := context.WithTimeout(r.Context(), forecastTimeout)
		defer cancel()
		var err error
		forecast, err = h.client.Forecast(ctx, id, kind)
		if err != nil {
			h.logger.Debug("weather forecast failed", "entity", id, "type", kind, "error", err)
			writeError(w, http.StatusBadGateway, "Could not get the forecast from Home Assistant.")
			return
		}
		if len(forecast) > maxForecastPoints {
			forecast = forecast[:maxForecastPoints]
		}
		if forecast == nil {
			forecast = []Forecast{}
		}
		h.forecasts.put(key, h.now(), forecast)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_ = json.NewEncoder(w).Encode(map[string]any{"forecast": forecast})
}
