package laravellocation

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/bowerbird-si/laravel-go-location"
	"github.com/bowerbird-si/laravel-go-location/locationtest"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/web"
)

// Resolver is the lookup interface for PHP's LocationManager and LocationFake.
// Both [*location.Manager] and [*locationtest.Fake] implement it.
type Resolver interface {
	Get(ctx context.Context, ip string) (location.Position, bool)
	Lookup(ctx context.Context, req location.Request) (location.Position, bool)
	Drivers() []location.Driver
}

var (
	_ Resolver        = (*location.Manager)(nil)
	_ Resolver        = (*locationtest.Fake)(nil)
	_ laravel.Package = (*Package)(nil)
)

// Package is PHP's LocationServiceProvider. The zero value registers defaults.
// Register constructs fresh service state for each application.
type Package struct {
	configure []func(*Config)
}

// New creates PHP's LocationServiceProvider. Use New() for defaults or pass
// callbacks to override the environment settings.
func New(configure ...func(*Config)) *Package {
	return &Package{configure: slices.Clone(configure)}
}

// Register installs PHP's LocationServiceProvider and location:update command.
func (p *Package) Register(app *laravel.Registrar) error {
	if p == nil {
		return invalidConfig("use laravellocation.New to construct the package")
	}
	cfg := DefaultConfig()
	cfg.MaxMind.LocalPath = filepath.Join(app.Config().App.BasePath, cfg.MaxMind.LocalPath)
	cfg.readFrom(app.Env())
	if err := app.Env().Err(); err != nil {
		return err
	}
	for _, configure := range p.configure {
		if configure != nil {
			configure(&cfg)
		}
	}
	cfg = cfg.clone()

	if cfg.Resolver != nil && nilValue(cfg.Resolver) {
		return invalidConfig("resolver is nil")
	}
	testing := app.Config().App.Env == config.Testing
	if !testing {
		if isLocationTestFake(cfg.Resolver) {
			return invalidConfig("a location test fake requires APP_ENV=testing")
		}
		for _, d := range cfg.Drivers {
			if isLocationTestFake(d) {
				return invalidConfig("a location test fake requires APP_ENV=testing")
			}
		}
	}
	options, err := cfg.managerOptions()
	if err != nil {
		return err
	}
	resolver := cfg.Resolver
	if resolver == nil {
		if disk := cfg.MaxMind.StorageDisk; disk != "" && app.Config().Filesystems.Disks[disk] == nil {
			return invalidConfig(fmt.Sprintf("MaxMind storage disk %q is not configured", disk))
		}
		resolver, err = location.NewManager(options...)
		if err != nil {
			return err
		}
	}
	if !testing {
		for _, d := range resolver.Drivers() {
			if isLocationTestFake(d) {
				return invalidConfig("a location test fake requires APP_ENV=testing")
			}
		}
	}
	app.Services(&service{config: cfg, resolver: resolver})
	app.Commands(updateCommand{})
	return nil
}

func isLocationTestFake(value any) bool {
	fake, ok := value.(interface{ IsLocationTestFake() bool })
	return ok && !nilValue(fake) && fake.IsLocationTestFake()
}

type service struct {
	config   Config
	resolver Resolver
}

func serviceFrom(ctx context.Context) *service {
	return laravel.ServicesOf[*service](ctx)
}

// From returns the resolver registered by PHP's LocationServiceProvider
// equivalent. Like [laravel.ServicesOf], it requires an application context.
func From(ctx context.Context) Resolver {
	return serviceFrom(ctx).resolver
}

// ConfigFrom returns a copy of the application's PHP location settings.
// Resolver, Driver, and HTTP transport objects are shared with the application.
func ConfigFrom(ctx context.Context) Config {
	return serviceFrom(ctx).config.clone()
}

// Get performs an explicit-IP lookup as in PHP's Location::get($ip).
// An empty IP uses the testing IP when enabled. Use GetForRequest in routes.
func Get(ctx context.Context, ip string) (location.Position, bool) {
	svc := serviceFrom(ctx)
	if ip == "" && svc.config.TestingEnabled {
		ip = svc.config.TestingIP
	}
	return svc.resolver.Get(ctx, ip)
}

// GetForRequest looks up the current client as in PHP's Location::get().
func GetForRequest(r *web.Request) (location.Position, bool) {
	return GetForRequestIP(r, "")
}

// GetForRequestIP looks up an explicit IP as in PHP's Location::get($ip),
// retaining the request's headers and direct peer. An empty IP uses the
// testing IP when enabled or the framework's client IP otherwise.
// Pass a non-nil request. An explicit IP does not change the Cloudflare headers,
// which describe the original request. Use Get for an unrelated address.
func GetForRequestIP(r *web.Request, ip string) (location.Position, bool) {
	ctx := r.Context()
	svc := serviceFrom(ctx)
	if ip == "" {
		ip = r.IP()
		if svc.config.TestingEnabled {
			ip = svc.config.TestingIP
		}
	}
	return svc.resolver.Lookup(ctx, location.Request{
		IP: ip, PeerAddr: r.RemoteAddr, Headers: r.Header.Clone(),
	})
}

// Drivers returns the lookup order as in PHP's Location::drivers().
func Drivers(ctx context.Context) []location.Driver {
	return From(ctx).Drivers()
}
