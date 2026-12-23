package routes

import (
	"net/http"

	"github.com/MapIHS/tempuploud/helpers"
)

// trustedProxies may append to X-Forwarded-For: Heroku's router, which
// connects from a private address, and Cloudflare (https://www.cloudflare.com/ips/).
// The nearest other address is the client; anything left of it can be forged.
var trustedProxies = []string{
	"10.0.0.0/8", "172.16.0.0/12",
	"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
	"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
	"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
	"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
	"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32",
	"2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
}

// requireAPIKey admits requests with a valid X-API-Key. With no key configured
// it admits nobody: a missing setting must not open uploads to the internet.
func requireAPIKey(keys []string) func(http.Handler) http.Handler {
	matches := helpers.SecretMatcher(keys)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case len(keys) == 0:
				helpers.WriteError(w, http.StatusServiceUnavailable, "Uploads are disabled: API_KEYS is not configured")
			case !matches(r.Header.Get("X-API-Key")):
				helpers.WriteError(w, http.StatusUnauthorized, "Missing or invalid API key")
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

// requireOriginSecret turns away requests that skip our Cloudflare zone, where
// a Transform Rule adds X-Origin-Secret. /health stays reachable for probes.
func requireOriginSecret(secrets []string) func(http.Handler) http.Handler {
	matches := helpers.SecretMatcher(secrets)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(secrets) > 0 && r.URL.Path != "/health" && !matches(r.Header.Get("X-Origin-Secret")) {
				helpers.WriteError(w, http.StatusForbidden, "Use the public domain")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
