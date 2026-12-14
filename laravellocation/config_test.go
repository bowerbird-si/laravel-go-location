package laravellocation_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
	"github.com/bowerbird-si/laravel-go-location/laravellocation"
	"github.com/bowerbird-si/laravel-go-location/locationtest"
	laravel "go.laravel.com"
)

func TestConfigDefaults(t *testing.T) {
	pkg := laravellocation.New()
	for _, name := range []string{"first app", "second app"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			app := openApp(t, appOptions(t, nil, pkg))
			ctx := app.Context(t.Context())
			cfg := laravellocation.ConfigFrom(ctx)
			want := laravellocation.DefaultConfig()
			want.MaxMind.LocalPath = filepath.Join(app.Config().App.BasePath, "database", "maxmind", "GeoLite2-City.mmdb")
			if !reflect.DeepEqual(cfg, want) ||
				cfg.TestingEnabled || cfg.TestingIP != "" || cfg.TotalTimeout != nil || len(cfg.CloudflareTrustedProxies) != 0 ||
				cfg.HTTPTimeout != 3*time.Second || cfg.HTTPConnectTimeout != 3*time.Second || cfg.HTTPMaxResponseBytes != 1<<20 {
				t.Fatalf("defaults: %+v", cfg)
			}
			drivers := laravellocation.Drivers(ctx)
			got := make([]string, len(drivers))
			for i, driver := range drivers {
				got[i] = driver.Name()
			}
			if !slices.Equal(got, []string{"ip_api", "ip2locationio", "ip_info", "geo_plugin", "maxmind"}) {
				t.Fatalf("driver order: %v", got)
			}
			cfg.Fallbacks[0] = "changed"
			cfg.MaxMind.Locales[0] = "changed"
			after := laravellocation.ConfigFrom(ctx)
			if after.Fallbacks[0] != "ip2locationio" || after.MaxMind.Locales[0] != "en" {
				t.Fatal("ConfigFrom exposed the application's configuration slices")
			}
		})
	}
}

