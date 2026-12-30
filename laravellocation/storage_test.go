package laravellocation_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/bowerbird-si/laravel-go-location/laravellocation"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/storage"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestMaxMindSharedStorage(t *testing.T) {
	db := syntheticPlaceMMDB(t, "GeoLite2-Country", "192.0.2.0/24", "GB", "United Kingdom")
	archive := databaseArchive(t, db)
	pkg := laravellocation.New(func(cfg *laravellocation.Config) {
		cfg.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "download.example.test" || r.URL.Path != "/database.tar.gz" {
				t.Fatalf("unexpected download URL: %s", r.URL)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(archive))}, nil
		})}
	})
	startApp := func() (localPath, sharedPath string, get func() (string, bool)) {
		t.Helper()
		sharedPath = t.TempDir()
		localPath = filepath.Join(t.TempDir(), "cache", "local.mmdb")
		opts := appOptions(t, map[string]string{
			"LOCATION_DRIVER": "maxmind", "LOCATION_FALLBACKS": "none",
			"MAXMIND_STORAGE_DISK": "local", "MAXMIND_STORAGE_PATH": "shared/synthetic.mmdb",
			"MAXMIND_LOCAL_TYPE": "country",
			"MAXMIND_LOCAL_PATH": localPath, "MAXMIND_LOCAL_URL": "https://download.example.test/database.tar.gz",
		}, pkg)
		opts.Configure = func(cfg *config.Config, _ *config.Env) {
			cfg.Filesystems.Disks["local"] = config.LocalDisk{Root: sharedPath}
		}
		app := openApp(t, opts)
		ctx := app.Context(t.Context())
		if err := app.Call(t.Context(), console.New(nil, io.Discard, io.Discard), "location:update"); err != nil {
			t.Fatal(err)
		}
		object, err := storage.Use("local").Get(ctx, "shared/synthetic.mmdb")
		if err != nil || !bytes.Equal(object, db) {
			t.Fatalf("shared object missing or corrupt: %v", err)
		}
		if err := os.Remove(localPath); err != nil {
			t.Fatal(err)
		}
		return localPath, sharedPath, func() (string, bool) {
			pos, ok := laravellocation.Get(ctx, "192.0.2.7")
			return pos.CountryCode, ok
		}
	}

	path1, shared1, get1 := startApp()
	path2, shared2, get2 := startApp()
	// Removing app 1's shared object must affect only app 1.
	if err := os.Remove(filepath.Join(shared1, "shared", "synthetic.mmdb")); err != nil {
		t.Fatal(err)
	}
	if _, ok := get1(); ok {
		t.Fatal("lookup used another application's disk")
	}
	country, ok := get2()
	if !ok || country != "GB" {
		t.Fatalf("lookup from app 2 shared disk: %q, %t", country, ok)
	}
	if _, err := os.Stat(path1); !os.IsNotExist(err) {
		t.Fatalf("unexpected file in app 1 cache: %v", err)
	}
	installed, err := os.ReadFile(path2)
	if err != nil || !bytes.Equal(installed, db) {
		t.Fatalf("local cache was not refreshed from %s: %v", shared2, err)
	}
}

func databaseArchive(t *testing.T, db []byte) []byte {
	t.Helper()
	var contents bytes.Buffer
	gz := gzip.NewWriter(&contents)
	archive := tar.NewWriter(gz)
	if err := archive.WriteHeader(&tar.Header{Name: "synthetic.mmdb", Mode: 0600, Size: int64(len(db))}); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write(db); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return contents.Bytes()
}

