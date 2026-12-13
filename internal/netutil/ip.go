// Package netutil provides trusted-proxy IP resolution, HTTPS detection,
// and WebSocket/CORS origin validation helpers.
package netutil

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// IPResolver safely extracts client IP addresses and forwarded protocol info,
// trusting X-Forwarded-* / X-Real-IP headers only when the direct peer belongs
// to the configured trusted proxy CIDRs or IPs.
type IPResolver struct {
	nets []*net.IPNet
}

// NewIPResolver constructs an IPResolver from a list of IPv4/IPv6 addresses or CIDRs.
func NewIPResolver(trusted []string) *IPResolver {
	var nets []*net.IPNet
	for _, entry := range trusted {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if _, cidr, err := net.ParseCIDR(entry); err == nil {
			nets = append(nets, cidr)
			continue
		}
		if ip := net.ParseIP(entry); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return &IPResolver{nets: nets}
}

// IsTrusted reports whether remoteAddr (host:port or host) belongs to a trusted proxy.
func (r *IPResolver) IsTrusted(remoteAddr string) bool {
	if r == nil || len(r.nets) == 0 {
		return false
	}
	ip := parseAddrIP(remoteAddr)
	if ip == nil {
		return false
	}
	return r.containsIP(ip)
}

func (r *IPResolver) containsIP(ip net.IP) bool {
	for _, n := range r.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP returns the client IP address for rate limiting and audit logging.
func (r *IPResolver) ClientIP(req *http.Request) string {
	direct := extractHost(req.RemoteAddr)
	if !r.IsTrusted(req.RemoteAddr) {
		return direct
	}

	if xff := req.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			candidate := strings.TrimSpace(parts[i])
			ip := net.ParseIP(candidate)
			if ip == nil {
				continue
			}
			// Walk right-to-left past any trusted proxies to reach the first untrusted hop.
			if !r.containsIP(ip) {
				return ip.String()
			}
		}
		// All hops were trusted; fall back to the leftmost valid IP.
		for _, p := range parts {
			if ip := net.ParseIP(strings.TrimSpace(p)); ip != nil {
				return ip.String()
			}
		}
	}

	if xri := strings.TrimSpace(req.Header.Get("X-Real-IP")); xri != "" {
		if ip := net.ParseIP(xri); ip != nil {
			return ip.String()
		}
	}

	return direct
}

// IsHTTPS returns true when the request arrived over TLS directly or through
// a trusted TLS-terminating reverse proxy.
func (r *IPResolver) IsHTTPS(req *http.Request) bool {
	if req.TLS != nil {
		return true
	}
	if r.IsTrusted(req.RemoteAddr) {
		proto := strings.TrimSpace(strings.Split(req.Header.Get("X-Forwarded-Proto"), ",")[0])
		if strings.EqualFold(proto, "https") {
			return true
		}
	}
	return false
}

// IsOriginAllowed validates a browser Origin header against the request's Host
// (same-origin) and any explicitly configured allowed origins.
// Requests without an Origin header (e.g. CLI / server-to-server) are allowed.
func IsOriginAllowed(req *http.Request, allowed []string) bool {
	origin := strings.TrimSpace(req.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, req.Host) {
		return true
	}
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a == "*" || strings.EqualFold(a, origin) {
			return true
		}
	}
	return false
}

func extractHost(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

func parseAddrIP(remoteAddr string) net.IP {
	return net.ParseIP(extractHost(remoteAddr))
}
