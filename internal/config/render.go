package config

import (
	"bytes"
	"strings"
	"text/template"
	"time"

	"go.yaml.in/yaml/v3"
)

// Render writes cfg as a commented config.yaml that Load reads back to the
// same values.
func Render(cfg Config) ([]byte, error) {
	var out bytes.Buffer
	if err := configTemplate.Execute(&out, cfg); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

var configTemplate = template.Must(template.New("config.yaml").Funcs(template.FuncMap{
	"q":    scalar,
	"list": list,
	"dur":  duration,
}).Parse(`# my-home configuration. Any setting can be overridden by an environment
# variable named APP_<SECTION>_<KEY>, such as APP_SERVER_PORT. API keys and
# tokens belong in .env, not here.

app:
  name: {{q .App.Name}}
  # development or production.
  env: {{q .App.Env}}
  # The address people use to open my-home, such as https://home.example.com.
  # Notifications link to it, and the server answers to its host name.
  url: {{q .App.URL}}
  description: {{q .App.Description}}

server:
  # 0.0.0.0 listens on every network; 127.0.0.1 only on this machine.
  host: {{q .Server.Host}}
  port: {{.Server.Port}}
  readTimeout: {{dur .Server.ReadTimeout}}
  writeTimeout: {{dur .Server.WriteTimeout}}
  idleTimeout: {{dur .Server.IdleTimeout}}
  shutdownTimeout: {{dur .Server.ShutdownTimeout}}
  # Host names the server answers to besides app.url's, localhost, IP
  # addresses, and private names such as myhome.local.
  allowedHosts: {{list .Server.AllowedHosts}}
  # Behind Cloudflare Tunnel: CF-Connecting-IP, believed only from
  # trustedProxies (addresses or CIDR ranges of cloudflared).
  clientIPHeader: {{q .Server.ClientIPHeader}}
  trustedProxies: {{list .Server.TrustedProxies}}

logging:
  # debug, info, warn, or error.
  level: {{q .Logging.Level}}
  # text or json.
  format: {{q .Logging.Format}}

ui:
  devProxyURL: {{q .UI.DevProxyURL}}

tasks:
  database_path: {{q .Tasks.DatabasePath}}
  # Services tasks may call, and entities they may act on ("light.*" matches a domain).
  allowed_actions: {{list .Tasks.AllowedActions}}
  allowed_entities: {{list .Tasks.AllowedEntities}}
  # Notify services a task may alert through: exact names, or a prefix ending in *.
  allowed_notifications: {{list .Tasks.AllowedNotifications}}
  late_grace: {{dur .Tasks.LateGrace}}
  shutdown_drain: {{dur .Tasks.ShutdownDrain}}

dashboard:
  # Services dashboards may call, and entities they may act on: exact names,
  # or a prefix ending in * ("light.*" matches a domain, "*" everything).
  allowed_actions: {{list .Dashboard.AllowedActions}}
  allowed_entities: {{list .Dashboard.AllowedEntities}}
  # Entities whose pictures, such as camera snapshots, dashboards may show.
  allowed_pictures: {{list .Dashboard.AllowedPictures}}
  # Scripts dashboards may run, named one by one, such as script.wind_down.
  allowed_scripts: {{list .Dashboard.AllowedScripts}}
  # Device classes dashboards may never act on, whatever the lists above
  # allow: garage doors, gates, and motorized doors. [] allows them.
  blocked_device_classes: {{list .Dashboard.BlockedDeviceClasses}}

agent:
  # openai or anthropic. Set the matching OPENAI_API_KEY or ANTHROPIC_API_KEY in .env.
  provider: {{q .Agent.Provider}}
  # Leave empty for OPENAI_MODEL or ANTHROPIC_MODEL, or the provider's default.
  model: {{q .Agent.Model}}
`))

// scalar quotes a string only when YAML needs it.
func scalar(value string) string {
	out, err := yaml.Marshal(value)
	if err != nil {
		return `""`
	}
	return strings.TrimSuffix(string(out), "\n")
}

func list(values []string) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = scalar(value)
		if strings.ContainsAny(value, ",[]{}:#") && !strings.HasPrefix(quoted[i], `"`) && !strings.HasPrefix(quoted[i], `'`) {
			quoted[i] = `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
		}
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// duration writes 15m rather than 15m0s.
func duration(value time.Duration) string {
	text := value.String()
	if strings.HasSuffix(text, "m0s") {
		text = strings.TrimSuffix(text, "0s")
	}
	if strings.HasSuffix(text, "h0m") {
		text = strings.TrimSuffix(text, "0m")
	}
	return text
}
