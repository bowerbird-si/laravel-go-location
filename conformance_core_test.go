package location_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
	"github.com/bowerbird-si/laravel-go-location/locationtest"
)

type coreCase struct {
	ID            string
	Fn            string
	IP            string
	Driver        string
	Fallbacks     []string
	Attributes    map[string]any
	Config        map[string]any
	Headers       map[string]string
	RemoteAddr    string            `json:"remote_addr"`
	CustomIP      string            `json:"custom_ip"`
	CustomHeaders map[string]string `json:"custom_headers"`
	Responses     map[string]map[string]any
	HTTPResponses map[string]struct {
		Status int
		Body   json.RawMessage
	} `json:"http_responses"`
	HTTP         map[string]float64
	TotalTimeout *float64 `json:"total_timeout"`
	LocalType    string   `json:"local_type"`
	DatabaseType string   `json:"database_type"`
	DBLanguages  []string `json:"db_languages"`
	Locales      []string
	Entries      map[string]map[string]any
}

func readCases[T any](t testing.TB, filename string) []T {
	t.Helper()
	f, err := os.Open(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var root struct{ Cases []T }
	decoder := json.NewDecoder(f)
	decoder.UseNumber()
	if err := decoder.Decode(&root); err != nil {
		t.Fatalf("%s: %v", filename, err)
	}
	return root.Cases
}

func TestCoreConformance(t *testing.T) {
	files, err := filepath.Glob("conformance/fixtures/*.json")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	seen := map[string]bool{}
	for _, file := range files {
		cases := map[string]coreCase{}
		for _, c := range readCases[coreCase](t, filepath.Join("conformance/cases", filepath.Base(file))) {
			cases[c.ID] = c
		}
		for _, fixture := range readCases[struct {
			ID  string
			Out map[string]any
		}](t, file) {
			count++
			t.Run(fixture.ID, func(t *testing.T) {
				c, ok := cases[fixture.ID]
				if !ok || seen[fixture.ID] {
					t.Fatal("missing input or duplicate fixture ID")
				}
				seen[fixture.ID] = true
				delete(cases, fixture.ID)
				got := runCoreCase(t, c)
				want := normalizePHPFixture(c, fixture.Out)
				if !reflect.DeepEqual(got, want) {
					g, _ := json.Marshal(got)
					w, _ := json.Marshal(want)
					t.Fatalf("got %s\nwant %s", g, w)
				}
			})
		}
		for id := range cases {
			t.Errorf("%s has no fixture for %s", file, id)
		}
	}
	if count != 66 {
		t.Errorf("loaded %d cases, want 66", count)
	}
}

func runCoreCase(t *testing.T, c coreCase) map[string]any {
	t.Helper()
	ctx := t.Context()
	httpCfg := location.HTTPConfig{HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept = %q", r.Header.Get("Accept"))
		}
		for pattern, response := range c.HTTPResponses {
			if pattern == "http://ipinfo.io/*" {
				pattern = "https://ipinfo.io/*"
			}
			if strings.HasPrefix(r.URL.String(), strings.TrimSuffix(pattern, "*")) {
				body := string(response.Body)
				if strings.HasPrefix(body, "\"") {
					_ = json.Unmarshal(response.Body, &body)
				}
				return testResponse(response.Status, body), nil
			}
		}
		t.Errorf("unexpected request %s", location.RedactURL(r.URL.String()))
		return testResponse(http.StatusNotFound, ""), nil
	})}}
	driver := func(name string) location.Driver {
		t.Helper()
		return fixtureDriver(name, c.Config, httpCfg)
	}
	switch c.Fn {
	case "position.make", "position.is_empty":
		p := location.MakePosition(c.Attributes)
		result := map[string]any{"is_empty": p.IsEmpty()}
		if c.Fn == "position.make" {
			result["array"] = p.ToMap()
		}
		return result
	case "driver.url":
		d := driver(c.Driver).(interface{ URL(string) (string, error) })
		value, err := d.URL(c.IP)
		if err != nil {
			t.Fatal(err)
		}
		return map[string]any{"url": value}
	case "manager.driver_not_found":
		_, err := location.NewManager(location.WithDriver(driver(c.Driver)))
		if !errors.Is(err, location.ErrDriverNotFound) {
			t.Fatalf("unknown driver error = %v", err)
		}
		return map[string]any{"error_class": "Stevebauman\\Location\\Exceptions\\DriverDoesNotExistException"}
	case "manager.drivers":
		m := fixtureManager(t, driver(c.Driver), c.Fallbacks, driver)
		var names []string
		for _, d := range m.Drivers() {
			names = append(names, d.Name())
		}
		return map[string]any{"drivers": jsonValue(t, names)}
	case "manager.resolve_request_using":
		m := fixtureManager(t, driver("cloudflare"), nil, driver)
		m.ResolveRequestUsing(func(context.Context) location.Request {
			return requestFixture(c.CustomIP, c.CustomHeaders)
		})
		p, ok := m.Get(ctx, "")
		return fixturePosition(p, ok)
	case "manager.total_timeout":
		return timeoutFixture(t, c)
	case "http.lookup", "cloudflare.lookup":
		var primary string
		var fallbackNames []string
		if c.Fn == "cloudflare.lookup" {
			primary, fallbackNames = "cloudflare", c.Fallbacks
		} else {
			primary, _ = c.Config["location.driver"].(string)
			for _, name := range c.Config["location.fallbacks"].([]any) {
				fallbackNames = append(fallbackNames, name.(string))
			}
		}
		enabled, _ := c.Config["location.testing.enabled"].(bool)
		testingIP, _ := c.Config["location.testing.ip"].(string)
		m := fixtureManager(t, driver(primary), fallbackNames, driver, location.WithTesting(enabled, testingIP))
		m.ResolveRequestUsing(func(context.Context) location.Request {
			return requestFixture(c.RemoteAddr, c.Headers)
		})
		p, ok := m.Get(ctx, c.IP)
		return fixturePosition(p, ok)
	case "fake.lookup":
		responses := make(map[string]location.Position)
		for pattern, attrs := range c.Responses {
			responses[pattern] = location.MakePosition(attrs)
		}
		fake := locationtest.NewFake(responses)
		p, ok := fake.Get(ctx, c.IP)
		return fixturePosition(p, ok)
	case "maxmind.local":
		d := location.MaxMindDriver{Config: location.MaxMindConfig{
			LocalType: c.LocalType, Locales: c.Locales, LocalPath: writeSyntheticMMDB(t, c),
		}}
		m := fixtureManager(t, d, nil, driver)
		p, ok := m.Get(ctx, c.IP)
		return fixturePosition(p, ok)
	case "maxmind.locales":
		return map[string]any{"locales": jsonValue(t, location.NormalizeLocales(c.Locales))}
	default:
		t.Fatalf("unknown fixture function %q", c.Fn)
		return nil
	}
}

