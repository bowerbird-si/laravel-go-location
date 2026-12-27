package laravellocation_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/bowerbird-si/laravel-go-location"
	"github.com/bowerbird-si/laravel-go-location/laravellocation"
	"github.com/bowerbird-si/laravel-go-location/locationtest"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func appOptions(t *testing.T, vars map[string]string, pkg laravel.Package) laravel.Options {
	t.Helper()
	return laravel.Options{
		Env:      config.NewEnv(vars).With(map[string]string{"APP_BASE_PATH": t.TempDir(), "APP_URL": "http://example.test"}),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Packages: []laravel.Package{pkg},
	}
}

func openApp(t *testing.T, opts laravel.Options) *laravel.App {
	t.Helper()
	app, err := laravel.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	})
	return app
}

func locationRoute(handler func(*web.Request) *web.Response) laravel.Routes {
	return laravel.Routes{
		Bare: func(route *routing.Router, _ *config.Config) {
			route.Get("/location", handler)
		},
	}
}

func serveLocation(t *testing.T, app *laravel.App, headers http.Header) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://example.test/location", nil)
	req.RemoteAddr = "192.0.2.50:4321"
	req.Header = headers
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

type testResolver struct {
	drivers []location.Driver
	request func(context.Context, location.Request) (location.Position, bool)
}

func (r testResolver) Get(ctx context.Context, ip string) (location.Position, bool) {
	return r.Lookup(ctx, location.Request{IP: ip})
}

func (r testResolver) Lookup(ctx context.Context, req location.Request) (location.Position, bool) {
	return r.request(ctx, req)
}

func (r testResolver) Drivers() []location.Driver { return r.drivers }

func TestTrustedProxies(t *testing.T) {
	for _, tc := range []struct {
		name      string
		proxies   []string
		forwarded string
		wantIP    string
	}{
		{name: "untrusted", forwarded: "198.51.100.99", wantIP: "192.0.2.50"},
		{name: "trusted", proxies: []string{"192.0.2.0/24"}, forwarded: "203.0.113.42", wantIP: "203.0.113.42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkg := laravellocation.New(func(cfg *laravellocation.Config) {
				cfg.Resolver = testResolver{request: func(_ context.Context, req location.Request) (location.Position, bool) {
					if req.PeerAddr != "192.0.2.50:4321" {
						t.Errorf("peer = %q", req.PeerAddr)
					}
					req.Headers.Set("CF-IPCountry", "changed")
					req.Headers.Values("X-Test")[0] = "changed"
					return location.Position{IP: req.IP}, true
				}}
			})
			opts := appOptions(t, nil, pkg)
			opts.Middleware = func(m *laravel.Middleware, _ *config.Config) { m.TrustedProxies = tc.proxies }
			opts.Routes = locationRoute(func(r *web.Request) *web.Response {
				pos, ok := laravellocation.GetForRequest(r)
				if !ok || r.Header.Get("CF-IPCountry") != "GB" || r.Header.Get("X-Test") != "original" {
					t.Error("lookup failed or modified the request headers")
				}
				return web.Text(pos.IP)
			})
			app := openApp(t, opts)
			headers := make(http.Header)
			headers.Set("X-Forwarded-For", tc.forwarded)
			headers.Set("Forwarded", "for=198.51.100.12")
			headers.Set("X-Real-IP", "198.51.100.13")
			headers.Set("CF-Connecting-IP", "198.51.100.14")
			headers.Set("CF-IPCountry", "GB")
			headers.Set("X-Test", "original")
			if got := serveLocation(t, app, headers); got != tc.wantIP {
				t.Fatalf("client IP = %q, want %q", got, tc.wantIP)
			}
		})
	}
}

type staticDriver struct {
	name string
}

func (d staticDriver) Name() string { return d.name }
func (staticDriver) Lookup(context.Context, location.Request) (location.Position, bool, error) {
	return location.Position{CountryCode: "BE"}, true, nil
}

