# Troubleshooting

Diagnose common setup, proxy, MaxMind, timeout, and testing errors when running `laravel-go-location`.

## Lookups return `ok == false` with the Cloudflare driver

**Symptom:** `laravellocation.GetForRequest(r)` falls back to the next driver or returns `false` even though `CF-IPCountry` is present on the request.

**Cause:** Either the direct TCP peer (`r.RemoteAddr`) is not listed in `LOCATION_CLOUDFLARE_TRUSTED_PROXIES`, `CF-IPCountry` is `XX` (unknown) or `T1` (Tor), or a `CF-*` header contains duplicate/ambiguous keys or CR/LF control characters.

**Fix:** Add your reverse proxy or Cloudflare CIDR ranges to `LOCATION_CLOUDFLARE_TRUSTED_PROXIES` (or `cfg.CloudflareTrustedProxies`), and check that `CF-IPCountry` contains a valid country code.

## `GetForRequest` resolves the load balancer IP instead of the visitor IP

**Symptom:** Geolocation returns the data center of your reverse proxy instead of the visitor's location.

**Cause:** `go.laravel.com` ignores `X-Forwarded-For` unless the proxy's address is in `Middleware.Proxies`.

**Fix:** Configure `m.Proxies` in `laravel.Options.Middleware` (for example `m.Proxies = []string{"192.0.2.0/24"}`). `laravellocation` intentionally relies on `*web.Request.IP()` and never parses forwarded headers directly.

## Startup fails with `location.ErrDriverNotFound`

**Symptom:** `laravel.New` returns an error matching `errors.Is(err, location.ErrDriverNotFound)`.

**Cause:** `LOCATION_DRIVER` or an entry in `LOCATION_FALLBACKS` names a driver that is not built in and not registered in `cfg.Drivers`.

**Fix:** Check the exact driver names in [Drivers](drivers.md) (for example `ip_api`, `ip_info`, `geo_plugin`, `maxmind`), or register custom drivers in `cfg.Drivers`.

## Disabling fallbacks with `LOCATION_FALLBACKS=` still runs default fallbacks

**Symptom:** Setting `LOCATION_FALLBACKS=` in `.env` still attempts `ip2locationio`, `ip_info`, `geo_plugin`, and `maxmind`.

**Cause:** `go.laravel.com/config` treats an empty environment value as unset and falls back to the default slice.

**Fix:** Set `LOCATION_FALLBACKS=none` in `.env`, or set `cfg.Fallbacks = nil` in `laravellocation.New(...)`.

## Local HTTP test server fails with `location.ErrSSRFBlocked`

**Symptom:** Unit tests pointing an HTTP driver's `BaseURL` at an `httptest.NewServer` fail with `location.ErrSSRFBlocked`.

**Cause:** The default safe dialer blocks loopback, private (RFC 1918 / ULA), link-local, and CGNAT destinations to prevent SSRF.

**Fix:** In tests against a plain `httptest.NewServer`, set `HTTPConfig{AllowPrivateTargets: true}` (or pass an `HTTPClient` with a non-nil custom `Transport`, since `server.Client()` leaves `Transport` nil for plain HTTP servers). Never enable `AllowPrivateTargets` for untrusted endpoints in production.

## Startup fails when installing `locationtest.Fake`

**Symptom:** `laravel.New` fails with `a location test fake requires APP_ENV=testing`.

**Cause:** `locationtest.Fake` is rejected outside `APP_ENV=testing` so test doubles cannot accidentally ship to production.

**Fix:** Run tests with `laraveltest.New` (which sets `APP_ENV=testing`) or set `APP_ENV=testing` in your test environment.

## `MaxMind` lookup misses or `location:update` fails

**Symptom:** `MaxMindDriver` returns `ErrNotFound`, `ErrDatabaseInvalid`, `ErrArchiveInvalid`, or `ErrResponseTooLarge`.

**Cause:**
- `ErrNotFound`: the `.mmdb` file does not exist at `MAXMIND_LOCAL_PATH` or the IP is not present in the database.
- `ErrDatabaseInvalid`: the file is corrupt, not a regular file, exceeds `MaxDatabaseBytes`, or fails `maxminddb.Reader.Verify()`.
- `ErrArchiveInvalid`: the downloaded `.tar.gz` contains unsafe paths (`..`, absolute paths, symlinks), has no `.mmdb` entry, or exceeds decompressed size limits.
- `ErrResponseTooLarge`: the response exceeded `HTTPMaxResponseBytes` (1 MiB default for JSON APIs) or `MaxArchiveBytes` (256 MiB default for MaxMind downloads).

**Fix:** Verify `MAXMIND_LOCAL_PATH` points to a readable, valid `.mmdb` file (or run `location:update` with a valid `MAXMIND_LICENSE_KEY` and writable target directory).

## Error sentinels reference

| Sentinel | Trigger |
| --- | --- |
| `location.ErrDriverNotFound` | Unknown driver name or nil driver in `NewManager` / `Config` |
| `location.ErrInvalidConfig` | Malformed config, invalid testing IP, invalid MaxMind type, or fake outside testing |
| `location.ErrInvalidIP` | Non-literal IP, zone ID, control characters, or URL injection characters |
| `location.ErrNotFound` | Address not found or missing local `.mmdb` file |
| `location.ErrTimeout` | Per-driver timeout, connect timeout, or `TotalTimeout` context expired |
| `location.ErrResponseTooLarge` | HTTP JSON body or MaxMind archive exceeded configured byte limit |
| `location.ErrUntrustedProxy` | `CloudflareDriver` called from a peer not in `TrustedProxies` |
| `location.ErrUnsafeURL` | Non-HTTP(S) scheme, empty host, or embedded URL userinfo |
| `location.ErrSSRFBlocked` | DNS resolved to loopback, private, link-local, multicast, or CGNAT address |
| `location.ErrArchiveInvalid` | Corrupt gzip/tar, path traversal, symlink, or missing `.mmdb` in archive |
| `location.ErrDatabaseInvalid` | Unreadable, corrupt, oversized, or unverified `.mmdb` file |
