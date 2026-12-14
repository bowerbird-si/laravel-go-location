package location_test

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bowerbird-si/laravel-go-location"
)

func FuzzParseDriverResponses(f *testing.F) {
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg := location.HTTPConfig{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return testResponse(200, string(data)), nil
		})}}
		for _, name := range []string{"ip_api", "ip_api_pro", "ip_info", "ip_info_lite", "ip_data", "ip2locationio", "geo_plugin", "kloudend"} {
			d := fixtureDriver(name, nil, cfg)
			p, ok, err := d.Lookup(t.Context(), location.Request{IP: "192.0.2.10"})
			if ok && (p.IsEmpty() || err != nil || p.ZipCode != p.PostalCode) {
				t.Fatalf("%s inconsistent hydration: %+v, %v", name, p, err)
			}
		}
	})
}

func FuzzCloudflareHeaders(f *testing.F) {
	f.Fuzz(func(t *testing.T, country, city, peer, cidr, extra string, duplicateCountry, duplicateCity bool) {
		prefixes, all, err := location.ParseTrustedProxies(cidr)
		if err != nil {
			if !errors.Is(err, location.ErrInvalidConfig) {
				t.Fatalf("unexpected proxy config error: %v", err)
			}
			return
		}
		host, _, err := net.SplitHostPort(peer)
		if err != nil {
			host = peer
		}
		ip, _ := location.ValidateIP(host)
		trusted := all || slices.ContainsFunc(prefixes, func(p netip.Prefix) bool {
			return p.Contains(ip) || p.Contains(ip.Unmap())
		})
		d := location.CloudflareDriver{Config: location.CloudflareConfig{TrustedProxies: prefixes, TrustAllProxies: all}}
		req := location.Request{
			IP: "192.0.2.10", PeerAddr: peer,
			Headers: http.Header{"Cf-Ipcountry": {country}, "Cf-Ipcity": {city}},
		}
		if duplicateCountry {
			req.Headers.Add("Cf-Ipcountry", extra)
		}
		if duplicateCity {
			req.Headers.Add("Cf-Ipcity", extra)
		}
		p, ok, err := d.Lookup(t.Context(), req)
		if ok && (!trusted || err != nil || duplicateCountry || duplicateCity ||
			strings.ContainsAny(country+city, "\r\n") || p.CountryCode != p.ISOCode ||
			len(p.CountryCode) != 2 || strings.Contains(p.CountryCode, ",")) {
			t.Fatalf("invalid Cloudflare hydration: %+v, %v", p, err)
		}
	})
}

func FuzzMaxMindWebJSON(f *testing.F) {
	f.Fuzz(func(t *testing.T, data []byte, locale string) {
		d := location.MaxMindDriver{Config: location.MaxMindConfig{
			WebEnabled: true, Locales: []string{locale},
			HTTP: location.HTTPConfig{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return testResponse(200, string(data)), nil
			})}},
		}}
		p, ok, err := d.Lookup(t.Context(), location.Request{IP: "192.0.2.10"})
		if ok && (err != nil || p.IsEmpty() || p.CountryCode != p.ISOCode || p.ZipCode != p.PostalCode) {
			t.Fatalf("inconsistent MaxMind web hydration: %+v, %v", p, err)
		}
		var namesOnly struct {
			Country struct{ Names map[string]string }
		}
		if ok && json.Unmarshal(data, &namesOnly) == nil {
			want := namesOnly.Country.Names[locale]
			if want == "" {
				want = namesOnly.Country.Names["en"]
			}
			if p.CountryName != want {
				t.Fatalf("country locale fallback = %q, want %q", p.CountryName, want)
			}
		}
	})
}

func FuzzValidateIP(f *testing.F) {
	f.Fuzz(func(t *testing.T, raw, token string) {
		d := location.IpApiProDriver{Token: token}
		addr, ipErr := location.ValidateIP(raw)
		endpoint, urlErr := d.URL(raw)
		if ipErr != nil {
			if !errors.Is(ipErr, location.ErrInvalidIP) || !errors.Is(urlErr, location.ErrInvalidIP) || endpoint != "" {
				t.Fatalf("driver accepted invalid IP: %v, %v", ipErr, urlErr)
			}
			return
		}
		if urlErr != nil {
			t.Fatal(urlErr)
		}
		u, err := url.Parse(endpoint)
		if err != nil || u.Host != "pro.ip-api.com" || u.Scheme != "https" ||
			u.Path != "/json/"+addr.String() || u.Query().Get("key") != token || len(u.Query()) != 2 {
			t.Fatal("address or token escaped its URL component")
		}
		redacted, err := url.Parse(location.RedactURL(endpoint))
		if err != nil || redacted.Query().Get("key") != "REDACTED" || redacted.Query().Get("fields") != u.Query().Get("fields") {
			t.Fatal("URL redaction failed to preserve the public fields and hide the token")
		}
	})
}

func FuzzMaxMindDB(f *testing.F) {
	c := maxMindFixture(f)
	f.Add(syntheticMMDB(f, c))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 64<<10 {
			t.Skip()
		}
		disk := filepath.Join(t.TempDir(), "fuzz.mmdb")
		if err := os.WriteFile(disk, raw, 0600); err != nil {
			t.Fatal(err)
		}
		d := location.MaxMindDriver{Config: location.MaxMindConfig{LocalPath: disk}}
		p, ok, err := d.Lookup(t.Context(), location.Request{IP: c.IP})
		if ok && (err != nil || p.IsEmpty() || p.CountryCode != p.ISOCode || p.ZipCode != p.PostalCode) {
			t.Fatalf("inconsistent MMDB lookup: %+v, %v", p, err)
		}
	})
}

func FuzzExtractMMDBArchive(f *testing.F) {
	c := maxMindFixture(f)
	f.Add(archiveBytes(f, archiveEntry{"edition/file.mmdb", tar.TypeReg, syntheticMMDB(f, c)}))
	f.Add(archiveBytes(f, archiveEntry{"../file.mmdb", tar.TypeReg, nil}))
	f.Add(archiveBytes(f, archiveEntry{"symlink.mmdb", tar.TypeSymlink, nil}))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			t.Skip()
		}
		dir := t.TempDir()
		filename := filepath.Join(dir, "installed.mmdb")
		d := location.MaxMindDriver{Config: location.MaxMindConfig{
			LocalPath: filename, DownloadURL: "https://example.test/geodata.tar.gz",
			MaxArchiveBytes: 64 << 10, MaxDatabaseBytes: 64 << 10,
			HTTP: location.HTTPConfig{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return testResponse(200, string(data)), nil
			})}},
		}}
		err := d.Update(t.Context())
		if err != nil {
			if _, err := os.Stat(filename); !os.IsNotExist(err) {
				t.Fatal("invalid update published a database")
			}
		}
		if paths, err := filepath.Glob(filepath.Join(dir, ".maxmind-*")); err != nil || len(paths) != 0 {
			t.Fatalf("archive extraction leaked temp files: %v, %v", paths, err)
		}
	})
}
