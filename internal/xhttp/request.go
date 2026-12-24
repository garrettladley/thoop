package xhttp

import (
	"net"
	"net/http"
)

func GetRequestIP(r *http.Request) string {
	// X-Forwarded-For may start with entries sent by the client itself, and Fly
	// ends it with the app's own address, so prefer the address Fly's proxy saw.
	if ip := r.Header.Get(FlyClientIP); ip != "" {
		return ip
	}
	if xff := r.Header.Get(XForwardedFor); xff != "" {
		if ip, _, err := net.SplitHostPort(xff); err == nil {
			return ip
		}
		return xff
	}
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return ip
	}
	return r.RemoteAddr
}
