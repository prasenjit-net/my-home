package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"

	"github.com/prasenjit-net/my-home/internal/config"
)

func run(t *testing.T, dir, input string, yes, force bool) string {
	t.Helper()
	var out bytes.Buffer
	if err := Run(Options{Dir: dir, Yes: yes, Force: force, In: strings.NewReader(input), Out: &out}); err != nil {
		t.Fatalf("Run: %v\n%s", err, out.String())
	}
	return out.String()
}

func loadConfig(t *testing.T, dir string) config.Config {
	t.Helper()
	v := viper.New()
	config.SetDefaults(v)
	v.SetConfigFile(filepath.Join(dir, "config.yaml"))
	if err := v.ReadInConfig(); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(v)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func loadEnv(t *testing.T, dir string) map[string]string {
	t.Helper()
	env, err := godotenv.Read(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func write(t *testing.T, dir, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestYesWritesTheDefaults(t *testing.T) {
	dir := t.TempDir()
	out := run(t, dir, "", true, false)
	if strings.Contains(out, "[") || !strings.Contains(out, "Created config.yaml") || !strings.Contains(out, "Created .env") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if cfg := loadConfig(t, dir); !reflect.DeepEqual(cfg, config.Default()) {
		t.Errorf("config.yaml = %#v", cfg)
	}
	if got := read(t, dir, ".env"); got != EnvExample || read(t, dir, ".env.example") != EnvExample {
		t.Errorf(".env = %q", got)
	}
	if info, err := os.Stat(filepath.Join(dir, ".env")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf(".env mode = %v, %v", info.Mode(), err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", ".gitkeep")); err != nil {
		t.Error(err)
	}
}

func TestAnswersAreValidatedAndSaved(t *testing.T) {
	dir := t.TempDir()
	answers := strings.Join([]string{
		"Casa", "", "", "127.0.0.1",
		"abc", "9090", // an invalid port is asked again
		"", "http://ha.local:8123", "ha-secret",
		"anthropic", "sk-ant-123", "", "", "",
	}, "\n") + "\n"
	out := run(t, dir, answers, false, false)
	for _, want := range []string{"Name [my-home]: ", "Port [8080]: ", "enter a port from 1 to 65535", "Long-lived access token", "[not set]", "Model [the default, claude-opus-5-5]: "} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sk-ant-123") || strings.Contains(out, "ha-secret") {
		t.Error("a secret was echoed")
	}
	if !strings.Contains(out, "voice needs GEMINI_API_KEY") || strings.Contains(out, "Agent needs") {
		t.Errorf("unexpected next steps:\n%s", out)
	}

	cfg := loadConfig(t, dir)
	if cfg.App.Name != "Casa" || cfg.Server.Host != "127.0.0.1" || cfg.Server.Port != 9090 || cfg.Agent.Provider != "anthropic" || cfg.Agent.Model != "" {
		t.Errorf("config = %#v", cfg)
	}
	env := loadEnv(t, dir)
	if env["ANTHROPIC_API_KEY"] != "sk-ant-123" || env["HOME_ASSISTANT_URL"] != "http://ha.local:8123" || env["HOME_ASSISTANT_TOKEN"] != "ha-secret" {
		t.Errorf(".env = %#v", env)
	}
}

func TestExistingProjectDefaultsToItsValues(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "config.yaml", "server:\n  port: 7000\ntasks:\n  allowed_actions: [light.turn_on, switch.toggle]\nagent:\n  model: gpt-x\n")
	write(t, dir, ".env", "# mine\nAPP_SERVER_PORT=7100\nPRIVATE_MCP_TOKEN='a b$c'\nOPENAI_API_KEY=old-key\nGEMINI_API_KEY=g-old\n")
	// Enter for everything, - to clear the Gemini key, then confirm.
	out := run(t, dir, strings.Repeat("\n", 10)+"-\n\n\n", false, false)
	for _, want := range []string{"Port [7100]", "OpenAI API key [set; Enter keeps it]", "Model [gpt-x]", "config.yaml   update", "Write these files? [Y/n]", "Updated .env"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	cfg := loadConfig(t, dir)
	if cfg.Server.Port != 7100 || !reflect.DeepEqual(cfg.Tasks.AllowedActions, []string{"light.turn_on", "switch.toggle"}) || cfg.Agent.Model != "gpt-x" {
		t.Errorf("config = %#v", cfg)
	}
	text := read(t, dir, ".env")
	if !strings.HasPrefix(text, "# mine\nAPP_SERVER_PORT=7100\nPRIVATE_MCP_TOKEN='a b$c'\nOPENAI_API_KEY=old-key\nGEMINI_API_KEY=\n") {
		t.Errorf(".env = %q", text)
	}
	if env := loadEnv(t, dir); env["PRIVATE_MCP_TOKEN"] != "a b$c" {
		t.Errorf("PRIVATE_MCP_TOKEN = %q", env["PRIVATE_MCP_TOKEN"])
	}
}

func TestYesKeepsExistingFilesUnlessForced(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "config.yaml", "app:\n  name: mine\n")
	write(t, dir, ".env", "OPENAI_API_KEY=k\n")
	out := run(t, dir, "", true, false)
	if read(t, dir, "config.yaml") != "app:\n  name: mine\n" || read(t, dir, ".env") != "OPENAI_API_KEY=k\n" || !strings.Contains(out, "Kept config.yaml") {
		t.Errorf("existing files changed:\n%s", out)
	}
	if read(t, dir, ".env.example") != EnvExample {
		t.Error("the missing .env.example was not created")
	}

	run(t, dir, "", true, true)
	if cfg := loadConfig(t, dir); cfg.App.Name != "mine" || cfg.Server.Port != 8080 {
		t.Errorf("forced rewrite lost the value: %#v", cfg.App)
	}
	if env := loadEnv(t, dir); env["OPENAI_API_KEY"] != "k" {
		t.Errorf("forced rewrite lost the key: %#v", env)
	}
}

func TestDecliningWritesNothing(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "config.yaml", "app:\n  name: mine\n")
	out := run(t, dir, strings.Repeat("\n", 12)+"n\n", false, false)
	if !strings.Contains(out, "Nothing was written.") || read(t, dir, "config.yaml") != "app:\n  name: mine\n" {
		t.Errorf("declined run wrote files:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".env")); err == nil {
		t.Error("declined run created .env")
	}
}

func TestEndOfInputAfterAnInvalidAnswerFails(t *testing.T) {
	var out bytes.Buffer
	err := Run(Options{Dir: t.TempDir(), In: strings.NewReader("x\n\n\n\nnot-a-port"), Out: &out})
	if err == nil || !strings.Contains(err.Error(), "port") {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
}

func TestEnvValueQuoting(t *testing.T) {
	for value, want := range map[string]string{
		"sk-ant-123":        "sk-ant-123",
		"http://h.local:80": "http://h.local:80",
		"a b$c#d":           "'a b$c#d'",
		`it's "x" $y`:       `"it's \"x\" \$y"`,
	} {
		line := "K=" + envValue(value)
		parsed, err := godotenv.Unmarshal(line)
		if got := envValue(value); got != want || err != nil || parsed["K"] != value {
			t.Errorf("envValue(%q) = %s, reads back %q, %v", value, got, parsed["K"], err)
		}
	}
}
