// Package requestctx carries facts about a request that the server's
// middleware establishes and handlers rely on.
package requestctx

import (
	"context"
	"net/http"
)

type httpsKey struct{}

// WithHTTPS marks a request that reached a trusted proxy over HTTPS, such as
// one Cloudflare Tunnel forwards as plain HTTP.
func WithHTTPS(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), httpsKey{}, true))
}

// IsHTTPS reports whether the browser used HTTPS: to this server directly, or
// to a trusted proxy in front of it.
func IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	https, _ := r.Context().Value(httpsKey{}).(bool)
	return https
}