// syntheticPlaceMMDB builds a minimal synthetic MMDB v2.0 database in memory
// containing one documentation-range CIDR entry, so no .mmdb binary is bundled.
func syntheticPlaceMMDB(t *testing.T, dbType, cidr, isoCode, countryName string) []byte {
	t.Helper()
	prefix := netip.MustParsePrefix(cidr)
	ip, bits := prefix.Addr().As16(), prefix.Bits()
	if prefix.Addr().Is4() {
		ip[10], ip[11] = 0, 0
		bits += 96
	}
	nodes := [][2]int{{}}
	node := 0
	for i := range bits {
		bit := (ip[i/8] >> (7 - i%8)) & 1
		if i == bits-1 {
			nodes[node][bit] = -1 // leaf at offset 0 in data section
			break
		}
		child := len(nodes)
		nodes[node][bit] = child
		nodes = append(nodes, [2]int{})
		node = child
	}
	var db []byte
	for _, pair := range nodes {
		for _, val := range pair {
			switch {
			case val < 0:
				val = len(nodes) + 16
			case val == 0:
				val = len(nodes)
			}
			db = append(db, byte(val>>16), byte(val>>8), byte(val))
		}
	}
	db = append(db, make([]byte, 16)...)
	encStr := func(s string) []byte {
		b := append([]byte{byte((2 << 5) | len(s))}, s...)
		return b
	}
	encUint := func(typ byte, v uint64, ext bool) []byte {
		var raw []byte
		for v > 0 {
			raw = append([]byte{byte(v)}, raw...)
			v >>= 8
		}
		if ext {
			return append([]byte{byte(len(raw)), typ - 7}, raw...)
		}
		return append([]byte{(typ << 5) | byte(len(raw))}, raw...)
	}
	encMap := func(pairs ...[]byte) []byte {
		out := []byte{(7 << 5) | byte(len(pairs)/2)}
		for _, p := range pairs {
			out = append(out, p...)
		}
		return out
	}
	// Data section: {"country": {"iso_code": isoCode, "names": {"en": countryName}}}
	db = append(db, encMap(
		encStr("country"),
		encMap(
			encStr("iso_code"), encStr(isoCode),
			encStr("names"), encMap(encStr("en"), encStr(countryName)),
		),
	)...)
	db = append(db, "\xab\xcd\xefMaxMind.com"...)
	langArr := append([]byte{1, 11 - 7}, encStr("en")...)
	db = append(db, encMap(
		encStr("binary_format_major_version"), encUint(5, 2, false),
		encStr("binary_format_minor_version"), encUint(5, 0, false),
		encStr("build_epoch"), encUint(9, 1700000000, true),
		encStr("database_type"), encStr(dbType),
		encStr("description"), encMap(encStr("en"), encStr("Synthetic test")),
		encStr("ip_version"), encUint(5, 6, false),
		encStr("languages"), langArr,
		encStr("node_count"), encUint(6, uint64(len(nodes)), false),
		encStr("record_size"), encUint(5, 24, false),
	)...)
	return db
}

func TestDefaultMaxMindUpdateURL(t *testing.T) {
	db := syntheticPlaceMMDB(t, "GeoLite2-City", "192.0.2.0/24", "GB", "United Kingdom")
	archive := databaseArchive(t, db)
	path := filepath.Join(t.TempDir(), "local.mmdb")
	pkg := laravellocation.New(func(cfg *laravellocation.Config) {
		cfg.HTTPClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			q := r.URL.Query()
			if r.URL.Scheme != "https" || r.URL.Host != "download.maxmind.com" || r.URL.Path != "/app/geoip_download_by_token" || q.Get("edition_id") != "GeoLite2-City" || q.Get("license_key") != "sample+key" || q.Get("suffix") != "tar.gz" {
				t.Fatal("unexpected default download request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(archive))}, nil
		})}
	})
	app := openApp(t, appOptions(t, map[string]string{"LOCATION_DRIVER": "maxmind", "LOCATION_FALLBACKS": "none", "MAXMIND_LICENSE_KEY": "sample+key", "MAXMIND_LOCAL_PATH": path}, pkg))
	if err := app.Call(t.Context(), console.New(nil, io.Discard, io.Discard), "location:update"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, db) {
		t.Fatal("default download was not installed", err)
	}
}
