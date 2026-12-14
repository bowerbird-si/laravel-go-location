# Security

Review the trust boundaries, SSRF defenses, header-spoofing protections, secret redaction guarantees, and archive validation enforced by `laravel-go-location`.

For reporting vulnerabilities privately, see the [security policy](../SECURITY.md). The detailed threat model lives in [`design/threat-model.md`](../design/threat-model.md).

## SSRF and outbound HTTP protections

- **Strict IP validation:** Every HTTP geolocation driver and the MaxMind web service validate the IP with `location.ValidateIP` (`netip.ParseAddr`, rejecting zone IDs, control characters, whitespace, `/`, `?`, `#`, `@`, and hostnames) before formatting the request URL.
- **No HTTP redirects:** The package's HTTP client sets `CheckRedirect` to return `http.ErrUseLastResponse`, so a remote provider or MITM cannot redirect requests to loopback, private network, or cloud metadata (`169.254.169.254`) endpoints, or forward API tokens and Basic Auth credentials to another host.
- **Verified DNS dialing:** Unless `AllowPrivateTargets` is explicitly enabled (or a custom `http.Transport` is supplied), the default dialer resolves DNS, verifies every returned address is global unicast (blocking loopback, RFC 1918/ULA private ranges, link-local, multicast, unspecified, CGNAT `100.64.0.0/10`, and IPv4-mapped IPv6 equivalents), and dials the verified IP literal directly to prevent DNS rebinding.
- **URL validation:** Custom base URLs and MaxMind download URLs must use `http` or `https`, specify a non-empty host, and carry no embedded userinfo.
- **Deadlines and response size caps:** Every HTTP lookup honors `context.Context` deadlines, `HTTPTimeout` (default `3s`), `HTTPConnectTimeout` (default `3s`), `Manager` `TotalTimeout`, and `MaxResponseBytes` (default 1 MiB for JSON responses).

## Trusted proxies and header spoofing

- **Forwarded headers (`X-Forwarded-For`, `Forwarded`):** Neither `location` nor `laravellocation` parses forwarded headers. `laravellocation.GetForRequest` reads `*web.Request.IP()`, which delegates forwarded-header evaluation strictly to `go.laravel.com`'s `Middleware.Proxies`. Core `location.RequestFromHTTP` falls back only to the direct peer IP from `r.RemoteAddr`.
- **Cloudflare `CF-IP*` headers:** `CloudflareDriver` fails closed by default. It refuses to read `CF-IP*` headers unless the direct peer matches `CloudflareConfig.TrustedProxies`, or `TrustAllProxies` / `Request.TrustedProxy` is explicitly opted in. Header values containing CR or LF characters and duplicate `CF-*` header names are rejected.
- **Safe defaults:** `TestingEnabled` defaults to `false`, and `locationtest.Fake` is rejected at startup outside `APP_ENV=testing`.

## Secret redaction

- `location.RedactURL` strips userinfo, fragments, and sensitive query parameters (`key`, `token`, `api-key`, `api_key`, `license_key`, `apikey`, `secret`, `password`).
- `location.SanitizeError` scrubs `*url.Error` and transport errors so API keys, tokens, and Basic Auth credentials are never included in returned error strings.
- All driver structs, `location.MaxMindConfig`, and `laravellocation.Config` implement `String()`, `GoString()`, and `slog.LogValuer` (`LogValue()`) without exposing tokens or license keys.
- `MaxMindDriver.Update` never echoes upstream response bodies or license keys into errors.

## Archive and `.mmdb` hardening

- `MaxMindDriver.Update` caps downloaded `.tar.gz` archives at `MaxArchiveBytes` (default 256 MiB) and decompressed `.mmdb` output at `MaxDatabaseBytes` (default 512 MiB), including trailing gzip padding.
- Tar extraction accepts only validated relative directory and regular-file entries, rejecting `..` traversal, absolute paths, symlinks, hardlinks, and device/FIFO entries.
- Candidate `.mmdb` files are written to a private temporary file in the destination directory, opened and verified via `maxminddb.Open` + `Verify()`, and atomically renamed into place under an exclusive `.lock` file.

## What your application must still do

- Configure `Middleware.Proxies` in `go.laravel.com` with only the exact proxy IPs/CIDRs in front of your application.
- Configure `LOCATION_CLOUDFLARE_TRUSTED_PROXIES` with only your Cloudflare or edge proxy CIDRs before enabling the `cloudflare` driver.
- Supply your own MaxMind `.mmdb` file and license key; never commit GeoLite2 databases to public repositories.
- Rate-limit endpoints that trigger external geolocation API calls so untrusted traffic cannot exhaust third-party provider quotas.
