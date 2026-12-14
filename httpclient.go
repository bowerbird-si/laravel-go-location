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

// RedactURL removes userinfo, fragments, and known credential parameters from a URL's display form.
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
		case "key", "token", "api-key", "api_key", "license_key", "apikey", "secret", "password":
			query.Set(key, "REDACTED")
		}
	}
	u.User = nil
	u.Fragment, u.RawFragment = "", ""
	u.RawQuery = query.Encode()
	return u.String()
}

// SanitizeError produces a safe HTTP error. It retains a redacted URL and known
// error categories, discarding opaque wrapper and transport messages that may echo credentials.
func SanitizeError(err error) error {
	if err == nil {
		return nil
	}
	kind := httpErrorKind(err)
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr != nil {
		return &url.Error{Op: "request", URL: RedactURL(urlErr.URL), Err: kind}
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
	}
	if client.Transport == nil {
		timeout := cfg.ConnectTimeout
		if timeout <= 0 {
			timeout = 3 * time.Second
		}
		dial := safeDialer(min(timeout, cfg.Timeout), cfg.AllowPrivateTargets)
		client.Transport = &http.Transport{
			// net/http detaches the dial context from the request deadline
			// to share dials. This transport belongs to a single request.
			DialContext: func(_ context.Context, network, addr string) (net.Conn, error) {
				return dial(ctx, network, addr)
			},
			ForceAttemptHTTP2:  true,
			DisableKeepAlives:  true,
			DisableCompression: true,
		}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if client.Timeout <= 0 || client.Timeout > cfg.Timeout {
		client.Timeout = cfg.Timeout
	}
	return &client
}

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

func allowedTarget(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !carrierNAT.Contains(ip)
}

func safeDialer(timeout time.Duration, allowPrivate bool) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: timeout}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if allowPrivate {
			return dialer.DialContext(ctx, network, address)
		}
		return dialVerified(ctx, network, address, net.DefaultResolver.LookupIPAddr, dialer.DialContext)
	}
}

func dialVerified(
	ctx context.Context,
	network, address string,
	resolve func(context.Context, string) ([]net.IPAddr, error),
	dial func(context.Context, string, string) (net.Conn, error),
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
		if !ok || addr.Zone != "" || !allowedTarget(ip) {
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

func (cfg HTTPConfig) get(ctx context.Context, endpoint, driver, accept, user, password string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &Error{Kind: ErrUnsafeURL, Driver: driver, Op: "request"}
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if user != "" || password != "" {
		req.SetBasicAuth(user, password)
	}
	resp, err := cfg.client(ctx).Do(req)
	if err != nil {
		return nil, &Error{Kind: httpErrorKind(err), Driver: driver, Op: "request"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, &Error{Kind: errHTTP, Driver: driver, Op: "request", Message: "status " + strconv.Itoa(resp.StatusCode)}
	}
	return resp, nil
}

func (cfg HTTPConfig) getJSON(ctx context.Context, endpoint, driver, user, password string) ([]byte, error) {
	resp, err := cfg.get(ctx, endpoint, driver, "application/json", user, password)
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
