package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/version"
)

func startApp(t *testing.T, path string) (*App, error) {
	t.Helper()
	cfg := testConfig()
	cfg.Tasks.DatabasePath = path
	app, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return app, app.Start(t.Context())
}

func TestOneServerPerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "my-home.db")
	first, err := startApp(t, path)
	if err != nil {
		t.Fatal(err)
	}
	second, err := startApp(t, path)
	if err == nil || !strings.Contains(err.Error(), "another my-home process") {
		second.Stop(t.Context())
		t.Fatalf("second server on the same database = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := first.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	third, err := startApp(t, path)
	if err != nil {
		t.Fatalf("start after the first stopped = %v", err)
	}
	third.Stop(ctx)
}

// TestRestoreThroughTheServer backs up and restores through the HTTP API,
// with the task runtime paused and started again around the restore.
func TestRestoreThroughTheServer(t *testing.T) {
	app, err := startApp(t, filepath.Join(t.TempDir(), "my-home.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	defer app.Stop(ctx)
	if _, err := app.auth.AddUser(ctx, "root", "Root", auth.RoleAdmin, testPassword, false); err != nil {
		t.Fatal(err)
	}
	handler := app.Handler()
	serve := func(method, path string, body []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	login := serve(http.MethodPost, "/api/auth/login", []byte(`{"username":"root","password":"`+testPassword+`"}`), nil)
	cookies := login.Result().Cookies()
	if login.Code != http.StatusOK || len(cookies) != 1 {
		t.Fatalf("sign in = %d %s", login.Code, login.Body)
	}
	cookie := cookies[0]

	download := serve(http.MethodGet, "/api/admin/backup", nil, cookie)
	if download.Code != http.StatusOK {
		t.Fatalf("backup = %d %s", download.Code, download.Body)
	}
	// Data added after the backup is wiped by restoring it.
	if _, err := app.auth.AddUser(ctx, "temp", "Temp", auth.RoleUser, testPassword, false); err != nil {
		t.Fatal(err)
	}
	upload := serve(http.MethodPost, "/api/admin/restore", download.Body.Bytes(), cookie)
	var staged struct {
		Token string `json:"token"`
		Mode  string `json:"mode"`
	}
	if err := json.Unmarshal(upload.Body.Bytes(), &staged); err != nil || upload.Code != http.StatusOK || staged.Mode != "replace" {
		t.Fatalf("upload = %d %s", upload.Code, upload.Body)
	}
	confirm := serve(http.MethodPost, "/api/admin/restore/"+staged.Token, []byte(`{"password":"`+testPassword+`"}`), cookie)
	if confirm.Code != http.StatusOK || strings.Contains(confirm.Body.String(), "warning") {
		t.Fatalf("confirm = %d %s", confirm.Code, confirm.Body)
	}
	if got := serve(http.MethodGet, "/api/meta", nil, cookie); got.Code != http.StatusUnauthorized {
		t.Fatalf("the restore must end the session, got %d", got.Code)
	}
	if _, _, err := app.auth.Store().UserByUsername(ctx, "temp"); err == nil {
		t.Fatal("the account added after the backup must be gone")
	}
	// The runtime was started again, so it can be stopped cleanly.
	if err := app.runtime.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.runtime.Start(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestNoBackupsInAnAddOn checks that an add-on leaves backups to Home
// Assistant: an admin finds no backup or restore routes, and the UI is told.
func TestNoBackupsInAnAddOn(t *testing.T) {
	cfg := testConfig()
	cfg.Tasks.DatabasePath = filepath.Join(t.TempDir(), "my-home.db")
	app, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Options{AddOn: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer app.Stop(ctx)
	if _, err := app.auth.AddUser(ctx, "root", "Root", auth.RoleAdmin, testPassword, false); err != nil {
		t.Fatal(err)
	}
	handler := app.Handler()
	serve := func(method, path string, body []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			request.AddCookie(cookie)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	login := serve(http.MethodPost, "/api/auth/login", []byte(`{"username":"root","password":"`+testPassword+`"}`), nil)
	if login.Code != http.StatusOK {
		t.Fatalf("sign in = %d %s", login.Code, login.Body)
	}
	cookie := login.Result().Cookies()[0]
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/admin/backup"},
		{http.MethodPost, "/api/admin/restore"},
		{http.MethodPost, "/api/admin/restore/abc"},
		{http.MethodDelete, "/api/admin/restore/abc"},
	} {
		if res := serve(route.method, route.path, []byte(`{}`), cookie); res.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want %d", route.method, route.path, res.Code, http.StatusNotFound)
		}
	}
	var meta struct {
		AddOn bool `json:"addon"`
	}
	res := serve(http.MethodGet, "/api/meta", nil, cookie)
	if err := json.Unmarshal(res.Body.Bytes(), &meta); err != nil || !meta.AddOn {
		t.Errorf("meta = %d %s, want addon true", res.Code, res.Body)
	}
}
