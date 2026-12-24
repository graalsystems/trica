package auth

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ForwardedForHeader is the one forwarding header read, and only from a trusted proxy.
const ForwardedForHeader = "X-Forwarded-For"

type clientAddrKey struct{}

// ParseTrustedProxies reads the CIDR ranges of the reverse proxies whose forwarding header is
// believed (http.trusted_proxies).
func ParseTrustedProxies(cidrs []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range cidrs {
		p, err := netip.ParsePrefix(strings.TrimSpace(s))
		if err != nil {
			return nil, fmt.Errorf("%q is not a CIDR range such as 10.0.0.0/8 or 192.0.2.1/32", s)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// TrustProxies makes ClientAddr answer the client behind the trusted proxies. It must be
// mounted outside whatever calls ClientAddr. With no range it changes nothing.
func TrustProxies(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if len(trusted) == 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			addr := forwardedClient(peerHost(r), r.Header.Values(ForwardedForHeader), trusted)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientAddrKey{}, addr)))
		})
	}
}

// ClientAddr is the address of the caller, without a port: the one TrustProxies found, else
// the peer's.
func ClientAddr(r *http.Request) string {
	if a, ok := r.Context().Value(clientAddrKey{}).(string); ok {
		return a
	}
	return peerHost(r)
}

func peerHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// forwardedClient walks the X-Forwarded-For chain from its end, which the nearest proxy
// wrote, towards its start, which anyone can write. It stops at the first address that is not
// a trusted proxy: that one was reported by a proxy we believe, and nothing before it can be.
// A peer that is not trusted keeps its own address. An entry that is not an address ends the
// walk at the last address read.
func forwardedClient(peer string, headers []string, trusted []netip.Prefix) string {
	client, ok := parseHop(peer)
	if !ok || !isTrusted(client, trusted) {
		return peer
	}
	hops := strings.Split(strings.Join(headers, ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		hop, ok := parseHop(hops[i])
		if !ok {
			break
		}
		client = hop
		if !isTrusted(hop, trusted) {
			break
		}
	}
	return client.String()
}

// parseHop reads an address, with or without a port; a v4-mapped IPv6 address is its IPv4.
func parseHop(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	a, err := netip.ParseAddr(s)
	if err != nil {
		ap, err := netip.ParseAddrPort(s)
		if err != nil {
			return netip.Addr{}, false
		}
		a = ap.Addr()
	}
	return a.Unmap().WithZone(""), true
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
