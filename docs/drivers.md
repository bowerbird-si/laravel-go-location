# Drivers

`laravel-go-location` ships ten built-in drivers matching `stevebauman/location` v7.8.2: eight HTTP geolocation APIs, Cloudflare request headers, and MaxMind GeoIP2 (local `.mmdb` and web service).

## Driver summary

| Config name | Core type | Transport | Credentials / setup |
| --- | --- | --- | --- |
| `ip_api` | `location.IpApiDriver` | HTTP (`ip-api.com`) | None (default primary) |
| `ip_api_pro` | `location.IpApiProDriver` | HTTPS (`pro.ip-api.com`) | `IP_API_TOKEN` |
| `ip_info` | `location.IpInfoDriver` | HTTPS (`ipinfo.io`) | Optional `IPINFO_TOKEN` |
| `ip_info_lite` | `location.IpInfoLiteDriver` | HTTPS (`api.ipinfo.io/lite`) | Optional `IPINFO_TOKEN` |
| `ip_data` | `location.IpDataDriver` | HTTPS (`api.ipdata.co`) | `IPDATA_TOKEN` |
| `ip2locationio` | `location.Ip2LocationIODriver` | HTTPS (`api.ip2location.io`) | `IP2LOCATIONIO_TOKEN` |
| `geo_plugin` | `location.GeoPluginDriver` | HTTP (`www.geoplugin.net`) | None |
| `kloudend` | `location.KloudendDriver` | HTTPS (`ipapi.co`) | Optional `KLOUDEND_TOKEN` |
| `cloudflare` | `location.CloudflareDriver` | Request headers (`CF-IP*`) | `LOCATION_CLOUDFLARE_TRUSTED_PROXIES` |
| `maxmind` | `location.MaxMindDriver` | Local `.mmdb` or GeoIP2 HTTPS | Local `.mmdb` file or `MAXMIND_WEB_USER_ID` + `MAXMIND_LICENSE_KEY` |

When a driver returns an error, a non-2xx HTTP response, invalid JSON, or an empty `Position`, `Manager` advances to the next configured fallback driver until one succeeds or the lookup deadline expires.

## HTTP drivers

All eight HTTP drivers share `location.HTTPConfig`:

- **IP validation:** every IP is parsed with `location.ValidateIP` (`netip.ParseAddr` without zone IDs) before URL construction.
- **Timeouts:** per-request `Timeout` (default `3s`) and `ConnectTimeout` (default `3s`), further capped by any active `context.Context` deadline or `Manager` `TotalTimeout`.
- **Size cap:** response bodies are capped at `MaxResponseBytes` (default 1 MiB); larger responses fail with `location.ErrResponseTooLarge` and fall back.
- **No redirects or private dials:** redirects are refused and resolved DNS addresses are verified before dialing (see [Security](security.md)).

## Cloudflare driver

`CloudflareDriver` reads `CF-IPCountry` and optional Managed Transform headers (`CF-IPCity`, `CF-IPLatitude`, `CF-IPLongitude`, `CF-Region`, `CF-Region-Code`, `CF-Postal-Code`, `CF-Timezone`).

- Unknown (`XX`), Tor (`T1`), and missing `CF-IPCountry` values return not-found and fall back to the next driver.
- Header values containing CR or LF characters are rejected.
- **Trusted proxy check:** `CloudflareDriver` refuses `CF-*` headers unless the direct peer (`Request.PeerAddr`) matches `CloudflareConfig.TrustedProxies`, or `TrustAllProxies` / `Request.TrustedProxy` is explicitly enabled. Set `LOCATION_CLOUDFLARE_TRUSTED_PROXIES` to your reverse proxy or Cloudflare CIDRs and configure your edge proxy to strip or overwrite client-supplied `CF-IP*` headers before using this driver in production.

## MaxMind driver

`MaxMindDriver` reads local `.mmdb` files using the pure-Go [`laravel-go-mmdb`](https://github.com/bowerbird-si/laravel-go-mmdb) reader, or queries the MaxMind GeoIP2 City web service over HTTPS with HTTP Basic Auth.

No GeoLite2 database is bundled in this module. Supply your own `.mmdb` file or download one with `location:update`.

### Local database mode (default)

- Set `MAXMIND_LOCAL_TYPE=city` (default) for City databases or `MAXMIND_LOCAL_TYPE=country` for Country databases.
- Set `MAXMIND_LOCAL_PATH` to the `.mmdb` file path (defaults to `<BasePath>/database/maxmind/GeoLite2-City.mmdb` in `laravellocation`).
- Set `MAXMIND_WEB_LOCALES` (comma-separated, e.g. `de,en`) to choose localized names. English (`en`) is appended automatically when missing so names fall back to English when a localized entry is absent.

### Web service mode

Set `MAXMIND_WEB_ENABLED=true`, `MAXMIND_WEB_USER_ID`, and `MAXMIND_LICENSE_KEY`. Requests go to `https://{MAXMIND_WEB_HOST}/geoip/v2.1/city/{ip}` (default host `geoip.maxmind.com`) with HTTP Basic Auth and `NormalizeLocales` applied to the JSON response.

### Shared storage disk and `location:update`

In multi-instance deployments, set `MAXMIND_STORAGE_DISK` to a configured Laravel storage disk (for example `s3` or `local`):

1. Run `location:update` on one worker or release step. `MaxMindDriver.Update` downloads the `.tar.gz` archive (capped at 256 MiB by default), rejects unsafe archive entries, extracts the `.mmdb` file (capped at 512 MiB), verifies it with `mmdb.Open` + `Verify()`, installs it atomically under a `.lock` file, and publishes it to `MAXMIND_STORAGE_PATH`.
2. Application instances check `MAXMIND_STORAGE_PATH` once per `MAXMIND_STORAGE_TTL` (default `3600s`), read the object and refresh their local cache atomically when its content changes.
3. If the shared storage disk is temporarily unreachable, instances continue serving from their last valid local `.mmdb` file.


Use exactly one regular `.mmdb` file per gzip archive. After the tar end marker only zero padding is accepted. The supported database types are `GeoLite2-City` and `GeoIP2-City` in city mode, and `GeoLite2-Country` and `GeoIP2-Country` in country mode.

The driver reuses an in-memory reader. Install updates by atomic replacement. A failed verification leaves the previous database in place. Go keeps up to eight readers per process. Opening a ninth path evicts the least recently used reader. Each lookup checks file identity, size and modification time.

Each refresh reads the shared object once, even if its timestamp is unchanged. Set the TTL with that transfer cost in mind. The local `.version` file contains the lowercase SHA-256 digest of the installed bytes. Two publishers can write during the same second without hiding a change.

## Custom drivers

Implement `location.Driver` (and optionally `location.Updatable`) and register it by name in `laravellocation.Config.Drivers` or pass it directly to `location.NewManager`:

```go
type StaticDriver struct{}

func (StaticDriver) Name() string { return "static" }

func (StaticDriver) Lookup(_ context.Context, _ location.Request) (location.Position, bool, error) {
	return location.Position{CountryCode: "GB", CityName: "Exampleford"}, true, nil
}
```
