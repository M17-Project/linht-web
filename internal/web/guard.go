package web

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Guard keeps other web sites out. There is no login: whoever reaches the
// radio may use it, but a page from somewhere else, open in the same browser,
// must not. Two checks do that:
//
//   - Host must be an address or a name of this radio. A foreign name that
//     points here (DNS rebinding) is refused.
//   - Origin must be this server, for all that changes something and for
//     WebSockets. Browsers always send it with those.
type Guard struct {
	hosts map[string]bool
}

// NewGuard allows the radio's host name, <host name>.local and the names in
// extra. Addresses and localhost are always allowed.
func NewGuard(hostname string, extra ...string) *Guard {
	g := &Guard{hosts: map[string]bool{"localhost": true}}
	if hostname != "" {
		g.hosts[strings.ToLower(hostname)] = true
		g.hosts[strings.ToLower(hostname)+".local"] = true
	}
	for _, h := range extra {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			g.hosts[h] = true
		}
	}
	return g
}

func (g *Guard) hostAllowed(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if net.ParseIP(strings.Trim(host, "[]")) != nil {
		return true
	}
	return g.hosts[host]
}

func sameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		return false
	}
	u, err := url.Parse(origins[0])
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, r.Host)
}

// Wrap checks each request before next gets it.
func (g *Guard) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.hostAllowed(r.Host) {
			http.Error(w, "This name does not belong to the radio. Open it by its address, "+
				"or start linht-web with -host <name>.", http.StatusForbidden)
			return
		}
		reads := r.Method == http.MethodGet || r.Method == http.MethodHead
		upgrade := r.Header.Get("Upgrade") != ""
		if (!reads || upgrade || r.Header.Get("Origin") != "") && !sameOrigin(r) {
			Fail(w, r, Errorf(http.StatusForbidden, "The request comes from another site"))
			return
		}

		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		// xterm.js sets styles; ws: is named because not every browser takes
		// 'self' for it
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data:; media-src 'self' blob:; connect-src 'self' ws://"+r.Host+" wss://"+r.Host+"; "+
			"frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		next.ServeHTTP(w, r)
	})
}
