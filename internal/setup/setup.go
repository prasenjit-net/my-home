// Package setup writes a project's config.yaml and .env, asking for each
// setting with its current value as the default.
package setup

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"

	"github.com/prasenjit-net/my-home/internal/agent"
	"github.com/prasenjit-net/my-home/internal/config"
)

// Options controls one run of my-home init.
type Options struct {
	Dir string
	// Yes accepts every default without asking. Existing files are kept
	// unless Force is set.
	Yes bool
	// Force rewrites existing files without asking for confirmation.
	Force bool
	In    io.Reader
	Out   io.Writer
	// ReadSecret reads one line without echoing it. Nil reads a visible line.
	ReadSecret func() (string, error)
}

// EnvExample is the template for .env and .env.example.
const EnvExample = `# Secrets and service endpoints for my-home. Settings live in config.yaml;
# any of them can be overridden here as APP_<SECTION>_<KEY>, such as APP_SERVER_PORT=9090.
HOME_ASSISTANT_URL=
HOME_ASSISTANT_TOKEN=
OPENAI_API_KEY=
OPENAI_MODEL=
ANTHROPIC_API_KEY=
ANTHROPIC_MODEL=
GEMINI_API_KEY=
AGENT_MCP_SERVERS=[]
`

// overrides maps each setting init asks for to the environment variable
// that would override it. When .env already sets one, init updates it too,
// so that config.yaml and .env agree.
var overrides = map[string]string{
	"app.name": "APP_APP_NAME", "app.env": "APP_APP_ENV", "app.url": "APP_APP_URL",
	"server.host": "APP_SERVER_HOST", "server.port": "APP_SERVER_PORT", "logging.level": "APP_LOGGING_LEVEL",
	"agent.provider": "APP_AGENT_PROVIDER", "agent.model": "APP_AGENT_MODEL", "tasks.database_path": "APP_TASKS_DATABASE_PATH",
}

type project struct {
	dir                           string
	configPath                    string
	cfg                           config.Config
	env                           map[string]string
	envLines                      []string
	hasConfig, hasEnv, hasExample bool
}

func (p *project) path(name string) string { return filepath.Join(p.dir, name) }

// configFile is where config.yaml is written: next to .env unless a target
// names another path.
func (p *project) configFile() string {
	if p.configPath != "" {
		return p.configPath
	}
	return p.path("config.yaml")
}

func load(dir string) (*project, error) { return loadAt(Target{Dir: dir}) }

// loadAt reads the config file and .env that t names, when they exist.
func loadAt(t Target) (*project, error) {
	p := &project{dir: t.Dir, configPath: t.ConfigPath, cfg: config.Default(), env: map[string]string{}}
	if _, err := os.Stat(p.configFile()); err == nil {
		p.hasConfig = true
		v := viper.New()
		config.SetDefaults(v)
		v.SetConfigFile(p.configFile())
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("read the existing config.yaml: %w", err)
		}
		if p.cfg, err = config.Load(v); err != nil {
			return nil, fmt.Errorf("read the existing config.yaml: %w", err)
		}
	}
	if raw, err := os.ReadFile(p.path(".env")); err == nil {
		p.hasEnv = true
		p.envLines = strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
		if p.env, err = godotenv.Unmarshal(string(raw)); err != nil {
			return nil, fmt.Errorf("read the existing .env: %w", err)
		}
	}
	_, err := os.Stat(p.path(".env.example"))
	p.hasExample = err == nil
	return p, nil
}

// current is a setting's effective value: a .env override wins, as it does
// when the server runs.
func (p *project) current(key, value string) string {
	if override, ok := p.env[overrides[key]]; ok && override != "" {
		return override
	}
	return value
}

// Run asks for the settings, unless Yes is set, and writes the files.
func Run(o Options) error {
	if err := os.MkdirAll(o.Dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", o.Dir, err)
	}
	p, err := load(o.Dir)
	if err != nil {
		return err
	}
	w := &wizard{out: o.Out, in: bufio.NewReader(o.In), secret: o.ReadSecret, quiet: o.Yes}
	a := ask(w, p)
	if w.err != nil {
		return w.err
	}

	writeConfig := !p.hasConfig || o.Force || !o.Yes
	writeEnv := !p.hasEnv || o.Force || !o.Yes
	writeExample := !p.hasExample || o.Force
	if !o.Yes {
		fmt.Fprintf(o.Out, "\nFiles in %s:\n", o.Dir)
		fmt.Fprintf(o.Out, "  config.yaml   %s\n", plan(writeConfig, p.hasConfig, "other settings kept"))
		fmt.Fprintf(o.Out, "  .env          %s\n", plan(writeEnv, p.hasEnv, "other variables kept"))
		fmt.Fprintf(o.Out, "  .env.example  %s\n", plan(writeExample, p.hasExample, ""))
		if !o.Force && (p.hasConfig || p.hasEnv) && !w.confirm("Write these files?") {
			fmt.Fprintln(o.Out, "Nothing was written.")
			return w.err
		}
		if w.err != nil {
			return w.err
		}
	}

	if err := os.MkdirAll(p.path("data"), 0o755); err != nil {
		return fmt.Errorf("create the data directory: %w", err)
	}
	if _, err := os.Stat(p.path("data/.gitkeep")); err != nil {
		if err := os.WriteFile(p.path("data/.gitkeep"), nil, 0o644); err != nil {
			return err
		}
	}
	if writeConfig {
		if err := writeConfigFile(p, a); err != nil {
			return err
		}
	}
	if writeEnv {
		if err := writeEnvFile(p, a); err != nil {
			return err
		}
	}
	if writeExample {
		if err := os.WriteFile(p.path(".env.example"), []byte(EnvExample), 0o644); err != nil {
			return err
		}
	}
	report(o.Out, p, a, writeConfig, writeEnv)
	return nil
}

