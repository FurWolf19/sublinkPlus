package middlewares

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func captureAccessLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	gin.SetMode(gin.TestMode)

	oldWriter := gin.DefaultWriter
	logs := &bytes.Buffer{}
	gin.DefaultWriter = logs
	t.Cleanup(func() { gin.DefaultWriter = oldWriter })
	return logs
}

func TestAccessLoggerRedactsPaymentReturnTokenPaths(t *testing.T) {
	logs := captureAccessLogs(t)

	engine := gin.New()
	engine.Use(AccessLogger())
	handler := func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	}
	engine.GET("/pay/return/:out_trade_no/:return_token", handler)
	engine.GET("/pay/status/:out_trade_no/:return_token", handler)
	engine.POST("/pay/start/:out_trade_no/:return_token", handler)

	cases := []struct {
		method      string
		path        string
		wantPath    string
		wantStatus  string
		orderNo     string
		returnToken string
	}{
		{
			method:      http.MethodGet,
			path:        "/pay/return/ORDER-REDACT-ME/TOKEN-REDACT-ME",
			wantPath:    "/pay/return/[redacted]",
			wantStatus:  "204",
			orderNo:     "ORDER-REDACT-ME",
			returnToken: "TOKEN-REDACT-ME",
		},
		{
			method:      http.MethodGet,
			path:        "/pay/status/ORDER-STATUS-SECRET/STATUS-RETURN-SECRET",
			wantPath:    "/pay/status/[redacted]",
			wantStatus:  "204",
			orderNo:     "ORDER-STATUS-SECRET",
			returnToken: "STATUS-RETURN-SECRET",
		},
		{
			method:      http.MethodPost,
			path:        "/pay/start/ORDER-LEGACY-SECRET/LEGACY-RETURN-SECRET",
			wantPath:    "/pay/start/[redacted]",
			wantStatus:  "204",
			orderNo:     "ORDER-LEGACY-SECRET",
			returnToken: "LEGACY-RETURN-SECRET",
		},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.wantPath, func(t *testing.T) {
			logs.Reset()

			recorder := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, nil)
			engine.ServeHTTP(recorder, request)

			if recorder.Code != http.StatusNoContent {
				t.Fatalf("status=%d, want 204", recorder.Code)
			}
			output := logs.String()
			if !strings.Contains(output, tc.method) ||
				!strings.Contains(output, tc.wantPath) ||
				!strings.Contains(output, tc.wantStatus) {
				t.Fatalf("access log missing basic fields: %q", output)
			}
			for _, secret := range []string{tc.orderNo, tc.returnToken} {
				if strings.Contains(output, secret) {
					t.Fatalf("access log leaked %q: %q", secret, output)
				}
			}
		})
	}
}

func TestAccessLoggerKeepsNonPaymentPaths(t *testing.T) {
	logs := captureAccessLogs(t)

	engine := gin.New()
	engine.Use(AccessLogger())
	engine.GET("/pay/returns/:out_trade_no/:return_token", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	engine.GET("/api/pay/return/:out_trade_no/:return_token", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	for _, path := range []string{
		"/pay/returns/visible-order/visible-token",
		"/api/pay/return/visible-order/visible-token",
	} {
		logs.Reset()

		recorder := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		engine.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d, want 200", recorder.Code)
		}
		output := logs.String()
		if !strings.Contains(output, path) {
			t.Fatalf("access log altered non-payment path %q: %q", path, output)
		}
		if strings.Contains(output, "[redacted]") {
			t.Fatalf("access log redacted non-payment path %q: %q", path, output)
		}
	}
}

func TestAccessLoggerDoesNotLogQuerySecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oldWriter := gin.DefaultWriter
	var logs bytes.Buffer
	gin.DefaultWriter = &logs
	t.Cleanup(func() { gin.DefaultWriter = oldWriter })

	engine := gin.New()
	engine.Use(AccessLogger())
	engine.GET("/c", func(c *gin.Context) {
		c.Status(http.StatusForbidden)
	})

	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(
		t.Context(), http.MethodGet,
		"/c?token=subscription-secret-token&sign=gateway-secret-sign", nil)
	engine.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d, want 403", recorder.Code)
	}
	output := logs.String()
	if !strings.Contains(output, http.MethodGet) || !strings.Contains(output, "/c") || !strings.Contains(output, "403") {
		t.Fatalf("access log missing basic fields: %q", output)
	}
	for _, secret := range []string{"subscription-secret-token", "gateway-secret-sign", "token=", "sign="} {
		if strings.Contains(output, secret) {
			t.Fatalf("access log leaked %q: %q", secret, output)
		}
	}
}