func fixtureDriver(name string, config map[string]any, httpCfg location.HTTPConfig) location.Driver {
	tokenKey := map[string]string{
		"ip_api_pro": "ip_api", "ip_info": "ipinfo", "ip_info_lite": "ipinfo",
		"ip_data": "ipdata", "ip2locationio": "ip2locationio", "kloudend": "kloudend",
	}[name]
	token, _ := config["location."+tokenKey+".token"].(string)
	cfg := location.HTTPDriverConfig{HTTP: httpCfg, Token: token}
	switch name {
	case "ip_api":
		return location.IpApiDriver(cfg)
	case "ip_api_pro":
		return location.IpApiProDriver(cfg)
	case "ip_info":
		return location.IpInfoDriver(cfg)
	case "ip_info_lite":
		return location.IpInfoLiteDriver(cfg)
	case "ip_data":
		return location.IpDataDriver(cfg)
	case "ip2locationio":
		return location.Ip2LocationIODriver(cfg)
	case "geo_plugin":
		return location.GeoPluginDriver(cfg)
	case "kloudend":
		return location.KloudendDriver(cfg)
	case "cloudflare":
		return location.CloudflareDriver{Config: location.CloudflareConfig{TrustAllProxies: true}}
	case "maxmind":
		return location.MaxMindDriver{}
	default:
		return nil
	}
}