func plan(write, exists bool, kept string) string {
	switch {
	case !write:
		return "keep as is"
	case !exists:
		return "create"
	case kept != "":
		return "update (" + kept + ")"
	default:
		return "rewrite"
	}
}

type answers struct {
	name, env, url, host, port, level string
	haURL, haToken                    string
	provider                          agent.ProviderInfo
	key, model, gemini, database      string
}

func ask(w *wizard, p *project) answers {
	cfg := p.cfg
	var a answers
	w.say("Set up my-home. Press Enter to accept the value in [brackets], or type - to clear an optional one.")

	w.section("App")
	a.name = w.ask(prompt{label: "Name", value: p.current("app.name", cfg.App.Name), check: required})
	a.env = w.ask(prompt{label: "Environment", hint: "development or production", value: p.current("app.env", cfg.App.Env), check: required})
	a.url = w.ask(prompt{label: "Address people open my-home at", value: p.current("app.url", cfg.App.URL), check: webURL})

	w.section("Server")
	a.host = w.ask(prompt{label: "Listen on", hint: "0.0.0.0 for your network, 127.0.0.1 for this machine only", value: p.current("server.host", cfg.Server.Host), check: required})
	a.port = w.ask(prompt{label: "Port", value: p.current("server.port", strconv.Itoa(cfg.Server.Port)), check: port})
	a.level = w.ask(prompt{label: "Log level", hint: "debug, info, warn, or error", value: p.current("logging.level", cfg.Logging.Level), check: oneOf("debug", "info", "warn", "error")})

	w.section("Home Assistant")
	a.haURL = w.ask(prompt{label: "Home Assistant URL", hint: "such as http://homeassistant.local:8123", value: p.env["HOME_ASSISTANT_URL"], optional: true, check: homeURL})
	a.haToken = p.env["HOME_ASSISTANT_TOKEN"]
	if a.haURL != "" {
		a.haToken = w.ask(prompt{label: "Long-lived access token", hint: "from your Home Assistant profile’s Security tab", value: a.haToken, optional: true, secret: true})
	}

	w.section("Agent")
	providers := agent.Providers()
	names := make([]string, len(providers))
	for i, provider := range providers {
		names[i] = provider.Name
	}
	current := strings.ToLower(p.current("agent.provider", cfg.Agent.Provider))
	chosen := w.ask(prompt{label: "Model provider", hint: strings.Join(names, " or "), value: current, check: oneOf(names...)})
	for _, provider := range providers {
		if provider.Name == chosen {
			a.provider = provider
		}
	}
	a.key = w.ask(prompt{label: a.provider.Label + " API key", value: p.env[a.provider.KeyEnv], optional: true, secret: true})
	model := p.current("agent.model", cfg.Agent.Model)
	if chosen != current {
		model = "" // the old model belongs to the other provider
	}
	a.model = w.ask(prompt{label: "Model", value: model, optional: true, empty: "the default, " + a.provider.DefaultModel})

	w.section("Voice")
	a.gemini = w.ask(prompt{label: "Gemini API key", hint: "for talking to the Agent", value: p.env["GEMINI_API_KEY"], optional: true, secret: true})

	w.section("Tasks")
	a.database = w.ask(prompt{label: "Task database", value: p.current("tasks.database_path", cfg.Tasks.DatabasePath), check: required})
	return a
}

func writeConfigFile(p *project, a answers) error {
	cfg := p.cfg
	cfg.App.Name, cfg.App.Env, cfg.App.URL = a.name, a.env, a.url
	cfg.Server.Host = a.host
	cfg.Server.Port, _ = strconv.Atoi(a.port)
	cfg.Logging.Level = a.level
	cfg.Agent.Provider, cfg.Agent.Model = a.provider.Name, a.model
	cfg.Tasks.DatabasePath = a.database
	rendered, err := config.Render(cfg)
	if err != nil {
		return err
	}
	return writeAtomic(p.configFile(), rendered, 0o644)
}