func TestCloudflareTrustedPeer(t *testing.T) {
	for _, tc := range []struct {
		name, trusted, want string
		trustForwarded      bool
	}{
		{"untrusted direct peer", "", "fallback BE 192.0.2.50", false},
		{"forwarded IP does not confer trust", "203.0.113.0/24", "fallback BE 203.0.113.42", true},
		{"trusted peer", "192.0.2.0/24", "cloudflare GB 203.0.113.42", true},
		{"trust all", "*", "cloudflare GB 203.0.113.42", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := appOptions(t, map[string]string{
				"LOCATION_DRIVER": "cloudflare", "LOCATION_FALLBACKS": "fallback",
				"LOCATION_CLOUDFLARE_TRUSTED_PROXIES": tc.trusted,
			}, laravellocation.New(func(cfg *laravellocation.Config) {
				cfg.Drivers = map[string]location.Driver{"fallback": staticDriver{"fallback"}}
			}))
			if tc.trustForwarded {
				opts.Middleware = func(m *laravel.Middleware, _ *config.Config) { m.TrustedProxies = []string{"192.0.2.0/24"} }
			}
			opts.Routes = locationRoute(func(r *web.Request) *web.Response {
				pos, ok := laravellocation.GetForRequest(r)
				if !ok {
					t.Error("lookup failed")
				}
				return web.Text(fmt.Sprintf("%s %s %s", pos.Driver, pos.CountryCode, pos.IP))
			})
			app := openApp(t, opts)
			headers := make(http.Header)
			headers.Set("X-Forwarded-For", "203.0.113.42")
			headers.Set("CF-IPCountry", "GB")
			if got := serveLocation(t, app, headers); got != tc.want {
				t.Fatalf("location = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFakeEnvironmentAndTestingIP(t *testing.T) {
	fake := locationtest.NewFake(map[string]location.Position{"*": {CityName: "Example"}})
	pkg := laravellocation.New(func(cfg *laravellocation.Config) { cfg.Resolver = fake })
	for _, env := range []string{"production", "local"} {
		opts := appOptions(t, map[string]string{"APP_ENV": env}, pkg)
		app, err := laravel.New(opts)
		if err == nil {
			_ = app.Close()
			t.Fatalf("fake accepted in %s", env)
		}
		if !strings.Contains(err.Error(), "APP_ENV=testing") {
			t.Fatalf("unexpected registration error: %v", err)
		}
	}

	for _, testIP := range []string{"", "2001:db8::4"} {
		fake.Reset()
		vars := map[string]string{"APP_ENV": "testing"}
		wantIP := "192.0.2.50"
		if testIP != "" {
			vars["LOCATION_TESTING"], vars["LOCATION_TESTING_IP"] = "true", testIP
			wantIP = testIP
		}
		opts := appOptions(t, vars, pkg)
		opts.Routes = locationRoute(func(r *web.Request) *web.Response {
			pos, ok := laravellocation.GetForRequest(r)
			explicit, explicitOK := laravellocation.GetForRequestIP(r, "198.51.100.15")
			if !ok || !explicitOK || pos.CityName != "Example" {
				t.Error("fake lookup failed")
			}
			return web.Text(pos.IP + " " + explicit.IP)
		})
		app := openApp(t, opts)
		ctx := app.Context(t.Context())
		if laravellocation.From(ctx) != fake {
			t.Fatal("registered resolver is not the supplied fake")
		}
		if got := serveLocation(t, app, make(http.Header)); got != wantIP+" 198.51.100.15" {
			t.Fatalf("request IPs = %q", got)
		}
		if got := fake.Lookups(); !slices.Equal(got, []string{wantIP, "198.51.100.15"}) {
			t.Fatalf("fake recorded %v", got)
		}
		pos, ok := laravellocation.Get(ctx, "192.0.2.6")
		if !ok || pos.IP != "192.0.2.6" {
			t.Fatalf("explicit Get = %+v, %v", pos, ok)
		}
	}
}
