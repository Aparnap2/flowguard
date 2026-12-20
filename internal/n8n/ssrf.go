package n8n

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"
)

// ErrBlockedAddress indicates a destination in a network range that could be
// abused for SSRF (cloud metadata, link-local, multicast, etc.).
var ErrBlockedAddress = errors.New("n8n: destination address is blocked by SSRF policy")

// Self-hosted n8n commonly lives on loopback, private LAN or Docker bridge
// addresses, so those ranges are deliberately allowed. Blocked ranges are the
// ones that only serve infrastructure or metadata endpoints.
var blockedPrefixes = mustPrefixes(
	"0.0.0.0/8",         // "this network"
	"169.254.0.0/16",    // IPv4 link-local, cloud metadata (169.254.169.254)
	"224.0.0.0/4",       // IPv4 multicast
	"240.0.0.0/4",       // reserved / broadcast
	"100.64.0.0/10",     // CGNAT, including Alibaba metadata 100.100.100.200
	"::/128",            // unspecified
	"fe80::/10",         // IPv6 link-local
	"ff00::/8",          // IPv6 multicast
	"fd00:ec2::254/128", // AWS IPv6 instance metadata
)

func mustPrefixes(values ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(values))
	for _, raw := range values {
		out = append(out, netip.MustParsePrefix(raw))
	}
	return out
}

// AllowedIP reports whether an address is permitted as an n8n destination.
func AllowedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	if addr.IsLoopback() || addr.IsPrivate() {
		return true
	}
	return true
}

// SafeDialContext resolves the destination and refuses to connect to blocked
// addresses. Resolving before dialling avoids DNS names that resolve to
// metadata addresses.
func SafeDialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("n8n: split destination %q: %w", address, err)
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("n8n: resolve destination %q: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("n8n: destination %q resolved to no addresses", host)
	}
	var lastErr error
	for _, ip := range ips {
		if !AllowedIP(ip) {
			return nil, fmt.Errorf("%w: %s resolves to %s", ErrBlockedAddress, host, ip)
		}
	}
	dialer := &net.Dialer{Control: dialControl}
	for _, ip := range ips {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, fmt.Errorf("n8n: dial %q: %w", host, lastErr)
}

// dialControl re-checks the concrete address at connect time, closing the DNS
// rebinding window between resolution and dial.
func dialControl(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("n8n: split dial address %q: %w", address, err)
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("n8n: parse dial address %q: %w", host, err)
	}
	if !AllowedIP(addr) {
		return fmt.Errorf("%w: %s", ErrBlockedAddress, addr)
	}
	return nil
}
