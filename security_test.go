package location_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
)

func TestRequestAndCloudflareTrust(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://example.test", nil)
	r.RemoteAddr = "192.0.2.2:443"
	for _, key := range []string{"X-Forwarded-For", "Forwarded", "X-Real-IP", "CF-Connecting-IP"} {
		r.Header.Set(key, "203.0.113.1")
	}
	r.Header.Set("CF-IPCountry", "GB")
	req := location.RequestFromHTTP(r, "")
	if req.IP != "192.0.2.2" || req.PeerAddr != r.RemoteAddr || req.TrustedProxy {
		t.Fatalf("direct peer request: %+v", req)
	}
	if explicit := location.RequestFromHTTP(r, "2001:db8::1"); explicit.IP != "2001:db8::1" {
		t.Fatalf("explicit IP: %s", explicit.IP)
	}
	r.Header.Set("CF-IPCountry", "XX")
	d := location.CloudflareDriver{}
	if _, ok, err := d.Lookup(t.Context(), req); ok || !errors.Is(err, location.ErrUntrustedProxy) {
		t.Fatalf("untrusted request: %v, %v", ok, err)
	}
	prefixes, all, err := location.ParseTrustedProxies("192.0.2.0/24", "2001:db8::1")
	if err != nil || all || len(prefixes) != 2 {
		t.Fatalf("parse proxies: %v %v %v", prefixes, all, err)
	}
	d.Config.TrustedProxies = prefixes
	if p, ok, err := d.Lookup(t.Context(), req); err != nil || !ok || p.CountryCode != "GB" {
		t.Fatalf("trusted request: %+v, %v, %v", p, ok, err)
	}
	req.Headers["Cf-Ipcity"] = []string{"Exampleton", "spoof\r\nvalue"}
	if _, ok, err := d.Lookup(t.Context(), req); ok || err == nil {
		t.Fatalf("CRLF header accepted: %v, %v", ok, err)
	}
}

func TestHTTPIPValidationAndTokenEncoding(t *testing.T) {
	d := location.IpApiProDriver{Token: "a&secret=#x?"}
	for _, ip := range []string{
		"../192.0.2.8", "192.0.2.8?key=evil", "192.0.2.8@evil.test",
		"2001:db8::7%iface", "192.0.2.8\r\n", "192.0.2.8/24", "example.test", "192.0.2.8#frag",
	} {
		if _, err := d.URL(ip); !errors.Is(err, location.ErrInvalidIP) {
			t.Errorf("URL(%q) error = %v", ip, err)
		}
	}
	raw, err := d.URL(" 2001:db8::1 ")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Path != "/json/2001:db8::1" || u.Query().Get("key") != d.Token || u.Query().Has("secret") {
		t.Fatalf("unexpected URL components")
	}
	for _, raw := range []string{"file:///data", "https:///data", "https://:@example.test", "https://user:password@example.test"} {
		if _, err := location.ValidateBaseURL(raw); !errors.Is(err, location.ErrUnsafeURL) {
			t.Errorf("invalid URL was accepted: %v", err)
		}
	}
}

func TestHTTPPrivateDialAndRedirect(t *testing.T) {
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("followed redirect to a secondary endpoint")
		w.WriteHeader(200)
	}))
	defer destination.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusFound)
	}))
	defer server.Close()
	d := location.IpInfoDriver{BaseURL: server.URL}
	req := location.Request{IP: "192.0.2.1"}
	if _, ok, err := d.Lookup(t.Context(), req); ok || !errors.Is(err, location.ErrSSRFBlocked) {
		t.Fatalf("private dial: %v, %v", ok, err)
	}
	d.HTTP.AllowPrivateTargets = true
	if _, ok, err := d.Lookup(t.Context(), req); ok || err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("redirect: %v, %v", ok, err)
	}

	// A caller-supplied HTTP client also inherits the no-redirect policy.
	d.HTTP.HTTPClient = server.Client()
	if _, ok, err := d.Lookup(t.Context(), req); ok || err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("custom client redirected: %v, %v", ok, err)
	}
}

