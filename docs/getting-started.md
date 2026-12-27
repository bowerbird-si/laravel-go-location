# Getting started

Install `laravel-go-location`, register the Laravel for Go package, and resolve a visitor's location from an HTTP request or an explicit IP address.

## Prerequisites

- Go 1.27 or newer.
- Laravel for Go `v0.7.0` (only required when importing `laravellocation`; the root `location` and `locationtest` packages have no framework dependency).
- If you use the local MaxMind driver, supply your own `.mmdb` database file (GeoLite2 data is not bundled in this module).

## Installation

Add the module to your Go project:

```shellscript
go get github.com/bowerbird-si/laravel-go-location
```

## Register the package in Laravel for Go

Pass `laravellocation.New()` in `laravel.Options.Packages` and call `laravellocation.GetForRequest(r)` inside a route handler:

```go
package main

import (
	"github.com/bowerbird-si/laravel-go-location/laravellocation"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			laravellocation.New(),
		},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/country", func(r *web.Request) *web.Response {
					position, ok := laravellocation.GetForRequest(r)
					if !ok {
						return web.Text("Country unavailable")
					}
					return web.Text(position.CountryCode)
				})
			},
		},
	}
}
```

By default, `laravellocation.New()` reads `LOCATION_*`, `MAXMIND_*`, and provider token environment variables, registers the lookup service, and adds the `location:update` console command.

`GetForRequest` reads the client IP from `*web.Request.IP()`, which respects your application's `Middleware.TrustedProxies` configuration. To look up a specific IP address outside a request handler, call `laravellocation.Get(ctx, "192.0.2.10")`.

## Use the core package without Laravel

Import `github.com/bowerbird-si/laravel-go-location` directly from any Go service, worker, or CLI:

```go
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
)

func main() {
	prefixes, _, err := location.ParseTrustedProxies("192.0.2.0/24")
	if err != nil {
		panic(err)
	}
	manager, err := location.NewManager(
		location.WithDriver(location.CloudflareDriver{
			Config: location.CloudflareConfig{TrustedProxies: prefixes},
		}),
		location.WithTotalTimeout(3*time.Second),
	)
	if err != nil {
		panic(err)
	}

	req := location.Request{
		IP:       "192.0.2.10",
		PeerAddr: "192.0.2.5:443",
		Headers: map[string][]string{
			"Cf-Ipcountry": {"GB"},
			"Cf-Ipcity":    {"Exampleford"},
		},
	}
	if pos, ok := manager.Lookup(context.Background(), req); ok {
		fmt.Printf("%s (%s) via %s\n", pos.CityName, pos.CountryCode, pos.Driver)
	}
}
```

## Next

- Choose and configure providers in [Drivers](drivers.md) and [Configuration](configuration.md).
- Test location-dependent code offline in [Testing](testing.md).
- Review proxy trust and SSRF guarantees in [Security](security.md).
