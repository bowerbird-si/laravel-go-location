package laravellocation

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
	"go.laravel.com/config"
)

// Config mirrors PHP's config/location.php. New loads environment settings
// before applying configuration callbacks.
type Config struct {
	// Driver selects PHP's location.driver (LOCATION_DRIVER).
	Driver string
	// Fallbacks selects PHP's location.fallbacks in lookup order
	// (LOCATION_FALLBACKS, comma-separated or "none").
	Fallbacks []string
	// HTTPTimeout is PHP's location.http.timeout (LOCATION_HTTP_TIMEOUT).
	HTTPTimeout time.Duration
	// HTTPConnectTimeout is PHP's location.http.connect_timeout (LOCATION_HTTP_CONNECT_TIMEOUT).
	HTTPConnectTimeout time.Duration
	// HTTPMaxResponseBytes adds a size limit to PHP's location.http settings
	// (LOCATION_HTTP_MAX_RESPONSE_BYTES).
	HTTPMaxResponseBytes int64
	// TotalTimeout is PHP's location.total_timeout (LOCATION_TOTAL_TIMEOUT).
	// Nil leaves the individual timeouts in effect. Zero skips the lookup.
	TotalTimeout *time.Duration
	// TestingEnabled is PHP's location.testing.enabled (LOCATION_TESTING).
	// It defaults to false.
	TestingEnabled bool
	// TestingIP is PHP's location.testing.ip (LOCATION_TESTING_IP).
	TestingIP string
	// CloudflareTrustedProxies restricts PHP's Cloudflare driver to these
	// direct peers (LOCATION_CLOUDFLARE_TRUSTED_PROXIES). An empty list
	// trusts no peers. Use IPs, CIDRs or "*" to trust every peer.
	CloudflareTrustedProxies []string

	// IpApiToken is PHP's location.ip_api.token (IP_API_TOKEN).
	IpApiToken string `json:"-"`
	// IpInfoToken is PHP's location.ipinfo.token (IPINFO_TOKEN).
	IpInfoToken string `json:"-"`
	// IpDataToken is PHP's location.ipdata.token (IPDATA_TOKEN).
	IpDataToken string `json:"-"`
	// Ip2LocationIOToken is PHP's location.ip2locationio.token (IP2LOCATIONIO_TOKEN).
	Ip2LocationIOToken string `json:"-"`
	// KloudendToken is PHP's location.kloudend.token (KLOUDEND_TOKEN).
	KloudendToken string `json:"-"`
	// MaxMind holds PHP's location.maxmind settings.
	MaxMind MaxMindConfig

	// HTTPClient supplies PHP's HttpDriver::resolveHttpBy transport override.
	HTTPClient *http.Client
	// AllowPrivateTargets permits private endpoints for PHP's HTTP drivers
	// when using the default transport.
	AllowPrivateTargets bool
	// Resolver replaces PHP's LocationManager, for example with a
	// [locationtest.Fake] in APP_ENV=testing.
	Resolver Resolver
	// Drivers adds or replaces named drivers for PHP's location.driver and
	// location.fallbacks settings.
	Drivers map[string]location.Driver
}

// MaxMindConfig mirrors PHP's location.maxmind web, local and storage settings.
type MaxMindConfig struct {
	// LicenseKey is PHP's location.maxmind.license_key (MAXMIND_LICENSE_KEY).
	LicenseKey string `json:"-"`
	// WebEnabled is PHP's location.maxmind.web.enabled (MAXMIND_WEB_ENABLED).
	WebEnabled bool
	// WebUserID is PHP's location.maxmind.web.user_id (MAXMIND_WEB_USER_ID).
	WebUserID string `json:"-"`
	// Locales is PHP's location.maxmind.web.locales (MAXMIND_WEB_LOCALES).
	Locales []string
	// WebHost is PHP's location.maxmind.web.options.host (MAXMIND_WEB_HOST).
	WebHost string
	// WebBaseURL overrides the endpoint from PHP's location.maxmind.web.options.host.
	WebBaseURL string
	// LocalType is PHP's location.maxmind.local.type (MAXMIND_LOCAL_TYPE).
	LocalType string
	// LocalPath is PHP's location.maxmind.local.path (MAXMIND_LOCAL_PATH).
	LocalPath string
	// DownloadURL is PHP's location.maxmind.local.url (MAXMIND_LOCAL_URL).
	// Use {key} for the URL-escaped license key. The default comes from MaxMindDriver.
	DownloadURL string
	// StorageDisk is PHP's location.maxmind.storage.disk (MAXMIND_STORAGE_DISK).
	StorageDisk string
	// StoragePath is PHP's location.maxmind.storage.path (MAXMIND_STORAGE_PATH).
	StoragePath string
	// StorageTTL is PHP's location.maxmind.storage.ttl (MAXMIND_STORAGE_TTL).
	StorageTTL time.Duration
	// MaxArchiveBytes bounds downloads from PHP's location.maxmind.local.url.
	MaxArchiveBytes int64
	// MaxDatabaseBytes bounds the extracted PHP MaxMind database size.
	MaxDatabaseBytes int64
}

