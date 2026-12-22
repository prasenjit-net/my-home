// Package addon makes my-home run as a Home Assistant add-on. The Supervisor
// starts an add-on with SUPERVISOR_TOKEN in its environment, which is how
// add-on mode is recognized, and keeps the add-on's files in /data.
package addon

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
)

const (
	// TokenEnv holds the token the Supervisor gives an add-on. It also
	// authenticates to Home Assistant through the Supervisor's proxy.
	TokenEnv = "SUPERVISOR_TOKEN"
	// CoreURL is where the Supervisor proxies Home Assistant Core. The
	// Home Assistant client adds /api and /api/websocket to it.
	CoreURL = "http://supervisor/core"
	// Port is the port the add-on listens on inside its container. The
	// Supervisor maps it to a host port, which the user sets on the add-on's
	// Network tab, so the app does not choose it.
	Port = 8080
)

// optionsPath is where the Supervisor writes the options set on the add-on's
// Configuration tab. Tests replace it.
var optionsPath = "/data/options.json"

// Active reports whether this process runs as a Home Assistant add-on.
func Active(getenv func(string) string) bool {
	return strings.TrimSpace(getenv(TokenEnv)) != ""
}

// HomeAssistant returns how to reach Home Assistant. An add-on uses the
// Supervisor's proxy and its token, so the user never makes a long-lived
// token. Outside an add-on it returns the URL and token from the
// environment. Both variables set explicitly win in an add-on too, for
// development against another Home Assistant.
func HomeAssistant(getenv func(string) string) (url, token string) {
	url, token = strings.TrimSpace(getenv("HOME_ASSISTANT_URL")), strings.TrimSpace(getenv("HOME_ASSISTANT_TOKEN"))
	if Active(getenv) && (url == "" || token == "") {
		return CoreURL, strings.TrimSpace(getenv(TokenEnv))
	}
	return url, token
}

// Options are the settings on the add-on's Configuration tab. Most settings
// live on my-home's own settings page; these are only what is needed before
// the app can start.
type Options struct {
	// SetupCode replaces the generated first-run setup code.
	SetupCode string `json:"setup_code"`
}

// LoadOptions reads the add-on options. A missing file is not an error: it
// means there are none.
func LoadOptions() (Options, error) {
	raw, err := os.ReadFile(optionsPath)
	if errors.Is(err, os.ErrNotExist) {
		return Options{}, nil
	}
	if err != nil {
		return Options{}, err
	}
	var options Options
	if err := json.Unmarshal(raw, &options); err != nil {
		return Options{}, err
	}
	options.SetupCode = strings.TrimSpace(options.SetupCode)
	return options, nil
}
