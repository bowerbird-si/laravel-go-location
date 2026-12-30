package laravellocation_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
	"github.com/bowerbird-si/laravel-go-location/laravellocation"
	"github.com/bowerbird-si/laravel-go-location/locationtest"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestCookbookTrustedProxyAndFakeRecipes(t *testing.T) {
	fake := locationtest.NewFake(map[string]location.Position{
		"192.0.2.*":   {CountryCode: "GB", CityName: "Exampleford"},
		"203.0.113.*": {CountryCode: "DE", CityName: "ProxyCity"},
	})

	routes := laravel.Routes{
		Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/region", func(r *web.Request) *web.Response {
				pos, ok := laravellocation.GetForRequest(r)
				if !ok {
					return web.Text("unavailable")
				}
				return web.Text(pos.CountryCode + ":" + pos.IP)
			})
		},
	}

	app := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{
			laravellocation.New(func(cfg *laravellocation.Config) {
				cfg.Resolver = fake
			}),
		},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.TrustedProxies = []string{"192.0.2.0/24"}
		},
		Routes: routes,
	})

	// Trusted proxy supplies X-Forwarded-For -> framework resolves 203.0.113.42.
	app.WithIP("192.0.2.5").
		WithHeader("X-Forwarded-For", "203.0.113.42").
		Get("/region").
		AssertSee("DE:203.0.113.42")

	// Untrusted peer spoofing X-Forwarded-For -> framework keeps peer 198.51.100.9.
	app.WithIP("198.51.100.9").
		WithHeader("X-Forwarded-For", "203.0.113.42").
		Get("/region").
		AssertSee("unavailable")
}

func TestCookbookCloudflareEdgeProxyFallback(t *testing.T) {
	fallback := locationtest.NewFake(map[string]location.Position{
		"203.0.113.50": {CountryCode: "FB", CityName: "Fallbackville"},
	})

	app := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{
			laravellocation.New(func(cfg *laravellocation.Config) {
				cfg.Driver = "cloudflare"
				cfg.Fallbacks = []string{"fallback_fake"}
				cfg.CloudflareTrustedProxies = []string{"192.0.2.0/24"}
				cfg.Drivers = map[string]location.Driver{
					"fallback_fake": fallback.AsDriver(),
				}
			}),
		},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/country", func(r *web.Request) *web.Response {
					pos, ok := laravellocation.GetForRequest(r)
					if !ok {
						return web.Text("unavailable")
					}
					return web.Text(pos.CountryCode + ":" + pos.Driver)
				})
			},
		},
	})

	// Direct untrusted peer spoofing CF-IPCountry -> falls back.
	app.WithIP("203.0.113.50").
		WithHeader("CF-IPCountry", "GB").
		Get("/country").
		AssertSee("FB:fake")

	// Trusted edge proxy -> Cloudflare header accepted.
	app.WithIP("192.0.2.10").
		WithHeader("CF-IPCountry", "GB").
		Get("/country").
		AssertSee("GB:cloudflare")
}

type fallbackCityDriver struct {
	inner location.Driver
}

func (d fallbackCityDriver) Name() string { return "enriched" }

func (d fallbackCityDriver) Lookup(ctx context.Context, req location.Request) (location.Position, bool, error) {
	pos, ok, err := d.inner.Lookup(ctx, req)
	if err != nil || !ok {
		return pos, ok, err
	}
	if pos.CityName == "" {
		pos.CityName = "Unknown"
	}
	return pos, true, nil
}

func TestCookbookMaxMindAndCustomDriverWrapper(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "synthetic.mmdb")
	if err := os.WriteFile(dbPath, syntheticPlaceMMDB(t, "GeoLite2-Country", "192.0.2.0/24", "GB", "United Kingdom"), 0600); err != nil {
		t.Fatal(err)
	}

	total := 2 * time.Second
	maxmindApp := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{
			laravellocation.New(func(cfg *laravellocation.Config) {
				cfg.Driver = "maxmind"
				cfg.Fallbacks = nil
				cfg.TotalTimeout = &total
				cfg.MaxMind.LocalType = "country"
				cfg.MaxMind.LocalPath = dbPath
				cfg.MaxMind.Locales = []string{"de"}
			}),
		},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/mm", func(r *web.Request) *web.Response {
					pos, ok := laravellocation.GetForRequest(r)
					if !ok {
						return web.Text("miss")
					}
					return web.Text(pos.CountryCode + ":" + pos.CountryName)
				})
			},
		},
	})

	maxmindApp.WithIP("192.0.2.10").Get("/mm").
		AssertStatus(http.StatusOK).
		AssertSee("GB:United Kingdom")

	// Custom wrapper enriches empty city names.
	inner := locationtest.NewFake(map[string]location.Position{
		"198.51.100.10": {CountryCode: "GB"},
	}).AsDriver()

	wrappedApp := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{
			laravellocation.New(func(cfg *laravellocation.Config) {
				cfg.Driver = "enriched"
				cfg.Fallbacks = nil
				cfg.Drivers = map[string]location.Driver{
					"enriched": fallbackCityDriver{inner: inner},
				}
			}),
		},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/enriched", func(r *web.Request) *web.Response {
					pos, ok := laravellocation.GetForRequest(r)
					if !ok {
						return web.Text("miss")
					}
					return web.Text(pos.CityName + ":" + pos.Driver)
				})
			},
		},
	})

	wrappedApp.WithIP("198.51.100.10").Get("/enriched").
		AssertStatus(http.StatusOK).
		AssertSee("Unknown:enriched")
}
