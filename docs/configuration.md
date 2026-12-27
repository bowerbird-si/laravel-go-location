# Configuration

Configure `laravellocation` through environment variables or Go callbacks passed to `laravellocation.New(...)`. Invalid environment values or unknown driver names fail application startup.

## Environment variables

| Variable | Default | Description |
| --- | --- | --- |
| `LOCATION_DRIVER` | `ip_api` | Primary driver name. Unknown names return `location.ErrDriverNotFound`. |
| `LOCATION_FALLBACKS` | `ip2locationio,ip_info,geo_plugin,maxmind` | Comma-separated fallback driver names in lookup order. Use `none` to disable fallbacks. |
| `LOCATION_HTTP_TIMEOUT` | `3s` | Per-driver HTTP request timeout (seconds integer or Go duration). |
| `LOCATION_HTTP_CONNECT_TIMEOUT` | `3s` | Per-driver TCP dial timeout (seconds integer or Go duration). |
| `LOCATION_HTTP_MAX_RESPONSE_BYTES` | `1048576` | Maximum JSON response size in bytes (default 1 MiB). |
| `LOCATION_TOTAL_TIMEOUT` | unset | Shared lookup deadline across primary and all fallbacks. `0` or `0s` expires the budget immediately. |
| `LOCATION_TESTING` | `false` | Enables testing IP override when no explicit IP is passed. |
| `LOCATION_TESTING_IP` | empty | Literal IP address used when `LOCATION_TESTING=true`. Required and validated when testing is enabled. |
| `LOCATION_CLOUDFLARE_TRUSTED_PROXIES` | empty | Comma-separated proxy IPs/CIDRs (or `*`) trusted to supply `CF-IP*` headers. |
| `IP_API_TOKEN` | empty | API key for `ip_api_pro`. |
| `IPINFO_TOKEN` | empty | Optional API token for `ip_info` and `ip_info_lite`. |
| `IPDATA_TOKEN` | empty | API key for `ip_data`. |
| `IP2LOCATIONIO_TOKEN` | empty | API key for `ip2locationio`. |
| `KLOUDEND_TOKEN` | empty | Optional API key for `kloudend` (`ipapi.co`). |
| `MAXMIND_LICENSE_KEY` | empty | MaxMind license key for web service auth and `location:update` downloads. |
| `MAXMIND_WEB_ENABLED` | `false` | Use MaxMind GeoIP2 web service instead of a local `.mmdb` file. |
| `MAXMIND_WEB_USER_ID` | empty | MaxMind account ID for web service Basic Auth. |
| `MAXMIND_WEB_LOCALES` | `en` | Comma-separated preference list for localized names (`en` appended if missing). |
| `MAXMIND_WEB_HOST` | `geoip.maxmind.com` | Hostname for the MaxMind GeoIP2 web service. |
| `MAXMIND_LOCAL_TYPE` | `city` | Local database type: `city` or `country`. |
| `MAXMIND_LOCAL_PATH` | `<BasePath>/database/maxmind/GeoLite2-City.mmdb` | Local `.mmdb` file path. |
| `MAXMIND_LOCAL_URL` | MaxMind download URL template | Download URL for `location:update` (`{key}` expands to URL-escaped `MAXMIND_LICENSE_KEY`). |
| `MAXMIND_STORAGE_DISK` | empty | Optional Laravel storage disk name for shared `.mmdb` caching and publishing. |
| `MAXMIND_STORAGE_PATH` | `maxmind/GeoLite2-City.mmdb` | Path inside the configured shared storage disk. |
| `MAXMIND_STORAGE_TTL` | `3600s` | Refresh check interval for the shared storage cache. |

Laravel for Go treats an empty environment variable (`LOCATION_FALLBACKS=`) as unset and keeps the default value. Pass `LOCATION_FALLBACKS=none` (or set `cfg.Fallbacks = nil` in Go) to disable fallback drivers.

## Configuring in Go

Callbacks passed to `laravellocation.New(...)` run after environment variables are loaded and validated:

```go
total := 2 * time.Second
pkg := laravellocation.New(func(cfg *laravellocation.Config) {
	cfg.Driver = "maxmind"
	cfg.Fallbacks = []string{"ip_info"}
	cfg.TotalTimeout = &total
	cfg.MaxMind.LocalPath = "/var/lib/geoip/GeoLite2-City.mmdb"
	cfg.MaxMind.Locales = []string{"de", "en"}
})
```

## Trusted proxies for client IP resolution

`laravellocation` does not define its own `X-Forwarded-For` parser. Configure trusted reverse proxies once in Laravel for Go's `Options.Middleware`:

```go
Middleware: func(m *laravel.Middleware, _ *config.Config) {
	m.TrustedProxies = []string{"192.0.2.0/24"}
},
```

`laravellocation.GetForRequest(r)` reads `r.IP()` from `*web.Request`, so your proxy trust list applies consistently across routes, sessions, rate limiters, and geolocation lookups.

## Startup validation and secret redaction

`Package.Register` fails closed at startup if:

- any environment variable has an invalid boolean, integer, duration, or IP syntax;
- `Driver` or any entry in `Fallbacks` is not registered (`location.ErrDriverNotFound`);
- `TestingEnabled` is `true` without a valid literal `TestingIP`;
- `MaxMind.LocalType` is not `city` or `country`;
- `MaxMind.StorageDisk` names a disk absent from `config.Filesystems.Disks`;
- `Resolver` is a `locationtest.Fake` outside `APP_ENV=testing`.

Formatting `laravellocation.Config` with `fmt.Sprint`, `%#v`, or `slog` omits all provider tokens and `MaxMind.LicenseKey`.
