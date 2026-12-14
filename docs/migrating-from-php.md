# Migrating from PHP

Map `stevebauman/location` v7.8.2 facade calls, drivers, config keys, fakes, and console commands to `laravel-go-location`, and review every deliberate difference.

## Side-by-side examples

### Route lookup

PHP:

```php
use Stevebauman\Location\Facades\Location;

Route::get('/country', function () {
    $position = Location::get();

    return $position ? $position->countryCode : 'Country unavailable';
});
```

Go (`laravellocation`):

```go
route.Get("/country", func(r *web.Request) *web.Response {
	position, ok := laravellocation.GetForRequest(r)
	if !ok {
		return web.Text("Country unavailable")
	}
	return web.Text(position.CountryCode)
})
```

### Testing with a fake

PHP:

```php
Location::fake([
    '192.0.2.*' => Position::make(['countryCode' => 'GB']),
]);

$position = Location::get('192.0.2.10');
```

Go (`locationtest` + `laravellocation`):

```go
fake := locationtest.NewFake(map[string]location.Position{
	"192.0.2.*": {CountryCode: "GB"},
})

pkg := laravellocation.New(func(cfg *laravellocation.Config) {
	cfg.Resolver = fake
})
```

## API mapping

| PHP (`stevebauman/location`) | Go (`location` / `laravellocation` / `locationtest`) |
| --- | --- |
| `Location::get()` | `laravellocation.GetForRequest(r)` |
| `Location::get($ip)` | `laravellocation.Get(ctx, ip)` or `laravellocation.GetForRequestIP(r, ip)` |
| `Location::drivers()` | `laravellocation.Drivers(ctx)` or `manager.Drivers()` |
| `Location::setDriver($driver)` | `manager.SetDriver(driver)` |
| `Location::resolveRequestUsing($cb)` | `manager.ResolveRequestUsing(fn)` |
| `Location::fake($responses)` | `locationtest.NewFake(responses)` or `locationtest.NewFakeOrdered(rules)` |
| `Position::make($attrs)` | `location.MakePosition(attrs)` or `location.Position{...}` |
| `$position->isEmpty()` | `position.IsEmpty()` |
| `$position->toArray()` | `position.ToMap()` |
| `HttpDriver::resolveHttpBy($cb)` | `location.HTTPConfig{HTTPClient: customClient}` |
| `php artisan location:update` | `location:update` command registered by `laravellocation.New()` |
| `DriverDoesNotExistException` | `errors.Is(err, location.ErrDriverNotFound)` |

## Config key mapping

| PHP `config/location.php` | Go `laravellocation.Config` | Environment variable |
| --- | --- | --- |
| `driver` | `Driver` | `LOCATION_DRIVER` |
| `fallbacks` | `Fallbacks` | `LOCATION_FALLBACKS` |
| `http.timeout` | `HTTPTimeout` | `LOCATION_HTTP_TIMEOUT` |
| `http.connect_timeout` | `HTTPConnectTimeout` | `LOCATION_HTTP_CONNECT_TIMEOUT` |
| `total_timeout` | `TotalTimeout` | `LOCATION_TOTAL_TIMEOUT` |
| `testing.enabled` | `TestingEnabled` | `LOCATION_TESTING` |
| `testing.ip` | `TestingIP` | `LOCATION_TESTING_IP` |
| `maxmind.license_key` | `MaxMind.LicenseKey` | `MAXMIND_LICENSE_KEY` |
| `maxmind.web.enabled` | `MaxMind.WebEnabled` | `MAXMIND_WEB_ENABLED` |
| `maxmind.web.user_id` | `MaxMind.WebUserID` | `MAXMIND_WEB_USER_ID` |
| `maxmind.web.locales` | `MaxMind.Locales` | `MAXMIND_WEB_LOCALES` |
| `maxmind.web.options.host` | `MaxMind.WebHost` | `MAXMIND_WEB_HOST` |
| `maxmind.local.type` | `MaxMind.LocalType` | `MAXMIND_LOCAL_TYPE` |
| `maxmind.local.path` | `MaxMind.LocalPath` | `MAXMIND_LOCAL_PATH` |
| `maxmind.local.url` | `MaxMind.DownloadURL` | `MAXMIND_LOCAL_URL` |
| `maxmind.storage.disk` | `MaxMind.StorageDisk` | `MAXMIND_STORAGE_DISK` |
| `maxmind.storage.path` | `MaxMind.StoragePath` | `MAXMIND_STORAGE_PATH` |
| `maxmind.storage.ttl` | `MaxMind.StorageTTL` | `MAXMIND_STORAGE_TTL` |
| `ip_api.token` | `IpApiToken` | `IP_API_TOKEN` |
| `ipinfo.token` | `IpInfoToken` | `IPINFO_TOKEN` |
| `ipdata.token` | `IpDataToken` | `IPDATA_TOKEN` |
| `ip2locationio.token` | `Ip2LocationIOToken` | `IP2LOCATIONIO_TOKEN` |
| `kloudend.token` | `KloudendToken` | `KLOUDEND_TOKEN` |