func TestHTTPRedactionAndSizeCap(t *testing.T) {
	const token = "test-only-credential"
	authURL := "https://user:" + token + "@example.test/path?ToKeN=" + token + "&x=keep"
	wrapped := fmt.Errorf("outer %s: %w", token, &url.Error{
		Op: token, URL: authURL, Err: fmt.Errorf("inner %s: %w", token, context.DeadlineExceeded),
	})
	err := location.SanitizeError(wrapped)
	var sanitized *url.Error
	if !errors.As(err, &sanitized) || sanitized.URL != "https://example.test" ||
		strings.Contains(err.Error(), token) || !errors.Is(err, location.ErrTimeout) {
		t.Fatalf("unsafe or untyped sanitized error")
	}
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, wrapped
	})}
	cfg := location.HTTPDriverConfig{Token: token, HTTP: location.HTTPConfig{HTTPClient: client}}
	drivers := []location.Driver{
		location.IpApiProDriver(cfg), location.IpInfoDriver(cfg), location.IpInfoLiteDriver(cfg),
		location.IpDataDriver(cfg), location.Ip2LocationIODriver(cfg), location.KloudendDriver(cfg),
		location.MaxMindDriver{Config: location.MaxMindConfig{LicenseKey: token, WebBaseURL: authURL}},
	}
	for _, d := range drivers {
		var output bytes.Buffer
		slog.New(slog.NewJSONHandler(&output, nil)).Info("driver", "config", d)
		encoded, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(fmt.Sprintf("%v %+v %#v %s %s", d, d, d, output.String(), encoded), token) {
			t.Errorf("%s exposes its credential", d.Name())
		}
		if d.Name() == "maxmind" {
			continue
		}
		_, _, err = d.Lookup(t.Context(), location.Request{IP: "192.0.2.1"})
		if err == nil || strings.Contains(err.Error(), token) {
			t.Errorf("%s returned an unsafe HTTP error", d.Name())
		}
	}

	const body = `{"country":"GB"}`
	d := location.IpInfoDriver{HTTP: location.HTTPConfig{
		MaxResponseBytes: int64(len(body) - 1),
		HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return testResponse(200, body), nil
		})},
	}}
	if _, ok, err := d.Lookup(t.Context(), location.Request{IP: "192.0.2.1"}); ok || !errors.Is(err, location.ErrResponseTooLarge) {
		t.Fatalf("over limit: %v, %v", ok, err)
	}
	d.HTTP.MaxResponseBytes++
	if p, ok, err := d.Lookup(t.Context(), location.Request{IP: "192.0.2.1"}); !ok || err != nil || p.CountryCode != "GB" {
		t.Fatalf("at limit: %+v, %v, %v", p, ok, err)
	}
}

