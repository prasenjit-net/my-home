package config

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
)

func TestLoadFromViper(t *testing.T) {
	v := viper.New()
	SetDefaults(v)
	v.Set("app.name", "My Home Test")
	v.Set("server.port", 9090)
	v.Set("server.readTimeout", "30s")

	cfg, err := Load(v)
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.App.Name != "My Home Test" {
		t.Fatalf("expected app name override, got %q", cfg.App.Name)
	}
	if cfg.Server.Port != 9090 {
		t.Fatalf("expected port 9090, got %d", cfg.Server.Port)
	}
	if cfg.Server.ReadTimeout != 30*time.Second {
		t.Fatalf("expected duration decode, got %s", cfg.Server.ReadTimeout)
	}
	if cfg.Agent.Provider != "openai" || cfg.Agent.Model != "" {
		t.Fatalf("unexpected agent defaults: %#v", cfg.Agent)
	}

	v.Set("agent.provider", "anthropic")
	v.Set("agent.model", "claude-test")
	cfg, err = Load(v)
	if err != nil || cfg.Agent.Provider != "anthropic" || cfg.Agent.Model != "claude-test" {
		t.Fatalf("agent override = %#v, %v", cfg.Agent, err)
	}
}

func TestRenderReadsBack(t *testing.T) {
	cfg := Default()
	cfg.App.Description = "Home: lights, heat & more"
	cfg.Server.ReadTimeout = 90 * time.Second
	cfg.Tasks.LateGrace = 2 * time.Hour
	cfg.Tasks.AllowedEntities = []string{"light.*", "switch.a,b", "*"}
	cfg.Dashboard.AllowedActions = []string{"light.*", "scene.turn_on"}
	cfg.Dashboard.AllowedEntities = []string{"light.kitchen_*", "scene.*"}
	cfg.Dashboard.AllowedPictures = []string{"camera.front_*"}
	cfg.Dashboard.AllowedScripts = []string{"script.wind_down"}
	cfg.Dashboard.BlockedDeviceClasses = []string{"garage"}
	cfg.Agent = AgentConfig{Provider: "anthropic", Model: "claude-sonnet-5-5"}
	cfg.Server.AllowedHosts = []string{"myhome.lan", "home.example.com"}
	cfg.Server.ClientIPHeader = "CF-Connecting-IP"
	cfg.Server.TrustedProxies = []string{"172.30.0.0/24", "::1"}
	rendered, err := Render(cfg)
	if err != nil {
		t.Fatal(err)
	}
	v := viper.New()
	SetDefaults(v)
	v.SetConfigType("yaml")
	if err := v.ReadConfig(bytes.NewReader(rendered)); err != nil {
		t.Fatalf("%v\n%s", err, rendered)
	}
	got, err := Load(v)
	if err != nil || !reflect.DeepEqual(got, cfg) {
		t.Fatalf("read back %#v, %v\n%s", got, err, rendered)
	}
}

func TestListsFromEnvironment(t *testing.T) {
	t.Setenv("APP_SERVER_TRUSTEDPROXIES", "172.30.0.0/24,127.0.0.1")
	t.Setenv("APP_SERVER_CLIENTIPHEADER", "CF-Connecting-IP")
	v := viper.New()
	SetDefaults(v)
	v.SetEnvPrefix("APP")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	cfg, err := Load(v)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"172.30.0.0/24", "127.0.0.1"}; !reflect.DeepEqual(cfg.Server.TrustedProxies, want) {
		t.Errorf("trustedProxies = %q, want %q", cfg.Server.TrustedProxies, want)
	}
	if cfg.Server.ClientIPHeader != "CF-Connecting-IP" {
		t.Errorf("clientIPHeader = %q", cfg.Server.ClientIPHeader)
	}
}
