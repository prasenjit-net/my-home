package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/requestctx"
	"github.com/prasenjit-net/my-home/internal/version"
)

func TestHostGuard(t *testing.T) {
	cfg := config.Default()
	cfg.App.URL = "https://home.example.com"
	cfg.Server.AllowedHosts = []string{"myhome.lan", "second.example.org:8443"}
	guard, err := newHostGuard(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"home.example.com":      true,
		"HOME.example.com.":     true,
		"home.example.com:443":  true,
		"localhost:8080":        true,
		"127.0.0.1:8080":        true,
		"192.168.1.20":          true,
		"[::1]:8080":            true,
		"[fe80::1]":             true,
		"myhome.local:8080":     true,
		"pi.home.arpa":          true,
		"app.localhost":         true,
		"myhome.lan":            true,
		"second.example.org":    true,
		"evil.example.com":      false,
		"home.example.com.evil": false,
		"myhome.local.evil.com": false,
		"":                      false,
	} {
		if got := guard.allows(host); got != want {
			t.Errorf("allows(%q) = %v, want %v", host, got, want)
		}
	}

	cfg.Server.AllowedHosts = []string{"*"}
	guard, _ = newHostGuard(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if !guard.allows("evil.example.com") {
		t.Error(`"*" should allow any host`)
	}

	cfg.App.URL = "not a url"
	if _, err := newHostGuard(cfg, nil); err == nil {
		t.Error("a relative app.url should be refused")
	}
}

func TestHandlerRefusesUnknownHosts(t *testing.T) {
	handler := testAppHandler(t, fstest.MapFS{"ui/dist/index.html": {Data: []byte("<!doctype html>")}})
	for _, tt := range []struct {
		host, target string
		status       int
	}{
		{"example.com", "/", http.StatusOK},
		// Past the host check, the API asks for a session.
		{"192.168.1.20:8080", "/api/health", http.StatusServiceUnavailable},
		{"rebound.attacker.test", "/", http.StatusMisdirectedRequest},
		{"rebound.attacker.test", "/api/health", http.StatusMisdirectedRequest},
		{"rebound.attacker.test", "/livez", http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodGet, tt.target, nil)
		req.Host = tt.host
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != tt.status {
			t.Errorf("GET %s at %s = %d, want %d", tt.target, tt.host, res.Code, tt.status)
		}
	}
}

func TestIngressPassesTheHostCheck(t *testing.T) {
	t.Setenv("SUPERVISOR_TOKEN", "sup")
	t.Setenv("MY_HOME_INGRESS_PROXIES", "")
	handler := testAppHandler(t, fstest.MapFS{"ui/dist/index.html": {Data: []byte("<!doctype html>")}})
	get := func(remote string) int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		// Home Assistant's remote address, as the companion app uses it.
		req.Host = "abcdef.ui.nabu.casa"
		req.RemoteAddr = remote
		req.Header.Set("X-Ingress-Path", "/api/hassio_ingress/abcdEFGH_1234-xyz")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res.Code
	}
	if code := get("172.30.32.2:4000"); code != http.StatusOK {
		t.Errorf("through ingress = %d, want %d", code, http.StatusOK)
	}
	if code := get("192.168.1.9:4000"); code != http.StatusMisdirectedRequest {
		t.Errorf("a forged ingress header from elsewhere = %d, want %d", code, http.StatusMisdirectedRequest)
	}
}

