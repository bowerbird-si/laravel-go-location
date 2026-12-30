package location

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ValidateIP parses a literal IP address for PHP-style driver URL interpolation.
func ValidateIP(raw string) (netip.Addr, error) {
	if strings.ContainsFunc(raw, unicode.IsControl) {
		return netip.Addr{}, &Error{Kind: ErrInvalidIP, Op: "parse"}
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil || ip.Zone() != "" {
		return netip.Addr{}, &Error{Kind: ErrInvalidIP, Op: "parse"}
	}
	return ip, nil
}

// HTTPConfig configures PHP's location.http settings and HttpDriver::resolveHttpBy.
// Zero or negative timeouts and size limits use the defaults.
type HTTPConfig struct {
	Timeout          time.Duration
	ConnectTimeout   time.Duration
	MaxResponseBytes int64
	// HTTPClient supplies optional client settings or a trusted transport.
	// When Transport is set, its dial and proxy policy belongs to the caller.
	// The package still disables redirects and imposes request deadlines and size caps.
	HTTPClient          *http.Client
	AllowPrivateTargets bool
}

// ValidateBaseURL accepts absolute HTTP(S) endpoints such as https://example.test/api.
func ValidateBaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return nil, &Error{Kind: ErrUnsafeURL, Op: "parse endpoint"}
	}
	return u, nil
}

func validateEndpoint(raw string, requireHTTPS bool) (*url.URL, error) {
	u, err := ValidateBaseURL(raw)
	if err == nil && requireHTTPS && u.Scheme != "https" {
		return nil, &Error{Kind: ErrUnsafeURL, Op: "require HTTPS"}
	}
	return u, err
}

// RedactURL removes userinfo and fragments and redacts query values outside the public allowlist.
// It preserves the path. Use SanitizeError for logs that should contain only the URL origin.
func RedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.Hostname() == "" {
		return "REDACTED"
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "REDACTED"
	}
	for key := range query {
		switch strings.ToLower(key) {
		case "fields", "ip", "edition_id", "suffix":
		default:
			query.Set(key, "REDACTED")
		}
	}
	u.User = nil
	u.Fragment, u.RawFragment = "", ""
	u.RawQuery = query.Encode()
	return u.String()
}

// SanitizeError produces a safe HTTP error. It retains only the URL origin and known
// error categories, discarding opaque wrapper and transport messages that may echo credentials.
func SanitizeError(err error) error {
	if err == nil {
		return nil
	}
	kind := httpErrorKind(err)
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr != nil {
		origin := "REDACTED"
		if u, err := url.Parse(urlErr.URL); err == nil && u.Opaque == "" && u.Hostname() != "" &&
			(u.Scheme == "http" || u.Scheme == "https") {
			origin = u.Scheme + "://" + u.Host
		}
		return &url.Error{Op: "request", URL: origin, Err: kind}
	}
	return &Error{Kind: kind, Op: "request"}
}

var errHTTP = errors.New("HTTP request failed")

func httpErrorKind(err error) error {
	for _, kind := range []error{
		ErrDriverNotFound, ErrInvalidConfig, ErrInvalidIP, ErrNotFound, ErrTimeout,
		ErrResponseTooLarge, ErrUntrustedProxy, ErrUnsafeURL, ErrArchiveInvalid,
		ErrDatabaseInvalid, ErrSSRFBlocked, context.Canceled,
	} {
		if errors.Is(err, kind) {
			return kind
		}
	}
	var timeout interface{ Timeout() bool }
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return ErrTimeout
	}
	return errHTTP
}

