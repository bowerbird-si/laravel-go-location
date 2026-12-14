package laravellocation_test

import (
	"github.com/bowerbird-si/laravel-go-location/laravellocation"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func Example() {
	_ = laravel.Options{
		Packages: []laravel.Package{laravellocation.New()},
		Routes: laravel.Routes{
			Web: func(route *routing.Router, _ *config.Config) {
				route.Get("/country", func(r *web.Request) *web.Response {
					position, ok := laravellocation.GetForRequest(r)
					if !ok {
						return web.Text("Country unavailable")
					}
					return web.Text(position.CountryCode)
				})
			},
		},
	}
}
