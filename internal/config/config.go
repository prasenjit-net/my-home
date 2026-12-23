package config

import (
	"fmt"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
)

type Config struct {
	App       AppConfig       `mapstructure:"app" yaml:"app"`
	Server    ServerConfig    `mapstructure:"server" yaml:"server"`
	Logging   LoggingConfig   `mapstructure:"logging" yaml:"logging"`
	UI        UIConfig        `mapstructure:"ui" yaml:"ui"`
	Tasks     TasksConfig     `mapstructure:"tasks" yaml:"tasks"`
	Dashboard DashboardConfig `mapstructure:"dashboard" yaml:"dashboard"`
	Agent     AgentConfig     `mapstructure:"agent" yaml:"agent"`
}

// DashboardConfig limits what dashboards may control. A pattern is an exact
// name, or a prefix ending in *: "light.*" matches a domain, "*" everything.
type DashboardConfig struct {
	AllowedActions  []string `mapstructure:"allowed_actions" yaml:"allowed_actions"`
	AllowedEntities []string `mapstructure:"allowed_entities" yaml:"allowed_entities"`
	// AllowedPictures lists the entities whose pictures, such as camera
	// snapshots, dashboards may show.
	AllowedPictures []string `mapstructure:"allowed_pictures" yaml:"allowed_pictures"`
	// AllowedScripts lists the scripts dashboards may start and stop. A
	// script can do anything, so name each one: patterns in AllowedActions
	// and AllowedEntities do not reach them.
	AllowedScripts []string `mapstructure:"allowed_scripts" yaml:"allowed_scripts"`
	// BlockedDeviceClasses are device classes dashboards may never act on,
	// whatever the patterns above allow: by default garage doors, gates,
	// and motorized doors, whose entity names may not say what they are.
	BlockedDeviceClasses []string `mapstructure:"blocked_device_classes" yaml:"blocked_device_classes"`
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
	// AllowedHosts lists host names the server answers to besides app.url's,
	// localhost, IP addresses, and private names such as *.local. "*" allows
	// any, which gives up the protection against DNS rebinding.
	AllowedHosts []string `mapstructure:"allowedHosts" yaml:"allowedHosts"`
	// ClientIPHeader names the header a proxy reports the client's address
	// in, such as CF-Connecting-IP behind Cloudflare Tunnel. It is believed
	// only from TrustedProxies, and empty means the connection's address.
	ClientIPHeader string `mapstructure:"clientIPHeader" yaml:"clientIPHeader"`
	// TrustedProxies lists the addresses or CIDR ranges of proxies, such as
	// cloudflared, whose ClientIPHeader is believed.
	TrustedProxies []string `mapstructure:"trustedProxies" yaml:"trustedProxies"`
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
			AllowedHosts:    []string{},
			TrustedProxies:  []string{},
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
		Dashboard: DashboardConfig{
			// What the dashboards use: Lights switches lights and runs
			// scenes, and Climate sets thermostats.
			AllowedActions:       []string{"light.*", "climate.*", "scene.turn_on"},
			AllowedEntities:      []string{"*"},
			AllowedPictures:      []string{"*"},
			AllowedScripts:       []string{},
			BlockedDeviceClasses: []string{"garage", "gate", "door"},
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
	v.SetDefault("server.allowedHosts", defaults.Server.AllowedHosts)
	v.SetDefault("server.clientIPHeader", defaults.Server.ClientIPHeader)
	v.SetDefault("server.trustedProxies", defaults.Server.TrustedProxies)
	v.SetDefault("logging.level", defaults.Logging.Level)
	v.SetDefault("logging.format", defaults.Logging.Format)
	v.SetDefault("ui.devProxyURL", defaults.UI.DevProxyURL)
	v.SetDefault("tasks.database_path", defaults.Tasks.DatabasePath)
	v.SetDefault("tasks.allowed_actions", defaults.Tasks.AllowedActions)
	v.SetDefault("tasks.allowed_entities", defaults.Tasks.AllowedEntities)
	v.SetDefault("tasks.allowed_notifications", defaults.Tasks.AllowedNotifications)
	v.SetDefault("tasks.late_grace", defaults.Tasks.LateGrace)
	v.SetDefault("tasks.shutdown_drain", defaults.Tasks.ShutdownDrain)
	v.SetDefault("dashboard.allowed_actions", defaults.Dashboard.AllowedActions)
	v.SetDefault("dashboard.allowed_entities", defaults.Dashboard.AllowedEntities)
	v.SetDefault("dashboard.allowed_pictures", defaults.Dashboard.AllowedPictures)
	v.SetDefault("dashboard.allowed_scripts", defaults.Dashboard.AllowedScripts)
	v.SetDefault("dashboard.blocked_device_classes", defaults.Dashboard.BlockedDeviceClasses)
	v.SetDefault("agent.provider", defaults.Agent.Provider)
	v.SetDefault("agent.model", defaults.Agent.Model)
}

func Load(v *viper.Viper) (Config, error) {
	cfg := Default()
	// A list from an environment variable is comma-separated, such as
	// APP_SERVER_TRUSTEDPROXIES=172.30.0.0/24,127.0.0.1.
	hooks := mapstructure.ComposeDecodeHookFunc(
		mapstructure.StringToTimeDurationHookFunc(), mapstructure.StringToSliceHookFunc(","),
	)
	if err := v.Unmarshal(&cfg, viper.DecodeHook(hooks)); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}

	return cfg, nil
}
