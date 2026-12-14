package location

import (
	"net"
	"net/http"
)

// Request carries the explicit client IP and proxy trust information used by a
// lookup. It corresponds to PHP's LocationRequest.
type Request struct {
	IP           string
	Headers      http.Header
	PeerAddr     string
	TrustedProxy bool
}

// RequestFromHTTP uses clientIP or the direct peer and clones the request headers.
// Set clientIP to the result of your application's trusted-proxy IP resolution.
func RequestFromHTTP(r *http.Request, clientIP string) Request {
	if r == nil {
		return Request{IP: clientIP}
	}
	if clientIP == "" {
		clientIP = peerIP(r.RemoteAddr)
	}
	return Request{IP: clientIP, Headers: r.Header.Clone(), PeerAddr: r.RemoteAddr}
}

func peerIP(remoteAddr string) string {
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		remoteAddr = host
	}
	if ip, err := ValidateIP(remoteAddr); err == nil {
		return ip.String()
	}
	return ""
}