// DefaultConfig returns the defaults for PHP's config/location.php on Go.
// Registration resolves the default database path relative to the app base path.
func DefaultConfig() Config {
	return Config{
		Driver:               "ip_api",
		Fallbacks:            []string{"ip2locationio", "ip_info", "geo_plugin", "maxmind"},
		HTTPTimeout:          3 * time.Second,
		HTTPConnectTimeout:   3 * time.Second,
		HTTPMaxResponseBytes: 1 << 20,
		MaxMind: MaxMindConfig{
			Locales:          []string{"en"},
			WebHost:          "geoip.maxmind.com",
			LocalType:        "city",
			LocalPath:        filepath.Join("database", "maxmind", "GeoLite2-City.mmdb"),
			StoragePath:      "maxmind/GeoLite2-City.mmdb",
			StorageTTL:       time.Hour,
			MaxArchiveBytes:  256 << 20,
			MaxDatabaseBytes: 512 << 20,
		},
	}
}

// Validate checks the settings for PHP's LocationServiceProvider.
func (c Config) Validate() error {
	_, err := c.managerOptions()
	return err
}

func (c Config) validateSettings() error {
	if c.HTTPTimeout <= 0 || c.HTTPConnectTimeout <= 0 || c.HTTPMaxResponseBytes <= 0 {
		return invalidConfig("HTTP timeouts and response size must be positive")
	}
	if c.TotalTimeout != nil && *c.TotalTimeout < 0 {
		return invalidConfig("total timeout must be non-negative")
	}
	if c.TestingEnabled {
		if _, err := location.ValidateIP(c.TestingIP); err != nil {
			return fmt.Errorf("testing IP: %w", err)
		}
	}
	return c.MaxMind.validate()
}

func (c MaxMindConfig) validate() error {
	switch c.LocalType {
	case "city", "country":
	default:
		return invalidConfig("MaxMind local type must be city or country")
	}
	if c.LocalPath == "" {
		return invalidConfig("MaxMind local path is required")
	}
	if c.StorageTTL <= 0 || c.MaxArchiveBytes <= 0 || c.MaxDatabaseBytes <= 0 {
		return invalidConfig("MaxMind storage TTL and size limits must be positive")
	}
	if c.WebBaseURL != "" {
		if _, err := location.ValidateBaseURL(c.WebBaseURL); err != nil {
			return fmt.Errorf("MaxMind web base URL: %w", err)
		}
	} else {
		if strings.ContainsAny(c.WebHost, "/?#@") {
			return invalidConfig("MaxMind web host must be a hostname with an optional port")
		}
		if _, err := location.ValidateBaseURL("https://" + c.WebHost); err != nil {
			return fmt.Errorf("MaxMind web host: %w", err)
		}
	}
	if c.DownloadURL != "" {
		if _, err := location.ValidateBaseURL(c.DownloadURL); err != nil {
			return fmt.Errorf("MaxMind download URL: %w", err)
		}
	}
	return nil
}

func invalidConfig(message string) error {
	return &location.Error{Kind: location.ErrInvalidConfig, Op: "configure", Message: message}
}

func (c Config) clone() Config {
	c.Fallbacks = slices.Clone(c.Fallbacks)
	c.CloudflareTrustedProxies = slices.Clone(c.CloudflareTrustedProxies)
	c.MaxMind.Locales = slices.Clone(c.MaxMind.Locales)
	c.Drivers = maps.Clone(c.Drivers)
	if c.TotalTimeout != nil {
		total := *c.TotalTimeout
		c.TotalTimeout = &total
	}
	if c.HTTPClient != nil {
		client := *c.HTTPClient
		c.HTTPClient = &client
	}
	return c
}

// String describes the PHP location settings without credentials.
func (c Config) String() string {
	return fmt.Sprintf("laravellocation.Config{Driver:%q, HTTPTimeout:%s, HTTPConnectTimeout:%s, TestingEnabled:%t}",
		c.Driver, c.HTTPTimeout, c.HTTPConnectTimeout, c.TestingEnabled)
}

// GoString describes the PHP location settings without credentials.
func (c Config) GoString() string { return c.String() }