## Deliberate differences from PHP

Every `diverged` entry in [`parity.toml`](../parity.toml):

1. **Testing mode defaults to disabled (`request.testing_default`):** `TestingEnabled` defaults to `false` with an empty `TestingIP`. Set `LOCATION_TESTING=true` and an explicit `LOCATION_TESTING_IP` when you want local development lookups to use a fixed address.
2. **Cloudflare driver requires trusted proxy verification (`driver.cloudflare.trusted_proxy`):** `CloudflareDriver` ignores `CF-IP*` headers unless the direct peer matches `CloudflareConfig.TrustedProxies` (configured via `LOCATION_CLOUDFLARE_TRUSTED_PROXIES`), or `TrustAllProxies` / `Request.TrustedProxy` is explicitly set, rejects repeated `CF-*` header values, and requires a two-letter ASCII country code excluding `XX`.
3. **IPinfo uses HTTPS (`driver.ip_info`):** `IpInfoDriver` defaults to `https://ipinfo.io` and requires HTTPS whenever a token is configured.
4. **Typed `Position` struct (`position.custom_class`):** Go returns a typed `location.Position` value rather than instantiating a configured subclass name. Wrap a `location.Driver` to normalize or enrich returned positions.
5. **Primary replacement preserves fallbacks (`manager.set_driver`):** `Manager.SetDriver` replaces the primary driver while keeping configured fallbacks and updating `Drivers()` to reflect the new primary.
6. **Immutable driver chains (`manager.set_default_driver`):** Construct driver chains through `NewManager` or `laravellocation.New` and swap the primary driver with `SetDriver` rather than re-reading mutable global configuration.
7. **No runtime `Macroable` injection (`manager.macroable`):** Extend lookup behaviour in Go by implementing `location.Driver` or wrapping `laravellocation.Resolver` with plain helper functions.
8. **Standard `http.Header` map (`request.get_header`):** `Request.Headers` exposes Go's `http.Header` map directly instead of a PHP accessor with a caller-supplied default.
9. **Typed `Driver.Lookup` (`http.process`):** Go HTTP drivers return a typed `(Position, bool, error)` directly from `Lookup` rather than an untyped intermediate map.
10. **Typed MaxMind web options (`driver.maxmind.web_options`):** `MaxMindConfig` exposes typed `WebHost`, `Locales`, `HTTP`, and `LicenseKey` fields rather than an untyped Guzzle options array or duplicate `web.license_key` alias.
11. **Environment and struct configuration (`provider.publish_config`):** Laravel for Go configures packages via environment variables and typed `Config` structs instead of publishing a PHP `config/location.php` file.

## Migration traps

- **Blank `LOCATION_FALLBACKS=`:** Laravel for Go treats an empty env value as unset, keeping the four default fallbacks. Set `LOCATION_FALLBACKS=none` to disable fallbacks via environment variables.
- **Unset `Position` fields:** Optional `Position` fields are empty strings (`""`) in Go rather than nullable pointers; `Position.ToMap()` emits `nil` for empty optional fields when serializing to a PHP-compatible map.
- **Return value on miss:** `Get` and `GetForRequest` return `(location.Position, bool)` instead of `Position|false`; always check `ok` before reading `position` fields.
