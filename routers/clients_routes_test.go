package routers

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"sublink/database"
	"sublink/internal/testutil"
	"sublink/models"

	"github.com/gin-gonic/gin"
)

// newClientsRouteTestEngine 用真实 routers.Clients 注册路由，并准备一个内存库，
// 让处理器走到“token 查不到”的门禁分支而不是解引用 nil database.DB。
func newClientsRouteTestEngine(t *testing.T) *gin.Engine {
	t.Helper()

	gin.SetMode(gin.TestMode)

	oldDB := database.DB
	oldDialect := database.Dialect
	oldInitialized := database.IsInitialized

	db := testutil.OpenMemoryDB(t, "clients_routes_test")
	if err := db.AutoMigrate(
		&models.Subcription{},
		&models.Node{},
		&models.SubcriptionNode{},
		&models.SubcriptionGroup{},
		&models.SubcriptionAirport{},
		&models.SubcriptionScript{},
		&models.SubscriptionShare{},
		&models.ShareDevice{},
		&models.SubscriptionChainRule{},
		&models.Script{},
		&models.SystemSetting{},
	); err != nil {
		t.Fatalf("auto migrate clients route tables: %v", err)
	}

	database.DB = db
	database.Dialect = database.DialectSQLite
	database.IsInitialized = true

	if err := models.InitNodeCache(); err != nil {
		t.Fatalf("init node cache: %v", err)
	}
	if err := models.InitSubcriptionCache(); err != nil {
		t.Fatalf("init subscription cache: %v", err)
	}
	if err := models.InitSubscriptionShareCache(); err != nil {
		t.Fatalf("init subscription share cache: %v", err)
	}
	if err := models.InitChainRuleCache(); err != nil {
		t.Fatalf("init chain rule cache: %v", err)
	}
	if err := models.InitScriptCache(); err != nil {
		t.Fatalf("init script cache: %v", err)
	}
	if err := models.InitSettingCache(); err != nil {
		t.Fatalf("init setting cache: %v", err)
	}

	t.Cleanup(func() {
		models.WaitForPendingAccessRecords()
		database.DB = oldDB
		database.Dialect = oldDialect
		database.IsInitialized = oldInitialized
		testutil.CloseDB(t, db)
	})

	engine := gin.New()
	engine.Use(gin.Recovery())
	Clients(engine)
	return engine
}

// AC-P1-01：/c 与 /c/ 都直接注册到同一个处理器，不依赖 trailing-slash 重定向。
func TestClientsRoutesRegisterBothSlashVariants(t *testing.T) {
	engine := newClientsRouteTestEngine(t)

	handlers := map[string]string{}
	for _, route := range engine.Routes() {
		handlers[route.Method+" "+route.Path] = route.Handler
	}

	for _, key := range []string{
		"GET /c", "HEAD /c", "GET /c/", "HEAD /c/",
	} {
		handler, ok := handlers[key]
		if !ok {
			t.Fatalf("route %q is not registered; registered: %v", key, sortedRouteKeys(handlers))
		}
		if !strings.HasSuffix(handler, "api.GetClient") {
			t.Fatalf("route %q points to %q, want api.GetClient", key, handler)
		}
		if strings.Contains(handler, "Redirect") {
			t.Fatalf("route %q is served by redirect handler %q", key, handler)
		}
	}
}

func sortedRouteKeys(routes map[string]string) []string {
	keys := make([]string, 0, len(routes))
	for key := range routes {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// AC-P1-01：真实引擎上 /c 和 /c/ 的 GET/HEAD 都不得返回 3xx。
func TestClientRoutesNoTrailingSlashRedirect(t *testing.T) {
	engine := newClientsRouteTestEngine(t)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for _, path := range []string{"/c?token=route-probe-token", "/c/?token=route-probe-token"} {
			t.Run(method+path, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				engine.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), method, path, nil))

				if recorder.Code >= 300 && recorder.Code < 400 {
					t.Fatalf("%s %s: got redirect %d (Location=%q), want no 3xx", method, path, recorder.Code, recorder.Header().Get("Location"))
				}
				if location := recorder.Header().Get("Location"); location != "" {
					t.Fatalf("%s %s: unexpected Location %q", method, path, location)
				}
				if recorder.Code != http.StatusNotFound {
					t.Fatalf("%s %s: got %d, want 404 for unknown token (body %q)", method, path, recorder.Code, recorder.Body.String())
				}
				if strings.Contains(recorder.Body.String(), "ss://") {
					t.Fatalf("%s %s: unknown token leaked node body %q", method, path, recorder.Body.String())
				}
				if method == http.MethodHead && recorder.Body.Len() != 0 {
					t.Fatalf("%s %s: HEAD body must be empty, got %q", method, path, recorder.Body.String())
				}
			})
		}
	}
}

// newClientsFallbackTestEngine 模拟 main.go 的 NoRoute：先走 /c 特判，其余走 SPA fallback。
func newClientsFallbackTestEngine(t *testing.T) *gin.Engine {
	t.Helper()

	engine := newClientsRouteTestEngine(t)
	engine.NoRoute(func(c *gin.Context) {
		if HandleClientFallback(c) {
			return
		}
		c.JSON(http.StatusOK, gin.H{"fallback": c.Request.URL.Path})
	})
	return engine
}

func TestClientNamespaceFallbackRejectsMethodsAndSubpaths(t *testing.T) {
	engine := newClientsFallbackTestEngine(t)

	for _, path := range []string{"/c", "/c/"} {
		t.Run("POST "+path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil))
			if recorder.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status=%d body=%q, want 405", recorder.Code, recorder.Body.String())
			}
			if allow := recorder.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) || !strings.Contains(allow, http.MethodHead) {
				t.Fatalf("Allow=%q, want GET and HEAD", allow)
			}
		})
	}

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/c/missing"},
		{http.MethodGet, "/c/missing?token=some-token"},
		{http.MethodPost, "/c/missing"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), tc.method, tc.path, nil))
			if recorder.Code != http.StatusNotFound {
				t.Fatalf("status=%d body=%q, want 404", recorder.Code, recorder.Body.String())
			}
			if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
				t.Fatalf("Content-Type=%q, want text/html", got)
			}
			if strings.Contains(recorder.Body.String(), "Subscription not found") {
				t.Fatalf("fallback returned legacy JSON error body: %q", recorder.Body.String())
			}
			if tc.method == http.MethodHead && recorder.Body.Len() != 0 {
				t.Fatalf("HEAD body=%q, want empty", recorder.Body.String())
			}
		})
	}

	// 其它路径仍由 SPA fallback 处理，不受 /c 特判影响。
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/dashboard", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"fallback":"/dashboard"`) {
		t.Fatalf("SPA fallback changed: status=%d body=%q", recorder.Code, recorder.Body.String())
	}
}
