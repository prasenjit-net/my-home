package config

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
)

type Config struct {
	App     AppConfig     `mapstructure:"app" yaml:"app"`
	Server  ServerConfig  `mapstructure:"server" yaml:"server"`
	Logging LoggingConfig `mapstructure:"logging" yaml:"logging"`
	UI      UIConfig      `mapstructure:"ui" yaml:"ui"`
	Tasks   TasksConfig   `mapstructure:"tasks" yaml:"tasks"`
	Agent   AgentConfig   `mapstructure:"agent" yaml:"agent"`
}

// AgentConfig chooses the model behind the Agent. API keys stay in the
// environment: OPENAI_API_KEY or ANTHROPIC_API_KEY.
type AgentConfig struct {
	// Provider is openai or anthropic.
	Provider string `mapstructure:"provider" yaml:"provider"`
	// Model overrides OPENAI_MODEL or ANTHROPIC_MODEL, and the provider's
	// default model, when set.
	Model string `mapstructure:"model" yaml:"model"`
}

type AppConfig struct {
	Name        string `mapstructure:"name" yaml:"name"`
	Env         string `mapstructure:"env" yaml:"env"`
	URL         string `mapstructure:"url" yaml:"url"`
	Description string `mapstructure:"description" yaml:"description"`
}

type ServerConfig struct {
	Host            string        `mapstructure:"host" yaml:"host"`
	Port            int           `mapstructure:"port" yaml:"port"`
	ReadTimeout     time.Duration `mapstructure:"readTimeout" yaml:"readTimeout"`
	WriteTimeout    time.Duration `mapstructure:"writeTimeout" yaml:"writeTimeout"`
	IdleTimeout     time.Duration `mapstructure:"idleTimeout" yaml:"idleTimeout"`
	ShutdownTimeout time.Duration `mapstructure:"shutdownTimeout" yaml:"shutdownTimeout"`
}

type LoggingConfig struct {
	Level  string `mapstructure:"level" yaml:"level"`
	Format string `mapstructure:"format" yaml:"format"`
}

type UIConfig struct {
	DevProxyURL string `mapstructure:"devProxyURL" yaml:"devProxyURL"`
}

type TasksConfig struct {
	DatabasePath    string   `mapstructure:"database_path" yaml:"database_path"`
	AllowedActions  []string `mapstructure:"allowed_actions" yaml:"allowed_actions"`
	AllowedEntities []string `mapstructure:"allowed_entities" yaml:"allowed_entities"`
	// AllowedNotifications lists the notify services a task's on_problem may
	// use: exact names, or a prefix ending in *.
	AllowedNotifications []string      `mapstructure:"allowed_notifications" yaml:"allowed_notifications"`
	LateGrace            time.Duration `mapstructure:"late_grace" yaml:"late_grace"`
	ShutdownDrain        time.Duration `mapstructure:"shutdown_drain" yaml:"shutdown_drain"`
}

func Default() Config {
	return Config{
		App: AppConfig{
			Name:        "my-home",
			Env:         "development",
			URL:         "http://localhost:8080",
			Description: "A personal project for home automation, an AI assistant, and voice conversations.",
		},
		Server: ServerConfig{
			Host:            "0.0.0.0",
			Port:            8080,
			ReadTimeout:     15 * time.Second,
			WriteTimeout:    15 * time.Second,
			IdleTimeout:     60 * time.Second,
			ShutdownTimeout: 10 * time.Second,
		},
		Logging: LoggingConfig{
			Level:  "info",
			Format: "text",
		},
		UI: UIConfig{
			DevProxyURL: "http://localhost:5173",
		},
		Tasks: TasksConfig{
			DatabasePath:         "data/my-home.db",
			AllowedActions:       []string{"light.turn_on", "light.turn_off", "climate.set_temperature"},
			AllowedEntities:      []string{"light.*", "climate.*"},
			AllowedNotifications: []string{"notify.persistent_notification", "notify.mobile_app_*"},
			LateGrace:            15 * time.Minute,
			ShutdownDrain:        10 * time.Second,
		},
		Agent: AgentConfig{Provider: "openai"},
	}
}

func (c Config) Address() string {
	return c.Server.Address()
}

func (s ServerConfig) Address() string {
	return fmt.Sprintf("%s:%d", s.Host, s.Port)
}

