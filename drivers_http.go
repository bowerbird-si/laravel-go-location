package location

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/url"
	"strings"
)

// HTTPDriverConfig holds the endpoint, token and transport for PHP's HTTP drivers.
// BaseURL can include a path prefix. Leave it empty to use the provider endpoint.
type HTTPDriverConfig struct {
	BaseURL string
	Token   string `json:"-"`
	HTTP    HTTPConfig
}

// String returns a credential-free representation of the HTTP options.
func (HTTPDriverConfig) String() string { return "location.HTTPDriverConfig" }

// GoString returns a credential-free Go representation.
func (c HTTPDriverConfig) GoString() string { return c.String() }

// LogValue returns a credential-free value for structured logging.
func (c HTTPDriverConfig) LogValue() slog.Value { return slog.StringValue(c.String()) }

// MarshalJSON encodes a credential-free description of the HTTP options.
func (c HTTPDriverConfig) MarshalJSON() ([]byte, error) { return json.Marshal(c.String()) }

// IpApiDriver corresponds to PHP's Drivers\IpApi.
type IpApiDriver HTTPDriverConfig

// Name returns the IpApi driver configuration name.
func (IpApiDriver) Name() string { return "ip_api" }

// URL returns the endpoint for ip, as in PHP's IpApi::url.
func (d IpApiDriver) URL(ip string) (string, error) {
	return driverURL(d.Name(), HTTPDriverConfig(d), ip)
}

// Lookup fetches and hydrates a position using PHP's IpApi mappings.
func (d IpApiDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	return lookupHTTP(ctx, d.Name(), HTTPDriverConfig(d), req.IP)
}

