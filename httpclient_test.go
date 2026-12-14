package location

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func TestPrivateAndSpecialTargets(t *testing.T) {
	// These addresses are inputs to the dial policy only. The test makes no connections.
	for label, raw := range map[string][4]byte{
		"private A": {10, 0, 0, 1}, "private B": {172, 16, 0, 1}, "private C": {192, 168, 0, 1},
		"metadata": {169, 254, 169, 254}, "CGNAT": {100, 64, 0, 1},
		"loopback": {127, 0, 0, 2}, "unspecified": {}, "multicast": {224, 0, 0, 1},
	} {
		ip := netip.AddrFrom4(raw)
		if allowedTarget(ip) || allowedTarget(netip.AddrFrom16(ip.As16())) {
			t.Errorf("%s passed outbound dial policy", label)
		}
	}
	for label, first := range map[string][2]byte{
		"ULA": {0xfc, 0x00}, "link-local": {0xfe, 0x80}, "IPv6 multicast": {0xff, 0x02},
	} {
		ip := netip.AddrFrom16([16]byte{first[0], first[1], 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1})
		if allowedTarget(ip) {
			t.Errorf("%s passed outbound dial policy", label)
		}
	}
}

func TestVerifiedDialRejectsMixedDNSBeforeDial(t *testing.T) {
	allowed := net.IPAddr{IP: net.ParseIP("192.0.2.42")}
	blocked := net.IPAddr{IP: net.IPv4(169, 254, 169, 254)}
	neverDial := func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("attempted to dial an unsafe DNS answer set")
		return nil, nil
	}
	resolve := func(_ context.Context, host string) ([]net.IPAddr, error) {
		if host != "example.test" {
			t.Fatalf("resolved host = %q", host)
		}
		return []net.IPAddr{allowed, blocked}, nil
	}
	if _, err := dialVerified(t.Context(), "tcp", "example.test:443", resolve, neverDial); !errors.Is(err, ErrSSRFBlocked) {
		t.Fatalf("mixed DNS result: %v", err)
	}

	sentinel := errors.New("dummy dial result")
	resolve = func(context.Context, string) ([]net.IPAddr, error) { return []net.IPAddr{allowed}, nil }
	dial := func(_ context.Context, network, endpoint string) (net.Conn, error) {
		if endpoint != "192.0.2.42:443" || network != "tcp" {
			t.Fatalf("dial = %s %s", network, endpoint)
		}
		return nil, sentinel
	}
	if _, err := dialVerified(t.Context(), "tcp", "example.test:443", resolve, dial); !errors.Is(err, sentinel) {
		t.Fatalf("verified dial result: %v", err)
	}
}

func TestConnectBudget(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cfg := HTTPConfig{ConnectTimeout: time.Hour}
	client := cfg.client(ctx)
	cancel()
	transport := client.Transport.(*http.Transport)
	// Use a detached context like net/http supplies to the transport's dial hook.
	// An expired request must still cancel the dial before attempting a connection.
	_, err := transport.DialContext(context.WithoutCancel(ctx), "tcp", "192.0.2.42:443")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("dial ignored request cancellation: %v", err)
	}
}
