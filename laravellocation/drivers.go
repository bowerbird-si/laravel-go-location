package laravellocation

import (
	"reflect"

	"github.com/bowerbird-si/laravel-go-location"
)

func (c Config) managerOptions() ([]location.ManagerOption, error) {
	if err := c.validateSettings(); err != nil {
		return nil, err
	}
	proxies, trustAll, err := location.ParseTrustedProxies(c.CloudflareTrustedProxies...)
	if err != nil {
		return nil, err
	}
	http := location.HTTPConfig{
		Timeout: c.HTTPTimeout, ConnectTimeout: c.HTTPConnectTimeout, MaxResponseBytes: c.HTTPMaxResponseBytes,
		HTTPClient: c.HTTPClient, AllowPrivateTargets: c.AllowPrivateTargets,
	}
	config := func(token string) location.HTTPDriverConfig {
		return location.HTTPDriverConfig{Token: token, HTTP: http}
	}
	drivers := map[string]location.Driver{
		"ip_api":        location.IpApiDriver(config("")),
		"ip_api_pro":    location.IpApiProDriver(config(c.IpApiToken)),
		"ip_info":       location.IpInfoDriver(config(c.IpInfoToken)),
		"ip_info_lite":  location.IpInfoLiteDriver(config(c.IpInfoToken)),
		"ip_data":       location.IpDataDriver(config(c.IpDataToken)),
		"ip2locationio": location.Ip2LocationIODriver(config(c.Ip2LocationIOToken)),
		"geo_plugin":    location.GeoPluginDriver(config("")),
		"kloudend":      location.KloudendDriver(config(c.KloudendToken)),
		"cloudflare": location.CloudflareDriver{Config: location.CloudflareConfig{
			TrustedProxies: proxies, TrustAllProxies: trustAll,
		}},
		"maxmind": location.MaxMindDriver{Config: c.MaxMind.driverConfig(http)},
	}
	for name, driver := range c.Drivers {
		drivers[name] = driver
	}
	primary, err := namedDriver(drivers, c.Driver)
	if err != nil {
		return nil, err
	}
	fallbacks := make([]location.Driver, 0, len(c.Fallbacks))
	for _, name := range c.Fallbacks {
		driver, err := namedDriver(drivers, name)
		if err != nil {
			return nil, err
		}
		fallbacks = append(fallbacks, driver)
	}
	options := []location.ManagerOption{
		location.WithDriver(primary),
		location.WithFallbacks(fallbacks...),
		location.WithTesting(c.TestingEnabled, c.TestingIP),
	}
	if c.TotalTimeout != nil {
		options = append(options, location.WithTotalTimeout(*c.TotalTimeout))
	}
	return options, nil
}

func namedDriver(drivers map[string]location.Driver, name string) (location.Driver, error) {
	d := drivers[name]
	if name == "" || nilValue(d) {
		return nil, &location.Error{Kind: location.ErrDriverNotFound, Driver: name, Op: "configure"}
	}
	return d, nil
}

func nilValue(v any) bool {
	switch value := reflect.ValueOf(v); value.Kind() {
	case reflect.Invalid:
		return true
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return value.IsNil()
	default:
		return false
	}
}

func (c MaxMindConfig) driverConfig(http location.HTTPConfig) location.MaxMindConfig {
	cfg := location.MaxMindConfig{
		LicenseKey: c.LicenseKey, WebEnabled: c.WebEnabled, WebUserID: c.WebUserID,
		Locales: c.Locales, WebHost: c.WebHost, WebBaseURL: c.WebBaseURL,
		LocalType: c.LocalType, LocalPath: c.LocalPath, DownloadURL: c.DownloadURL,
		StoragePath: c.StoragePath, StorageTTL: c.StorageTTL, HTTP: http,
		MaxArchiveBytes: c.MaxArchiveBytes, MaxDatabaseBytes: c.MaxDatabaseBytes,
	}
	if c.StorageDisk != "" {
		cfg.StorageDisk = newStorageDiskAdapter(c.StorageDisk)
	}
	return cfg
}
