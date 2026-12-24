package xhttp

import (
	"fmt"
	"math"
	"net/http"
	"time"
)

const (
	XForwardedFor    = "X-Forwarded-For"
	FlyClientIP      = "Fly-Client-Ip"
	XContentTypeOpts = "X-Content-Type-Options"
	XFrameOpts       = "X-Frame-Options"
	XXSSProtection   = "X-Xss-Protection"
	ReferrerPolicy   = "Referrer-Policy"
)

const (
	ContentType      = "Content-Type"
	ContentLength    = "Content-Length"
	ContentEncoding  = "Content-Encoding"
	AcceptEncoding   = "Accept-Encoding"
	Vary             = "Vary"
	XRateLimitReason = "X-Ratelimit-Reason"
	XSessionID       = "X-Session-Id"
	XAPIKey          = "X-Api-Key" //nolint:gosec // this is a header name, not a credential
)

func SetHeaderRequestID(w http.ResponseWriter, requestID string) {
	const headerName = "X-Request-ID"
	w.Header().Set(headerName, requestID)
}

func SetHeaderContentTypeApplicationJSON(w http.ResponseWriter) {
	const applicationJSON = "application/json"
	w.Header().Set(ContentType, applicationJSON)
}

func SetHeaderContentTypeTextHTMLCharsetUTF8(w http.ResponseWriter) {
	const textHTMLCharsetUTF8 = "text/html; charset=utf-8"
	w.Header().Set(ContentType, textHTMLCharsetUTF8)
}

func SetHeaderRetryAfter(w http.ResponseWriter, retryAfter time.Duration) {
	const retryAfterHeader = "Retry-After"
	// round up so clients don't retry before the limit resets
	retryAfterSeconds := int(math.Ceil(retryAfter.Seconds()))
	w.Header().Set(retryAfterHeader, fmt.Sprintf("%d", retryAfterSeconds))
}

func SetRequestHeaderSessionID(req *http.Request, sessionID string) {
	req.Header.Set(XSessionID, sessionID)
}

func SetRequestHeaderAPIKey(req *http.Request, apiKey string) {
	req.Header.Set(XAPIKey, apiKey)
}

func GetRequestHeaderSessionID(req *http.Request) string {
	return req.Header.Get(XSessionID)
}

func GetRequestHeaderAPIKey(req *http.Request) string {
	return req.Header.Get(XAPIKey)
}