func TestManagerBudgetAndDriverReplacement(t *testing.T) {
	calls := 0
	var first, second time.Duration
	primary := stubDriver{"first", func(ctx context.Context, _ location.Request) (location.Position, bool, error) {
		calls++
		deadline, _ := ctx.Deadline()
		first = time.Until(deadline)
		time.Sleep(time.Millisecond)
		return location.Position{IP: "192.0.2.8", Driver: "metadata-only"}, true, nil
	}}
	fallback := stubDriver{"second", func(ctx context.Context, _ location.Request) (location.Position, bool, error) {
		calls++
		deadline, _ := ctx.Deadline()
		second = time.Until(deadline)
		return location.Position{CountryCode: "GB"}, true, nil
	}}
	m, err := location.NewManager(location.WithDriver(primary), location.WithFallbacks(fallback),
		location.WithTotalTimeout(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	p, ok := m.Get(t.Context(), "203.0.113.7")
	if !ok || p.Driver != "second" || p.IP != "203.0.113.7" || calls != 2 ||
		first > time.Second || second <= 0 || second >= first {
		t.Fatalf("fallback budget: %+v %v, calls=%d, deadlines=%s/%s", p, ok, calls, first, second)
	}
	replacementCalls := 0
	m.SetDriver(stubDriver{"replacement", func(context.Context, location.Request) (location.Position, bool, error) {
		replacementCalls++
		return location.Position{}, false, nil
	}})
	if ds := m.Drivers(); len(ds) != 2 || ds[0].Name() != "replacement" || ds[1].Name() != "second" {
		t.Fatalf("drivers after replacement: %v", ds)
	}
	calls = 0
	if got, ok := m.Get(t.Context(), "203.0.113.7"); !ok || got.Driver != "second" || replacementCalls != 1 || calls != 1 {
		t.Fatalf("replacement lookup: %+v %v, replacement calls=%d, original/fallback calls=%d", got, ok, replacementCalls, calls)
	}
	blocked := stubDriver{"blocked", func(ctx context.Context, _ location.Request) (location.Position, bool, error) {
		<-ctx.Done()
		return location.Position{CountryName: "Too late"}, true, nil
	}}
	m, err = location.NewManager(location.WithDriver(primary), location.WithFallbacks(fallback),
		location.WithTotalTimeout(10*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	m.SetDriver(blocked)
	calls = 0
	if got, ok := m.Get(t.Context(), "203.0.113.7"); ok || calls != 0 || !got.IsEmpty() {
		t.Fatalf("expired fallback budget: %+v %v calls=%d", got, ok, calls)
	}
}

type stubDriver struct {
	name string
	get  func(context.Context, location.Request) (location.Position, bool, error)
}

func (d stubDriver) Name() string { return d.name }
func (d stubDriver) Lookup(ctx context.Context, req location.Request) (location.Position, bool, error) {
	return d.get(ctx, req)
}

func TestMaxMindWebAuthenticationAndRedaction(t *testing.T) {
	const key = "test-license-key"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "42" || password != key || r.Header.Get("Accept") != "application/json" {
			t.Error("web credentials or Accept header missing")
		}
		switch r.URL.Path {
		case "/geoip/v2.1/city/192.0.2.11":
			io.WriteString(w, `{"city":{"names":{"en":"Exampleford"}},"country":{"iso_code":"GB","names":{"en":"United Kingdom","de":"Vereinigtes Königreich"}},"location":{"latitude":0,"longitude":-1.25,"metro_code":0},"subdivisions":[{"iso_code":"ENG"},{"iso_code":"WBK"}]}`)
		case "/geoip/v2.1/city/192.0.2.12":
			w.WriteHeader(401)
			io.WriteString(w, key)
		default:
			t.Error("unexpected web path")
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	d := location.MaxMindDriver{Config: location.MaxMindConfig{
		WebEnabled: true, WebUserID: "42", LicenseKey: key, WebBaseURL: server.URL,
		Locales: []string{"de"}, HTTP: location.HTTPConfig{HTTPClient: server.Client()},
	}}
	p, ok, err := d.Lookup(t.Context(), location.Request{IP: "192.0.2.11"})
	if err != nil || !ok || p.CountryName != "Vereinigtes Königreich" || p.CityName != "Exampleford" ||
		p.RegionCode != "WBK" || p.Latitude != "0" || p.Longitude != "-1.25" || p.MetroCode != "" {
		t.Fatalf("web hydration: %+v, %v, %v", p, ok, err)
	}
	if _, ok, err := d.Lookup(t.Context(), location.Request{IP: "192.0.2.12"}); ok || err == nil || strings.Contains(err.Error(), key) {
		t.Fatal("MaxMind web failure leaked credentials or succeeded")
	}
}

func maxMindFixture(t testing.TB) coreCase {
	t.Helper()
	cases := readCases[coreCase](t, "conformance/cases/maxmind.json")
	for _, c := range cases {
		if c.ID == "maxmind-local-city-en" {
			return c
		}
	}
	t.Fatal("missing city fixture")
	return coreCase{}
}

type memoryDisk struct {
	body    []byte
	version time.Time
	failure bool
	reads   int
	checks  int
	writes  int
}

func (d *memoryDisk) LastModified(context.Context, string) (time.Time, error) {
	d.checks++
	if d.failure {
		return time.Time{}, errors.New("shared storage unavailable")
	}
	return d.version, nil
}

func (d *memoryDisk) Read(context.Context, string) (io.ReadCloser, error) {
	d.reads++
	if d.failure {
		return nil, errors.New("shared storage unavailable")
	}
	return io.NopCloser(bytes.NewReader(d.body)), nil
}

func (d *memoryDisk) Write(_ context.Context, _ string, r io.Reader) error {
	d.writes++
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	d.body = body
	d.version = d.version.Add(time.Second)
	return nil
}

func TestMaxMindStorageRefreshAndAtomicInstall(t *testing.T) {
	c := maxMindFixture(t)
	disk := &memoryDisk{body: syntheticMMDB(t, c), version: time.Now()}
	filename := filepath.Join(t.TempDir(), "cache", "local.mmdb")
	cfg := location.MaxMindConfig{LocalPath: filename, StorageDisk: disk, StorageTTL: time.Hour}
	db := location.NewLocalMaxMindDatabase(cfg)
	d := location.MaxMindDriver{Config: cfg}
	req := location.Request{IP: c.IP}
	assertCity := func(want string) {
		t.Helper()
		p, ok, err := d.Lookup(t.Context(), req)
		if err != nil || !ok || p.CityName != want {
			t.Fatalf("city: %+v, %v, %v, want %q", p, ok, err, want)
		}
	}
	expire := func() {
		t.Helper()
		past := time.Now().Add(-2 * time.Hour)
		if err := os.Chtimes(filename+".checked", past, past); err != nil {
			t.Fatal(err)
		}
	}
	assertCity("Exampleford")
	first := location.CachedReaderForTest()
	if first == nil {
		t.Fatal("missing initial reader")
	}
	c.Entries["192.0.2.0/24"]["city"] = map[string]any{"names": map[string]any{"en": "NewCity"}}
	disk.body = syntheticMMDB(t, c) // Multiple uploads can share one timestamp.
	assertCity("Exampleford")
	if disk.reads != 1 || disk.checks != 0 || first != location.CachedReaderForTest() {
		t.Fatalf("refresh before TTL: %+v", disk)
	}
	expire()
	assertCity("NewCity")
	second := location.CachedReaderForTest()
	if second == first {
		t.Fatal("reader was not replaced")
	}
	expire()
	assertCity("NewCity")
	if location.CachedReaderForTest() != second {
		t.Fatal("unchanged refresh replaced reader")
	}
	version, err := os.ReadFile(filename + ".version")
	if err != nil || string(version) != fmt.Sprintf("%x", sha256.Sum256(disk.body)) {
		t.Fatal("version differs from downloaded bytes", err)
	}
	disk.failure = true
	expire()
	assertCity("NewCity")
	disk.failure = false
	disk.body, disk.version = []byte("corrupt DB"), disk.version.Add(time.Second)
	expire()
	assertCity("NewCity")
	if err := db.Install(t.Context(), writeDatabaseBytes(t, []byte("invalid"))); !errors.Is(err, location.ErrDatabaseInvalid) {
		t.Fatalf("corrupt install error: %v", err)
	}
	assertCity("NewCity")
	if location.CachedReaderForTest() != second {
		t.Fatal("failed install replaced reader")
	}
	source := writeSyntheticMMDB(t, c)
	if err := db.Install(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(disk.body, syntheticMMDB(t, c)) || disk.writes != 1 {
		t.Fatal("install did not publish validated database")
	}
	if info, err := os.Stat(db.Path(t.Context())); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("installed database permissions: %v, %v", info, err)
	}
}

type archiveEntry struct {
	name string
	kind byte
	body []byte
}

func archiveBytes(t testing.TB, entries ...archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		header := &tar.Header{Name: entry.name, Typeflag: entry.kind, Size: int64(len(entry.body)), Mode: 0600}
		if entry.kind == tar.TypeSymlink || entry.kind == tar.TypeLink {
			header.Linkname = "target.mmdb"
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMaxMindUpdate(t *testing.T) {
	c := maxMindFixture(t)
	validDB := syntheticMMDB(t, c)
	valid := archiveBytes(t, archiveEntry{"edition/synthetic.mmdb", tar.TypeReg, validDB})
	zr, err := gzip.NewReader(bytes.NewReader(valid))
	if err != nil {
		t.Fatal(err)
	}
	var trailing bytes.Buffer
	zw := gzip.NewWriter(&trailing)
	if _, err := io.Copy(zw, zr); err != nil {
		t.Fatal(err)
	}
	if err := zr.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	const key = "test-update-key"
	for _, tt := range []struct {
		name      string
		body      []byte
		status    int
		archive   int64
		database  int64
		wantError error
	}{
		{name: "valid", body: valid, status: 200},
		{name: "valid with directory entry", body: archiveBytes(t,
			archiveEntry{"GeoLite2-City_20261214/", tar.TypeDir, nil},
			archiveEntry{"GeoLite2-City_20261214/README.txt", tar.TypeReg, []byte("synthetic")},
			archiveEntry{"GeoLite2-City_20261214/synthetic.mmdb", tar.TypeReg, validDB}), status: 200},
		{name: "tar slip directory", body: archiveBytes(t,
			archiveEntry{"../escape/", tar.TypeDir, nil},
			archiveEntry{"safe.mmdb", tar.TypeReg, validDB}), status: 200, wantError: location.ErrArchiveInvalid},
		{name: "tar slip after candidate", body: archiveBytes(t,
			archiveEntry{"safe.mmdb", tar.TypeReg, validDB},
			archiveEntry{"../bad", tar.TypeReg, nil}), status: 200, wantError: location.ErrArchiveInvalid},
		{name: "tar suffix", body: trailing.Bytes(), status: 200, wantError: location.ErrArchiveInvalid},
		{name: "duplicate", body: archiveBytes(t, archiveEntry{"a.mmdb", tar.TypeReg, validDB}, archiveEntry{"b.mmdb", tar.TypeReg, validDB}), status: 200, wantError: location.ErrArchiveInvalid},
		{name: "extra member", body: append(bytes.Clone(valid), valid...), status: 200, wantError: location.ErrArchiveInvalid},
		{name: "absolute", body: archiveBytes(t, archiveEntry{"/bad.mmdb", tar.TypeReg, validDB}),
			status: 200, wantError: location.ErrArchiveInvalid},
		{name: "symlink", body: archiveBytes(t, archiveEntry{"bad.mmdb", tar.TypeSymlink, nil}),
			status: 200, wantError: location.ErrArchiveInvalid},
		{name: "decompression limit", body: archiveBytes(t, archiveEntry{"bomb.mmdb", tar.TypeReg, make([]byte, 8192)}),
			status: 200, database: 2048, wantError: location.ErrArchiveInvalid},
		{name: "download limit", body: valid, status: 200, archive: 20, wantError: location.ErrResponseTooLarge},
		{name: "truncated gzip trailer", body: valid[:len(valid)-1], status: 200, wantError: location.ErrArchiveInvalid},
		{name: "corrupt mmdb", body: archiveBytes(t, archiveEntry{"bad.mmdb", tar.TypeReg, []byte("invalid")}),
			status: 200, wantError: location.ErrDatabaseInvalid},
		{name: "http failure", body: []byte(key), status: 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "updated.mmdb")
			d := location.MaxMindDriver{Config: location.MaxMindConfig{
				LocalPath: filename, LicenseKey: key, DownloadURL: "https://example.test/download?license_key={key}",
				MaxArchiveBytes: tt.archive, MaxDatabaseBytes: tt.database,
				HTTP: location.HTTPConfig{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					if r.URL.Query().Get("license_key") != key {
						t.Error("download request is missing its configured key")
					}
					resp := testResponse(tt.status, string(tt.body))
					resp.ContentLength = -1 // Exercise the streaming size cap.
					return resp, nil
				})}},
			}}
			err := d.Update(t.Context())
			switch {
			case tt.wantError != nil:
				if !errors.Is(err, tt.wantError) {
					t.Fatalf("error = %v, want %v", err, tt.wantError)
				}
			case tt.status != 200:
				if err == nil || strings.Contains(err.Error(), key) {
					t.Fatal("unsafe or missing download failure")
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
				p, ok, err := d.Lookup(t.Context(), location.Request{IP: c.IP})
				if err != nil || !ok || p.CityName != "Exampleford" {
					t.Fatalf("updated database lookup: %+v %v %v", p, ok, err)
				}
			}
			if err != nil {
				if _, statErr := os.Stat(filename); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatal("failed update left a database behind")
				}
			}
			if temp, _ := filepath.Glob(filepath.Join(filepath.Dir(filename), ".maxmind-*")); len(temp) != 0 {
				t.Fatalf("temporary files remain: %v", temp)
			}
		})
	}
}

func TestHTTPDeadlineAndSafeDefaultTransport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()
	d := location.IpInfoDriver{BaseURL: server.URL, HTTP: location.HTTPConfig{
		HTTPClient: &http.Client{Timeout: time.Second},
	}}
	req := location.Request{IP: "192.0.2.1"}
	if _, ok, err := d.Lookup(t.Context(), req); ok || !errors.Is(err, location.ErrSSRFBlocked) {
		t.Fatalf("client with default transport bypassed dial policy: %v, %v", ok, err)
	}

	d.HTTP.AllowPrivateTargets = true
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, ok, err := d.Lookup(ctx, req); ok || !errors.Is(err, location.ErrTimeout) {
		t.Fatalf("request deadline: %v, %v", ok, err)
	}
}

type updateStub struct {
	stubDriver
	update func(context.Context) error
}

func (d updateStub) Update(ctx context.Context) error { return d.update(ctx) }

func TestManagerUpdatesDriversInOrder(t *testing.T) {
	fail := errors.New("test update failure")
	var events []string
	updater := func(name string, err error) updateStub {
		return updateStub{stubDriver: stubDriver{name: name}, update: func(context.Context) error {
			events = append(events, name)
			return err
		}}
	}
	m, err := location.NewManager(location.WithDriver(updater("first", nil)),
		location.WithFallbacks(location.CloudflareDriver{}, updater("second", fail), updater("third", nil)))
	if err != nil {
		t.Fatal(err)
	}
	err = m.Update(t.Context(), func(name, status string) { events = append(events, name+" "+status) })
	if !errors.Is(err, fail) {
		t.Fatalf("update reported %v", err)
	}
	if got, want := strings.Join(events, ","), "first updating,first,first updated,second updating,second,second failed"; got != want {
		t.Fatalf("update events = %s, want %s", got, want)
	}
}

func TestCloudflareRejectsAmbiguousAndInvalidHeaders(t *testing.T) {
	proxies, _, err := location.ParseTrustedProxies("192.0.2.0/24")
	if err != nil {
		t.Fatal(err)
	}
	driver := location.CloudflareDriver{Config: location.CloudflareConfig{TrustedProxies: proxies}}
	for _, tt := range []struct {
		name, country string
		extra         http.Header
	}{
		{name: "duplicate country", country: "GB", extra: http.Header{"Cf-Ipcountry": {"GB", "US"}}},
		{name: "duplicate city", country: "GB", extra: http.Header{"Cf-Ipcity": {"London", "Exampleford"}}},
		{name: "duplicate unused header", country: "GB", extra: http.Header{"Cf-Ray": {"one", "two"}}},
		{name: "case collision", country: "GB", extra: http.Header{"cf-ipcountry": {"US"}}},
		{name: "joined unknown", country: "GB, XX"},
		{name: "joined countries", country: "US,DE"},
		{name: "non-ASCII", country: "É"},
		{name: "too long", country: "USA"},
		{name: "Tor", country: "T1"},
		{name: "unknown", country: "xx"},
		{name: "empty", country: " "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := location.Request{IP: "192.0.2.1", PeerAddr: "192.0.2.5:443", Headers: http.Header{"Cf-Ipcountry": {tt.country}}}
			for k, values := range tt.extra {
				req.Headers[k] = values
			}
			if _, ok, err := driver.Lookup(t.Context(), req); ok || !errors.Is(err, location.ErrNotFound) {
				t.Fatalf("invalid headers: %v, %v", ok, err)
			}
		})
	}
	req := location.Request{PeerAddr: "192.0.2.5:443", Headers: http.Header{"Cf-Ipcountry": {" gb "}}}
	if p, ok, err := driver.Lookup(t.Context(), req); !ok || err != nil || p.CountryCode != "gb" {
		t.Fatalf("trimmed lowercase country: %+v, %v, %v", p, ok, err)
	}
}

