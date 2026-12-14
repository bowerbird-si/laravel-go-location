package location_test

import (
	"context"
	"fmt"
	"time"

	"github.com/bowerbird-si/laravel-go-location"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	prefixes, _, err := location.ParseTrustedProxies("192.0.2.0/24")
	if err != nil {
		panic(err)
	}
	manager, err := location.NewManager(
		location.WithDriver(location.CloudflareDriver{
			Config: location.CloudflareConfig{TrustedProxies: prefixes},
		}),
		location.WithTotalTimeout(3*time.Second),
	)
	if err != nil {
		panic(err)
	}

	req := location.Request{
		IP:       "192.0.2.10",
		PeerAddr: "192.0.2.5:443",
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
