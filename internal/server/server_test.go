package server

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/version"
)

func TestEmbeddedSPA(t *testing.T) {
	const index = "<!doctype html><title>my-home</title>"
	const script = "console.log('my-home')"
	handler := testAppHandler(t, fstest.MapFS{
		"ui/dist/index.html":      {Data: []byte(index)},
		"ui/dist/assets/index.js": {Data: []byte(script)},
	})

	for _, tt := range []struct {
		name, method, target, accept string
		status                       int
		body, contentType, cache     string
	}{
		{"root", http.MethodGet, "/", "", http.StatusOK, index, "text/html", "no-cache"},
		{"direct link", http.MethodGet, "/settings?tab=devices", "text/html,application/xhtml+xml", http.StatusOK, index, "text/html", "no-cache"},
		{"nested link", http.MethodGet, "/rooms/kitchen/", "*/*", http.StatusOK, index, "text/html", "no-cache"},
		{"explicit index", http.MethodGet, "/index.html", "text/html", http.StatusOK, index, "text/html", "no-cache"},
		{"head", http.MethodHead, "/settings", "text/html", http.StatusOK, "", "text/html", "no-cache"},
		{"bundle", http.MethodGet, "/assets/index.js", "*/*", http.StatusOK, script, "text/javascript", ""},
		{"stale bundle", http.MethodGet, "/assets/old.js", "*/*", http.StatusNotFound, "404 page not found\n", "text/plain", ""},
		{"asset directory", http.MethodGet, "/assets/", "text/html", http.StatusNotFound, "404 page not found\n", "text/plain", ""},
		{"missing favicon", http.MethodGet, "/favicon.ico", "image/*", http.StatusNotFound, "404 page not found\n", "text/plain", ""},
		{"json request", http.MethodGet, "/settings", "application/json", http.StatusNotFound, "404 page not found\n", "text/plain", ""},
		{"html excluded", http.MethodGet, "/settings", "text/html;q=0, application/json", http.StatusNotFound, "404 page not found\n", "text/plain", ""},
		{"unsupported method", http.MethodPost, "/settings", "text/html", http.StatusMethodNotAllowed, "Method Not Allowed\n", "text/plain", ""},
		{"unknown API route", http.MethodGet, "/api/missing", "text/html", http.StatusNotFound, "404 page not found\n", "text/plain", "no-store"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.target, nil)
			req.Header.Set("Accept", tt.accept)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)

			if res.Code != tt.status || res.Body.String() != tt.body {
				t.Errorf("status and body = %d %q, want %d %q", res.Code, res.Body.String(), tt.status, tt.body)
			}
			if got := res.Header().Get("Content-Type"); !strings.HasPrefix(got, tt.contentType) {
				t.Errorf("Content-Type = %q, want prefix %q", got, tt.contentType)
			}
			if got := res.Header().Get("Cache-Control"); got != tt.cache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cache)
			}
			if got := res.Header().Get("Location"); got != "" {
				t.Errorf("unexpected redirect to %q", got)
			}
		})
	}
}

func TestMissingEmbeddedUI(t *testing.T) {
	handler := testAppHandler(t, fstest.MapFS{"ui/dist/.gitkeep": {}})
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/settings", nil))
	if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "embedded UI missing") {
		t.Fatalf("status and body = %d %q, want missing UI error", res.Code, res.Body.String())
	}

	// The API is still served: this app is not started, so it answers that
	// it is starting rather than that the UI is missing.
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "starting") {
		t.Fatalf("health = %d %q, want the API's answer", res.Code, res.Body.String())
	}
}

func testAppHandler(t *testing.T, uiFS fs.FS) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	app, err := New(testConfig(), logger, version.Current(), Options{UIFS: uiFS})
	if err != nil {
		t.Fatalf("create app: %v", err)
	}
	return app.Handler()
}

// testConfig is the default configuration served at example.com, the host
// httptest.NewRequest uses.
func testConfig() config.Config {
	cfg := config.Default()
	cfg.App.URL = "http://example.com"
	return cfg
}

const testPassword = "correct horse battery"

// signIn creates the account alice on a started app, if it is missing, and
// returns the session cookie from signing in through handler.
func signIn(t *testing.T, app *App, handler http.Handler) *http.Cookie {
	t.Helper()
	if _, err := app.auth.AddUser(t.Context(), "alice", "Alice", auth.RoleUser, testPassword, false); err != nil && !errors.Is(err, auth.ErrUsernameTaken) {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"alice","password":"`+testPassword+`"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "my_home_session" && cookie.Value != "" {
			return cookie
		}
	}
	t.Fatalf("sign in = %d: %s", response.Code, response.Body)
	return nil
}
