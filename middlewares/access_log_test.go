package middlewares

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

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