func TestClientIP(t *testing.T) {
	resolver, err := newClientIP(config.ServerConfig{
		ClientIPHeader: "cf-connecting-ip", TrustedProxies: []string{"172.30.0.0/24", "127.0.0.1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ peer, header, want string }{
		{"172.30.0.5", "203.0.113.9", "203.0.113.9"},
		{"127.0.0.1", "2001:db8::7", "2001:db8::7"},
		{"::ffff:127.0.0.1", "203.0.113.9", "203.0.113.9"},
		{"192.168.1.50", "203.0.113.9", "192.168.1.50"},
		{"172.30.0.5", "", "172.30.0.5"},
		{"172.30.0.5", "not-an-ip", "172.30.0.5"},
	} {
		if got := resolver.resolve(netip.MustParseAddr(tt.peer).Unmap(), tt.header).String(); got != tt.want {
			t.Errorf("resolve(%s, %q) = %s, want %s", tt.peer, tt.header, got, tt.want)
		}
	}

	forwarded, _ := newClientIP(config.ServerConfig{ClientIPHeader: "X-Forwarded-For", TrustedProxies: []string{"10.0.0.0/8"}})
	if got := forwarded.resolve(netip.MustParseAddr("10.0.0.2"), "198.51.100.1, 203.0.113.9, 10.0.0.3").String(); got != "203.0.113.9" {
		t.Errorf("X-Forwarded-For client = %s, want the nearest untrusted hop", got)
	}

	plain, _ := newClientIP(config.ServerConfig{})
	if got := plain.resolve(netip.MustParseAddr("192.168.1.50"), "203.0.113.9").String(); got != "192.168.1.50" {
		t.Errorf("without a configured header, client = %s", got)
	}

	if _, err := newClientIP(config.ServerConfig{ClientIPHeader: "CF-Connecting-IP"}); err == nil {
		t.Error("a client IP header without trusted proxies should be refused")
	}
	if _, err := newClientIP(config.ServerConfig{TrustedProxies: []string{"cloudflared"}}); err == nil {
		t.Error("a trusted proxy that is not an address should be refused")
	}
}

func TestClientIPRewritesRemoteAddr(t *testing.T) {
	resolver, _ := newClientIP(config.ServerConfig{ClientIPHeader: "CF-Connecting-IP", TrustedProxies: []string{"172.30.0.0/24"}})
	var seen string
	handler := resolver.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.RemoteAddr }))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "172.30.0.5:41234"
	req.Header.Set("CF-Connecting-IP", "203.0.113.9")
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if seen != "203.0.113.9" {
		t.Errorf("RemoteAddr = %q, want the client's address", seen)
	}
}

func TestSecurityHeaders(t *testing.T) {
	ui := fstest.MapFS{"ui/dist/index.html": {Data: []byte("<!doctype html>")}}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	serve := func(cfg config.Config, options Options, host, target string) http.Header {
		t.Helper()
		app, err := New(cfg, logger, version.Current(), options)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Host = host
		res := httptest.NewRecorder()
		app.Handler().ServeHTTP(res, req)
		return res.Header()
	}

	cfg := config.Default()
	cfg.App.URL = "https://home.example.com"
	header := serve(cfg, Options{UIFS: ui}, "home.example.com", "/")
	for name, want := range map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"Referrer-Policy":           "same-origin",
		"X-Frame-Options":           "DENY",
		"Strict-Transport-Security": "max-age=31536000",
	} {
		if got := header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	csp := header.Get("Content-Security-Policy")
	for _, directive := range []string{"script-src 'self'", "frame-ancestors 'none'", "connect-src 'self' ws://home.example.com wss://home.example.com"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("Content-Security-Policy %q lacks %q", csp, directive)
		}
	}
	if !strings.Contains(header.Get("Permissions-Policy"), "microphone=(self)") {
		t.Errorf("Permissions-Policy = %q, want the microphone allowed for voice", header.Get("Permissions-Policy"))
	}

	if got := serve(cfg, Options{UIFS: ui}, "home.example.com", "/api/health").Get("Cache-Control"); got != "no-store" {
		t.Errorf("API Cache-Control = %q, want no-store", got)
	}

	cfg.App.URL = "http://localhost:8080"
	if got := serve(cfg, Options{UIFS: ui}, "localhost:8080", "/").Get("Strict-Transport-Security"); got != "" {
		t.Errorf("Strict-Transport-Security = %q on a plain HTTP app.url", got)
	}
	if got := serve(cfg, Options{DevMode: true}, "localhost:8080", "/api/health").Get("Content-Security-Policy"); got != "" {
		t.Errorf("Content-Security-Policy = %q with the Vite proxy, which needs inline scripts", got)
	}
}

func TestContentSecurityPolicyIgnoresUnusualHosts(t *testing.T) {
	if csp := contentSecurityPolicy("evil.test;script-src *", "'none'"); strings.Contains(csp, "evil") || !strings.Contains(csp, "connect-src 'self';") {
		t.Errorf("policy %q should not carry the host", csp)
	}
}