func TestConfigEnvironment(t *testing.T) {
	app := openApp(t, appOptions(t, map[string]string{
		"LOCATION_DRIVER": "ip_api_pro", "LOCATION_FALLBACKS": "ip_info_lite, ip_data, ip2locationio, kloudend, maxmind",
		"LOCATION_HTTP_TIMEOUT": "5", "LOCATION_HTTP_CONNECT_TIMEOUT": "250ms", "LOCATION_HTTP_MAX_RESPONSE_BYTES": "4096",
		"LOCATION_TOTAL_TIMEOUT": "2s", "LOCATION_TESTING": "yes", "LOCATION_TESTING_IP": "2001:db8::f",
		"LOCATION_CLOUDFLARE_TRUSTED_PROXIES": "192.0.2.0/24, 2001:db8::1",
		"IP_API_TOKEN":                        "api-example", "IPINFO_TOKEN": "info-example", "IPDATA_TOKEN": "data-example",
		"IP2LOCATIONIO_TOKEN": "ip2-example", "KLOUDEND_TOKEN": "kloudend-example",
		"MAXMIND_LICENSE_KEY": "license-example", "MAXMIND_WEB_ENABLED": "true", "MAXMIND_WEB_USER_ID": "123",
		"MAXMIND_WEB_LOCALES": "de, fr", "MAXMIND_WEB_HOST": "geoip.example.test",
		"MAXMIND_LOCAL_TYPE": "country", "MAXMIND_LOCAL_PATH": "/example/cache.mmdb",
		"MAXMIND_LOCAL_URL":    "https://geoip.example.test/archive?key={key}",
		"MAXMIND_STORAGE_DISK": "local", "MAXMIND_STORAGE_PATH": "example.mmdb", "MAXMIND_STORAGE_TTL": "15",
	}, laravellocation.New(func(cfg *laravellocation.Config) {
		cfg.HTTPMaxResponseBytes *= 2
	})))
	ctx := app.Context(t.Context())
	got := laravellocation.ConfigFrom(ctx)
	totalTimeout := 2 * time.Second
	want := laravellocation.Config{
		Driver: "ip_api_pro", Fallbacks: []string{"ip_info_lite", "ip_data", "ip2locationio", "kloudend", "maxmind"},
		HTTPTimeout: 5 * time.Second, HTTPConnectTimeout: 250 * time.Millisecond, HTTPMaxResponseBytes: 8192,
		TotalTimeout: &totalTimeout, TestingEnabled: true, TestingIP: "2001:db8::f",
		CloudflareTrustedProxies: []string{"192.0.2.0/24", "2001:db8::1"},
		IpApiToken:               "api-example", IpInfoToken: "info-example", IpDataToken: "data-example",
		Ip2LocationIOToken: "ip2-example", KloudendToken: "kloudend-example",
		MaxMind: laravellocation.MaxMindConfig{
			LicenseKey: "license-example", WebEnabled: true, WebUserID: "123",
			Locales: []string{"de", "fr"}, WebHost: "geoip.example.test",
			LocalType: "country", LocalPath: "/example/cache.mmdb",
			DownloadURL: "https://geoip.example.test/archive?key={key}",
			StorageDisk: "local", StoragePath: "example.mmdb", StorageTTL: 15 * time.Second,
			MaxArchiveBytes: 256 << 20, MaxDatabaseBytes: 512 << 20,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded configuration differs: %+v", got)
	}
	drivers := laravellocation.Drivers(ctx)
	for i, driver := range []location.HTTPDriverConfig{
		location.HTTPDriverConfig(drivers[0].(location.IpApiProDriver)),
		location.HTTPDriverConfig(drivers[1].(location.IpInfoLiteDriver)),
		location.HTTPDriverConfig(drivers[2].(location.IpDataDriver)),
		location.HTTPDriverConfig(drivers[3].(location.Ip2LocationIODriver)),
		location.HTTPDriverConfig(drivers[4].(location.KloudendDriver)),
	} {
		token := []string{want.IpApiToken, want.IpInfoToken, want.IpDataToken, want.Ip2LocationIOToken, want.KloudendToken}[i]
		if driver.Token != token || driver.HTTP.Timeout != want.HTTPTimeout ||
			driver.HTTP.ConnectTimeout != want.HTTPConnectTimeout || driver.HTTP.MaxResponseBytes != want.HTTPMaxResponseBytes {
			t.Fatalf("driver %d has incorrect HTTP options or token", i)
		}
	}
	m := drivers[5].(location.MaxMindDriver).Config
	if m.LicenseKey != want.MaxMind.LicenseKey || m.LocalType != want.MaxMind.LocalType || m.StorageDisk == nil {
		t.Fatal("MaxMind driver did not receive configured options")
	}
}

func TestConfigRejectsInvalidSettings(t *testing.T) {
	for _, tc := range []struct {
		vars map[string]string
		key  string
		kind error
	}{
		{map[string]string{"LOCATION_DRIVER": "unknown"}, "unknown", location.ErrDriverNotFound},
		{map[string]string{"LOCATION_FALLBACKS": "ip_api, unknown"}, "unknown", location.ErrDriverNotFound},
		{map[string]string{"LOCATION_HTTP_TIMEOUT": "3msx"}, "LOCATION_HTTP_TIMEOUT", nil},
		{map[string]string{"LOCATION_HTTP_CONNECT_TIMEOUT": "9223372036854775807"}, "LOCATION_HTTP_CONNECT_TIMEOUT", nil},
		{map[string]string{"LOCATION_HTTP_MAX_RESPONSE_BYTES": "-5"}, "LOCATION_HTTP_MAX_RESPONSE_BYTES", nil},
		{map[string]string{"LOCATION_TOTAL_TIMEOUT": "-1s"}, "LOCATION_TOTAL_TIMEOUT", nil},
		{map[string]string{"LOCATION_TESTING": "maybe"}, "LOCATION_TESTING", nil},
		{map[string]string{"LOCATION_TESTING": "yes"}, "testing IP", location.ErrInvalidIP},
		{map[string]string{"LOCATION_TESTING": "yes", "LOCATION_TESTING_IP": "invalid"}, "testing IP", location.ErrInvalidIP},
		{map[string]string{"LOCATION_CLOUDFLARE_TRUSTED_PROXIES": "*, invalid"}, "trusted proxies", location.ErrInvalidConfig},
		{map[string]string{"MAXMIND_WEB_ENABLED": "some"}, "MAXMIND_WEB_ENABLED", nil},
		{map[string]string{"MAXMIND_LOCAL_TYPE": "bogus"}, "local type", location.ErrInvalidConfig},
		{map[string]string{"MAXMIND_STORAGE_TTL": "-1h"}, "MAXMIND_STORAGE_TTL", nil},
		{map[string]string{"MAXMIND_STORAGE_DISK": "nowhere"}, "storage disk", location.ErrInvalidConfig},
		{map[string]string{"MAXMIND_LOCAL_URL": "file:///example"}, "download URL", location.ErrUnsafeURL},
	} {
		t.Run(tc.key, func(t *testing.T) {
			app, err := laravel.New(appOptions(t, tc.vars, laravellocation.New()))
			if err == nil {
				_ = app.Close()
				t.Fatal("invalid configuration accepted")
			}
			if !strings.Contains(err.Error(), tc.key) || tc.kind != nil && !errors.Is(err, tc.kind) {
				t.Fatalf("unexpected registration error: %v", err)
			}
		})
	}
}

func TestConfigZeroLookupBudgetAndNoFallbacks(t *testing.T) {
	for _, raw := range []string{"0", "0s"} {
		t.Run(raw, func(t *testing.T) {
			app := openApp(t, appOptions(t, map[string]string{
				"LOCATION_TOTAL_TIMEOUT": raw, "LOCATION_FALLBACKS": "none",
			}, laravellocation.New(func(cfg *laravellocation.Config) {
				cfg.Drivers = map[string]location.Driver{"ip_api": staticDriver{"replacement"}}
			})))
			ctx := app.Context(t.Context())
			cfg := laravellocation.ConfigFrom(ctx)
			if cfg.TotalTimeout == nil || *cfg.TotalTimeout != 0 || len(cfg.Fallbacks) != 0 {
				t.Fatal("explicit zero budget or disabled fallbacks was lost")
			}
			if ds := laravellocation.Drivers(ctx); len(ds) != 1 || ds[0].Name() != "replacement" {
				t.Fatalf("drivers = %v", ds)
			}
			if _, ok := laravellocation.Get(ctx, "192.0.2.7"); ok {
				t.Fatal("expired budget allowed the primary driver to resolve the lookup")
			}
		})
	}
}

func TestConfigRedactsSecrets(t *testing.T) {
	pkg := laravellocation.New(func(cfg *laravellocation.Config) {
		cfg.Driver = "ip_api_pro"
		cfg.Fallbacks = []string{"ip_info", "ip_info_lite", "ip_data", "ip2locationio", "kloudend", "maxmind"}
		cfg.IpApiToken = "redact-api"
		cfg.IpInfoToken = "redact-info"
		cfg.IpDataToken = "redact-data"
		cfg.Ip2LocationIOToken = "redact-ip2"
		cfg.KloudendToken = "redact-kloudend"
		cfg.MaxMind.LicenseKey = "redact-maxmind"
		cfg.MaxMind.WebUserID = "redact-user-id"
		cfg.MaxMind.DownloadURL = "https://example.test/download/redact-path?custom=redact-url"
	})
	app := openApp(t, appOptions(t, nil, pkg))
	ctx := app.Context(t.Context())
	cfg := laravellocation.ConfigFrom(ctx)
	drivers := laravellocation.Drivers(ctx)
	manager := laravellocation.From(ctx)
	wantNames := "location.Manager{drivers:[ip_api_pro ip_info ip_info_lite ip_data ip2locationio kloudend maxmind]}"
	if got := fmt.Sprintf("%+v", manager); got != wantNames {
		t.Errorf("manager representation does not match configured driver order")
	}
	for _, value := range []any{drivers, manager, cfg, cfg.MaxMind} {
		var output bytes.Buffer
		slog.New(slog.NewJSONHandler(&output, nil)).Info("location settings", "value", value)
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, display := range []string{fmt.Sprintf("%+v %#v", value, value), output.String(), string(encoded)} {
			if strings.Contains(display, "redact-") {
				t.Errorf("%T disclosed a provider credential", value)
			}
		}
	}
}

func TestFakeDriverEnvironment(t *testing.T) {
	fake := locationtest.NewFake(map[string]location.Position{"*": {CountryCode: "GB"}})
	for _, placement := range []string{"primary", "fallback", "custom resolver", "unused override"} {
		for _, env := range []string{"production", "testing"} {
			t.Run(placement+"/"+env, func(t *testing.T) {
				pkg := laravellocation.New(func(cfg *laravellocation.Config) {
					cfg.Driver, cfg.Fallbacks = "cloudflare", nil
					switch placement {
					case "primary":
						cfg.Driver = "custom"
						cfg.Drivers = map[string]location.Driver{"custom": fake.AsDriver()}
					case "fallback":
						cfg.Fallbacks = []string{"custom"}
						cfg.Drivers = map[string]location.Driver{"custom": fake.AsDriver()}
					case "custom resolver":
						m, err := location.NewManager(location.WithDriver(fake.AsDriver()))
						if err != nil {
							t.Fatal(err)
						}
						cfg.Resolver = m
					case "unused override":
						cfg.Drivers = map[string]location.Driver{"custom": fake.AsDriver()}
					}
				})
				opts := appOptions(t, map[string]string{"APP_ENV": env}, pkg)
				if env == "testing" {
					app := openApp(t, opts)
					if placement != "unused override" {
						if p, ok := laravellocation.Get(app.Context(t.Context()), "192.0.2.1"); !ok || p.CountryCode != "GB" {
							t.Fatalf("testing fake lookup: %+v, %v", p, ok)
						}
					}
					return
				}
				app, err := laravel.New(opts)
				if app != nil {
					defer app.Close()
				}
				if !errors.Is(err, location.ErrInvalidConfig) || !strings.Contains(err.Error(), "APP_ENV=testing") {
					t.Fatalf("production accepted fake: %v", err)
				}
			})
		}
	}
}