func SetDefaults(v *viper.Viper) {
	defaults := Default()

	v.SetDefault("app.name", defaults.App.Name)
	v.SetDefault("app.env", defaults.App.Env)
	v.SetDefault("app.url", defaults.App.URL)
	v.SetDefault("app.description", defaults.App.Description)
	v.SetDefault("server.host", defaults.Server.Host)
	v.SetDefault("server.port", defaults.Server.Port)
	v.SetDefault("server.readTimeout", defaults.Server.ReadTimeout)
	v.SetDefault("server.writeTimeout", defaults.Server.WriteTimeout)
	v.SetDefault("server.idleTimeout", defaults.Server.IdleTimeout)
	v.SetDefault("server.shutdownTimeout", defaults.Server.ShutdownTimeout)
	v.SetDefault("logging.level", defaults.Logging.Level)
	v.SetDefault("logging.format", defaults.Logging.Format)
	v.SetDefault("ui.devProxyURL", defaults.UI.DevProxyURL)
	v.SetDefault("tasks.database_path", defaults.Tasks.DatabasePath)
	v.SetDefault("tasks.allowed_actions", defaults.Tasks.AllowedActions)
	v.SetDefault("tasks.allowed_entities", defaults.Tasks.AllowedEntities)
	v.SetDefault("tasks.allowed_notifications", defaults.Tasks.AllowedNotifications)
	v.SetDefault("tasks.late_grace", defaults.Tasks.LateGrace)
	v.SetDefault("tasks.shutdown_drain", defaults.Tasks.ShutdownDrain)
	v.SetDefault("agent.provider", defaults.Agent.Provider)
	v.SetDefault("agent.model", defaults.Agent.Model)
}

func Load(v *viper.Viper) (Config, error) {
	cfg := Default()
	if err := v.Unmarshal(&cfg, viper.DecodeHook(mapstructure.StringToTimeDurationHookFunc())); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}

	return cfg, nil
}

func InitProject(dir string, force bool) error {
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}

	files := map[string]string{
		filepath.Join(dir, "config.yaml"):  DefaultConfigYAML,
		filepath.Join(dir, ".env.example"): DefaultEnvExample,
		filepath.Join(dir, ".env"):         DefaultEnvExample,
	}

	for path, contents := range files {
		if !force {
			if _, err := os.Stat(path); err == nil {
				continue
			}
		}
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}

	keepFile := filepath.Join(dir, "data", ".gitkeep")
	if force || !fileExists(keepFile) {
		if err := os.WriteFile(keepFile, []byte{}, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", keepFile, err)
		}
	}

	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

const DefaultConfigYAML = `app:
  name: my-home
  env: development
  url: http://localhost:8080
  description: A personal project for home automation, an AI assistant, and voice conversations.

server:
  host: 0.0.0.0
  port: 8080
  readTimeout: 15s
  writeTimeout: 15s
  idleTimeout: 60s
  shutdownTimeout: 10s

logging:
  level: info
  format: text

ui:
  devProxyURL: http://localhost:5173

tasks:
  database_path: data/my-home.db
  allowed_actions: [light.turn_on, light.turn_off, climate.set_temperature]
  allowed_entities: ["light.*", "climate.*"]
  allowed_notifications: [notify.persistent_notification, "notify.mobile_app_*"]
  late_grace: 15m
  shutdown_drain: 10s

agent:
  # openai or anthropic. Set the matching OPENAI_API_KEY or ANTHROPIC_API_KEY.
  provider: openai
  # Leave empty for OPENAI_MODEL or ANTHROPIC_MODEL, or the provider's default.
  model: ""
`

const DefaultEnvExample = `APP_APP_ENV=development
APP_APP_NAME=my-home
APP_SERVER_HOST=0.0.0.0
APP_SERVER_PORT=8080
APP_LOGGING_LEVEL=debug
APP_LOGGING_FORMAT=text
APP_UI_DEV_PROXY_URL=http://localhost:5173
GEMINI_API_KEY=
HOME_ASSISTANT_URL=
HOME_ASSISTANT_TOKEN=
OPENAI_API_KEY=
OPENAI_MODEL=
ANTHROPIC_API_KEY=
ANTHROPIC_MODEL=
AGENT_MCP_SERVERS=[]
`
