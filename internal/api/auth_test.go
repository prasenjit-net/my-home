package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/version"
)

const testPassword = "correct horse battery"

// signedInRouter returns the API router with one user, and a function that
// adds that user's session cookie to a request.
func signedInRouter(t *testing.T) (http.Handler, func(*http.Request) *http.Request) {
	t.Helper()
	store, err := auth.OpenStore(t.Context(), filepath.Join(t.TempDir(), "my-home.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	users, err := auth.NewService(auth.Options{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := users.AddUser(t.Context(), "alice", "Alice", auth.RoleUser, testPassword, false); err != nil {
		t.Fatal(err)
	}
	router := NewRouter(config.Default(), slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Dependencies{Auth: users})
	login := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"alice","password":"`+testPassword+`"}`))
	login.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	router.ServeHTTP(res, login)
	cookies := res.Result().Cookies()
	if res.Code != http.StatusOK || len(cookies) != 1 {
		t.Fatalf("sign in = %d %v: %s", res.Code, cookies, res.Body)
	}
	return router, func(r *http.Request) *http.Request {
		r.AddCookie(cookies[0])
		return r
	}
}

func TestAPIRequiresSignIn(t *testing.T) {
	router, signIn := signedInRouter(t)
	serve := func(r *http.Request) int {
		res := httptest.NewRecorder()
		router.ServeHTTP(res, r)
		return res.Code
	}
	for _, path := range []string{"/health", "/meta", "/home/stream", "/agent/status", "/tasks", "/voice/status", "/home/entities/camera.door/picture"} {
		if got := serve(httptest.NewRequest(http.MethodGet, path, nil)); got != http.StatusUnauthorized {
			t.Errorf("GET %s without a session = %d, want 401", path, got)
		}
	}
	if got := serve(httptest.NewRequest(http.MethodPost, "/home/services/light/turn_on", strings.NewReader(`{}`))); got != http.StatusUnauthorized {
		t.Errorf("service call without a session = %d, want 401", got)
	}
	if got := serve(signIn(httptest.NewRequest(http.MethodGet, "/meta", nil))); got != http.StatusOK {
		t.Errorf("GET /meta signed in = %d", got)
	}
	if got := serve(signIn(httptest.NewRequest(http.MethodGet, "/users/", nil))); got != http.StatusForbidden {
		t.Errorf("GET /users as a user = %d, want 403", got)
	}
	if got := serve(httptest.NewRequest(http.MethodGet, "/users/", nil)); got != http.StatusUnauthorized {
		t.Errorf("GET /users without a session = %d, want 401", got)
	}
	for _, r := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/admin/backup", nil),
		httptest.NewRequest(http.MethodPost, "/admin/restore", strings.NewReader(`{}`)),
		httptest.NewRequest(http.MethodPost, "/admin/restore/token", strings.NewReader(`{}`)),
	} {
		if got := serve(signIn(r)); got != http.StatusForbidden {
			t.Errorf("%s %s as a user = %d, want 403", r.Method, r.URL.Path, got)
		}
	}
	if got := serve(httptest.NewRequest(http.MethodGet, "/admin/backup", nil)); got != http.StatusUnauthorized {
		t.Errorf("GET /admin/backup without a session = %d, want 401", got)
	}
	if got := serve(httptest.NewRequest(http.MethodGet, "/dashboards/manifest?slug=kitchen", nil)); got != http.StatusOK {
		t.Errorf("the manifest needs no session, got %d", got)
	}

	forged := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"alice","password":"`+testPassword+`"}`))
	forged.Header.Set("Content-Type", "application/json")
	forged.Header.Set("Sec-Fetch-Site", "cross-site")
	if got := serve(forged); got != http.StatusForbidden {
		t.Errorf("cross-site sign-in = %d, want 403", got)
	}
	forgedRestore := signIn(httptest.NewRequest(http.MethodPost, "/admin/restore", strings.NewReader(`{}`)))
	forgedRestore.Header.Set("Content-Type", "application/json")
	forgedRestore.Header.Set("Sec-Fetch-Site", "cross-site")
	if got := serve(forgedRestore); got != http.StatusForbidden {
		t.Errorf("cross-site restore = %d, want 403", got)
	}

	if got := serve(signIn(httptest.NewRequest(http.MethodPost, "/auth/logout", nil))); got != http.StatusNoContent {
		t.Errorf("sign out = %d", got)
	}
	if got := serve(signIn(httptest.NewRequest(http.MethodGet, "/meta", nil))); got != http.StatusUnauthorized {
		t.Errorf("GET /meta after sign-out = %d, want 401", got)
	}
}

func TestAPIRefusesWhileStarting(t *testing.T) {
	router := NewRouter(config.Default(), slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Dependencies{})
	res := httptest.NewRecorder()
	router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/health", nil))
	if res.Code != http.StatusServiceUnavailable {
		t.Errorf("without the user database, GET /health = %d, want 503", res.Code)
	}
}