func TestCredentialBearingRequestsRequireHTTPS(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("dispatched an insecure credential-bearing request")
		return testResponse(200, "{}"), nil
	})}
	cfg := location.HTTPDriverConfig{
		BaseURL: "http://example.test", HTTP: location.HTTPConfig{HTTPClient: client},
	}
	req := location.Request{IP: "192.0.2.1"}
	always := []location.Driver{
		location.IpApiProDriver(cfg), location.IpDataDriver(cfg), location.Ip2LocationIODriver(cfg),
		location.MaxMindDriver{Config: location.MaxMindConfig{WebEnabled: true, WebBaseURL: cfg.BaseURL, HTTP: cfg.HTTP}},
		location.MaxMindDriver{Config: location.MaxMindConfig{WebEnabled: true, WebHost: cfg.BaseURL, HTTP: cfg.HTTP}},
	}
	cfg.Token = "test-driver-token"
	withToken := []location.Driver{
		location.IpInfoDriver(cfg), location.IpInfoLiteDriver(cfg), location.KloudendDriver(cfg),
	}
	for _, d := range append(always, withToken...) {
		if _, ok, err := d.Lookup(t.Context(), req); ok || !errors.Is(err, location.ErrUnsafeURL) {
			t.Errorf("%s lookup: %v, %v", d.Name(), ok, err)
		}
	}
	for _, mm := range []location.MaxMindConfig{
		{DownloadURL: "http://example.test/database", LicenseKey: "test-license-key"},
		{DownloadURL: "http://example.test/download/{key}/database"},
		{DownloadURL: "http://example.test/signed?sig=opaque"},
	} {
		mm.LocalPath, mm.HTTP = filepath.Join(t.TempDir(), "local.mmdb"), cfg.HTTP
		if err := (location.MaxMindDriver{Config: mm}).Update(t.Context()); !errors.Is(err, location.ErrUnsafeURL) {
			t.Errorf("insecure download: %v", err)
		}
	}
	if _, err := (location.IpApiDriver{BaseURL: "http://example.test/custom?token=opaque"}).URL(req.IP); !errors.Is(err, location.ErrUnsafeURL) {
		t.Errorf("custom HTTP base URL with query: %v", err)
	}
	for _, d := range []interface{ URL(string) (string, error) }{
		location.IpInfoDriver{BaseURL: cfg.BaseURL},
		location.IpInfoLiteDriver{BaseURL: cfg.BaseURL},
		location.KloudendDriver{BaseURL: cfg.BaseURL},
	} {
		if endpoint, err := d.URL(req.IP); err != nil || !strings.HasPrefix(endpoint, cfg.BaseURL+"/") {
			t.Errorf("tokenless endpoint = %q, %v", endpoint, err)
		}
	}
}

