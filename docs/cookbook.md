# Cookbook

End-to-end recipes for running `laravel-go-location` behind trusted reverse proxies, chaining MaxMind with HTTP fallbacks, refreshing shared `.mmdb` databases, wrapping custom drivers, and using the core package standalone.

Every Go recipe on this page is backed by compiled tests in [`laravellocation/cookbook_test.go`](../laravellocation/cookbook_test.go) and [`example_test.go`](../example_test.go).

## 1. Resolve visitor country behind a trusted reverse proxy

**Goal:** Determine a visitor's country in a web route behind a load balancer while ignoring spoofed `X-Forwarded-For` headers from untrusted peers.

**Setup:** Configure `m.TrustedProxies` in `laravel.Options.Middleware` with your proxy subnet and register `laravellocation.New()`.

```go
app := laravel.Options{
	Packages: []laravel.Package{
		laravellocation.New(),
	},
	Middleware: func(m *laravel.Middleware, _ *config.Config) {
		m.TrustedProxies = []string{"192.0.2.0/24"}
	},
	Routes: laravel.Routes{
		Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/region", func(r *web.Request) *web.Response {
				pos, ok := laravellocation.GetForRequest(r)
				if !ok {
					return web.Text("unavailable")
				}
				return web.Text(pos.CountryCode + ":" + pos.IP)
			})
		},
	},
}
```

**How it works and pitfalls:** `go.laravel.com/web` evaluates `X-Forwarded-For` only when `RemoteAddr` matches `m.TrustedProxies` and strips forwarded headers from untrusted peers. `laravellocation.GetForRequest` reads `r.IP()` directly and never parses `X-Forwarded-For` itself. If `m.TrustedProxies` is left empty, `r.IP()` always returns the direct peer IP, except on Laravel Cloud, where it defaults to `*`.

## 2. Trust Cloudflare geolocation headers only from edge proxies

**Goal:** Use header-based `CF-IP*` lookups when requests arrive from Cloudflare or your trusted edge proxy, and fall back to an HTTP driver when headers are absent or arrive from an untrusted peer.

**Setup:** Set `Driver: "cloudflare"`, `Fallbacks: []string{"ip_api"}`, and list only your edge proxy CIDRs in `CloudflareTrustedProxies` (or `LOCATION_CLOUDFLARE_TRUSTED_PROXIES`).

```go
pkg := laravellocation.New(func(cfg *laravellocation.Config) {
	cfg.Driver = "cloudflare"
	cfg.Fallbacks = []string{"ip_api"}
	cfg.CloudflareTrustedProxies = []string{"192.0.2.0/24"}
})
```

**How it works and pitfalls:** If a client connects directly from `203.0.113.50` and sends `CF-IPCountry: GB`, `CloudflareDriver` rejects the untrusted peer (`location.ErrUntrustedProxy`) and `Manager` falls back to `ip_api`. When the request arrives from `192.0.2.10` with `CF-IPCountry: XX` (unknown) or `T1` (Tor), `CloudflareDriver` returns not-found and falls back as well.

## 3. Local MaxMind `.mmdb` primary with HTTP fallback and shared budget

**Goal:** Serve most lookups locally from a user-supplied MaxMind City `.mmdb` file with localized names, falling back to `ip_info` on misses under a strict 2-second total deadline.

**Setup:** Supply your own `.mmdb` file path in `MAXMIND_LOCAL_PATH` (or `cfg.MaxMind.LocalPath`).

```go
total := 2 * time.Second
pkg := laravellocation.New(func(cfg *laravellocation.Config) {
	cfg.Driver = "maxmind"
	cfg.Fallbacks = []string{"ip_info"}
	cfg.TotalTimeout = &total
	cfg.MaxMind.LocalType = "city"
	cfg.MaxMind.LocalPath = dbPath
	cfg.MaxMind.Locales = []string{"de"}
})
```

**How it works and pitfalls:** `NormalizeLocales` automatically appends `"en"` to `["de"]`, so missing German city names fall back to English. Because `TotalTimeout` is set, the fallback HTTP driver receives only the time remaining in the 2-second lookup budget.

## 4. Register a custom driver or wrapper

**Goal:** Add a custom geolocation source or enrich positions returned by an existing driver without mutating global state.

**Setup:** Implement `location.Driver` and register it in `cfg.Drivers`.

```go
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

pkg := laravellocation.New(func(cfg *laravellocation.Config) {
	cfg.Driver = "enriched"
	cfg.Fallbacks = nil
	cfg.Drivers = map[string]location.Driver{
		"enriched": fallbackCityDriver{inner: myDriver},
	}
})
```

**How it works and pitfalls:** Returning `ok == false` or an empty `Position` causes `Manager` to advance to the next fallback driver. Returning a non-empty `Position` stops the chain and sets `pos.IP` and `pos.Driver = d.Name()`.

## 5. Run `location:update` with shared storage

**Goal:** Download a fresh MaxMind archive once, verify and install it atomically, and publish it to a shared Laravel storage disk so web replicas refresh lazily on TTL expiry.

**Setup:** Configure a storage disk in `config.Filesystems.Disks`, set `MAXMIND_STORAGE_DISK`, `MAXMIND_STORAGE_PATH`, `MAXMIND_LOCAL_PATH`, and `MAXMIND_LICENSE_KEY`, then invoke `location:update`.

```shellscript
go run . location:update
```

**How it works and pitfalls:** `MaxMindDriver.Update` validates every tar entry before extracting the `.mmdb` file to a private temporary file, verifies the database with `maxminddb.Open` and `Verify()`, atomically renames it under a `.lock` file, and uploads it to `MAXMIND_STORAGE_DISK`. If the shared disk is later unreachable, web instances continue serving their last local `.mmdb` file until the disk recovers.
