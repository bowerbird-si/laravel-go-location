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
5. **Request latency** against hung upstream providers, stalled TLS handshakes, or unbounded
   fallback chains.

## Trust boundaries

- **Untrusted:** incoming HTTP request headers (`X-Forwarded-For`, `Forwarded`, `CF-IP*`),
  application-supplied IP strings derived from user input, remote HTTP geolocation API responses
  (status, headers, redirects, body), downloaded `.tar.gz` archives, and `.mmdb` database bytes.
- **Trusted:** application configuration and environment variables, the `go.laravel.com` web
  kernel's `Middleware.TrustedProxies` trusted-proxy evaluation (`*web.Request.IP()`), explicitly
  configured `Cloudflare.TrustedProxies` CIDRs, an application-owned MaxMind cache directory with
  trusted ancestors, and operator-provisioned local/shared `.mmdb` files.

## Threats and mitigations

### 1. SSRF and outbound HTTP security

- **IP interpolation injection:** Every HTTP driver and MaxMind web lookup validates the IP with
  `netip.ParseAddr` (rejecting zones, control characters, `/`, `?`, `#`, `@`, `%`, and hostnames)
  before formatting the canonical IP into the URL path or query.
- **Redirect pivoting:** Lookup clients refuse all redirects (`CheckRedirect` returns
  `http.ErrUseLastResponse`). `MaxMindDriver.Update` supports at most one HTTPS redirect handoff for
  presigned downloads; the follow-up request enforces HTTPS, uses the same verified dial policy, and
  omits the original license key, `Authorization` header, and `Referer`.
- **Private-network dialing & DNS rebinding:** The default safe dialer resolves DNS via
  `net.DefaultResolver.LookupIPAddr`, validates every resolved address against the IANA
  special-purpose egress policy (blocking loopback, private RFC 1918 / ULA, link-local, cloud
  metadata, unspecified, multicast, carrier-grade NAT per RFC 6598, benchmarking, documentation,
  NAT64/6to4 translation, and IPv4-mapped equivalents), and dials the verified IP literal directly
  to close TOCTOU DNS rebinding windows. `AllowPrivateTargets` is disabled by default and reserved
  for explicit tests or private internal mirrors. Custom `http.Transport` values own their own
  dialing, proxy routing, and cancellation.
- **URL scheme and credential transport:** Custom base URLs and MaxMind download URLs require `http`
  or `https` schemes with a non-empty host and no embedded userinfo. Requests that transmit provider
  credentials (tokens, license keys, or Basic Auth) require `https`. Token-free default endpoints
  for `ip_api` and `geo_plugin` use plain HTTP, which exposes looked-up IPs on the wire and allows
  on-path tampering; use HTTPS providers or local MaxMind for confidential or tamper-resistant
  lookups.

### 2. Header spoofing

- **Forwarded headers (`X-Forwarded-For`, `Forwarded`):** Neither the core package nor
  `laravellocation` parses `X-Forwarded-For`, `Forwarded`, `X-Real-IP`, or `CF-Connecting-IP`.
  In `laravellocation`, the client IP comes solely from `*web.Request.IP()`, which enforces the
  framework's `Middleware.TrustedProxies` configuration. In the core package, `RequestFromHTTP` falls back
  only to the direct peer IP from `r.RemoteAddr`.
- **Cloudflare `CF-IP*` headers:** `CloudflareDriver` fails closed by default and refuses `CF-*`
  headers unless the direct peer (`Request.PeerAddr`) matches a configured `TrustedProxies` CIDR, or
  `TrustAllProxies` / `Request.TrustedProxy` is explicitly enabled. The driver rejects repeated
  `CF-*` values under the same or duplicate header keys, rejects values containing CR or LF, and
  requires a two-letter ASCII country code excluding `XX` (and `T1`).
- **Default testing mode:** `TestingEnabled` defaults to `false` with an empty `TestingIP` so
  unconfigured production deployments never attribute visitors to a fixed address.
