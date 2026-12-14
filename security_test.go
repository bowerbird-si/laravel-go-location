package location_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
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
	if strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "REDACTED") || !errors.Is(err, location.ErrTimeout) {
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
		if strings.Contains(fmt.Sprintf("%v %+v %#v %s", d, d, d, output.String()), token) {
			t.Errorf("%s exposes its credential", d.Name())
		}
		if d.Name() == "maxmind" {
			continue
		}
		_, _, err := d.Lookup(t.Context(), location.Request{IP: "192.0.2.1"})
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		Locales: []string{"de"}, HTTP: location.HTTPConfig{AllowPrivateTargets: true},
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
	c.Entries["192.0.2.0/24"]["city"] = map[string]any{"names": map[string]any{"en": "NewCity"}}
	disk.body, disk.version = syntheticMMDB(t, c), disk.version.Add(time.Second)
	assertCity("Exampleford")
	if disk.reads != 1 || disk.checks != 1 {
		t.Fatalf("refresh before TTL: %+v", disk)
	}
	expire()
	assertCity("NewCity")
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