func TestClientIPMarksHTTPSOnlyFromTrustedProxies(t *testing.T) {
	resolver, _ := newClientIP(config.ServerConfig{ClientIPHeader: "CF-Connecting-IP", TrustedProxies: []string{"172.30.0.2"}})
	var https bool
	handler := resolver.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { https = requestctx.IsHTTPS(r) }))
	for _, tt := range []struct {
		peer, name, value string
		want              bool
	}{
		{"172.30.0.2:5000", "X-Forwarded-Proto", "https", true},
		{"172.30.0.2:5000", "CF-Visitor", `{"scheme":"https"}`, true},
		{"172.30.0.2:5000", "X-Forwarded-Proto", "http", false},
		{"192.168.1.50:5000", "X-Forwarded-Proto", "https", false},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = tt.peer
		req.Header.Set(tt.name, tt.value)
		handler.ServeHTTP(httptest.NewRecorder(), req)
		if https != tt.want {
			t.Errorf("%s from %s: HTTPS = %v, want %v", tt.name, tt.peer, https, tt.want)
		}
	}
}

func TestIngressServesUnderHomeAssistantsPath(t *testing.T) {
	t.Setenv("SUPERVISOR_TOKEN", "sup")
	t.Setenv("MY_HOME_INGRESS_PROXIES", "")
	const prefix = "/api/hassio_ingress/abcdEFGH_1234-xyz"
	ui := fstest.MapFS{"ui/dist/index.html": {Data: []byte(`<!doctype html><head><base href="/"></head><body>app</body>`)}}
	app, err := New(config.Default(), slog.New(slog.NewTextHandler(io.Discard, nil)), version.Current(), Options{UIFS: ui})
	if err != nil {
		t.Fatal(err)
	}
	get := func(remote string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
		req.Header.Set("Accept", "text/html")
		req.Host = "172.30.33.5:8080" // the add-on's address, which the Supervisor proxies to
		req.RemoteAddr = remote
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res := httptest.NewRecorder()
		app.Handler().ServeHTTP(res, req)
		return res
	}

	via := get("172.30.32.2:4000", map[string]string{
		"X-Ingress-Path": prefix, "X-Forwarded-Proto": "https", "X-Forwarded-Host": "home.example.com",
	})
	if !strings.Contains(via.Body.String(), `<base href="`+prefix+`/">`) {
		t.Errorf("the page keeps its root base: %s", via.Body)
	}
	if got := via.Header().Get("X-Frame-Options"); got != "" {
		t.Errorf("X-Frame-Options = %q: Home Assistant could not show the add-on", got)
	}
	if csp := via.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors https://home.example.com") {
		t.Errorf("Content-Security-Policy = %q, want framing by Home Assistant only", csp)
	}

	// The same headers from anywhere else are just headers.
	direct := get("192.168.1.9:4000", map[string]string{"X-Ingress-Path": prefix})
	if !strings.Contains(direct.Body.String(), `<base href="/">`) {
		t.Errorf("a forged header changed the page: %s", direct.Body)
	}
	if direct.Header().Get("X-Frame-Options") != "DENY" || !strings.Contains(direct.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Error("a forged header allowed framing")
	}
}

func TestHomeAssistantUserSignsInThroughIngress(t *testing.T) {
	t.Setenv("SUPERVISOR_TOKEN", "sup")
	t.Setenv("MY_HOME_INGRESS_PROXIES", "")
	app, err := startApp(t, filepath.Join(t.TempDir(), "my-home.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Stop(t.Context())
	me := func(remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		req.RemoteAddr = remote
		req.Header.Set("X-Ingress-Path", "/api/hassio_ingress/abcdEFGH_1234-xyz")
		req.Header.Set("X-Remote-User-Id", "0123456789abcdef0123456789abcdef")
		req.Header.Set("X-Remote-User-Name", "prasenjit")
		res := httptest.NewRecorder()
		app.Handler().ServeHTTP(res, req)
		return res
	}
	if res := me("172.30.32.2:4000"); res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"source":"homeassistant"`) {
		t.Errorf("through ingress = %d %s", res.Code, res.Body)
	}
	if res := me("192.168.1.9:4000"); res.Code != http.StatusUnauthorized {
		t.Errorf("forged headers from elsewhere = %d %s", res.Code, res.Body)
	}
}
