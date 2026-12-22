package addon

import (
	"os"
	"path/filepath"
	"testing"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestActive(t *testing.T) {
	if Active(env(nil)) || Active(env(map[string]string{TokenEnv: "  "})) {
		t.Fatal("active without a Supervisor token")
	}
	if !Active(env(map[string]string{TokenEnv: "abc"})) {
		t.Fatal("not active with a Supervisor token")
	}
}

func TestHomeAssistant(t *testing.T) {
	cases := []struct {
		name, url, token string
		env              map[string]string
	}{
		{"standalone", "http://ha:8123", "tok", map[string]string{"HOME_ASSISTANT_URL": "http://ha:8123", "HOME_ASSISTANT_TOKEN": "tok"}},
		{"standalone unset", "", "", nil},
		{"add-on", CoreURL, "sup", map[string]string{TokenEnv: "sup"}},
		{"add-on ignores a half-set override", CoreURL, "sup", map[string]string{TokenEnv: "sup", "HOME_ASSISTANT_URL": "http://ha:8123"}},
		{"add-on with an explicit override", "http://ha:8123", "tok", map[string]string{TokenEnv: "sup", "HOME_ASSISTANT_URL": "http://ha:8123", "HOME_ASSISTANT_TOKEN": "tok"}},
	}
	for _, c := range cases {
		url, token := HomeAssistant(env(c.env))
		if url != c.url || token != c.token {
			t.Errorf("%s: got %q %q, want %q %q", c.name, url, token, c.url, c.token)
		}
	}
}

func TestLoadOptions(t *testing.T) {
	old := optionsPath
	defer func() { optionsPath = old }()

	optionsPath = filepath.Join(t.TempDir(), "missing.json")
	if o, err := LoadOptions(); err != nil || o.SetupCode != "" {
		t.Fatalf("missing file: %+v %v", o, err)
	}
	optionsPath = filepath.Join(t.TempDir(), "options.json")
	if err := os.WriteFile(optionsPath, []byte(`{"setup_code":" open sesame 42 "}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if o, err := LoadOptions(); err != nil || o.SetupCode != "open sesame 42" {
		t.Fatalf("options: %+v %v", o, err)
	}
	if err := os.WriteFile(optionsPath, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOptions(); err == nil {
		t.Fatal("bad JSON accepted")
	}
}