// String returns the driver name with credentials omitted.
func (d IpApiDriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d IpApiDriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d IpApiDriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d IpApiDriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

// IpApiProDriver corresponds to PHP's Drivers\IpApiPro.
type IpApiProDriver HTTPDriverConfig

// Name returns the IpApiPro driver configuration name.
func (IpApiProDriver) Name() string { return "ip_api_pro" }

// URL returns the endpoint for ip, as in PHP's IpApiPro::url.
func (d IpApiProDriver) URL(ip string) (string, error) {
	return driverURL(d.Name(), HTTPDriverConfig(d), ip)
}

// Lookup fetches and hydrates a position using PHP's IpApiPro mappings.
func (d IpApiProDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	return lookupHTTP(ctx, d.Name(), HTTPDriverConfig(d), req.IP)
}

// String returns the driver name with credentials omitted.
func (d IpApiProDriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d IpApiProDriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d IpApiProDriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d IpApiProDriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

// IpInfoDriver corresponds to PHP's Drivers\IpInfo.
type IpInfoDriver HTTPDriverConfig

// Name returns the IpInfo driver configuration name.
func (IpInfoDriver) Name() string { return "ip_info" }

// URL returns the endpoint for ip, as in PHP's IpInfo::url.
func (d IpInfoDriver) URL(ip string) (string, error) {
	return driverURL(d.Name(), HTTPDriverConfig(d), ip)
}

// Lookup fetches and hydrates a position using PHP's IpInfo mappings.
func (d IpInfoDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	return lookupHTTP(ctx, d.Name(), HTTPDriverConfig(d), req.IP)
}

// String returns the driver name with credentials omitted.
func (d IpInfoDriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d IpInfoDriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d IpInfoDriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d IpInfoDriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

// IpInfoLiteDriver corresponds to PHP's Drivers\IpInfoLite.
type IpInfoLiteDriver HTTPDriverConfig

// Name returns the IpInfoLite driver configuration name.
func (IpInfoLiteDriver) Name() string { return "ip_info_lite" }

// URL returns the endpoint for ip, as in PHP's IpInfoLite::url.
func (d IpInfoLiteDriver) URL(ip string) (string, error) {
	return driverURL(d.Name(), HTTPDriverConfig(d), ip)
}

// Lookup fetches and hydrates a position using PHP's IpInfoLite mappings.
func (d IpInfoLiteDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	return lookupHTTP(ctx, d.Name(), HTTPDriverConfig(d), req.IP)
}

// String returns the driver name with credentials omitted.
func (d IpInfoLiteDriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d IpInfoLiteDriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d IpInfoLiteDriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d IpInfoLiteDriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

// IpDataDriver corresponds to PHP's Drivers\IpData.
type IpDataDriver HTTPDriverConfig

// Name returns the IpData driver configuration name.
func (IpDataDriver) Name() string { return "ip_data" }

// URL returns the endpoint for ip, as in PHP's IpData::url.
func (d IpDataDriver) URL(ip string) (string, error) {
	return driverURL(d.Name(), HTTPDriverConfig(d), ip)
}

// Lookup fetches and hydrates a position using PHP's IpData mappings.
func (d IpDataDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	return lookupHTTP(ctx, d.Name(), HTTPDriverConfig(d), req.IP)
}

// String returns the driver name with credentials omitted.
func (d IpDataDriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d IpDataDriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d IpDataDriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d IpDataDriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

// Ip2LocationIODriver corresponds to PHP's Drivers\Ip2locationio.
type Ip2LocationIODriver HTTPDriverConfig

// Name returns the Ip2locationio driver configuration name.
func (Ip2LocationIODriver) Name() string { return "ip2locationio" }

// URL returns the endpoint for ip, as in PHP's Ip2locationio::url.
func (d Ip2LocationIODriver) URL(ip string) (string, error) {
	return driverURL(d.Name(), HTTPDriverConfig(d), ip)
}

// Lookup fetches and hydrates a position using PHP's Ip2locationio mappings.
func (d Ip2LocationIODriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	return lookupHTTP(ctx, d.Name(), HTTPDriverConfig(d), req.IP)
}

// String returns the driver name with credentials omitted.
func (d Ip2LocationIODriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d Ip2LocationIODriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d Ip2LocationIODriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d Ip2LocationIODriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

// GeoPluginDriver corresponds to PHP's Drivers\GeoPlugin.
type GeoPluginDriver HTTPDriverConfig

// Name returns the GeoPlugin driver configuration name.
func (GeoPluginDriver) Name() string { return "geo_plugin" }

// URL returns the endpoint for ip, as in PHP's GeoPlugin::url.
func (d GeoPluginDriver) URL(ip string) (string, error) {
	return driverURL(d.Name(), HTTPDriverConfig(d), ip)
}

// Lookup fetches and hydrates a position using PHP's GeoPlugin mappings.
func (d GeoPluginDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	return lookupHTTP(ctx, d.Name(), HTTPDriverConfig(d), req.IP)
}

// String returns the driver name with credentials omitted.
func (d GeoPluginDriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d GeoPluginDriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d GeoPluginDriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d GeoPluginDriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

// KloudendDriver corresponds to PHP's Drivers\Kloudend.
type KloudendDriver HTTPDriverConfig

// Name returns the Kloudend driver configuration name.
func (KloudendDriver) Name() string { return "kloudend" }

// URL returns the endpoint for ip, as in PHP's Kloudend::url.
func (d KloudendDriver) URL(ip string) (string, error) {
	return driverURL(d.Name(), HTTPDriverConfig(d), ip)
}

// Lookup fetches and hydrates a position using PHP's Kloudend mappings.
func (d KloudendDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	return lookupHTTP(ctx, d.Name(), HTTPDriverConfig(d), req.IP)
}

// String returns the driver name with credentials omitted.
func (d KloudendDriver) String() string { return d.Name() }

// GoString returns the driver name with credentials omitted.
func (d KloudendDriver) GoString() string { return d.Name() }

// LogValue returns the driver name for structured logging.
func (d KloudendDriver) LogValue() slog.Value { return slog.StringValue(d.Name()) }

// MarshalJSON encodes only the driver name.
func (d KloudendDriver) MarshalJSON() ([]byte, error) { return json.Marshal(d.Name()) }

const ipAPIFields = "status,message,country,countryCode,region,regionName,city,zip,lat,lon,timezone,currency,isp,org,as,query"

func driverURL(driver string, cfg HTTPDriverConfig, rawIP string) (string, error) {
	ip, err := ValidateIP(rawIP)
	if err != nil {
		return "", err
	}
	addr, token := ip.String(), url.QueryEscape(cfg.Token)
	var base, suffix, query string
	var requireHTTPS bool
	switch driver {
	case "ip_api":
		base, suffix, query = "http://ip-api.com", "/json/"+addr, "fields="+ipAPIFields
	case "ip_api_pro":
		requireHTTPS = true
		base, suffix, query = "https://pro.ip-api.com", "/json/"+addr, "key="+token+"&fields="+ipAPIFields
	case "ip_info", "ip_info_lite":
		base, suffix = "https://ipinfo.io", "/"+addr
		if driver == "ip_info_lite" {
			base, suffix = "https://api.ipinfo.io", "/lite/"+addr
		}
		if token != "" {
			requireHTTPS = true
			query = "token=" + token
		}
	case "ip_data":
		requireHTTPS = true
		base, suffix, query = "https://api.ipdata.co", "/"+addr, "api-key="+token
	case "ip2locationio":
		requireHTTPS = true
		base, suffix, query = "https://api.ip2location.io", "/", "key="+token+"&ip="+addr
	case "geo_plugin":
		base, suffix, query = "http://www.geoplugin.net", "/json.gp", "ip="+addr
	case "kloudend":
		base, suffix = "https://ipapi.co", "/"+addr+"/json"
		if token != "" {
			requireHTTPS = true
			query = "key=" + token
		}
	default:
		return "", &Error{Kind: ErrDriverNotFound, Op: "build URL"}
	}
	if cfg.BaseURL != "" {
		base = cfg.BaseURL
	}
	return endpointURL(base, suffix, query, requireHTTPS)
}

func endpointURL(base, suffix, query string, requireHTTPS bool) (string, error) {
	u, err := validateEndpoint(base, requireHTTPS)
	if err != nil {
		return "", err
	}
	if u.RawQuery != "" && u.Scheme != "https" {
		return "", &Error{Kind: ErrUnsafeURL, Op: "parse endpoint"}
	}
	u.RawPath = strings.TrimRight(u.EscapedPath(), "/") + suffix
	u.Path = strings.TrimRight(u.Path, "/") + suffix
	u.Fragment, u.RawFragment = "", ""
	if query != "" {
		if u.RawQuery != "" {
			u.RawQuery += "&"
		}
		u.RawQuery += query
	}
	return u.String(), nil
}

func lookupHTTP(ctx context.Context, driver string, cfg HTTPDriverConfig, ip string) (Position, bool, error) {
	endpoint, err := driverURL(driver, cfg, ip)
	if err != nil {
		return Position{}, false, err
	}
	body, err := cfg.HTTP.getJSON(ctx, endpoint, driver, nil)
	if err != nil {
		return Position{}, false, err
	}
	return parseDriverResponse(driver, body)
}

func parseDriverResponse(driver string, body []byte) (Position, bool, error) {
	var record map[string]any
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	if err := decoder.Decode(&record); err != nil || decoder.Decode(new(any)) != io.EOF {
		return Position{}, false, &Error{Kind: errHTTP, Driver: driver, Op: "decode JSON"}
	}
	p := hydrateHTTP(driver, record)
	return p, !p.IsEmpty(), nil
}

func hydrateHTTP(driver string, record map[string]any) Position {
	get := func(key string) string { return positionString(record[key]) }
	var p Position
	switch driver {
	case "ip_api", "ip_api_pro":
		p.CountryName, p.CountryCode = get("country"), get("countryCode")
		p.RegionCode, p.RegionName, p.CityName = get("region"), get("regionName"), get("city")
		p.PostalCode, p.Latitude, p.Longitude = get("zip"), get("lat"), get("lon")
		p.Timezone, p.CurrencyCode = get("timezone"), get("currency")
	case "ip_info":
		p.CountryCode, p.RegionName, p.CityName = get("country"), get("region"), get("city")
		p.PostalCode, p.Timezone = get("postal"), get("timezone")
		lat, rest, _ := strings.Cut(get("loc"), ",")
		lon, _, _ := strings.Cut(rest, ",")
		p.Latitude, p.Longitude = lat, lon
	case "ip_info_lite":
		p.CountryCode, p.CountryName = get("country_code"), get("country")
	case "ip_data", "kloudend":
		p.CountryName, p.CountryCode = get("country_name"), get("country_code")
		p.RegionCode, p.RegionName, p.CityName = get("region_code"), get("region"), get("city")
		p.PostalCode, p.Latitude, p.Longitude = get("postal"), get("latitude"), get("longitude")
		if driver == "ip_data" {
			p.Timezone = nestedString(record, "time_zone", "name")
			p.CurrencyCode = nestedString(record, "currency", "code")
		} else {
			p.Timezone, p.CurrencyCode = get("timezone"), get("currency")
		}
	case "ip2locationio":
		p.CountryName, p.CountryCode = get("country_name"), get("country_code")
		p.RegionName, p.CityName, p.PostalCode = get("region_name"), get("city_name"), get("zip_code")
		p.Latitude, p.Longitude, p.Timezone = get("latitude"), get("longitude"), get("time_zone")
		p.RegionCode = nestedString(record, "region", "code")
		p.CurrencyCode = nestedString(record, "country", "currency", "code")
		p.MetroCode, p.AreaCode = nestedString(record, "geotargeting", "metro"), get("area_code")
	case "geo_plugin":
		p.CountryCode, p.CountryName = get("geoplugin_countryCode"), get("geoplugin_countryName")
		p.RegionName, p.RegionCode, p.CityName = get("geoplugin_regionName"), get("geoplugin_regionCode"), get("geoplugin_city")
		p.Latitude, p.Longitude = get("geoplugin_latitude"), get("geoplugin_longitude")
		p.AreaCode, p.Timezone = get("geoplugin_areaCode"), get("geoplugin_timezone")
	}
	p.ZipCode = p.PostalCode
	return p
}

func nestedString(record map[string]any, keys ...string) string {
	for _, key := range keys[:len(keys)-1] {
		record, _ = record[key].(map[string]any)
	}
	return positionString(record[keys[len(keys)-1]])
}
