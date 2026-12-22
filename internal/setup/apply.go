package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/prasenjit-net/my-home/internal/agent"
	"github.com/prasenjit-net/my-home/internal/config"
)

// Target says where Apply writes. ConfigPath defaults to config.yaml in Dir.
type Target struct {
	Dir        string
	ConfigPath string
}

// Values are the settings the web setup collects.
type Values struct {
	Name     string `json:"name"`
	Env      string `json:"env"`
	URL      string `json:"url"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	LogLevel string `json:"logLevel"`
	Database string `json:"database"`

	HAURL   string `json:"haURL"`
	HAToken string `json:"haToken"`

	Provider string `json:"provider"`
	APIKey   string `json:"apiKey"`
	Model    string `json:"model"`
	Gemini   string `json:"gemini"`
}

// Validate checks each value with the rules `my-home init` asks by, and
// returns a message per invalid field, keyed by its JSON name.
func (v *Values) Validate() map[string]string {
	problems := map[string]string{}
	check := func(field, value string, fn func(string) error) {
		if err := fn(value); err != nil {
			problems[field] = err.Error()
		}
	}
	v.Name, v.Env, v.URL = strings.TrimSpace(v.Name), strings.TrimSpace(v.Env), strings.TrimSpace(v.URL)
	v.Host, v.Database = strings.TrimSpace(v.Host), strings.TrimSpace(v.Database)
	v.HAURL, v.HAToken = strings.TrimSpace(v.HAURL), strings.TrimSpace(v.HAToken)
	v.APIKey, v.Model, v.Gemini = strings.TrimSpace(v.APIKey), strings.TrimSpace(v.Model), strings.TrimSpace(v.Gemini)
	check("name", v.Name, required)
	check("env", v.Env, oneOf("development", "production"))
	check("url", v.URL, webURL)
	check("host", v.Host, required)
	check("port", strconv.Itoa(v.Port), port)
	check("logLevel", v.LogLevel, oneOf("debug", "info", "warn", "error"))
	check("database", v.Database, required)
	names := make([]string, 0)
	for _, provider := range agent.Providers() {
		names = append(names, provider.Name)
	}
	check("provider", v.Provider, oneOf(names...))
	if v.HAURL != "" {
		check("haURL", v.HAURL, homeURL)
	}
	for field, value := range map[string]string{"haToken": v.HAToken, "apiKey": v.APIKey, "gemini": v.Gemini, "model": v.Model} {
		if strings.ContainsAny(value, "\r\n\x00") {
			problems[field] = "this must be on one line"
		}
	}
	return problems
}

// Apply writes config.yaml, .env, and .env.example from v, keeping other
// variables a .env already has. Call Validate first.
func Apply(t Target, v Values) error {
	if t.Dir == "" {
		return errors.New("setup: a directory is required")
	}
	if err := os.MkdirAll(t.Dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", t.Dir, err)
	}
	p, err := load(t.Dir)
	if err != nil {
		return err
	}
	if t.ConfigPath != "" {
		p.configPath, p.hasConfig, p.cfg = t.ConfigPath, false, config.Default()
	}
	var chosen agent.ProviderInfo
	for _, provider := range agent.Providers() {
		if provider.Name == v.Provider {
			chosen = provider
		}
	}
	if chosen.Name == "" {
		return fmt.Errorf("unknown provider %q", v.Provider)
	}
	a := answers{
		name: v.Name, env: v.Env, url: v.URL, host: v.Host, port: strconv.Itoa(v.Port), level: v.LogLevel,
		haURL: v.HAURL, haToken: v.HAToken, provider: chosen, key: v.APIKey, model: v.Model,
		gemini: v.Gemini, database: v.Database,
	}
	if err := os.MkdirAll(p.path("data"), 0o755); err != nil {
		return fmt.Errorf("create the data directory: %w", err)
	}
	if err := writeConfigFile(p, a); err != nil {
		return err
	}
	if err := writeEnvFile(p, a); err != nil {
		return err
	}
	if !p.hasExample {
		return writeAtomic(p.path(".env.example"), []byte(EnvExample), 0o644)
	}
	return nil
}

// writeAtomic replaces path in one step, so a crash never leaves half a file.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
