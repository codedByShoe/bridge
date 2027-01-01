package middleware

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// RealIPConfig configures trusted-proxy client IP extraction.
type RealIPConfig struct {
	// TrustedProxies lists proxy CIDR blocks or single IP addresses allowed to
	// supply forwarding headers (for example, "10.0.0.0/8", "127.0.0.1", "::1").
	// Invalid entries panic at startup.
	TrustedProxies []string

	// TrustAllProxies trusts forwarding headers from any immediate peer.
	// Enable this only when the server is strictly unreachable except through
	// an edge proxy that overwrites forwarding headers.
	TrustAllProxies bool

	// Headers specifies the forwarding headers inspected in priority order.
	// Defaults to []string{"X-Forwarded-For", "X-Real-IP"}.
	Headers []string
}

// RealIP resolves the true client IP address when requests arrive through
// trusted reverse proxies, storing it in the request context and updating
// req.RemoteAddr. Untrusted direct peers cannot spoof forwarding headers.
func RealIP(cfg RealIPConfig) func(http.Handler) http.Handler {
	prefixes := parseTrustedPrefixes(cfg.TrustedProxies)
	headers := cfg.Headers
	if len(headers) == 0 {
		headers = []string{"X-Forwarded-For", "X-Real-IP"}
	} else {
		headers = slices.Clone(headers)
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			peerAddr, peerOK := parseAddrFromRemote(req.RemoteAddr)
			resolved := req.RemoteAddr
			if peerOK {
				resolved = peerAddr.String()
			}

			if peerOK && (cfg.TrustAllProxies || isTrustedAddr(peerAddr, prefixes)) {
				if forwarded, ok := extractForwardedIP(req, headers, cfg.TrustAllProxies, prefixes); ok {
					resolved = forwarded.String()
					req.RemoteAddr = resolved
				}
			}

			ctx := context.WithValue(req.Context(), clientIPContextKey{}, resolved)
			next.ServeHTTP(w, req.WithContext(ctx))
		})
	}
}

// ClientIPFromContext returns the client IP resolved by RealIP, or an empty
// string if RealIP middleware did not run.
func ClientIPFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	ip, _ := ctx.Value(clientIPContextKey{}).(string)
	return ip
}

type clientIPContextKey struct{}

func parseTrustedPrefixes(specs []string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(specs))
	for _, raw := range specs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				panic(fmt.Sprintf("middleware.RealIP: invalid TrustedProxies CIDR %q: %v", raw, err))
			}
			prefixes = append(prefixes, p.Masked())
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			panic(fmt.Sprintf("middleware.RealIP: invalid TrustedProxies IP %q: %v", raw, err))
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes
}

func isTrustedAddr(addr netip.Addr, prefixes []netip.Prefix) bool {
	unmapped := addr.Unmap()
	for _, p := range prefixes {
		if p.Contains(unmapped) {
			return true
		}
	}
	return false
}

func extractForwardedIP(
	req *http.Request,
	headers []string,
	trustAll bool,
	prefixes []netip.Prefix,
) (netip.Addr, bool) {
	for _, h := range headers {
		if strings.EqualFold(h, "X-Forwarded-For") {
			if addr, ok := resolveXForwardedFor(req.Header.Values(h), trustAll, prefixes); ok {
				return addr, true
			}
			continue
		}
		raw := strings.TrimSpace(req.Header.Get(h))
		if raw == "" {
			continue
		}
		if addr, ok := parseCleanAddr(raw); ok {
			return addr, true
		}
	}
	return netip.Addr{}, false
}

func resolveXForwardedFor(values []string, trustAll bool, prefixes []netip.Prefix) (netip.Addr, bool) {
	if len(values) == 0 {
		return netip.Addr{}, false
	}
	var hops []netip.Addr
	for _, line := range values {
		for part := range strings.SplitSeq(line, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			addr, ok := parseCleanAddr(part)
			if !ok {
				continue
			}
			hops = append(hops, addr)
		}
	}
	if len(hops) == 0 {
		return netip.Addr{}, false
	}

	if trustAll {
		return hops[0], true
	}

	// Walk right-to-left skipping trusted proxies; the first untrusted address
	// from the right is the connecting client that entered our trusted boundary.
	for _, candidate := range slices.Backward(hops) {
		if !isTrustedAddr(candidate, prefixes) {
			return candidate, true
		}
	}
	return hops[0], true
}

func parseAddrFromRemote(remoteAddr string) (netip.Addr, bool) {
	s := strings.TrimSpace(remoteAddr)
	if s == "" {
		return netip.Addr{}, false
	}
	if host, _, err := net.SplitHostPort(s); err == nil {
		s = host
	}
	return parseCleanAddr(s)
}

func parseCleanAddr(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.WithZone("").Unmap(), true
}

func resolveClientIP(req *http.Request) string {
	if ip := ClientIPFromContext(req.Context()); ip != "" {
		return ip
	}
	if addr, ok := parseAddrFromRemote(req.RemoteAddr); ok {
		return addr.String()
	}
	return req.RemoteAddr
}