func writeEnvFile(p *project, a answers) error {
	updates := map[string]string{
		"HOME_ASSISTANT_URL": a.haURL, "HOME_ASSISTANT_TOKEN": a.haToken,
		a.provider.KeyEnv: a.key, "GEMINI_API_KEY": a.gemini,
	}
	order := []string{"HOME_ASSISTANT_URL", "HOME_ASSISTANT_TOKEN", a.provider.KeyEnv, "GEMINI_API_KEY"}
	settings := map[string]string{
		"app.name": a.name, "app.env": a.env, "app.url": a.url, "server.host": a.host, "server.port": a.port,
		"logging.level": a.level, "agent.provider": a.provider.Name, "agent.model": a.model, "tasks.database_path": a.database,
	}
	for key, value := range settings {
		if _, set := p.env[overrides[key]]; set {
			updates[overrides[key]] = value
		}
	}
	lines := p.envLines
	if !p.hasEnv {
		lines = strings.Split(strings.TrimRight(EnvExample, "\n"), "\n")
	}
	merged := strings.Join(mergeEnv(lines, updates, order), "\n") + "\n"
	path := p.path(".env")
	// The file holds secrets: readable by its owner only.
	return writeAtomic(path, []byte(merged), 0o600)
}

// mergeEnv sets each updated variable where the file defines it, keeping
// every other line, and appends the rest in order.
func mergeEnv(lines []string, updates map[string]string, order []string) []string {
	out := make([]string, 0, len(lines)+len(order))
	done := map[string]bool{}
	for _, line := range lines {
		key := envKey(line)
		if value, ok := updates[key]; ok && key != "" {
			out = append(out, key+"="+envValue(value))
			done[key] = true
			continue
		}
		out = append(out, line)
	}
	for _, key := range order {
		if !done[key] {
			out = append(out, key+"="+envValue(updates[key]))
			done[key] = true
		}
	}
	return out
}

func envKey(line string) string {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return ""
	}
	line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
	key, _, found := strings.Cut(line, "=")
	if !found {
		return ""
	}
	return strings.TrimSpace(key)
}

var plainValue = regexp.MustCompile(`^[A-Za-z0-9_./:@+,=-]*$`)

func envValue(value string) string {
	switch {
	case plainValue.MatchString(value):
		return value
	case !strings.Contains(value, "'"):
		return "'" + value + "'" // single quotes keep $ and # literal
	default:
		escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "\n", `\n`).Replace(value)
		return `"` + escaped + `"`
	}
}

func report(out io.Writer, p *project, a answers, wroteConfig, wroteEnv bool) {
	fmt.Fprintln(out)
	for _, file := range []struct {
		name          string
		wrote, exists bool
	}{{"config.yaml", wroteConfig, p.hasConfig}, {".env", wroteEnv, p.hasEnv}} {
		switch {
		case file.wrote && file.exists:
			fmt.Fprintf(out, "Updated %s\n", file.name)
		case file.wrote:
			fmt.Fprintf(out, "Created %s\n", file.name)
		default:
			fmt.Fprintf(out, "Kept %s as it is (use --force to rewrite it)\n", file.name)
		}
	}
	if !wroteEnv {
		return
	}
	var missing []string
	if a.key == "" {
		missing = append(missing, "the Agent needs "+a.provider.KeyEnv)
	}
	if a.haURL == "" || a.haToken == "" {
		missing = append(missing, "tasks need HOME_ASSISTANT_URL and HOME_ASSISTANT_TOKEN")
	}
	if a.gemini == "" {
		missing = append(missing, "voice needs GEMINI_API_KEY")
	}
	if len(missing) > 0 {
		fmt.Fprintf(out, "Still to set in .env: %s.\n", strings.Join(missing, "; "))
	}
	fmt.Fprintf(out, "Next: run `my-home serve` and open %s\n", a.url)
}

// The checks return a message to show before asking again.

func required(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("enter a value")
	}
	return nil
}

func port(value string) error {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 65535 {
		return errors.New("enter a port from 1 to 65535")
	}
	return nil
}

func oneOf(choices ...string) func(string) error {
	return func(value string) error {
		for _, choice := range choices {
			if value == choice {
				return nil
			}
		}
		return fmt.Errorf("enter %s", strings.Join(choices, " or "))
	}
}

func webURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return errors.New("enter a URL such as http://localhost:8080")
	}
	return nil
}

func homeURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return errors.New("enter a URL such as http://homeassistant.local:8123, without credentials")
	}
	switch parsed.Scheme {
	case "http", "https", "ws", "wss":
		return nil
	}
	return errors.New("the URL must start with http://, https://, ws://, or wss://")
}
