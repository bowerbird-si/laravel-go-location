// Package laravellocation registers IP geolocation in Laravel for Go, as PHP's
// LocationServiceProvider does. Register New() in laravel.Options.Packages and
// call GetForRequest from a route. Client IPs come from the framework's
// trusted-proxy configuration. Cloudflare geolocation headers have a separate
// allowlist for the request's direct peer.
package laravellocation
