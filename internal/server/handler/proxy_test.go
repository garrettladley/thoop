package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/garrettladley/thoop/internal/service/proxy"
	"github.com/garrettladley/thoop/internal/xcontext"
)

type fakeProxy struct{ got *proxy.ProxyRequest }

func (*fakeProxy) CheckRateLimit(context.Context, int64) (*proxy.RateLimitInfo, error) {
	return nil, nil
}

func (f *fakeProxy) ProxyRequest(_ context.Context, req *proxy.ProxyRequest) (*proxy.ProxyResponse, error) {
	f.got = req
	return &proxy.ProxyResponse{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

func TestHandleWhoopProxy_KeepsPathEscaped(t *testing.T) {
	t.Parallel()

	const path = "/api/whoop/v2/activity/sleep/a%3Fb%2Fc"

	var service fakeProxy
	req := httptest.NewRequestWithContext(xcontext.SetWhoopUserID(t.Context(), 1), http.MethodGet, path+"?limit=1", nil)
	NewProxy(&service).HandleWhoopProxy(httptest.NewRecorder(), req)

	if service.got == nil {
		t.Fatal("expected the request to be proxied")
	}
	if service.got.Path != path || service.got.Query != "limit=1" {
		t.Errorf("proxied path %q and query %q, want %q and %q", service.got.Path, service.got.Query, path, "limit=1")
	}
}
