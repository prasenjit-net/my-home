package homeassistant

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/homeassistant/hatest"
)

func mediaServer(t *testing.T, client *Client, pictures []string, now time.Time) *httptest.Server {
	t.Helper()
	handler := NewMediaHandler(client, pictures, quietLogger())
	handler.now = func() time.Time { return now }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/home/entities/{entity_id}/picture", handler.Picture)
	mux.HandleFunc("GET /api/home/entities/{entity_id}/history", handler.History)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func get(t *testing.T, server *httptest.Server, path string) (*http.Response, string) {
	t.Helper()
	response, err := server.Client().Get(server.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	return response, string(body)
}

func TestPictureProxiesHomeAssistantPictures(t *testing.T) {
	fake := hatest.New(t)
	fake.SetState("camera.front_door", "idle", map[string]any{"entity_picture": "/api/camera_proxy/camera.front_door?token=abc"})
	fake.SetState("camera.indoor", "idle", map[string]any{"entity_picture": "/api/camera_proxy/camera.indoor?token=abc"})
	fake.SetState("media_player.web", "playing", map[string]any{"entity_picture": "https://images.example/cover.jpg"})
	fake.SetState("person.away", "home", map[string]any{"entity_picture": "/../../etc/passwd"})
	fake.SetState("light.kitchen", "on", nil)
	client := startClient(t, fake)
	waitFor(t, "initial sync", client.Synced)
	server := mediaServer(t, client, []string{"camera.front_*", "media_player.*", "person.*", "light.*"}, time.Now())

	response, body := get(t, server, "/api/home/entities/camera.front_door/picture")
	if response.StatusCode != http.StatusOK || body != string(hatest.Picture) || response.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("snapshot: status %d, type %q, body %q", response.StatusCode, response.Header.Get("Content-Type"), body)
	}
	if !strings.Contains(response.Header.Get("Cache-Control"), "no-store") {
		t.Errorf("snapshot may be cached: %q", response.Header.Get("Cache-Control"))
	}

	for _, tc := range []struct {
		entity string
		status int
	}{
		{"camera.indoor", http.StatusForbidden},       // not in the allowlist
		{"media_player.web", http.StatusNotFound},     // the browser can load it itself
		{"person.away", http.StatusNotFound},          // not a Home Assistant API path
		{"light.kitchen", http.StatusNotFound},        // no picture at all
		{"camera.not_there", http.StatusForbidden},    // matches no pattern
		{"media_player.missing", http.StatusNotFound}, // unknown entity
	} {
		if response, body := get(t, server, "/api/home/entities/"+tc.entity+"/picture"); response.StatusCode != tc.status {
			t.Errorf("%s: status %d, want %d: %s", tc.entity, response.StatusCode, tc.status, body)
		}
	}
}

func TestHistoryReturnsNumericPoints(t *testing.T) {
	fake := hatest.New(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	fake.SetHistory("sensor.grid_power", []hatest.HistoryState{
		{State: "0.5", At: now.Add(-30 * time.Hour)}, // in effect before the period starts
		{State: "unavailable", At: now.Add(-3 * time.Hour)},
		{State: "1.25", At: now.Add(-2 * time.Hour)},
		{State: "0.75", At: now.Add(-time.Hour)},
	})
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	server := mediaServer(t, client, nil, now)

	response, body := get(t, server, "/api/home/entities/sensor.grid_power/history?hours=24")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	var result struct {
		Points [][2]float64 `json:"points"`
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	start := float64(now.Add(-24 * time.Hour).UnixMilli())
	want := [][2]float64{{start, 0.5}, {float64(now.Add(-2 * time.Hour).UnixMilli()), 1.25}, {float64(now.Add(-time.Hour).UnixMilli()), 0.75}}
	if len(result.Points) != len(want) {
		t.Fatalf("points = %v, want %v", result.Points, want)
	}
	for i := range want {
		if result.Points[i] != want[i] {
			t.Errorf("point %d = %v, want %v", i, result.Points[i], want[i])
		}
	}
	queries := fake.HistoryQueries()
	if len(queries) != 1 || !strings.Contains(queries[0], "minimal_response") || !strings.Contains(queries[0], "no_attributes") {
		t.Errorf("history query = %v", queries)
	}

	for _, query := range []string{"?hours=0", "?hours=169", "?hours=day"} {
		if response, _ := get(t, server, "/api/home/entities/sensor.grid_power/history"+query); response.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", query, response.StatusCode)
		}
	}
}

func TestDownsampleAveragesIntoBuckets(t *testing.T) {
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	end := start.Add(4 * time.Hour)
	var points []Point
	for minute := range 240 {
		points = append(points, Point{At: start.Add(time.Duration(minute) * time.Minute), Value: float64(minute / 60)})
	}
	out := downsample(points, start, end, 4)
	if len(out) != 4 {
		t.Fatalf("got %d points, want 4", len(out))
	}
	for i, point := range out {
		if point.Value != float64(i) || !point.At.Equal(start.Add(time.Duration(i)*time.Hour+30*time.Minute)) {
			t.Errorf("bucket %d = %+v", i, point)
		}
	}
	if few := downsample(points[:3], start, end, 4); len(few) != 3 {
		t.Errorf("short series changed: %v", few)
	}
}

func TestRootIsHomeAssistantsBaseURL(t *testing.T) {
	for base, want := range map[string]string{
		"http://homeassistant.local:8123":        "http://homeassistant.local:8123",
		"http://homeassistant.local:8123/":       "http://homeassistant.local:8123",
		"https://home.example/ha":                "https://home.example/ha",
		"ws://192.168.1.10:8123/api/websocket":   "http://192.168.1.10:8123",
		"https://home.example/ha/api/websocket/": "https://home.example/ha",
	} {
		root := NewClient(base, "token", quietLogger()).root()
		if got := strings.TrimSuffix(root.String(), "/"); got != want {
			t.Errorf("root(%q) = %q, want %q", base, got, want)
		}
	}
}

func TestActivityListsWhatHappenedNewestFirst(t *testing.T) {
	fake := hatest.New(t)
	now := time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC)
	fake.SetHistory("event.entrance_smart_detection", []hatest.HistoryState{
		{State: "2026-12-20T08:00:00Z", At: now.Add(-12 * time.Hour), Attributes: map[string]any{"event_type": "vehicle"}}, // in effect at the start
		{State: "unknown", At: now.Add(-5 * time.Hour)},
		{State: "2026-12-21T20:00:00Z", At: now.Add(-2*time.Hour + time.Second), Attributes: map[string]any{"event_type": "person"}},
	})
	fake.SetHistory("binary_sensor.backyard_motion", []hatest.HistoryState{
		{State: "on", At: now.Add(-12 * time.Hour)}, // dated to the start, as Home Assistant does
		{State: "on", At: now.Add(-3 * time.Hour)},
		{State: "off", At: now.Add(-3*time.Hour + time.Minute)},
		{State: "unavailable", At: now.Add(-90 * time.Minute)},
	})
	fake.SetHistory("lock.entrance_gate", []hatest.HistoryState{
		{State: "locked", At: now.Add(-20 * time.Hour)},
		{State: "unlocked", At: now.Add(-time.Hour)},
		{State: "locked", At: now.Add(-50 * time.Minute)},
	})
	client := NewClient(fake.URL, hatest.Token, quietLogger())
	handler := NewMediaHandler(client, nil, quietLogger())
	handler.now = func() time.Time { return now }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/home/activity", handler.Activity)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	response, body := get(t, server, "/api/home/activity?entities=event.entrance_smart_detection,binary_sensor.backyard_motion,lock.entrance_gate&hours=12")
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	var result struct {
		Changes []Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	want := []Change{
		{EntityID: "lock.entrance_gate", State: "locked", At: now.Add(-50 * time.Minute)},
		{EntityID: "lock.entrance_gate", State: "unlocked", At: now.Add(-time.Hour)},
		{EntityID: "event.entrance_smart_detection", State: "2026-12-21T20:00:00Z", At: now.Add(-2 * time.Hour), EventType: "person"},
		{EntityID: "binary_sensor.backyard_motion", State: "on", At: now.Add(-3 * time.Hour)},
	}
	if len(result.Changes) != len(want) {
		t.Fatalf("changes = %+v, want %+v", result.Changes, want)
	}
	for i := range want {
		got := result.Changes[i]
		if got.EntityID != want[i].EntityID || got.State != want[i].State || !got.At.Equal(want[i].At) || got.EventType != want[i].EventType {
			t.Errorf("change %d = %+v, want %+v", i, got, want[i])
		}
	}
	if queries := fake.HistoryQueries(); len(queries) != 1 || strings.Contains(queries[0], "no_attributes") {
		t.Errorf("history query = %v", queries)
	}

	for _, query := range []string{"", "?entities=", "?entities=Light.Bad", "?entities=lock.a&hours=0", "?entities=lock.a&hours=49", "?entities=" + manyEntities(41)} {
		if response, _ := get(t, server, "/api/home/activity"+query); response.StatusCode != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", query, response.StatusCode)
		}
	}
}

func manyEntities(n int) string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = "sensor.s" + strconv.Itoa(i)
	}
	return strings.Join(ids, ",")
}
