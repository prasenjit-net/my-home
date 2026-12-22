package addon

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
)

// IngressProxiesEnv overrides which addresses count as the Supervisor's
// ingress proxy, as a comma-separated list. Only for development: the
// Supervisor always connects from the default.
const IngressProxiesEnv = "MY_HOME_INGRESS_PROXIES"

// defaultIngressProxy is the Supervisor's ingress proxy in the add-on
// network. Home Assistant has already signed in whoever reaches an add-on
// through it, and only an admin if the add-on's panel_admin is set.
const defaultIngressProxy = "172.30.32.2"

var (
	// ingressPath is what the Supervisor puts in X-Ingress-Path: where the
	// add-on is served under Home Assistant, with no trailing slash.
	ingressPath   = regexp.MustCompile(`^/api/hassio_ingress/[A-Za-z0-9_-]{8,128}$`)
	forwardedHost = regexp.MustCompile(`^[A-Za-z0-9.\-]+(:[0-9]{1,5})?$|^\[[0-9A-Fa-f:]+\](:[0-9]{1,5})?$`)
)

// Ingress describes a request that came through Home Assistant's ingress.
type Ingress struct {
	// Prefix is the path the app is served under, such as
	// /api/hassio_ingress/<token>, with no trailing slash.
	Prefix string
	// Origin is the Home Assistant address in the person's browser, such as
	// https://home.example.com, when the proxy said so. It is empty
	// otherwise.
	Origin string
}

// FromRequest reports whether r came through Home Assistant's ingress: from
// the Supervisor's proxy address, with the path header it sets. Anything
// else, such as a request to the add-on's published port, is not, whatever
// headers it sends.
func FromRequest(r *http.Request) (Ingress, bool) {
	if !Active(os.Getenv) {
		return Ingress{}, false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !isIngressProxy(peer.Unmap()) {
		return Ingress{}, false
	}
	prefix := r.Header.Get("X-Ingress-Path")
	if !ingressPath.MatchString(prefix) {
		return Ingress{}, false
	}
	in := Ingress{Prefix: prefix}
	proto := strings.ToLower(r.Header.Get("X-Forwarded-Proto"))
	if forwarded := r.Header.Get("X-Forwarded-Host"); (proto == "http" || proto == "https") && forwardedHost.MatchString(forwarded) {
		in.Origin = proto + "://" + forwarded
	}
	return in, true
}

func isIngressProxy(peer netip.Addr) bool {
	list := defaultIngressProxy
	if override := strings.TrimSpace(os.Getenv(IngressProxiesEnv)); override != "" {
		list = override
	}
	for _, entry := range strings.Split(list, ",") {
		if addr, err := netip.ParseAddr(strings.TrimSpace(entry)); err == nil && addr.Unmap() == peer {
			return true
		}
	}
	return false
}

type ingressKey struct{}

// WithIngress records on ctx that the request came through ingress. The
// server does this before anything rewrites the client's address.
func WithIngress(ctx context.Context, in Ingress) context.Context {
	return context.WithValue(ctx, ingressKey{}, in)
}

// IngressFrom returns what WithIngress recorded.
func IngressFrom(ctx context.Context) (Ingress, bool) {
	in, ok := ctx.Value(ingressKey{}).(Ingress)
	return in, ok
}