func TestStalledTLSHandshakeClosesConnection(t *testing.T) {
	for _, mode := range []string{"cancel request", "request deadline", "handshake timeout"} {
		t.Run(mode, func(t *testing.T) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()

			started := make(chan struct{})
			closed := make(chan error, 1)
			go func() {
				conn, err := listener.Accept()
				if err != nil {
					closed <- err
					return
				}
				defer conn.Close()
				_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
				var hello [1]byte
				if _, err := io.ReadFull(conn, hello[:]); err != nil {
					closed <- err
					return
				}
				close(started)
				_, err = io.Copy(io.Discard, conn)
				closed <- err // io.Copy returns nil at EOF.
			}()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cfg := location.HTTPConfig{AllowPrivateTargets: true, Timeout: 10 * time.Second, ConnectTimeout: 10 * time.Second}
			want := error(location.ErrTimeout)
			switch mode {
			case "cancel request":
				want = context.Canceled
			case "request deadline":
				var cancelDeadline context.CancelFunc
				ctx, cancelDeadline = context.WithTimeout(ctx, 200*time.Millisecond)
				defer cancelDeadline()
			case "handshake timeout":
				cfg.ConnectTimeout = 200 * time.Millisecond
			}
			d := location.IpInfoDriver{BaseURL: "https://" + listener.Addr().String(), HTTP: cfg}
			result := make(chan error, 1)
			go func() {
				_, _, err := d.Lookup(ctx, location.Request{IP: "192.0.2.1"})
				result <- err
			}()
			select {
			case <-started:
			case err := <-closed:
				t.Fatalf("failed to read the TLS ClientHello: %v", err)
			case <-time.After(2 * time.Second):
				t.Fatal("TLS handshake never started")
			}
			if mode == "cancel request" {
				cancel()
			}
			select {
			case err := <-result:
				if !errors.Is(err, want) {
					t.Fatalf("TLS lookup = %v, want %v", err, want)
				}
			case <-time.After(time.Second):
				t.Fatal("stalled TLS request did not return promptly")
			}
			select {
			case err := <-closed:
				if err != nil {
					t.Fatalf("server did not observe EOF: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("stalled TLS socket remained open")
			}
		})
	}
}

func TestURLRedactionDropsDownloadSecrets(t *testing.T) {
	raw := "https://example.test/download/secret-key/file?custom=secret"
	var sanitized *url.Error
	if err := location.SanitizeError(&url.Error{URL: raw, Err: errors.New(raw)}); !errors.As(err, &sanitized) ||
		sanitized.URL != "https://example.test" || strings.Contains(err.Error(), "secret") {
		t.Fatal("sanitized error retained a URL path, query, or opaque error")
	}
	if err := location.SanitizeError(&url.Error{URL: "%", Err: errors.New(raw)}); !errors.As(err, &sanitized) || sanitized.URL != "REDACTED" {
		t.Fatal("malformed URL was not redacted")
	}
	raw = "https://user:test-secret@example.test/path?custom=test-secret&custom=two&key=test-secret&token=test-secret&api-key=test-secret&license_key=test-secret&fields=country&ip=192.0.2.1&edition_id=GeoLite2-City&suffix=tar.gz#test-secret"
	redacted, err := url.Parse(location.RedactURL(raw))
	if err != nil || redacted.User != nil || redacted.Fragment != "" || strings.Contains(redacted.String(), "test-secret") {
		t.Fatal("redacted URL retained credentials")
	}
	query := redacted.Query()
	for _, name := range []string{"custom", "key", "token", "api-key", "license_key"} {
		if got := query.Get(name); got != "REDACTED" {
			t.Errorf("%s was not redacted", name)
		}
	}
	for name, want := range map[string]string{"fields": "country", "ip": "192.0.2.1", "edition_id": "GeoLite2-City", "suffix": "tar.gz"} {
		if got := query.Get(name); got != want {
			t.Errorf("public query value %s = %q, want %q", name, got, want)
		}
	}
}

func TestMaxMindLocalDatabaseTypeAndFallback(t *testing.T) {
	c := maxMindFixture(t)
	for _, tt := range []struct {
		database, mode string
		country, city  string
	}{
		{database: "GeoLite2-Country"},
		{database: "GeoLite2-Country", mode: "city"},
		{database: "GeoLite2-City", mode: "country"},
		{database: "GeoIP2-Enterprise", mode: "city"},
		{database: "GeoIP2-Enterprise", mode: "country"},
		{database: "GeoLite2-ASN", mode: "country"},
		{database: "Custom-Country", mode: "country"},
		{database: "Custom-City", mode: "city"},
		{database: "GeoLite2-City", mode: "city", country: "GB", city: "Exampleford"},
		{database: "GeoLite2-Country", mode: "country", country: "GB"},
	} {
		t.Run(tt.database+"/"+tt.mode, func(t *testing.T) {
			c.DatabaseType = tt.database
			driver := location.MaxMindDriver{Config: location.MaxMindConfig{LocalPath: writeSyntheticMMDB(t, c), LocalType: tt.mode}}
			p, ok, err := driver.Lookup(t.Context(), location.Request{IP: c.IP})
			if tt.country != "" {
				if !ok || err != nil || p.CountryCode != tt.country || p.CityName != tt.city {
					t.Fatalf("valid database mode: %+v, %v, %v", p, ok, err)
				}
				return
			}
			if ok || !errors.Is(err, location.ErrDatabaseInvalid) {
				t.Fatalf("incompatible database: %v, %v", ok, err)
			}
			fallback := stubDriver{"fallback", func(context.Context, location.Request) (location.Position, bool, error) {
				return location.Position{CountryCode: "BE"}, true, nil
			}}
			m, err := location.NewManager(location.WithDriver(driver), location.WithFallbacks(fallback))
			if err != nil {
				t.Fatal(err)
			}
			if p, ok := m.Get(t.Context(), c.IP); !ok || p.Driver != "fallback" || p.CountryCode != "BE" {
				t.Fatalf("fallback after incompatible database: %+v, %v", p, ok)
			}
		})
	}

	// Installing an incompatible database must fail before replacing a working one.
	t.Run("install rejects incompatible type without clobbering active db", func(t *testing.T) {
		activePath := filepath.Join(t.TempDir(), "active.mmdb")
		cityCase := c
		cityCase.DatabaseType = "GeoLite2-City"
		citySrc := writeSyntheticMMDB(t, cityCase)
		asnCase := c
		asnCase.DatabaseType = "GeoLite2-ASN"
		asnSrc := writeSyntheticMMDB(t, asnCase)

		cfg := location.MaxMindConfig{LocalPath: activePath, LocalType: "city"}
		db := location.NewLocalMaxMindDatabase(cfg)
		if err := db.Install(t.Context(), citySrc); err != nil {
			t.Fatalf("install initial city db: %v", err)
		}
		if err := db.Install(t.Context(), asnSrc); !errors.Is(err, location.ErrDatabaseInvalid) {
			t.Fatalf("install incompatible ASN db: err = %v, want ErrDatabaseInvalid", err)
		}
		driver := location.MaxMindDriver{Config: cfg}
		if p, ok, err := driver.Lookup(t.Context(), location.Request{IP: c.IP}); !ok || err != nil || p.CityName != "Exampleford" {
			t.Fatalf("active city db was clobbered: %+v, %v, %v", p, ok, err)
		}
	})
}

func TestMaxMindDownloadRedirect(t *testing.T) {
	const key = "test-redirect-license"
	c := maxMindFixture(t)
	body := archiveBytes(t, archiveEntry{"edition/file.mmdb", tar.TypeReg, syntheticMMDB(t, c)})
	for _, tt := range []struct {
		name, redirect string
		secondStatus   int
		wantError      error
	}{
		{name: "presigned HTTPS", redirect: "https://cdn.example.test/object?signature=presigned", secondStatus: 200},
		{name: "relative HTTPS", redirect: "/object?signature=presigned", secondStatus: 200},
		{name: "HTTP downgrade", redirect: "http://cdn.example.test/object", wantError: location.ErrUnsafeURL},
		{name: "userinfo", redirect: "https://user:password@cdn.example.test/object", wantError: location.ErrUnsafeURL},
		{name: "inherited key path", redirect: "next-object", wantError: location.ErrUnsafeURL},
		{name: "reflected key in query", redirect: "https://cdn.example.test/object?leaked=" + key, wantError: location.ErrUnsafeURL},
		{name: "reflected key in path", redirect: "https://cdn.example.test/prefix/" + key + "/object", wantError: location.ErrUnsafeURL},
		{name: "double redirect", redirect: "https://cdn.example.test/object?signature=presigned", secondStatus: 302},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "local.mmdb")
			calls := 0
			firstBody := &trackedResponseBody{Reader: strings.NewReader("redirect")}
			d := location.MaxMindDriver{Config: location.MaxMindConfig{
				LocalPath: filename, LicenseKey: key,
				DownloadURL: "https://download.example.test/download/{key}/start?license_key={key}",
				HTTP: location.HTTPConfig{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					switch calls {
					case 1:
						if r.Method != http.MethodGet || r.URL.Query().Get("license_key") != key {
							t.Error("initial download omitted its license key")
						}
						return &http.Response{StatusCode: 302, Header: http.Header{"Location": {tt.redirect}}, Body: firstBody}, nil
					case 2:
						if tt.secondStatus == 0 {
							t.Fatal("sent a request to an unsafe redirect target")
						}
						if !firstBody.closed || r.Method != http.MethodGet || r.URL.Path != "/object" ||
							r.URL.Query().Get("signature") != "presigned" || strings.Contains(r.URL.String(), key) ||
							r.Header.Get("Authorization") != "" || r.Header.Get("Referer") != "" {
							t.Error("redirect handoff retained credentials or left the first body open")
						}
						resp := testResponse(tt.secondStatus, string(body))
						resp.Header = http.Header{"Location": {"https://third.example.test/object"}}
						return resp, nil
					default:
						t.Fatal("followed more than one redirect")
						return nil, nil
					}
				})}},
			}}
			err := d.Update(t.Context())
			switch {
			case tt.wantError != nil:
				if !errors.Is(err, tt.wantError) || calls != 1 {
					t.Fatalf("unsafe redirect: calls=%d, error=%v", calls, err)
				}
			case tt.secondStatus == 302:
				if err == nil || !strings.Contains(err.Error(), "302") || calls != 2 {
					t.Fatalf("double redirect: calls=%d, error=%v", calls, err)
				}
			default:
				if err != nil || calls != 2 {
					t.Fatalf("valid redirect: calls=%d, error=%v", calls, err)
				}
				if p, ok, err := d.Lookup(t.Context(), location.Request{IP: c.IP}); !ok || err != nil || p.CityName != "Exampleford" {
					t.Fatalf("redirected install: %+v, %v, %v", p, ok, err)
				}
			}
			if !firstBody.closed {
				t.Fatal("redirect body remained open")
			}
			if err != nil {
				if _, err := os.Stat(filename); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("failed redirect published a database")
				}
			}
		})
	}
}

