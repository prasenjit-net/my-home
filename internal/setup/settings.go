package setup

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/prasenjit-net/my-home/internal/agent"
)

// Secrets say which secret settings have a value. The settings page never
// receives the values themselves.
type Secrets struct {
	HAToken bool `json:"haToken"`
	APIKey  bool `json:"apiKey"`
	Gemini  bool `json:"gemini"`
}

// Current reads the saved settings from config.yaml and .env, as the
// settings page shows them. Secrets are left blank in Values.
func Current(t Target) (Values, Secrets, error) {
	p, err := loadAt(t)
	if err != nil {
		return Values{}, Secrets{}, err
	}
	if !p.hasConfig {
		return Values{}, Secrets{}, errors.New("my-home has no saved settings yet")
	}
	cfg := p.cfg
	provider := providerByName(strings.ToLower(cfg.Agent.Provider))
	v := Values{
		Name: cfg.App.Name, Env: cfg.App.Env, URL: cfg.App.URL,
		Host: cfg.Server.Host, Port: cfg.Server.Port, LogLevel: cfg.Logging.Level,
		Database: cfg.Tasks.DatabasePath, HAURL: p.env["HOME_ASSISTANT_URL"],
		Provider: provider.Name, Model: cfg.Agent.Model,
	}
	secrets := Secrets{
		HAToken: p.env["HOME_ASSISTANT_TOKEN"] != "",
		APIKey:  p.env[provider.KeyEnv] != "",
		Gemini:  p.env["GEMINI_API_KEY"] != "",
	}
	return v, secrets, nil
}

// Update changes saved settings. A blank secret keeps the saved one; name it
// in Clear to remove it.
type Update struct {
	Values
	// Clear lists the secrets to remove, by JSON name: haToken, apiKey,
	// gemini.
	Clear []string `json:"clear"`
}

// Save validates u and writes it to config.yaml and .env, keeping every
// setting and variable the form does not cover. It returns a message per
// invalid field and writes nothing when there are any.
//
// The database path is never changed here: moving it would leave the data
// behind. When addOn is set, Home Assistant's address and token and the
// listen address and port stay as they are, because the add-on fixes them.
func Save(t Target, u Update, addOn bool) (map[string]string, error) {
	p, err := loadAt(t)
	if err != nil {
		return nil, err
	}
	if !p.hasConfig {
		return nil, errors.New("my-home has no saved settings yet")
	}
	current, _, err := Current(t)
	if err != nil {
		return nil, err
	}
	v := u.Values
	v.Database = current.Database
	if addOn {
		v.HAURL, v.HAToken = current.HAURL, ""
		v.Host, v.Port = current.Host, current.Port
	}
	for _, name := range u.Clear {
		if !slices.Contains([]string{"haToken", "apiKey", "gemini"}, name) {
			return map[string]string{"clear": "unknown secret " + name}, nil
		}
	}
	if problems := v.Validate(); len(problems) > 0 {
		return problems, nil
	}

	provider := providerByName(v.Provider)
	keep := func(entered, saved, name string) string {
		switch {
		case slices.Contains(u.Clear, name):
			return ""
		case entered != "":
			return entered
		}
		return saved
	}
	if addOn {
		v.HAToken = p.env["HOME_ASSISTANT_TOKEN"]
	} else {
		v.HAToken = keep(v.HAToken, p.env["HOME_ASSISTANT_TOKEN"], "haToken")
	}
	v.APIKey = keep(v.APIKey, p.env[provider.KeyEnv], "apiKey")
	v.Gemini = keep(v.Gemini, p.env["GEMINI_API_KEY"], "gemini")

	a := answers{
		name: v.Name, env: v.Env, url: v.URL, host: v.Host, port: strconv.Itoa(v.Port), level: v.LogLevel,
		haURL: v.HAURL, haToken: v.HAToken, provider: provider, key: v.APIKey, model: v.Model,
		gemini: v.Gemini, database: v.Database,
	}
	if err := writeConfigFile(p, a); err != nil {
		return nil, fmt.Errorf("write config.yaml: %w", err)
	}
	if err := writeEnvFile(p, a); err != nil {
		return nil, fmt.Errorf("write .env: %w", err)
	}
	return nil, nil
}

func providerByName(name string) agent.ProviderInfo {
	for _, provider := range agent.Providers() {
		if provider.Name == name {
			return provider
		}
	}
	return agent.Providers()[0]
}
