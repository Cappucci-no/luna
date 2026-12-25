package rest

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Proxies describes the peers whose forwarding headers Luna trusts.
// A zero Proxies trusts no peer.
type Proxies struct {
	all      bool
	networks []netip.Prefix
}

// ParseProxies parses trusted proxy IP addresses and CIDR prefixes.
// Blank entries are ignored, and "*" trusts every peer.
//
//	proxies, err := rest.ParseProxies("10.0.0.0/8", "192.168.1.10")
func ParseProxies(proxies ...string) (Proxies, error) {
	var parsed Proxies

	for _, raw := range proxies {
		value := strings.TrimSpace(raw)
		if value == "" {
			continue
		}
		if value == "*" {
			parsed.all = true
			continue
		}

		if strings.Contains(value, "/") {
			prefix, err := netip.ParsePrefix(value)
			if err != nil {
				return Proxies{}, fmt.Errorf("rest: invalid trusted proxy %q: %w", raw, err)
			}
			parsed.networks = append(parsed.networks, prefix.Masked())
			continue
		}

		address, err := netip.ParseAddr(value)
		if err != nil {
			return Proxies{}, fmt.Errorf("rest: invalid trusted proxy %q: %w", raw, err)
		}
		address = address.Unmap()
		parsed.networks = append(parsed.networks, netip.PrefixFrom(address, address.BitLen()))
	}

	return parsed, nil
}

// contains reports whether address belongs to a trusted proxy network.
func (p Proxies) contains(address netip.Addr) bool {
	if !address.IsValid() {
		return false
	}
	address = address.Unmap()
	if p.all {
		return true
	}

	for _, prefix := range p.networks {
		if prefix.Contains(address) {
			return true
		}
	}

	return false
}

// clientIP returns the first untrusted X-Forwarded-For address walking right
// to left, falling back to the leftmost forwarded or peer address.
func (p Proxies) clientIP(r *http.Request) string {
	remote, host := peerAddress(r.RemoteAddr)
	if !remote.IsValid() || !p.contains(remote) {
		return host
	}

	forwarded := r.Header.Values("X-Forwarded-For")
	leftmost := host
	for i := len(forwarded) - 1; i >= 0; i-- {
		values := strings.Split(forwarded[i], ",")
		for j := len(values) - 1; j >= 0; j-- {
			address, ok := forwardedAddress(values[j])
			if !ok {
				continue
			}
			if !p.contains(address) {
				return address.String()
			}
			leftmost = address.String()
		}
	}

	return leftmost
}

// peerAddress splits a remote address into its parsed IP and original host text.
func peerAddress(remoteAddr string) (netip.Addr, string) {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}

	address, _ := netip.ParseAddr(host)

	return address.Unmap(), host
}

// forwardedAddress parses an IP or host:port entry from a forwarding header.
func forwardedAddress(value string) (netip.Addr, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return netip.Addr{}, false
	}

	if address, err := netip.ParseAddr(value); err == nil {
		return address.Unmap(), true
	}

	if host, _, err := net.SplitHostPort(value); err == nil {
		if address, parseErr := netip.ParseAddr(host); parseErr == nil {
			return address.Unmap(), true
		}
	}

	return netip.Addr{}, false
}
