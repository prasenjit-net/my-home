package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/version"
)

func TestDashboardManifest(t *testing.T) {
	router := NewRouter(config.Default(), slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Dependencies{})
	get := func(query string) *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/dashboards/manifest"+query, nil))
		return res
	}

	res := get("?slug=kitchen&title=Kitchen+wall+tablet%0A")
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("status %d, Content-Type %q: %s", res.Code, res.Header().Get("Content-Type"), res.Body.String())
	}
	var manifest map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"id": "/d/kitchen", "start_url": "/d/kitchen?kiosk", "scope": "/d/kitchen",
		"name": "Kitchen wall tablet", "short_name": "Kitchen wall", "display": "fullscreen",
	} {
		if manifest[key] != want {
			t.Errorf("%s = %v, want %q", key, manifest[key], want)
		}
	}

	if manifest := get("?slug=hall"); manifest.Code != http.StatusOK {
		t.Errorf("no title: status %d", manifest.Code)
	}
	for _, query := range []string{"", "?slug=../agent", "?slug=Kitchen", "?slug=https://example.com"} {
		if res := get(query); res.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", query, res.Code)
		}
	}
}
