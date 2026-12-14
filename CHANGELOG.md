# Changelog

All notable changes to this package. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow the package standards'
versioning rules: while the version is `0.x`, a minor release may break, a patch never does.

## [Unreleased]

## [0.1.0] - 2026-12-14

### Added

- Framework-free `location` core package porting `stevebauman/location` v7.8.2 with `Position`, `Request`, typed sentinel errors, and concurrent-safe `Manager` supporting ordered fallbacks and shared `TotalTimeout` context deadlines.
- Ten built-in geolocation drivers: `IpApiDriver`, `IpApiProDriver`, `IpInfoDriver` (HTTPS by default), `IpInfoLiteDriver`, `IpDataDriver`, `Ip2LocationIODriver`, `GeoPluginDriver`, `KloudendDriver`, `CloudflareDriver` (with fail-closed trusted-proxy peer verification and repeated-header rejection), and `MaxMindDriver` (local `.mmdb` via ISC-licensed `github.com/oschwald/maxminddb-golang/v2`, GeoIP2 web service, shared storage caching, and atomic `Update` with single-hop HTTPS redirect handoff).
- Outbound HTTP hardening: literal IP validation before URL building, verified DNS dialing blocking IANA special-purpose ranges, HTTPS enforcement for credential-bearing requests, bounded TLS handshakes with context cancellation cleanup, size-capped responses and archives, and credential-free JSON/string/slog formatting and error redaction.
- `locationtest.Fake` supporting exact and wildcard `*` IP matching, lookup recording, and manager forwarding.
- `laravellocation` adapter for Laravel for Go v0.3.0 with `laravellocation.New`, environment-driven `Config`, trusted-proxy client IP delegation through `*web.Request.IP()`, `location:update` console command, shared `go.laravel.com/storage` disk adapter, and startup rejection of test fakes outside `APP_ENV=testing`.
- 66 PHP parity fixtures (38 covered, 8 diverged, 0 planned; `full` parity), six seeded Go fuzz targets, user documentation (`docs/`), and compiled cookbook tests.