// LogValue describes the PHP location settings for slog without credentials.
func (c Config) LogValue() slog.Value { return slog.StringValue(c.String()) }

// MarshalJSON encodes a credential-free description of the PHP location settings.
func (c Config) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

// String describes PHP's MaxMind configuration without credentials.
func (MaxMindConfig) String() string { return "laravellocation.MaxMindConfig" }

// GoString describes PHP's MaxMind configuration without credentials.
func (c MaxMindConfig) GoString() string { return c.String() }

// LogValue describes PHP's MaxMind configuration for slog without credentials.
func (c MaxMindConfig) LogValue() slog.Value { return slog.StringValue(c.String()) }

// MarshalJSON encodes a credential-free description of the PHP location settings.
func (c MaxMindConfig) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

func (c *Config) readFrom(env *config.Env) {
	c.Driver = env.String("LOCATION_DRIVER", c.Driver)
	if raw, ok := env.Lookup("LOCATION_FALLBACKS"); ok {
		c.Fallbacks = nil
		if !strings.EqualFold(raw, "none") {
			c.Fallbacks = env.List("LOCATION_FALLBACKS")
		}
	}
	c.HTTPTimeout = env.Value("LOCATION_HTTP_TIMEOUT", c.HTTPTimeout, parsePositiveDuration)
	c.HTTPConnectTimeout = env.Value("LOCATION_HTTP_CONNECT_TIMEOUT", c.HTTPConnectTimeout, parsePositiveDuration)
	c.HTTPMaxResponseBytes = env.Value("LOCATION_HTTP_MAX_RESPONSE_BYTES", c.HTTPMaxResponseBytes, parsePositiveInt64)
	c.TotalTimeout = env.Value("LOCATION_TOTAL_TIMEOUT", c.TotalTimeout, func(raw string) (*time.Duration, error) {
		d, err := parseDuration(raw)
		return &d, err
	})
	c.TestingEnabled = env.Bool("LOCATION_TESTING", c.TestingEnabled)
	c.TestingIP = env.String("LOCATION_TESTING_IP", c.TestingIP)
	c.CloudflareTrustedProxies = env.List("LOCATION_CLOUDFLARE_TRUSTED_PROXIES")
	c.IpApiToken = env.String("IP_API_TOKEN", c.IpApiToken)
	c.IpInfoToken = env.String("IPINFO_TOKEN", c.IpInfoToken)
	c.IpDataToken = env.String("IPDATA_TOKEN", c.IpDataToken)
	c.Ip2LocationIOToken = env.String("IP2LOCATIONIO_TOKEN", c.Ip2LocationIOToken)
	c.KloudendToken = env.String("KLOUDEND_TOKEN", c.KloudendToken)

	m := &c.MaxMind
	m.LicenseKey = env.String("MAXMIND_LICENSE_KEY", m.LicenseKey)
	m.WebEnabled = env.Bool("MAXMIND_WEB_ENABLED", m.WebEnabled)
	m.WebUserID = env.String("MAXMIND_WEB_USER_ID", m.WebUserID)
	if _, ok := env.Lookup("MAXMIND_WEB_LOCALES"); ok {
		m.Locales = env.List("MAXMIND_WEB_LOCALES")
	}
	m.WebHost = env.String("MAXMIND_WEB_HOST", m.WebHost)
	m.LocalType = env.String("MAXMIND_LOCAL_TYPE", m.LocalType)
	m.LocalPath = env.String("MAXMIND_LOCAL_PATH", m.LocalPath)
	m.DownloadURL = env.String("MAXMIND_LOCAL_URL", m.DownloadURL)
	m.StorageDisk = env.String("MAXMIND_STORAGE_DISK", m.StorageDisk)
	m.StoragePath = env.String("MAXMIND_STORAGE_PATH", m.StoragePath)
	m.StorageTTL = env.Value("MAXMIND_STORAGE_TTL", m.StorageTTL, parsePositiveDuration)
}

func parsePositiveInt64(raw string) (int64, error) {
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("isn't a positive byte count")
	}
	return n, nil
}

func parseDuration(raw string) (time.Duration, error) {
	if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if seconds >= 0 && seconds <= math.MaxInt64/int64(time.Second) {
			return time.Duration(seconds) * time.Second, nil
		}
	} else if d, err := time.ParseDuration(raw); err == nil && d >= 0 {
		return d, nil
	}
	return 0, fmt.Errorf("isn't a non-negative number of seconds or Go duration")
}

func parsePositiveDuration(raw string) (time.Duration, error) {
	d, err := parseDuration(raw)
	if err != nil || d == 0 {
		return 0, fmt.Errorf("isn't a positive number of seconds or Go duration")
	}
	return d, nil
}