func fixturePosition(p location.Position, ok bool) map[string]any {
	if !ok {
		return map[string]any{"position": false}
	}
	result := p.ToMap()
	if p.Driver == "" {
		// The PHP fake fixture omits the unset driver property.
		delete(result, "driver")
	} else {
		classes := map[string]string{
			"ip_api": "IpApi", "ip_api_pro": "IpApiPro", "ip_info": "IpInfo",
			"ip_info_lite": "IpInfoLite", "ip_data": "IpData", "ip2locationio": "Ip2locationio",
			"geo_plugin": "GeoPlugin", "kloudend": "Kloudend", "cloudflare": "Cloudflare",
			"maxmind": "MaxMind",
		}
		result["driver_class"] = "Stevebauman\\Location\\Drivers\\" + classes[p.Driver]
	}
	return map[string]any{"position": result}
}

func fixtureManager(t *testing.T, primary location.Driver, names []string, driver func(string) location.Driver, opts ...location.ManagerOption) *location.Manager {
	t.Helper()
	fallbacks := make([]location.Driver, 0, len(names))
	for _, name := range names {
		fallbacks = append(fallbacks, driver(name))
	}
	m, err := location.NewManager(append(opts, location.WithDriver(primary), location.WithFallbacks(fallbacks...))...)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func requestFixture(ip string, headers map[string]string) location.Request {
	r, _ := http.NewRequest(http.MethodGet, "http://example.test", nil)
	r.RemoteAddr = ip
	for key, val := range headers {
		r.Header.Set(key, val)
	}
	return location.RequestFromHTTP(r, "")
}

func timeoutFixture(t *testing.T, c coreCase) map[string]any {
	t.Helper()
	var deadlines []time.Duration
	httpCfg := location.HTTPConfig{
		Timeout:        fixtureDuration(c.HTTP["timeout"]),
		ConnectTimeout: fixtureDuration(c.HTTP["connect_timeout"]),
		HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			deadline, ok := r.Context().Deadline()
			if !ok {
				t.Fatal("HTTP request lacked a deadline")
			}
			deadlines = append(deadlines, time.Until(deadline))
			return testResponse(500, ""), nil
		})},
	}
	var opts []location.ManagerOption
	if c.TotalTimeout != nil {
		opts = append(opts, location.WithTotalTimeout(fixtureDuration(*c.TotalTimeout)))
	}
	driver := func(name string) location.Driver { return fixtureDriver(name, nil, httpCfg) }
	m := fixtureManager(t, driver("ip_api"), []string{"ip_info", "geo_plugin"}, driver, opts...)
	p, ok := m.Get(t.Context(), c.IP)
	result := fixturePosition(p, ok)
	result["calls"] = jsonValue(t, len(deadlines))
	result["first_timeout_le_budget"] = nil
	if c.TotalTimeout == nil {
		for _, remaining := range deadlines {
			if remaining <= 2*time.Second || remaining > fixtureDuration(c.HTTP["timeout"]) {
				t.Errorf("HTTP deadline = %s", remaining)
			}
		}
	} else if len(deadlines) > 0 {
		result["first_timeout_le_budget"] = deadlines[0] > 0 && deadlines[0] <= fixtureDuration(*c.TotalTimeout)
	}
	return result
}

// Compare observable behavior across the two runtimes. PHP's exception text and
// Guzzle option representation have Go-specific equivalents. The dial deadline
// has a separate transport test (TestConnectBudget).
func normalizePHPFixture(c coreCase, out map[string]any) map[string]any {
	switch c.ID {
	case "ipinfo-url-no-token", "ipinfo-url-with-token":
		// The Go driver upgrades the PHP endpoint to HTTPS to protect tokens.
		out["url"] = strings.Replace(out["url"].(string), "http://ipinfo.io/", "https://ipinfo.io/", 1)
	}
	switch c.Fn {
	case "manager.driver_not_found":
		delete(out, "message")
	case "manager.total_timeout":
		delete(out, "first_connect_le_budget")
		delete(out, "exact_options")
	}
	return out
}

func fixtureDuration(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second))
}

func jsonValue(t *testing.T, value any) any {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}