type trackedResponseBody struct {
	io.Reader
	closed bool
}

func (b *trackedResponseBody) Close() error {
	b.closed = true
	return nil
}

func TestAlternatingLocalDatabases(t *testing.T) {
	c := maxMindFixture(t)
	dir := t.TempDir()
	lookup := func(name string) any {
		t.Helper()
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := os.WriteFile(path, syntheticMMDB(t, c), 0600); err != nil {
				t.Fatal(err)
			}
		}
		driver := location.MaxMindDriver{Config: location.MaxMindConfig{LocalPath: path}}
		if _, ok, err := driver.Lookup(t.Context(), location.Request{IP: c.IP}); err != nil || !ok {
			t.Fatalf("%s: %v, %v", name, ok, err)
		}
		return location.CachedReaderForTest()
	}
	a, b := lookup("a"), lookup("b")
	if a == nil || b == nil || a == b || lookup("a") != a || lookup("b") != b {
		t.Fatal("alternating paths must reuse distinct readers")
	}
	for _, name := range []string{"c", "d", "e", "f", "g", "h"} {
		lookup(name)
	}
	if lookup("a") != a {
		t.Fatal("eviction before capacity")
	}
	lookup("i")
	if lookup("a") != a || lookup("b") == b {
		t.Fatal("expected only the least recently used reader to be evicted")
	}
}