func (cfg HTTPConfig) client(ctx context.Context) *http.Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	var client http.Client
	if cfg.HTTPClient != nil {
		client = *cfg.HTTPClient
		if client.Timeout > 0 {
			cfg.Timeout = min(cfg.Timeout, client.Timeout)
		}
	}
	if client.Transport == nil {
		timeout := cfg.ConnectTimeout
		if timeout <= 0 {
			timeout = 3 * time.Second
		}
		timeout = min(timeout, cfg.Timeout)
		dial := safeDialer(timeout, cfg.AllowPrivateTargets)
		client.Transport = &http.Transport{
			// net/http detaches the dial context from the request deadline
			// to share dials. This transport belongs to a single request.
			DialContext: func(_ context.Context, network, addr string) (net.Conn, error) {
				conn, err := dial(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
				return &requestConn{Conn: conn, stop: stop}, nil
			},
			TLSHandshakeTimeout:   timeout,
			ResponseHeaderTimeout: cfg.Timeout,
			ForceAttemptHTTP2:     true,
			DisableKeepAlives:     true,
			DisableCompression:    true,
		}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if client.Timeout <= 0 || client.Timeout > cfg.Timeout {
		client.Timeout = cfg.Timeout
	}
	return &client
}

// requestConn unregisters the cancellation callback when the transport closes the socket.
type requestConn struct {
	net.Conn
	stop func() bool
}

func (c *requestConn) Close() error {
	c.stop()
	return c.Conn.Close()
}

var specialPurposeTargets = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("100:0:0:1::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2620:4f:8000::/48"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}

func allowedTarget(ip netip.Addr) bool {
	// Apply the IPv4 policy to addresses in the IPv4-mapped IPv6 prefix.
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() {
		return false
	}
	for _, prefix := range specialPurposeTargets {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

type dialContextFunc func(context.Context, string, string) (net.Conn, error)

func safeDialer(timeout time.Duration, allowPrivate bool) dialContextFunc {
	dialer := &net.Dialer{}
	if allowPrivate {
		return boundDial(timeout, dialer.DialContext)
	}
	return boundDial(timeout, func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialVerified(ctx, network, address, net.DefaultResolver.LookupIPAddr, dialer.DialContext)
	})
}

func boundDial(timeout time.Duration, dial dialContextFunc) dialContextFunc {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return dial(ctx, network, address)
	}
}

func dialVerified(
	ctx context.Context,
	network, address string,
	resolve func(context.Context, string) ([]net.IPAddr, error),
	dial dialContextFunc,
) (net.Conn, error) {
	return dialVerifiedWithPolicy(ctx, network, address, resolve, dial, allowedTarget)
}

func dialVerifiedWithPolicy(
	ctx context.Context,
	network, address string,
	resolve func(context.Context, string) ([]net.IPAddr, error),
	dial dialContextFunc,
	allow func(netip.Addr) bool,
) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addrs, err := resolve(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, addr := range addrs {
		ip, ok := netip.AddrFromSlice(addr.IP)
		if !ok || addr.Zone != "" || !allow(ip.Unmap()) {
			return nil, ErrSSRFBlocked
		}
	}
	if len(addrs) == 0 {
		return nil, errHTTP
	}
	for _, addr := range addrs {
		var conn net.Conn
		conn, err = dial(ctx, network, net.JoinHostPort(addr.IP.String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}

func (cfg HTTPConfig) request(ctx context.Context, endpoint, driver, accept string, credentials *url.Userinfo) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &Error{Kind: ErrUnsafeURL, Driver: driver, Op: "request"}
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if credentials != nil {
		if req.URL.Scheme != "https" {
			return nil, &Error{Kind: ErrUnsafeURL, Driver: driver, Op: "require HTTPS"}
		}
		password, _ := credentials.Password()
		req.SetBasicAuth(credentials.Username(), password)
	}
	resp, err := cfg.client(ctx).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, &Error{Kind: httpErrorKind(err), Driver: driver, Op: "request"}
	}
	return resp, nil
}

func (cfg HTTPConfig) get(ctx context.Context, endpoint, driver, accept string, credentials *url.Userinfo) (*http.Response, error) {
	resp, err := cfg.request(ctx, endpoint, driver, accept, credentials)
	if err != nil {
		return nil, err
	}
	return checkHTTPStatus(resp, driver)
}

func checkHTTPStatus(resp *http.Response, driver string) (*http.Response, error) {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, &Error{Kind: errHTTP, Driver: driver, Op: "request", Message: "status " + strconv.Itoa(resp.StatusCode)}
	}
	return resp, nil
}

func (cfg HTTPConfig) getJSON(ctx context.Context, endpoint, driver string, credentials *url.Userinfo) ([]byte, error) {
	resp, err := cfg.get(ctx, endpoint, driver, "application/json", credentials)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	limit := cfg.MaxResponseBytes
	if limit <= 0 {
		limit = 1 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limitPlusOne(limit)))
	if err != nil {
		return nil, &Error{Kind: httpErrorKind(err), Driver: driver, Op: "read response"}
	}
	if int64(len(body)) > limit {
		return nil, &Error{Kind: ErrResponseTooLarge, Driver: driver, Op: "read response"}
	}
	return body, nil
}

func limitPlusOne(limit int64) int64 {
	if limit == math.MaxInt64 {
		return limit
	}
	return limit + 1
}
