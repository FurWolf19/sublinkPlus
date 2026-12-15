package routers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func newPaymentRouteTestEngine(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	Payment(engine)
	return engine
}

func TestPaymentRoutesRegistered(t *testing.T) {
	engine := newPaymentRouteTestEngine(t)

	found := map[string]bool{}
	for _, route := range engine.Routes() {
		found[route.Method+" "+route.Path] = true
	}

	want := []string{
		"GET /api/v1/settings/payment",
		"POST /api/v1/settings/payment",
		"POST /pay/start",
		"POST /pay/start/:out_trade_no/:return_token",
		"GET /pay/return/:out_trade_no/:return_token",
		"GET /pay/status/:out_trade_no/:return_token",
		"GET /api/v1/public/payments/epay/notify",
		"GET /api/v1/orders",
		"GET /api/v1/orders/:id",
		"POST /api/v1/orders/renew",
		"POST /api/v1/orders/:id/mark-paid",
		"POST /api/v1/orders/:id/close",
	}
	for _, route := range want {
		if !found[route] {
			t.Fatalf("missing route %s (have %v)", route, found)
		}
	}
}

func TestPaymentNotifyOnlyAcceptsGet(t *testing.T) {
	engine := newPaymentRouteTestEngine(t)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/public/payments/epay/notify", nil)
			engine.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusNotFound && recorder.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s: status=%d body=%q", method, recorder.Code, recorder.Body.String())
			}
			if recorder.Body.String() == "success" {
				t.Fatalf("%s: notification endpoint accepted a non-GET request", method)
			}
		})
	}
}

func TestPaymentAdminRoutesRequireAuth(t *testing.T) {
	engine := newPaymentRouteTestEngine(t)

	paths := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/settings/payment"},
		{http.MethodPost, "/api/v1/settings/payment"},
		{http.MethodGet, "/api/v1/orders"},
		{http.MethodGet, "/api/v1/orders/1"},
		{http.MethodPost, "/api/v1/orders/renew"},
		{http.MethodPost, "/api/v1/orders/1/mark-paid"},
		{http.MethodPost, "/api/v1/orders/1/close"},
	}
	for _, tc := range paths {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, nil)
			engine.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusForbidden {
				t.Fatalf("%s: status=%d body=%q", tc.path, recorder.Code, recorder.Body.String())
			}
		})
	}
}
