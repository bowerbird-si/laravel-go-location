package location

import (
	"encoding/json"
	"reflect"
	"strconv"
)

// Position is the geolocation record returned by PHP's Stevebauman\Location\Position.
type Position struct {
	IP           string
	Driver       string
	CountryName  string
	CurrencyCode string
	CountryCode  string
	RegionCode   string
	RegionName   string
	CityName     string
	// ZipCode mirrors PostalCode when populated by a driver.
	// Deprecated: use PostalCode, as in PHP's Position.
	ZipCode    string
	ISOCode    string
	PostalCode string
	Latitude   string
	Longitude  string
	MetroCode  string
	AreaCode   string
	Timezone   string
}

type positionField struct {
	camel, snake string
	value        *string
}

func (p *Position) fields() [16]positionField {
	return [16]positionField{
		{"ip", "ip", &p.IP}, {"driver", "driver", &p.Driver},
		{"countryName", "country_name", &p.CountryName}, {"currencyCode", "currency_code", &p.CurrencyCode},
		{"countryCode", "country_code", &p.CountryCode}, {"regionCode", "region_code", &p.RegionCode},
		{"regionName", "region_name", &p.RegionName}, {"cityName", "city_name", &p.CityName},
		{"zipCode", "zip_code", &p.ZipCode}, {"isoCode", "iso_code", &p.ISOCode},
		{"postalCode", "postal_code", &p.PostalCode}, {"latitude", "latitude", &p.Latitude},
		{"longitude", "longitude", &p.Longitude}, {"metroCode", "metro_code", &p.MetroCode},
		{"areaCode", "area_code", &p.AreaCode}, {"timezone", "timezone", &p.Timezone},
	}
}

// MakePosition implements PHP's Position::make. For example, country_code and
// countryCode both populate CountryCode. The camelCase key wins when both exist.
func MakePosition(attrs map[string]any) Position {
	var p Position
	for _, field := range p.fields() {
		value, ok := attrs[field.camel]
		if !ok {
			value = attrs[field.snake]
		}
		*field.value = positionString(value)
	}
	return p
}

func positionString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case json.Number:
		return v.String()
	}
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.String:
		return v.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'f', -1, v.Type().Bits())
	case reflect.Bool:
		if v.Bool() {
			return "1"
		}
	}
	return ""
}

// IsEmpty implements PHP's Position::isEmpty for the location fields.
func (p Position) IsEmpty() bool {
	p.IP, p.Driver = "", ""
	return p == (Position{})
}

// ToMap implements PHP's Position::toArray with camelCase keys and nil for unset values.
func (p Position) ToMap() map[string]any {
	fields := p.fields()
	result := make(map[string]any, len(fields))
	for _, field := range fields {
		if *field.value == "" {
			result[field.camel] = nil
		} else {
			result[field.camel] = *field.value
		}
	}
	return result
}
