package server

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/prasenjit-net/my-home/internal/addon"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/requestctx"
)

// privateSuffixes are special-use names that no one can register in public
// DNS, so a hostile site cannot point one at this server by DNS rebinding.
var privateSuffixes = []string{".localhost", ".local", ".home.arpa", ".internal"}

// hostGuard refuses requests whose Host is not one this server answers to.
// Without it, a web page on a domain the attacker controls can rebind that
// domain to a LAN address and send requests that look same-origin.
type hostGuard struct {
	any    bool
	exact  map[string]bool
	logger *slog.Logger
}

func newHostGuard(cfg config.Config, logger *slog.Logger) (*hostGuard, error) {
	guard := &hostGuard{exact: map[string]bool{"localhost": true}, logger: logger}
	if raw := strings.TrimSpace(cfg.App.URL); raw != "" {
		appURL, err := url.Parse(raw)
		if err != nil || appURL.Hostname() == "" {
			return nil, fmt.Errorf("app.url %q is not an absolute URL", raw)
		}
		guard.exact[normalizeHost(appURL.Hostname())] = true
	}
	for _, entry := range cfg.Server.AllowedHosts {
		entry = strings.TrimSpace(entry)
		switch {
		case entry == "":
		case entry == "*":
			guard.any = true
		default:
			guard.exact[normalizeHost(stripPort(entry))] = true
		}
	}
	return guard, nil
}

func (g *hostGuard) allows(host string) bool {
	host = normalizeHost(stripPort(host))
	if host == "" {
		return false
	}
	if g.any || g.exact[host] {
		return true
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	for _, suffix := range privateSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func (g *hostGuard) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Home Assistant's ingress passes on the Host the browser used for
		// Home Assistant, such as its remote address, which this server has
		// no reason to know. Rebinding cannot reach this server that way:
		// the browser is on Home Assistant's own origin, which has signed
		// the person in, and only the Supervisor's proxy counts as ingress.
		_, viaIngress := addon.IngressFrom(r.Context())
		if !viaIngress && !g.allows(r.Host) {
			g.logger.Warn("request for a host this server does not answer to", "host", r.Host, "remote", r.RemoteAddr)
			http.Error(w, "my-home does not answer to this host name. Add it to server.allowedHosts in config.yaml.", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP replaces RemoteAddr with the address a trusted proxy reports, such
// as Cloudflare's CF-Connecting-IP from cloudflared. A header from any other
// peer is ignored, since anyone can send it.
type clientIP struct {
	header  string
	trusted []netip.Prefix
}

func newClientIP(cfg config.ServerConfig) (*clientIP, error) {
	resolver := &clientIP{header: http.CanonicalHeaderKey(strings.TrimSpace(cfg.ClientIPHeader))}
	for _, entry := range cfg.TrustedProxies {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			addr, addrErr := netip.ParseAddr(entry)
			if addrErr != nil {
				return nil, fmt.Errorf("server.trustedProxies: %q is not an IP address or CIDR range", entry)
			}
			prefix = netip.PrefixFrom(addr, addr.BitLen())
		}
		resolver.trusted = append(resolver.trusted, prefix.Masked())
	}
	if resolver.header != "" && len(resolver.trusted) == 0 {
		return nil, fmt.Errorf("server.clientIPHeader is %s, so server.trustedProxies must name the proxy that sets it", resolver.header)
	}
	return resolver, nil
}

func (c *clientIP) isTrusted(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, prefix := range c.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// resolve returns the client's address for a request from peer.
func (c *clientIP) resolve(peer netip.Addr, header string) netip.Addr {
	if c.header == "" || !c.isTrusted(peer) {
		return peer
	}
	// X-Forwarded-For lists every hop: the client is the nearest one that is
	// not itself a trusted proxy. Other headers hold a single address.
	hops := strings.Split(header, ",")
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			return peer
		}
		if !c.isTrusted(addr) || i == 0 {
			return addr.Unmap()
		}
	}
	return peer
}

// forwardedHTTPS reports whether a proxy says the browser used HTTPS.
// Cloudflare sends both headers.
func forwardedHTTPS(header http.Header) bool {
	return strings.EqualFold(header.Get("X-Forwarded-Proto"), "https") ||
		strings.Contains(strings.ReplaceAll(header.Get("CF-Visitor"), " ", ""), `"scheme":"https"`)
}

func (c *clientIP) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		if peer, err := netip.ParseAddr(host); err == nil {
			peer = peer.Unmap()
			r.RemoteAddr = c.resolve(peer, r.Header.Get(c.header)).String()
			if c.isTrusted(peer) && forwardedHTTPS(r.Header) {
				r = requestctx.WithHTTPS(r)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders tells the browser what the page may do: load scripts and
// styles only from this server, never be framed by another site, and use the
// microphone but not the camera or location.
func securityHeaders(cfg config.Config, devProxy bool) func(http.Handler) http.Handler {
	hsts := strings.HasPrefix(strings.ToLower(strings.TrimSpace(cfg.App.URL)), "https://")
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			header := w.Header()
			header.Set("X-Content-Type-Options", "nosniff")
			header.Set("Referrer-Policy", "same-origin")
			ingress, viaIngress := addon.IngressFrom(r.Context())
			if !viaIngress {
				header.Set("X-Frame-Options", "DENY")
			}
			header.Set("Cross-Origin-Opener-Policy", "same-origin")
			header.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(self), payment=(), usb=()")
			// Vite's development server injects inline scripts, so the
			// policy applies only to the embedded build.
			if !devProxy {
				header.Set("Content-Security-Policy", contentSecurityPolicy(r.Host, framedBy(ingress, viaIngress)))
			}
			// Browsers ignore this header over plain HTTP, so it is harmless
			// when the LAN address is used instead of app.url.
			if hsts {
				header.Set("Strict-Transport-Security", "max-age=31536000")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// contentSecurityPolicy names the host explicitly for WebSockets, because
// older Safari does not let 'self' match ws: and wss:. A Host header may hold
// characters such as ; that would end the directive, so an unusual one gets
// 'self' alone.
// framedBy is who may show this app in a frame: nobody, except that Home
// Assistant shows an add-on inside its own page. Home Assistant's address is
// used when the proxy said what it is.
func framedBy(in addon.Ingress, viaIngress bool) string {
	switch {
	case !viaIngress:
		return "'none'"
	case in.Origin != "":
		return in.Origin
	default:
		return "*"
	}
}

func contentSecurityPolicy(host, frameAncestors string) string {
	connect := "connect-src 'self'"
	if isPlainHost(host) {
		connect += " ws://" + host + " wss://" + host
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self'",
		"img-src 'self' data: blob:",
		"media-src 'self' blob:",
		"font-src 'self'",
		connect,
		"worker-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors " + frameAncestors,
	}, "; ")
}

// isPlainHost reports whether host holds only letters, digits, and the
// characters of a name, an IP address, and a port.
func isPlainHost(host string) bool {
	if host == "" {
		return false
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(".-:[]", c)) {
			return false
		}
	}
	return true
}

func normalizeHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
}

// stripPort removes a port, leaving IPv6 addresses without one intact.
func stripPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}
