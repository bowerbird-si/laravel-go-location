package location

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrivateAndSpecialTargets(t *testing.T) {
	// These addresses are inputs to the dial policy only. The test makes no connections.
	for _, raw := range []string{
		"0.1.2.3", "10.0.0.1", "100.64.0.1", "127.0.0.2", "169.254.169.254", "172.16.0.1",
		"192.0.0.1", "192.0.2.1", "192.31.196.1", "192.52.193.1", "192.88.99.1", "192.168.0.1", "192.175.48.1", "198.18.0.1", "198.51.100.1",
		"203.0.113.1", "224.0.0.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "64:ff9b::192.0.2.1", "64:ff9b:1::1", "100::1", "100:0:0:1::1",
		"2001::1", "2001:2::1", "2001:10::1", "2001:db8::1", "2002:c000:0201::1", "2620:4f:8000::1",
		"3fff::1", "5f00::1", "fc00::1", "fe80::1", "ff00::1",
	} {
		ip := netip.MustParseAddr(raw)
		if allowedTarget(ip) || (ip.Is4() && allowedTarget(netip.AddrFrom16(ip.As16()))) {
			t.Errorf("%s passed outbound dial policy", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "::ffff:8.8.8.8", "2606:4700::1111"} {
		if !allowedTarget(netip.MustParseAddr(raw)) {
			t.Errorf("globally reachable %s was blocked", raw)
		}
	}
}

func TestVerifiedDialRejectsMixedDNSBeforeDial(t *testing.T) {
	allowed := net.IPAddr{IP: net.ParseIP("8.8.8.8")}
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
	resolve = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("192.0.2.42")}}, nil
	}
	dial := func(_ context.Context, network, endpoint string) (net.Conn, error) {
		if endpoint != "192.0.2.42:443" || network != "tcp" {
			t.Fatalf("dial = %s %s", network, endpoint)
		}
		return nil, sentinel
	}
	allowFixture := func(ip netip.Addr) bool { return ip == netip.MustParseAddr("192.0.2.42") }
	if _, err := dialVerifiedWithPolicy(t.Context(), "tcp", "example.test:443", resolve, dial, allowFixture); !errors.Is(err, sentinel) {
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

	for _, tt := range []struct {
		name                      string
		connect, total, remaining time.Duration
	}{
		{"connect budget", time.Second, 2 * time.Second, 3 * time.Second},
		{"HTTP budget", 2 * time.Second, time.Second, 3 * time.Second},
		{"remaining request budget", 2 * time.Second, 3 * time.Second, time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requestDeadline := time.Now().Add(tt.remaining)
			ctx, cancel := context.WithDeadline(t.Context(), requestDeadline)
			defer cancel()
			cfg := HTTPConfig{ConnectTimeout: tt.connect, Timeout: tt.total}
			transport := cfg.client(ctx).Transport.(*http.Transport)
			connectBudget := min(tt.connect, tt.total)
			if transport.TLSHandshakeTimeout != connectBudget || transport.ResponseHeaderTimeout != tt.total {
				t.Fatalf("unexpected TLS/header timeouts: %v / %v", transport.TLSHandshakeTimeout, transport.ResponseHeaderTimeout)
			}
			before := time.Now()
			dial := boundDial(transport.TLSHandshakeTimeout, func(ctx context.Context, _, _ string) (net.Conn, error) {
				deadline, ok := ctx.Deadline()
				earliest := before.Add(connectBudget)
				latest := time.Now().Add(connectBudget)
				if requestDeadline.Before(earliest) {
					earliest = requestDeadline
				}
				if requestDeadline.Before(latest) {
					latest = requestDeadline
				}
				if !ok || deadline.Before(earliest) || deadline.After(latest) {
					t.Fatalf("effective dial deadline = %s, want range %s to %s", deadline, earliest, latest)
				}
				return nil, nil
			})
			_, _ = dial(ctx, "tcp", "example.test:443")
		})
	}

}

func TestMaxMindDownloadRedirectEnforcesDialPolicy(t *testing.T) {
	for _, target := range []string{"https://127.0.0.1/object", "https://192.0.2.1/object"} {
		t.Run(target, func(t *testing.T) {
			verified := (HTTPConfig{}).client(t.Context()).Transport
			calls := 0
			d := MaxMindDriver{Config: MaxMindConfig{
				LocalPath: filepath.Join(t.TempDir(), "local.mmdb"), DownloadURL: "https://download.example.test/start",
				HTTP: HTTPConfig{HTTPClient: &http.Client{Transport: testTransportFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if calls == 1 {
						return &http.Response{StatusCode: 302, Header: http.Header{"Location": {target}},
							Body: io.NopCloser(strings.NewReader(""))}, nil
					}
					return verified.RoundTrip(r)
				})}},
			}}
			if err := d.Update(t.Context()); !errors.Is(err, ErrSSRFBlocked) || calls != 2 {
				t.Fatalf("redirect dial policy: calls=%d, error=%v", calls, err)
			}
		})
	}
}

type testTransportFunc func(*http.Request) (*http.Response, error)

func (f testTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestShortClientTimeout(t *testing.T) {
	const budget = 250 * time.Millisecond
	supplied := &http.Client{Timeout: budget}
	client := (HTTPConfig{HTTPClient: supplied}).client(t.Context())
	transport := client.Transport.(*http.Transport)
	if transport.TLSHandshakeTimeout != budget || transport.ResponseHeaderTimeout != budget || supplied.Transport != nil {
		t.Fatal("client budget or original transport changed")
	}
}
