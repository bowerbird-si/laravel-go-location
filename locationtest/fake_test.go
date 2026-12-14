package locationtest_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/bowerbird-si/laravel-go-location"
	"github.com/bowerbird-si/laravel-go-location/locationtest"
)

func TestOrderedFakeAndManager(t *testing.T) {
	m, err := location.NewManager(location.WithDriver(location.CloudflareDriver{}))
	if err != nil {
		t.Fatal(err)
	}
	template := location.Position{IP: "192.0.2.7", CityName: "Exampleville"}
	fake := locationtest.NewFakeOrdered([]locationtest.Rule{
		{Pattern: "192.*.2.*", Position: template},
		{Pattern: "192.0.2.1", Position: location.Position{CityName: "Exact"}},
		{Pattern: "127.0.0.1", Position: template},
	}, m)
	for _, ip := range []string{"192.0.2.1", "192.0.2.2", ""} {
		want := ip
		if want == "" {
			want = "127.0.0.1"
		}
		got, ok := fake.Get(t.Context(), ip)
		if !ok || got.CityName != template.CityName || got.IP != want {
			t.Fatalf("Get(%q): %+v, %v", ip, got, ok)
		}
	}
	if got := fake.Lookups(); !slices.Equal(got, []string{"192.0.2.1", "192.0.2.2", "127.0.0.1"}) {
		t.Fatalf("lookups: %v", got)
	}
	if got := fake.Drivers(); len(got) != 1 || got[0].Name() != "cloudflare" {
		t.Fatalf("drivers: %v", got)
	}
	if !fake.IsLocationTestFake() {
		t.Fatal("fake marker missing")
	}
	fake.Reset()
	if len(fake.Lookups()) > 0 {
		t.Fatal("reset retained lookups")
	}
}

func TestMapFakeConcurrentLookups(t *testing.T) {
	fake := locationtest.NewFake(map[string]location.Position{
		"*":           {CityName: "Fallback"},
		"192.0.2.100": {CityName: "Exact"},
	})
	var callers sync.WaitGroup
	for range 20 {
		callers.Go(func() {
			pos, ok := fake.Get(t.Context(), "192.0.2.100")
			if !ok || pos.CityName != "Exact" {
				t.Errorf("exact lookup: %+v, %v", pos, ok)
			}
		})
	}
	callers.Wait()
	snapshot := fake.Lookups()
	if len(snapshot) != 20 {
		t.Fatalf("lookups: %v", snapshot)
	}
	snapshot[0] = ""
	if fake.Lookups()[0] != "192.0.2.100" {
		t.Fatal("lookups exposed internal slice")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok, err := fake.AsDriver().Lookup(ctx, location.Request{IP: "192.0.2.100"}); ok || err == nil {
		t.Fatalf("canceled lookup: %v, %v", ok, err)
	}
}
