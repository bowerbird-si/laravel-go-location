package location

import (
	"context"
	"net/netip"
	"strings"
)

// CloudflareConfig controls which direct peers may supply PHP's Cloudflare geolocation headers.
type CloudflareConfig struct {
	TrustedProxies  []netip.Prefix
	TrustAllProxies bool
}

// ParseTrustedProxies accepts IP literals, CIDR ranges, and "*" for explicit opt-in
// to PHP's unconditional Cloudflare header handling.
func ParseTrustedProxies(entries ...string) ([]netip.Prefix, bool, error) {
	var prefixes []netip.Prefix
	var all bool
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "*" {
			all = true
			continue
		}
		if ip, err := ValidateIP(entry); err == nil {
			prefixes = append(prefixes, netip.PrefixFrom(ip, ip.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return nil, false, &Error{Kind: ErrInvalidConfig, Driver: "cloudflare", Op: "parse trusted proxies"}
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, all, nil
}

// CloudflareDriver corresponds to PHP's Drivers\Cloudflare.
type CloudflareDriver struct{ Config CloudflareConfig }

// Name returns the PHP Cloudflare driver's configuration name.
func (CloudflareDriver) Name() string { return "cloudflare" }

// Lookup hydrates a position from Cloudflare headers after verifying proxy trust.
func (d CloudflareDriver) Lookup(ctx context.Context, req Request) (Position, bool, error) {
	if err := ctx.Err(); err != nil {
		return Position{}, false, err
	}
	if !req.TrustedProxy && !d.Config.TrustAllProxies && !d.trustsPeer(req.PeerAddr) {
		return Position{}, false, &Error{Kind: ErrUntrustedProxy, Driver: d.Name(), Op: "lookup"}
	}
	headers := make(map[string]string)
	for key, values := range req.Headers {
		key = strings.ToLower(key)
		if !strings.HasPrefix(key, "cf-") {
			continue
		}
		if len(values) == 0 {
			continue
		}
		if _, exists := headers[key]; exists || len(values) > 1 {
			return Position{}, false, &Error{Kind: ErrNotFound, Driver: d.Name(), Op: "lookup", Message: "ambiguous Cloudflare header"}
		}
		if strings.ContainsAny(key, "\r\n") || strings.ContainsAny(values[0], "\r\n") {
			return Position{}, false, &Error{Kind: ErrNotFound, Driver: d.Name(), Op: "lookup", Message: "invalid Cloudflare header"}
		}
		headers[key] = values[0]
	}
	country := strings.TrimSpace(headers["cf-ipcountry"])
	if len(country) != 2 || !asciiLetter(country[0]) || !asciiLetter(country[1]) || strings.EqualFold(country, "XX") {
		return Position{}, false, &Error{Kind: ErrNotFound, Driver: d.Name(), Op: "lookup", Message: "invalid Cloudflare country code"}
	}
	postal := headers["cf-postal-code"]
	return Position{
		CountryCode: country, ISOCode: country, CityName: headers["cf-ipcity"],
		Longitude: headers["cf-iplongitude"], Latitude: headers["cf-iplatitude"],
		RegionName: headers["cf-region"], RegionCode: headers["cf-region-code"],
		ZipCode: postal, PostalCode: postal, Timezone: headers["cf-timezone"],
	}, true, nil
}

func asciiLetter(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}

func (d CloudflareDriver) trustsPeer(peer string) bool {
	ip, err := netip.ParseAddr(peerIP(peer))
	if err != nil {
		return false
	}
	for _, prefix := range d.Config.TrustedProxies {
		if prefix.Contains(ip) || prefix.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}
