package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"

	"github.com/prasenjit-net/my-home/internal/config"
)

func newWeb(t *testing.T) (*webSetup, string) {
	t.Helper()
	dir := t.TempDir()
	defaults := config.Default()
	defaults.Tasks.DatabasePath = filepath.Join(dir, "data", "my-home.db")
	s := &webSetup{
		opts: WebOptions{Target: Target{Dir: dir, ConfigPath: filepath.Join(dir, "config.yaml")}, Defaults: defaults, Code: "ABCD-EFGH"},
		code: "ABCDEFGH", done: make(chan struct{}),
	}
	s.opts.Logger = nil
	s.opts.Logger = discard()
	return s, dir
}

func validBody(dir string) map[string]any {
	return map[string]any{
		"code": "abcd-efgh", "name": "My Home", "env": "production", "url": "http://home.local:8080",
		"host": "0.0.0.0", "port": 9090, "logLevel": "info", "database": filepath.Join(dir, "data", "my-home.db"),
		"haURL": "http://homeassistant.local:8123", "haToken": "tok'en $1", "provider": "anthropic", "apiKey": "sk-test",
		"model": "", "gemini": "",
		"admin": map[string]any{"username": "Alice", "name": "Alice", "password": "correct horse battery"},
	}
}

func post(s *webSetup, body any) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/setup", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, req)
	return rec
}

func TestSetupWritesFilesAndAdmin(t *testing.T) {
	s, dir := newWeb(t)
	rec := post(s, validBody(dir))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	select {
	case <-s.done:
	default:
		t.Fatal("setup did not finish")
	}
	cfg := loadConfig(t, dir)
	if cfg.Server.Port != 9090 || cfg.Agent.Provider != "anthropic" || cfg.App.Name != "My Home" {
		t.Fatalf("unexpected config %+v", cfg)
	}
	if env := loadEnv(t, dir); env["HOME_ASSISTANT_TOKEN"] != "tok'en $1" || env["ANTHROPIC_API_KEY"] != "sk-test" {
		t.Fatalf("unexpected env %v", env)
	}
	if info, err := os.Stat(filepath.Join(dir, ".env")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf(".env mode: %v %v", info, err)
	}
	if Needed(filepath.Join(dir, "config.yaml"), filepath.Join(dir, "data", "my-home.db")) {
		t.Fatal("setup is still needed after finishing")
	}
	// A second submission is refused.
	if rec := post(s, validBody(dir)); rec.Code != http.StatusConflict {
		t.Fatalf("second submit: %d", rec.Code)
	}
	_ = viper.New()
}

func TestSetupRejectsWrongCodeAndLocksOut(t *testing.T) {
	s, dir := newWeb(t)
	body := validBody(dir)
	body["code"] = "NOPE-NOPE"
	for i := 0; i < maxCodeFailures; i++ {
		if rec := post(s, body); rec.Code != http.StatusForbidden {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	if rec := post(s, validBody(dir)); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after lockout: %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.yaml")); err == nil {
		t.Fatal("config written without a valid code")
	}
}

func TestSetupValidationWritesNothing(t *testing.T) {
	s, dir := newWeb(t)
	body := validBody(dir)
	body["port"] = 0
	body["admin"] = map[string]any{"username": "alice", "password": "short"}
	rec := post(s, body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var out struct{ Fields map[string]string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Fields["port"] == "" || out.Fields["adminPassword"] == "" {
		t.Fatalf("fields %v", out.Fields)
	}
	for _, name := range []string{"config.yaml", ".env", filepath.Join("data", "my-home.db")} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Fatalf("%s written despite invalid input", name)
		}
	}
}

func TestSetupNeedsJSON(t *testing.T) {
	s, _ := newWeb(t)
	req := httptest.NewRequest(http.MethodPost, "/api/setup", bytes.NewBufferString("code=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestWebStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := Web(ctx, WebOptions{Addr: "127.0.0.1:0", Target: Target{Dir: t.TempDir()}, Code: "ABCD-EFGH"})
	if err == nil {
		t.Fatal("expected the context error")
	}
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestResolveCode(t *testing.T) {
	code, generated, err := ResolveCode("")
	if err != nil || !generated || len(normalizeCode(code)) != 8 {
		t.Fatalf("generated: %q %v %v", code, generated, err)
	}
	code, generated, err = ResolveCode("  my secret code ")
	if err != nil || generated || code != "my secret code" {
		t.Fatalf("from env: %q %v %v", code, generated, err)
	}
	if _, _, err := ResolveCode("short"); err == nil {
		t.Fatal("a short code was accepted")
	}
}

func TestSetupInAddOnIgnoresHomeAssistantAndListenSettings(t *testing.T) {
	s, dir := newWeb(t)
	s.opts.AddOn = true
	body := validBody(dir) // sets a Home Assistant URL and token, and port 9090
	body["host"] = "127.0.0.1"
	if rec := post(s, body); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	cfg := loadConfig(t, dir)
	if cfg.Server.Port != 8080 || cfg.Server.Host != "0.0.0.0" {
		t.Fatalf("listen settings %s:%d, want 0.0.0.0:8080", cfg.Server.Host, cfg.Server.Port)
	}
	env := loadEnv(t, dir)
	if env["HOME_ASSISTANT_URL"] != "" || env["HOME_ASSISTANT_TOKEN"] != "" {
		t.Fatalf("Home Assistant settings were saved: %v", env)
	}
}

func TestOptionsTellThePageItIsAnAddOn(t *testing.T) {
	s, _ := newWeb(t)
	s.opts.AddOn = true
	rec := httptest.NewRecorder()
	s.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/setup/options", nil))
	var out struct{ AddOn bool }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if !out.AddOn {
		t.Fatalf("addon flag missing: %s", rec.Body)
	}
}

func TestSetupThroughIngressNeedsNoCode(t *testing.T) {
	t.Setenv("SUPERVISOR_TOKEN", "sup")
	t.Setenv("MY_HOME_INGRESS_PROXIES", "")
	s, dir := newWeb(t)
	s.opts.AddOn = true
	const prefix = "/api/hassio_ingress/abcdEFGH_1234-xyz"
	send := func(remote string, withHeader bool) *httptest.ResponseRecorder {
		body := validBody(dir)
		body["code"] = ""
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/setup", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = remote
		if withHeader {
			req.Header.Set("X-Ingress-Path", prefix)
		}
		rec := httptest.NewRecorder()
		s.handler().ServeHTTP(rec, req)
		return rec
	}
	// The published port, even with a forged header, still needs the code.
	if rec := send("192.168.1.9:5000", true); rec.Code != http.StatusForbidden {
		t.Fatalf("forged ingress without a code: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.yaml")); err == nil {
		t.Fatal("config written without a code")
	}
	if rec := send("172.30.32.2:5000", true); rec.Code != http.StatusOK {
		t.Fatalf("ingress without a code: %d %s", rec.Code, rec.Body)
	}
}
