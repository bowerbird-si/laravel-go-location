package location_test

import (
	"context"
	"fmt"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	manager, err := location.NewManager(
		location.WithDriver(location.CloudflareDriver{
			Config: location.CloudflareConfig{TrustAllProxies: true},
		}),
		location.WithTotalTimeout(3*time.Second),
	)
	if err != nil {
		panic(err)
	}

	req := location.Request{
		IP:           "192.0.2.10",
		TrustedProxy: true,
		Headers: map[string][]string{
			"Cf-Ipcountry": {"GB"},
			"Cf-Ipcity":    {"Exampleford"},
		},
	}
	if pos, ok := manager.Lookup(context.Background(), req); ok {
		fmt.Printf("%s (%s) via %s\n", pos.CityName, pos.CountryCode, pos.Driver)
	}
	// Output: Exampleford (GB) via cloudflare
}
