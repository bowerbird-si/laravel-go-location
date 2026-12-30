# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

## [0.5.0] - 2026-12-30

### Changed

- **Breaking:** the exported `Version` constant now reports `0.5.0`.

### Migration from 0.4

Update exact version checks from `location.Version == "0.4.0"` to `location.Version == "0.5.0"`.

### Fixed

- Reuse readers when alternating between up to eight local MaxMind database paths. File replacement still refreshes the affected path.

## [0.4.0] - 2026-12-30

### Changed

- **Breaking:** local lookup accepts the four GeoLite2 and GeoIP2 City and Country editions. Archives must contain exactly one database and only zero padding after the tar end marker.
- Reuse the Bowerbird MMDB reader and replace it after a verified update.
- Track shared databases by SHA-256. Refresh reads the object once per TTL.
- The default HTTP transport respects a shorter timeout on a supplied client.
- The exported `Version` constant now reports `0.4.0`.

### Migration from 0.3

Replace custom database type names with the matching MaxMind edition. For example, use `GeoLite2-City` instead of `Custom-City`. The next refresh replaces timestamp sidecars automatically. Replace checks for the old `Version` value of `0.1.0` with `0.4.0`.

## [0.3.0] - 2026-12-27

Requires `go.laravel.com` v0.7.0 (was v0.4.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.7.0 (was v0.4.0).
- The guides and the tests name `Middleware.TrustedProxies`, the field `go.laravel.com` v0.7.0 renamed from `Middleware.Proxies`. The cookbook also notes that Laravel Cloud defaults it to `*`.

### Migration from 0.2

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-location v0.2.0
    go.laravel.com v0.4.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.7.0 github.com/bowerbird-si/laravel-go-location@v0.3.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-location v0.3.0
    go.laravel.com v0.7.0
)
```

No package API changes are needed. If your application sets `Middleware.Proxies`, rename it to `Middleware.TrustedProxies`.

## [0.2.0] - 2026-12-17

Requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Changed

- **Breaking:** requires `go.laravel.com` v0.4.0 (was v0.3.0).

### Migration from 0.1

Before, your application's `go.mod` listed:

```go
require (
    github.com/bowerbird-si/laravel-go-location v0.1.0
    go.laravel.com v0.3.0
)
```

Update both dependencies:

```sh
go get go.laravel.com@v0.4.0 github.com/bowerbird-si/laravel-go-location@v0.2.0
go mod tidy
```

After, your `go.mod` should list:

```go
require (
    github.com/bowerbird-si/laravel-go-location v0.2.0
    go.laravel.com v0.4.0
)
```

No package API changes are needed.

## [0.1.0] - 2026-12-14

### Added

- Framework-free `location` core package porting `stevebauman/location` v7.8.2 with `Position`, `Request`, typed sentinel errors, and concurrent-safe `Manager` supporting ordered fallbacks and shared `TotalTimeout` context deadlines.
- Ten built-in geolocation drivers: `IpApiDriver`, `IpApiProDriver`, `IpInfoDriver` (HTTPS by default), `IpInfoLiteDriver`, `IpDataDriver`, `Ip2LocationIODriver`, `GeoPluginDriver`, `KloudendDriver`, `CloudflareDriver` (with fail-closed trusted-proxy peer verification and repeated-header rejection), and `MaxMindDriver` (local `.mmdb` via ISC-licensed `github.com/oschwald/maxminddb-golang/v2`, GeoIP2 web service, shared storage caching, and atomic `Update` with single-hop HTTPS redirect handoff).
- Outbound HTTP hardening: literal IP validation before URL building, verified DNS dialing blocking IANA special-purpose ranges, HTTPS enforcement for credential-bearing requests, bounded TLS handshakes with context cancellation cleanup, size-capped responses and archives, and credential-free JSON/string/slog formatting and error redaction.
- `locationtest.Fake` supporting exact and wildcard `*` IP matching, lookup recording, and manager forwarding.
- `laravellocation` adapter for Laravel for Go v0.3.0 with `laravellocation.New`, environment-driven `Config`, trusted-proxy client IP delegation through `*web.Request.IP()`, `location:update` console command, shared `go.laravel.com/storage` disk adapter, and startup rejection of test fakes outside `APP_ENV=testing`.
- 66 PHP parity fixtures (38 covered, 8 diverged, 0 planned; `full` parity), six seeded Go fuzz targets, user documentation (`docs/`), and compiled cookbook tests.
