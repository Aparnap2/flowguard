package n8n

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

func TestAllowedIP(t *testing.T) {
	t.Parallel()
	allowed := []string{
		"127.0.0.1",    // loopback: local self-hosted n8n
		"::1",          // IPv6 loopback
		"10.0.0.5",     // private LAN / Docker network
		"172.18.0.4",   // Docker bridge
		"192.168.1.10", // private LAN
		"fd12:3456::1", // private IPv6
		"203.0.113.10", // public documentation range
	}
	for _, raw := range allowed {
		if !AllowedIP(netip.MustParseAddr(raw)) {
			t.Errorf("AllowedIP(%s) = false, want true", raw)
		}
	}
	blocked := []string{
		"169.254.169.254", // cloud metadata
		"169.254.0.1",     // link-local
		"100.100.100.200", // Alibaba metadata (CGNAT)
		"224.0.0.1",       // multicast
		"255.255.255.255", // broadcast
		"0.0.0.0",         // unspecified
		"fe80::1",         // IPv6 link-local
		"ff02::1",         // IPv6 multicast
		"::",
		"fd00:ec2::254", // AWS IPv6 metadata
		"::ffff:169.254.169.254",
		"::ffff:100.100.100.200",
	}
	for _, raw := range blocked {
		if AllowedIP(netip.MustParseAddr(raw)) {
			t.Errorf("AllowedIP(%s) = true, want false", raw)
		}
	}
	if AllowedIP(netip.Addr{}) {
		t.Error("invalid addr should not be allowed")
	}
}

func TestSafeDialContextBlocksMetadata(t *testing.T) {
	t.Parallel()
	_, err := SafeDialContext(context.Background(), "tcp", "169.254.169.254:80")
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("error = %v, want ErrBlockedAddress", err)
	}
}

func TestSafeDialContextRejectsUnresolvableHost(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := SafeDialContext(ctx, "tcp", "127.0.0.1:80"); err == nil {
		t.Fatal("expected error for cancelled context")
	}
}
