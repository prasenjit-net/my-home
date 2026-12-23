package addon

import (
	"net/http"
	"net/http/httptest"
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

func ingressRequest(remote, path string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remote
	if path != "" {
		r.Header.Set("X-Ingress-Path", path)
	}
	return r
}

func TestIngressOnlyFromTheSupervisorProxy(t *testing.T) {
	t.Setenv(TokenEnv, "sup")
	t.Setenv(IngressProxiesEnv, "")
	const path = "/api/hassio_ingress/abcdEFGH_1234-xyz"

	in, ok := FromRequest(ingressRequest("172.30.32.2:51234", path))
	if !ok || in.Prefix != path || in.Origin != "" {
		t.Fatalf("proxy request: %+v %v", in, ok)
	}
	for name, r := range map[string]*http.Request{
		"another address":    ingressRequest("192.168.1.9:5000", path),
		"the add-on gateway": ingressRequest("172.30.32.1:5000", path),
		"no header":          ingressRequest("172.30.32.2:5000", ""),
		"a path outside":     ingressRequest("172.30.32.2:5000", "/other"),
		"a path with dots":   ingressRequest("172.30.32.2:5000", "/api/hassio_ingress/../../x/12345678"),
		"a trailing slash":   ingressRequest("172.30.32.2:5000", path+"/"),
	} {
		if _, ok := FromRequest(r); ok {
			t.Errorf("%s was treated as ingress", name)
		}
	}

	t.Setenv(TokenEnv, "")
	if _, ok := FromRequest(ingressRequest("172.30.32.2:5000", path)); ok {
		t.Error("ingress outside an add-on")
	}
}

func TestIngressOriginFromForwardedHeaders(t *testing.T) {
	t.Setenv(TokenEnv, "sup")
	r := ingressRequest("172.30.32.2:1", "/api/hassio_ingress/abcdEFGH1234")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Host", "home.example.com:8123")
	if in, _ := FromRequest(r); in.Origin != "https://home.example.com:8123" {
		t.Fatalf("origin %q", in.Origin)
	}
	r.Header.Set("X-Forwarded-Host", "evil.example; frame-ancestors *")
	if in, _ := FromRequest(r); in.Origin != "" {
		t.Fatalf("a forged host became the origin: %q", in.Origin)
	}
}

func TestIngressProxyOverride(t *testing.T) {
	t.Setenv(TokenEnv, "sup")
	t.Setenv(IngressProxiesEnv, "127.0.0.1, ::1")
	const path = "/api/hassio_ingress/abcdEFGH1234"
	if _, ok := FromRequest(ingressRequest("127.0.0.1:9", path)); !ok {
		t.Error("override ignored")
	}
	if _, ok := FromRequest(ingressRequest("172.30.32.2:9", path)); ok {
		t.Error("the default stayed trusted despite the override")
	}
}

func TestIngressRemoteUser(t *testing.T) {
	t.Setenv(TokenEnv, "sup")
	t.Setenv(IngressProxiesEnv, "")
	const path = "/api/hassio_ingress/abcdEFGH1234"
	withUser := func(remote, id string) *http.Request {
		r := ingressRequest(remote, path)
		r.Header.Set("X-Remote-User-Id", id)
		r.Header.Set("X-Remote-User-Name", "  prasenjit ")
		r.Header.Set("X-Remote-User-Display-Name", "Prasenjit\x00\n P")
		return r
	}

	in, ok := FromRequest(withUser("172.30.32.2:1", "0123456789abcdef0123456789abcdef"))
	if !ok || in.User == nil {
		t.Fatalf("no user: %+v %v", in, ok)
	}
	if want := (RemoteUser{ID: "0123456789abcdef0123456789abcdef", Name: "prasenjit", DisplayName: "Prasenjit P"}); *in.User != want {
		t.Errorf("user = %+v, want %+v", *in.User, want)
	}

	if in, _ := FromRequest(ingressRequest("172.30.32.2:1", path)); in.User != nil {
		t.Errorf("a user without the header: %+v", in.User)
	}
	if in, _ := FromRequest(withUser("172.30.32.2:1", "has spaces; and more")); in.User != nil {
		t.Errorf("a malformed ID was believed: %+v", in.User)
	}
	if in, ok := FromRequest(withUser("192.168.1.9:1", "0123456789abcdef0123456789abcdef")); ok || in.User != nil {
		t.Error("the user header was believed from outside the proxy")
	}
}
