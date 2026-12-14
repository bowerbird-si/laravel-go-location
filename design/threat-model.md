# Threat model: laravel-go-location

## Scope and assets

`laravel-go-location` resolves IP addresses to geographic positions via pluggable drivers: external
HTTP geolocation APIs (`ip-api`, `ip-api-pro`, `ipinfo`, `ipinfo-lite`, `ipdata`, `ip2location.io`,
`geoplugin`, `kloudend`, MaxMind GeoIP2 Web Service), proxy-injected headers (`cloudflare`), and
local MaxMind `.mmdb` databases (`maxmind`, including optional shared-storage refresh and `.tar.gz`
updates).

Assets protected by this package:

1. **Internal network and cloud metadata endpoints** against Server-Side Request Forgery (SSRF) via
   caller-supplied IP inputs, misconfigured URLs, HTTP redirects, or DNS rebinding.
2. **Location integrity** against HTTP header spoofing (`X-Forwarded-For`, `Forwarded`, `CF-IP*`)
   by untrusted direct clients.
3. **API tokens and MaxMind license keys** against leakage into error strings, logs, debug
   formatting, or redirect targets.
4. **Host filesystem and memory** against malicious or corrupted `.tar.gz` / `.mmdb` files and
   unbounded HTTP responses.
5. **Request latency** against hung upstream providers or unbounded fallback chains.

## Trust boundaries

- **Untrusted:** incoming HTTP request headers (`X-Forwarded-For`, `Forwarded`, `CF-IP*`),
  application-supplied IP strings derived from user input, remote HTTP geolocation API responses
  (status, headers, redirects, body), downloaded `.tar.gz` archives, and `.mmdb` database bytes.
- **Trusted:** application configuration and environment variables, the `go.laravel.com` web
  kernel's `Middleware.Proxies` trusted-proxy evaluation (`*web.Request.IP()`), explicitly
  configured `Cloudflare.TrustedProxies` CIDRs, and operator-provisioned local/shared `.mmdb` files.

## Threats and mitigations

### 1. SSRF and URL injection

- **IP interpolation injection:** Every HTTP driver and MaxMind web lookup validates the IP with
  `netip.ParseAddr` (rejecting zones, whitespace, `/`, `?`, `#`, `@`, `%`, hostnames, and control
  characters) before formatting the canonical IP into the URL path or query.
- **Redirect pivoting:** Outbound HTTP clients reject all redirects by default (`CheckRedirect`
  returns `http.ErrUseLastResponse`), preventing a compromised or MITM upstream from redirecting a
  request to loopback, RFC 1918, link-local, or cloud metadata (`169.254.169.254`) endpoints or
  exfiltrating API keys and Basic Auth headers to third-party hosts.
- **Private-network dialing & DNS rebinding:** The default safe dialer resolves DNS via
  `net.DefaultResolver.LookupIPAddr`, validates every resolved address, and refuses to dial
  loopback, private (RFC 1918 / ULA), link-local, unspecified, multicast, CGNAT (`100.64.0.0/10`),
  or IPv4-mapped IPv6 equivalents. It dials the verified IP literal directly to close TOCTOU DNS
  rebinding windows. `AllowPrivateTargets` is disabled by default and reserved for explicit tests or
  private internal mirrors.
- **URL scheme and host validation:** Custom base URLs and MaxMind download URLs require `http` or
  `https` schemes with a non-empty host and no embedded userinfo.

### 2. Header spoofing

- **Forwarded headers (`X-Forwarded-For`, `Forwarded`):** Neither the core package nor
  `laravellocation` parses `X-Forwarded-For`, `Forwarded`, `X-Real-IP`, or `CF-Connecting-IP`.
  In `laravellocation`, the client IP comes solely from `*web.Request.IP()`, which enforces the
  framework's `Middleware.Proxies` configuration. In the core package, `RequestFromHTTP` falls back
  only to the direct peer IP from `r.RemoteAddr`.
- **Cloudflare `CF-IP*` headers:** Unlike PHP `stevebauman/location`, which reads `CF-IPCountry`
  and related headers unconditionally from any request, `CloudflareDriver` fails closed by default:
  it refuses `CF-*` headers unless the direct peer (`Request.PeerAddr`) matches a configured
  `TrustedProxies` CIDR, or `TrustAllProxies` / `Request.TrustedProxy` is explicitly enabled.
  Header values containing CR/LF control characters are rejected.
- **Default testing mode:** PHP defaults `location.testing.enabled` to `true` with a hardcoded
  public IP. Go defaults `Testing.Enabled` to `false` so unconfigured production deployments never
  silently attribute all visitors to a fixed address.
- **Test fake outside testing:** `laravellocation` rejects `locationtest.Fake` at startup unless
  `APP_ENV=testing`.

### 3. Secret leakage in errors and logs

- All HTTP client errors (`*url.Error`) are sanitized with `RedactURL` before returning: userinfo
  and sensitive query parameters (`key`, `token`, `api-key`, `api_key`, `license_key`, `apikey`,
  `secret`, `password`) are replaced with `REDACTED`.
- All driver structs and `laravellocation.Config` implement `String()`, `GoString()`, and
  `slog.LogValuer` (`LogValue()`) omitting or redacting tokens, license keys, and Basic Auth
  credentials.
- MaxMind download errors never echo raw upstream response bodies or license keys.

### 4. Unbounded responses, timeouts, and archive / MMDB parsing

- **Response size caps:** JSON geolocation API responses are capped with `io.LimitReader` (default
  1 MiB; over-limit responses return `ErrResponseTooLarge` and trigger fallback). MaxMind archive
  downloads are capped (default 256 MiB) and extracted `.mmdb` files are capped (default 512 MiB)
  against decompression bombs.
- **Context deadlines and total timeout:** Every driver honors `ctx`, per-request `Timeout`
  (default 3s), `ConnectTimeout` (default 3s), and `Manager` `TotalTimeout`. Each driver's timeout
  and dial timeout are bounded by the remaining lookup budget; expired contexts stop fallback
  execution immediately.
- **Tar archive extraction (`MaxMind.Update`):** Rejects non-regular entries (symlinks, hardlinks,
  devices, FIFOs), path traversal (`..`, absolute paths, clean-path mismatches), and oversized
  entries. Extracts into a private temporary file in the target directory, validates it by opening
  with `github.com/oschwald/maxminddb-golang/v2`, and replaces the target atomically via rename
  under an exclusive `.lock` file.
- **Binary `.mmdb` parsing:** Delegated to the pure-Go ISC-licensed
  `github.com/oschwald/maxminddb-golang/v2` reader; fuzz-tested against malformed inputs.

## Fuzz targets

- `FuzzParseDriverResponses` — JSON hydration across all HTTP drivers.
- `FuzzCloudflareHeaders` — `CF-IP*` header parsing and trusted-proxy gating.
- `FuzzMaxMindDB` — `.mmdb` binary parsing and lookup decoding.
- `FuzzExtractMMDBArchive` — gzip/tar `.mmdb` archive extraction hardening.

## Application responsibilities

- Configure `Middleware.Proxies` in `go.laravel.com` accurately for your reverse proxy topology.
- Configure `Cloudflare.TrustedProxies` with only your edge proxy / Cloudflare IP ranges before
  enabling the Cloudflare driver.
- Supply your own MaxMind `.mmdb` file and license key; never commit GeoLite2 databases to public
  repositories.
- Rate-limit endpoints that trigger external geolocation lookups to protect provider quotas.
