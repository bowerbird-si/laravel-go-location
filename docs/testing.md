# Testing

Test location-dependent routes and services offline with `locationtest.Fake`, matching exact IPs and wildcard patterns without calling external geolocation APIs.

## Using `locationtest.Fake` in Laravel for Go

Construct a fake with `locationtest.NewFake` (map) or `locationtest.NewFakeOrdered` (explicit rule precedence) and attach it through `cfg.Resolver`:

```go
fake := locationtest.NewFake(map[string]location.Position{
	"192.0.2.*": {CountryCode: "GB", CityName: "Exampleford"},
})

app := laraveltest.New(t, laravel.Options{
	Packages: []laravel.Package{
		laravellocation.New(func(cfg *laravellocation.Config) {
			cfg.Resolver = fake
		}),
	},
	Routes: laravel.Routes{
		Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/country", func(r *web.Request) *web.Response {
				pos, ok := laravellocation.GetForRequest(r)
				if !ok {
					return web.Text("unknown")
				}
				return web.Text(pos.CountryCode)
			})
		},
	},
})

app.WithIP("192.0.2.42").Get("/country").AssertSee("GB")
app.WithIP("203.0.113.9").Get("/country").AssertSee("unknown")
```

## Exact and wildcard matching

- Patterns match exact IP strings or wildcards using `*` (matching PHP's `Str::is`), such as `"192.0.2.*"` or `"2001:db8:*"`.
- When `NewFake` receives a `map[string]location.Position`, patterns are evaluated in deterministic sorted order. Use `NewFakeOrdered([]locationtest.Rule{...})` when a more specific rule must precede a broader wildcard (for example `"192.0.2.10"` before `"192.0.2.*"`).
- `Fake` sets `Position.IP` on a copy of the matched template without mutating stored entries, so it is safe to share across parallel tests.
- Calling `fake.Get(ctx, "")` defaults the empty IP to `"127.0.0.1"`, matching PHP's `LocationFake::get(null)`.

## Inspecting lookups and forwarding `Drivers()`

`Fake` records every IP passed to `Get` and `Lookup`:

- `fake.Lookups() []string` returns a snapshot of recorded IPs in call order.
- `fake.Reset()` clears the recorded lookup history.
- Pass an optional `*location.Manager` to `NewFake(responses, manager)` so `fake.Drivers()` forwards to the underlying manager's driver list.
- Call `fake.AsDriver()` to plug a `Fake` into a `location.Manager` fallback chain alongside real drivers.

## Production safety guard

`laravellocation.Package.Register` refuses any `Resolver` whose `IsLocationTestFake()` returns `true` unless `APP_ENV=testing`. Installing `locationtest.Fake` in `production`, `staging`, or `local` stops application startup with `location.ErrInvalidConfig`.
