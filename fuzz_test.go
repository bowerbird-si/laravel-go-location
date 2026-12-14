package location_test

import (
	"archive/tar"
	"net/http"
	"os"
	"path/filepath"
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
	f.Fuzz(func(t *testing.T, country, city string, trusted bool) {
		d := location.CloudflareDriver{}
		req := location.Request{
			IP: "192.0.2.10", PeerAddr: "198.51.100.1:443", TrustedProxy: trusted,
			Headers: http.Header{"Cf-Ipcountry": {country}, "Cf-Ipcity": {city}},
		}
		p, ok, err := d.Lookup(t.Context(), req)
		if ok && (!trusted || err != nil || strings.ContainsAny(country+city, "\r\n") || p.CountryCode != p.ISOCode) {
			t.Fatalf("invalid Cloudflare hydration: %+v, %v", p, err)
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
