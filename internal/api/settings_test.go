package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/joho/godotenv"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/setup"
	"github.com/prasenjit-net/my-home/internal/version"
)

type settingsEnv struct {
	router   http.Handler
	dir      string
	cookies  map[string]*http.Cookie
	restarts atomic.Int32
}

func newSettingsEnv(t *testing.T, addOn bool) *settingsEnv {
	t.Helper()
	dir := t.TempDir()
	target := setup.Target{Dir: dir, ConfigPath: filepath.Join(dir, "config.yaml")}
	err := setup.Apply(target, setup.Values{
		Name: "my-home", Env: "production", URL: "http://localhost:8080", Host: "0.0.0.0", Port: 8080,
		LogLevel: "info", Database: filepath.Join(dir, "my-home.db"), HAURL: "http://ha.local:8123", HAToken: "ha-token",
		Provider: "openai", APIKey: "sk-old", Gemini: "gem-old",
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := auth.OpenStore(t.Context(), filepath.Join(dir, "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	users, err := auth.NewService(auth.Options{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	for name, role := range map[string]auth.Role{"admin": auth.RoleAdmin, "bob": auth.RoleUser} {
		if _, err := users.AddUser(t.Context(), name, name, role, testPassword, false); err != nil {
			t.Fatal(err)
		}
	}
	e := &settingsEnv{dir: dir, cookies: map[string]*http.Cookie{}}
	e.router = NewRouter(config.Default(), slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Dependencies{
		Auth:     users,
		Settings: &SettingsOptions{Target: target, AddOn: addOn, Restart: func() { e.restarts.Add(1) }},
	})
	for name := range map[string]bool{"admin": true, "bob": true} {
		login := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"username":"`+name+`","password":"`+testPassword+`"}`))
		login.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		e.router.ServeHTTP(res, login)
		if res.Code != http.StatusOK {
			t.Fatalf("sign in %s: %d %s", name, res.Code, res.Body)
		}
		e.cookies[name] = res.Result().Cookies()[0]
	}
	return e
}

func (e *settingsEnv) do(method, user, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/settings/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.AddCookie(e.cookies[user])
	}
	res := httptest.NewRecorder()
	e.router.ServeHTTP(res, req)
	return res
}

func TestSettingsAreAdminOnly(t *testing.T) {
	e := newSettingsEnv(t, false)
	if got := e.do(http.MethodGet, "", "").Code; got != http.StatusUnauthorized {
		t.Errorf("GET signed out = %d, want 401", got)
	}
	if got := e.do(http.MethodGet, "bob", "").Code; got != http.StatusForbidden {
		t.Errorf("GET as a user = %d, want 403", got)
	}
	if got := e.do(http.MethodPut, "bob", `{}`).Code; got != http.StatusForbidden {
		t.Errorf("PUT as a user = %d, want 403", got)
	}
	if got := e.do(http.MethodGet, "admin", "").Code; got != http.StatusOK {
		t.Errorf("GET as an admin = %d, want 200", got)
	}
}

func TestSettingsNeverReturnSecrets(t *testing.T) {
	e := newSettingsEnv(t, false)
	res := e.do(http.MethodGet, "admin", "")
	for _, secret := range []string{"sk-old", "ha-token", "gem-old"} {
		if strings.Contains(res.Body.String(), secret) {
			t.Fatalf("the response holds %q: %s", secret, res.Body)
		}
	}
	var out struct {
		Secrets setup.Secrets
		Values  setup.Values
	}
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Secrets.APIKey || !out.Secrets.HAToken || !out.Secrets.Gemini || out.Values.HAURL != "http://ha.local:8123" {
		t.Fatalf("unexpected settings %+v", out)
	}
}

func update(t *testing.T, e *settingsEnv, change func(map[string]any)) *httptest.ResponseRecorder {
	t.Helper()
	res := e.do(http.MethodGet, "admin", "")
	var current struct{ Values map[string]any }
	if err := json.Unmarshal(res.Body.Bytes(), &current); err != nil {
		t.Fatal(err)
	}
	change(current.Values)
	body, _ := json.Marshal(current.Values)
	return e.do(http.MethodPut, "admin", string(body))
}

func TestSettingsSaveKeepsBlankSecretsAndRestarts(t *testing.T) {
	e := newSettingsEnv(t, false)
	res := update(t, e, func(v map[string]any) { v["name"] = "Casa"; v["logLevel"] = "debug"; v["model"] = "gpt-x" })
	if res.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", res.Code, res.Body)
	}
	env, err := godotenv.Read(filepath.Join(e.dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	if env["OPENAI_API_KEY"] != "sk-old" || env["HOME_ASSISTANT_TOKEN"] != "ha-token" || env["GEMINI_API_KEY"] != "gem-old" {
		t.Fatalf("blank secrets were not kept: %v", env)
	}
	raw, _ := os.ReadFile(filepath.Join(e.dir, "config.yaml"))
	if !strings.Contains(string(raw), "name: Casa") || !strings.Contains(string(raw), "level: debug") || !strings.Contains(string(raw), "model: gpt-x") {
		t.Fatalf("config.yaml was not updated:\n%s", raw)
	}
	deadline := time.Now().Add(2 * time.Second)
	for e.restarts.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if e.restarts.Load() != 1 {
		t.Fatalf("restarts = %d, want 1", e.restarts.Load())
	}
}

func TestSettingsReplaceAndClearSecrets(t *testing.T) {
	e := newSettingsEnv(t, false)
	res := update(t, e, func(v map[string]any) { v["apiKey"] = "sk-new"; v["clear"] = []string{"gemini"} })
	if res.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", res.Code, res.Body)
	}
	env, _ := godotenv.Read(filepath.Join(e.dir, ".env"))
	if env["OPENAI_API_KEY"] != "sk-new" || env["GEMINI_API_KEY"] != "" || env["HOME_ASSISTANT_TOKEN"] != "ha-token" {
		t.Fatalf("unexpected .env %v", env)
	}
}

func TestSettingsRejectInvalidAndWriteNothing(t *testing.T) {
	e := newSettingsEnv(t, false)
	before, _ := os.ReadFile(filepath.Join(e.dir, "config.yaml"))
	res := update(t, e, func(v map[string]any) { v["url"] = "not a url"; v["logLevel"] = "loud" })
	if res.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PUT = %d: %s", res.Code, res.Body)
	}
	var out struct{ Fields map[string]string }
	_ = json.Unmarshal(res.Body.Bytes(), &out)
	if out.Fields["url"] == "" || out.Fields["logLevel"] == "" {
		t.Fatalf("fields %v", out.Fields)
	}
	after, _ := os.ReadFile(filepath.Join(e.dir, "config.yaml"))
	if string(before) != string(after) || e.restarts.Load() != 0 {
		t.Fatal("an invalid save changed the files or restarted")
	}
}

func TestSettingsInAddOnKeepWhatTheAddOnFixes(t *testing.T) {
	e := newSettingsEnv(t, true)
	res := update(t, e, func(v map[string]any) {
		v["host"] = "127.0.0.1"
		v["port"] = 9999
		v["haURL"] = "http://elsewhere:8123"
		v["haToken"] = "stolen"
		v["database"] = "/tmp/other.db"
		v["name"] = "Casa"
	})
	if res.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", res.Code, res.Body)
	}
	raw, _ := os.ReadFile(filepath.Join(e.dir, "config.yaml"))
	for _, want := range []string{"host: 0.0.0.0", "port: 8080", "name: Casa", filepath.Join(e.dir, "my-home.db")} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("config.yaml lacks %q:\n%s", want, raw)
		}
	}
	env, _ := godotenv.Read(filepath.Join(e.dir, ".env"))
	if env["HOME_ASSISTANT_URL"] != "http://ha.local:8123" || env["HOME_ASSISTANT_TOKEN"] != "ha-token" {
		t.Fatalf("Home Assistant settings changed: %v", env)
	}
}
