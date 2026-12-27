# Security

Review the trust boundaries, SSRF defenses, header-spoofing protections, secret redaction guarantees, and archive validation enforced by `laravel-go-location`.

For reporting vulnerabilities privately, see the [security policy](../SECURITY.md). The detailed threat model lives in [`design/threat-model.md`](../design/threat-model.md).

## SSRF and outbound HTTP protections

- **Strict IP validation:** Every HTTP geolocation driver and the MaxMind web service validate the IP with `location.ValidateIP` (`netip.ParseAddr`, rejecting zone IDs, control characters, `/`, `?`, `#`, `@`, and hostnames) before formatting the request URL.
- **Redirect policy:** Lookups refuse all redirects. `MaxMindDriver.Update` can follow at most one HTTPS redirect to a presigned download URL; the follow-up request enforces HTTPS, uses the same outbound dial policy, and omits the original license key, `Authorization` header, and `Referer`.
- **Verified DNS dialing:** Unless `AllowPrivateTargets` is explicitly enabled (or a custom `http.Transport` is supplied), the default dialer resolves DNS, verifies every returned address is global unicast outside blocked IANA special-purpose ranges (including loopback, RFC 1918/ULA private ranges, link-local and cloud metadata ranges, carrier-grade NAT per RFC 6598, benchmarking, documentation, address translation, and IPv4-mapped equivalents), and dials the verified IP literal directly to prevent DNS rebinding.
- **URL and credential transport validation:** Custom base URLs and MaxMind download URLs must use `http` or `https`, specify a non-empty host, and carry no embedded userinfo. Every request that sends provider credentials (API tokens, license keys, or Basic Auth) requires `https`. Token-free default endpoints for `ip_api` and `geo_plugin` use plain HTTP, which exposes looked-up IPs in transit and allows on-path tampering; choose an HTTPS driver or local MaxMind database when confidentiality or response integrity matters.
- **Deadlines, TLS handshakes, and response size caps:** Built-in HTTP drivers honor `context.Context` deadlines, `HTTPTimeout` (default `3s`), `HTTPConnectTimeout` (default `3s`), bounded `TLSHandshakeTimeout` and `ResponseHeaderTimeout`, `Manager` `TotalTimeout`, and `MaxResponseBytes` (default 1 MiB for JSON responses). Dialed connections close when the lookup context cancels so stalled TLS handshakes release resources promptly. Custom `http.Transport` and `location.Driver` implementations own their own dialing, proxy routing, and context cancellation.

## Trusted proxies and header spoofing

- **Forwarded headers (`X-Forwarded-For`, `Forwarded`):** Neither `location` nor `laravellocation` parses forwarded headers. `laravellocation.GetForRequest` reads `*web.Request.IP()`, which delegates forwarded-header evaluation strictly to `go.laravel.com`'s `Middleware.TrustedProxies`. Core `location.RequestFromHTTP` falls back only to the direct peer IP from `r.RemoteAddr`.
- **Cloudflare `CF-IP*` headers:** `CloudflareDriver` fails closed by default. It refuses to read `CF-IP*` headers unless the direct peer matches `CloudflareConfig.TrustedProxies`, or `TrustAllProxies` / `Request.TrustedProxy` is explicitly opted in. The driver rejects repeated `CF-*` header values and values containing CR or LF, and requires a two-letter ASCII country code excluding `XX`.
- **Safe defaults:** `TestingEnabled` defaults to `false`, and registration rejects `locationtest.Fake` and drivers returned by `Fake.AsDriver()` in `Config.Resolver` or driver chains outside `APP_ENV=testing`.

## Secret redaction

- `location.RedactURL` strips userinfo and fragments and redacts query values except for `fields`, `ip`, `edition_id`, and `suffix`.
- `location.SanitizeError` retains only the HTTP origin (`scheme://host`) and a safe error category, omitting paths, query strings, fragments, and userinfo.
- Credential-bearing drivers, `MaxMindConfig`, `laravellocation.Config`, and `*location.Manager` provide credential-free output for JSON (`MarshalJSON`), formatted strings (`String`/`GoString`), and structured logs (`LogValue`).
- `MaxMindDriver.Update` never echoes upstream response bodies or license keys into errors.

## Archive and `.mmdb` hardening

- `MaxMindDriver.Update` caps downloaded `.tar.gz` archives at `MaxArchiveBytes` (default 256 MiB) and decompressed `.mmdb` output at `MaxDatabaseBytes` (default 512 MiB), including trailing gzip padding.
- Tar extraction accepts only validated relative directory and regular-file entries, rejecting `..` traversal, absolute paths, symlinks, hardlinks, and device/FIFO entries.
- Candidate `.mmdb` files are written to a private temporary file in the destination directory, opened and verified via `maxminddb.Open` + `Verify()`, checked against `LocalType` (`city` vs `country`), and atomically renamed into place under an exclusive `.lock` file. Sidecar `.version` and `.checked` metadata files are atomically replaced via temporary files; on Unix, `.version` reads (bounded to 64 bytes) and `.lock` opens refuse symlinks (`O_NOFOLLOW`).

## What your application must still do

- Configure `Middleware.TrustedProxies` in `go.laravel.com` with only the exact proxy IPs/CIDRs in front of your application.
- Configure `LOCATION_CLOUDFLARE_TRUSTED_PROXIES` with only your Cloudflare or edge proxy CIDRs before enabling the `cloudflare` driver, and ensure your trusted edge proxy strips or overwrites client-supplied `CF-IP*` headers before forwarding requests.
- Place `MaxMind.LocalPath` in an application-owned directory with trusted parent directories.
- Supply your own MaxMind `.mmdb` file and license key; never commit GeoLite2 databases to public repositories.
- Rate-limit endpoints that trigger external geolocation API calls so untrusted traffic cannot exhaust third-party provider quotas.