- **Test fake outside testing:** `laravellocation` rejects `locationtest.Fake` and `Fake.AsDriver()`
  in `Config.Resolver` or driver chains at startup unless `APP_ENV=testing`.

### 3. Secret leakage in errors and logs

- HTTP errors returned by drivers expose only a safe error category. `SanitizeError` keeps only
  the URL origin (`scheme://host`) and a safe category, discarding paths, queries, fragments, and
  userinfo. `RedactURL` strips userinfo and fragments and redacts query values outside the public
  allowlist (`fields`, `ip`, `edition_id`, `suffix`).
- Credential-bearing drivers, `MaxMindConfig`, `laravellocation.Config`, and `*location.Manager`
  provide credential-free JSON (`MarshalJSON`), formatted strings (`String`/`GoString`), and
  structured logs (`LogValue`).
- MaxMind download errors never echo raw upstream response bodies or license keys.

### 4. Unbounded responses, timeouts, and archive / MMDB parsing

- **Response size caps:** JSON geolocation API responses are capped with `io.LimitReader` (default
  1 MiB; over-limit responses return `ErrResponseTooLarge` and trigger fallback). MaxMind archive
  downloads are capped (default 256 MiB) and extracted `.mmdb` files are capped (default 512 MiB)
  against decompression bombs.
- **Context deadlines, TLS handshakes, and total timeout:** Built-in HTTP drivers honor `ctx`,
  per-request `Timeout` (default 3s), `ConnectTimeout` (default 3s), `TLSHandshakeTimeout`
  (bounded by `min(ConnectTimeout, Timeout)`), `ResponseHeaderTimeout`, and `Manager`
  `TotalTimeout`. Dialed sockets close on context cancellation so stalled handshakes do not leak
  connections. Custom drivers and transports must honor `ctx` themselves.
- **Tar archive extraction (`MaxMind.Update`):** Accepts only validated relative directories and
  regular files; rejects non-regular entries (symlinks, hardlinks, devices, FIFOs), path traversal
  (`..`, absolute paths, Windows separators, NUL bytes), and oversized entries. Extracts into a
  private temporary file in the target directory, verifies it with `maxminddb.Open` + `Verify()`,
  and atomically renames it under an exclusive `.lock` file. Sidecar `.version` and `.checked`
  files are written via temporary file + rename; on Unix, `.version` reads (bounded to 64 bytes)
  and `.lock` opens refuse symlinks (`O_NOFOLLOW`) and require regular files. Database type is
  checked against `LocalType`. Note that `Verify()` runs synchronously under the lookup lock and
  portable locking on non-Unix platforms is process-local.
- **Binary `.mmdb` parsing:** Delegated to the pure-Go ISC-licensed
  `github.com/oschwald/maxminddb-golang/v2` reader.

## Fuzz targets

- `FuzzParseDriverResponses` — JSON hydration across all HTTP drivers.
- `FuzzCloudflareHeaders` — `CF-IP*` header parsing, repeated headers, peer/CIDR matching, and trusted-proxy gating.
- `FuzzMaxMindDB` — `.mmdb` binary parsing and lookup decoding.
- `FuzzMaxMindWebJSON` — MaxMind GeoIP2 web service JSON decoding and locale fallback.
- `FuzzExtractMMDBArchive` — gzip/tar `.mmdb` archive extraction hardening.
- `FuzzValidateIP` — IP validation, driver URL construction, and URL/error redaction.

## Application responsibilities

- Configure `Middleware.TrustedProxies` in `go.laravel.com` accurately for your reverse proxy topology.
- Configure `Cloudflare.TrustedProxies` with only your edge proxy / Cloudflare IP ranges before
  enabling the Cloudflare driver, and ensure that edge proxy strips or overwrites client-supplied
  `CF-IP*` headers.
- Place `MaxMind.LocalPath` in an application-owned directory with trusted parent directories.
- Supply your own MaxMind `.mmdb` file and license key; never commit GeoLite2 databases to public
  repositories.
- Rate-limit endpoints that trigger external geolocation lookups to protect provider quotas.
