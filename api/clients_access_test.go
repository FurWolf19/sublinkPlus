package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sublink/models"
	"sublink/utils"

	"github.com/gin-gonic/gin"
)

// 门禁测试使用的客户端身份。判定不得依赖 UA，测试用它们证明“所有 UA 一样”。
const (
	gateBrowserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	gateClashUA   = "clash-verge/v2.0.0"
	gateSurgeUA   = "Surge/5.9.0"
)

var gateUserAgents = []struct {
	name string
	ua   string
}{
	{name: "browser", ua: gateBrowserUA},
	{name: "clash", ua: gateClashUA},
	{name: "surge", ua: gateSurgeUA},
	{name: "none", ua: ""},
}

var gateMethods = []string{http.MethodGet, http.MethodHead}

var gatePaths = []string{"/c", "/c/"}

type gateShareOptions struct {
	Token      string
	SubName    string
	LinkName   string
	Enabled    *bool
	MaxDevices int
	ExpireAt   *time.Time
}

// newGateShare 复用既有夹具建一个可用 share，再按选项打上门禁相关状态。
// Enabled=false 必须走 UpdateFields：SubscriptionShare.Enabled 带 gorm default:true，
// 直接 Create 时 false 会被数据库默认值覆盖。
func newGateShare(t *testing.T, opts gateShareOptions) *models.SubscriptionShare {
	t.Helper()

	subName := opts.SubName
	if subName == "" {
		subName = opts.Token + "-sub"
	}
	linkName := opts.LinkName
	if linkName == "" {
		linkName = opts.Token + " node"
	}
	createClientSubscriptionFixture(t, writeTestClashTemplate(t), writeTestSurgeTemplate(t), subName, opts.Token, linkName)

	share, err := models.GetSubscriptionShareByToken(opts.Token)
	if err != nil {
		t.Fatalf("load share %s: %v", opts.Token, err)
	}

	updates := map[string]any{}
	if opts.Enabled != nil {
		updates["enabled"] = *opts.Enabled
	}
	if opts.ExpireAt != nil {
		updates["expire_type"] = models.ExpireTypeDateTime
		updates["expire_at"] = opts.ExpireAt
	}
	if opts.MaxDevices != 0 {
		updates["max_devices"] = opts.MaxDevices
	}
	if len(updates) > 0 {
		if err := share.UpdateFields(updates); err != nil {
			t.Fatalf("apply share state %s: %v", opts.Token, err)
		}
	}

	return share
}

func gateRequest(t *testing.T, method, path, ua string) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequestWithContext(t.Context(), method, path, nil)
	if ua != "" {
		ginContext.Request.Header.Set("User-Agent", ua)
	}
	GetClient(ginContext)
	return recorder
}

func assertNoRedirect(t *testing.T, recorder *httptest.ResponseRecorder, label string) {
	t.Helper()

	if recorder.Code >= 300 && recorder.Code < 400 {
		t.Fatalf("%s: got redirect %d (Location=%q), want no 3xx", label, recorder.Code, recorder.Header().Get("Location"))
	}
	if location := recorder.Header().Get("Location"); location != "" {
		t.Fatalf("%s: unexpected Location %q", label, location)
	}
}

func assertHTMLContentType(t *testing.T, recorder *httptest.ResponseRecorder, label string) {
	t.Helper()

	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Fatalf("%s: Content-Type=%q, want text/html", label, got)
	}
}

// assertNoSubscriptionLeak 断言未授权响应既不携带订阅元数据头，也不包含节点、
// 订阅头文本、token 原文或崩溃痕迹。
func assertNoSubscriptionLeak(t *testing.T, recorder *httptest.ResponseRecorder, token, label string) {
	t.Helper()

	for _, header := range []string{"subscription-userinfo", "profile-update-interval", "Content-Disposition"} {
		if value := recorder.Header().Get(header); value != "" {
			t.Fatalf("%s: leaked subscription header %s=%q", label, header, value)
		}
	}

	body := recorder.Body.String()
	decoded := utils.Base64Decode(body)
	for _, marker := range []string{"ss://", "vmess://", "proxies:", "[Proxy]", "subscription-userinfo", "panic", "goroutine"} {
		if strings.Contains(body, marker) {
			t.Fatalf("%s: body leaks %q: %q", label, marker, body)
		}
		if strings.Contains(decoded, marker) {
			t.Fatalf("%s: decoded body leaks %q: %q", label, marker, decoded)
		}
	}

	if token != "" && strings.Contains(body, token) {
		t.Fatalf("%s: body echoes token %q: %q", label, token, body)
	}
}

func TestAccessGateMissingToken(t *testing.T) {
	setupClientsAPITestDB(t)

	tokens := []struct {
		name  string
		query string
	}{
		{name: "no query", query: ""},
		{name: "empty value", query: "?token="},
		{name: "unknown token", query: "?token=no-such-token"},
		{name: "oversized token", query: "?token=" + strings.Repeat("a", 301)},
		{name: "nul byte token", query: "?token=%00abc"},
	}

	for _, token := range tokens {
		for _, path := range gatePaths {
			for _, method := range gateMethods {
				label := fmt.Sprintf("%s %s%s", method, path, token.query)
				t.Run(token.name+"/"+method+path, func(t *testing.T) {
					recorder := gateRequest(t, method, path+token.query, gateBrowserUA)

					if recorder.Code != http.StatusNotFound {
						t.Fatalf("%s: got %d, want 404 (body %q)", label, recorder.Code, recorder.Body.String())
					}
					assertNoRedirect(t, recorder, label)
					assertHTMLContentType(t, recorder, label)
					assertNoSubscriptionLeak(t, recorder, strings.TrimPrefix(token.query, "?token="), label)
					if method == http.MethodHead && recorder.Body.Len() != 0 {
						t.Fatalf("%s: HEAD body must be empty, got %q", label, recorder.Body.String())
					}
				})
			}
		}
	}
}

func TestAccessGateDisabledShare(t *testing.T) {
	for _, maxDevices := range []int{0, 3} {
		t.Run(fmt.Sprintf("max_devices_%d", maxDevices), func(t *testing.T) {
			setupClientsAPITestDB(t)

			enabled := false
			token := fmt.Sprintf("disabled-gate-token-%d", maxDevices)
			newGateShare(t, gateShareOptions{
				Token:      token,
				Enabled:    &enabled,
				MaxDevices: maxDevices,
				LinkName:   "Disabled Node",
			})

			for _, agent := range gateUserAgents {
				for _, path := range gatePaths {
					for _, method := range gateMethods {
						label := fmt.Sprintf("%s %s UA=%s", method, path, agent.name)
						t.Run(fmt.Sprintf("%s/%s%s", agent.name, method, path), func(t *testing.T) {
							recorder := gateRequest(t, method, path+"?token="+token, agent.ua)

							if recorder.Code != http.StatusForbidden {
								t.Fatalf("%s: got %d, want 403 (body %q)", label, recorder.Code, recorder.Body.String())
							}
							assertNoRedirect(t, recorder, label)
							assertHTMLContentType(t, recorder, label)
							assertNoSubscriptionLeak(t, recorder, token, label)
							if method == http.MethodHead && recorder.Body.Len() != 0 {
								t.Fatalf("%s: HEAD body must be empty, got %q", label, recorder.Body.String())
							}
						})
					}
				}
			}

			// client 参数只选格式，不得改变门禁结论。
			for _, client := range []string{"clash", "surge", "loon", "v2ray", "uri", "garbage"} {
				for _, method := range gateMethods {
					label := fmt.Sprintf("%s client=%s disabled share", method, client)
					t.Run("client_"+client+"/"+method, func(t *testing.T) {
						recorder := gateRequest(t, method, "/c/?token="+token+"&client="+client, gateBrowserUA)

						if recorder.Code != http.StatusForbidden {
							t.Fatalf("%s: got %d, want 403 (body %q)", label, recorder.Code, recorder.Body.String())
						}
						assertNoSubscriptionLeak(t, recorder, token, label)
					})
				}
			}
		})
	}
}

func TestAccessGateExpiredShare(t *testing.T) {
	for _, maxDevices := range []int{0, 3} {
		t.Run(fmt.Sprintf("max_devices_%d", maxDevices), func(t *testing.T) {
			setupClientsAPITestDB(t)

			expireAt := time.Now().Add(-time.Hour)
			token := fmt.Sprintf("expired-gate-token-%d", maxDevices)
			newGateShare(t, gateShareOptions{
				Token:      token,
				MaxDevices: maxDevices,
				ExpireAt:   &expireAt,
				LinkName:   "Expired Node",
			})

			for _, agent := range gateUserAgents {
				for _, path := range gatePaths {
					for _, method := range gateMethods {
						label := fmt.Sprintf("%s %s UA=%s expired share", method, path, agent.name)
						t.Run(fmt.Sprintf("%s/%s%s", agent.name, method, path), func(t *testing.T) {
							recorder := gateRequest(t, method, path+"?token="+token, agent.ua)

							if recorder.Code != http.StatusForbidden {
								t.Fatalf("%s: got %d, want 403 (body %q)", label, recorder.Code, recorder.Body.String())
							}
							assertNoRedirect(t, recorder, label)
							assertHTMLContentType(t, recorder, label)
							assertNoSubscriptionLeak(t, recorder, token, label)
							if method == http.MethodHead && recorder.Body.Len() != 0 {
								t.Fatalf("%s: HEAD body must be empty, got %q", label, recorder.Body.String())
							}
						})
					}
				}
			}

			for _, client := range []string{"clash", "surge", "loon", "v2ray", "uri", "garbage"} {
				for _, method := range gateMethods {
					label := fmt.Sprintf("%s client=%s expired share", method, client)
					t.Run("client_"+client+"/"+method, func(t *testing.T) {
						recorder := gateRequest(t, method, "/c/?token="+token+"&client="+client, gateBrowserUA)

						if recorder.Code != http.StatusForbidden {
							t.Fatalf("%s: got %d, want 403 (body %q)", label, recorder.Code, recorder.Body.String())
						}
						assertNoSubscriptionLeak(t, recorder, token, label)
					})
				}
			}
		})
	}
}

func TestAccessGateFreeActiveUnchanged(t *testing.T) {
	setupClientsAPITestDB(t)
	const token = "free-active-gate-token"
	newGateShare(t, gateShareOptions{Token: token, SubName: "free-active-gate", LinkName: "Free Gate Node"})

	cases := []struct {
		name       string
		path       string
		ua         string
		wantBodies []string
	}{
		{
			name:       "clash",
			path:       "/c/?token=" + token + "&client=clash",
			ua:         gateClashUA,
			wantBodies: []string{"proxies:", "name: Free Gate Node"},
		},
		{
			name:       "surge",
			path:       "/c/?token=" + token + "&client=surge",
			ua:         gateSurgeUA,
			wantBodies: []string{"[Proxy]", "Free Gate Node = ss"},
		},
		{
			name:       "uri",
			path:       "/c/?token=" + token + "&client=uri",
			wantBodies: []string{"ss://"},
		},
		{
			name:       "browser default",
			path:       "/c/?token=" + token,
			ua:         gateBrowserUA,
			wantBodies: []string{"ss://"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, method := range gateMethods {
				label := fmt.Sprintf("%s %s", method, tc.path)
				recorder := gateRequest(t, method, tc.path, tc.ua)

				if recorder.Code != http.StatusOK {
					t.Fatalf("%s: got %d, want 200 (body %q)", label, recorder.Code, recorder.Body.String())
				}
				assertNoRedirect(t, recorder, label)
				if got := recorder.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
					t.Fatalf("%s: Content-Type=%q, want text/plain; charset=utf-8", label, got)
				}
				if got := recorder.Header().Get("Content-Disposition"); got == "" {
					t.Fatalf("%s: missing Content-Disposition", label)
				}
				if got := recorder.Header().Get("subscription-userinfo"); got == "" {
					t.Fatalf("%s: missing subscription-userinfo", label)
				}
				if method == http.MethodHead {
					if recorder.Body.Len() != 0 {
						t.Fatalf("%s: HEAD body must be empty, got %q", label, recorder.Body.String())
					}
					continue
				}
				body := recorder.Body.String()
				for _, want := range tc.wantBodies {
					if !strings.Contains(body, want) {
						t.Fatalf("%s: body missing %q: %q", label, want, body)
					}
				}
			}
		})
	}
}

// 未授权状态必须先于渲染短路，否则带 client=<Sub-Store target> 的请求会把节点
// 送到上游转换，形成绕过门禁读取节点的通道。
func TestAccessGateExpiredShareDoesNotCallSubStore(t *testing.T) {
	setupClientsAPITestDB(t)

	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"par_res":""}}`))
	}))
	defer server.Close()
	saveSubStoreSettings(t, server.URL, []string{"loon"})

	expireAt := time.Now().Add(-time.Hour)
	const token = "expired-substore-gate-token"
	newGateShare(t, gateShareOptions{Token: token, ExpireAt: &expireAt, LinkName: "Expired SubStore Node"})

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token+"&client=loon", gateBrowserUA)

	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("expired share reached Sub-Store %d time(s), want 0 (status %d, body %q)", got, recorder.Code, recorder.Body.String())
	}
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("GET expired share with client=loon: got %d, want 403 (body %q)", recorder.Code, recorder.Body.String())
	}
	assertNoSubscriptionLeak(t, recorder, token, "expired share client=loon")
}

func TestAccessGateHeadMatchesGetStatus(t *testing.T) {
	setupClientsAPITestDB(t)

	enabled := false
	newGateShare(t, gateShareOptions{Token: "head-gate-free-token", LinkName: "Head Free Node"})
	newGateShare(t, gateShareOptions{Token: "head-gate-disabled-token", Enabled: &enabled, LinkName: "Head Disabled Node"})

	cases := []struct {
		name string
		path string
		want int
	}{
		{name: "unknown token", path: "/c/?token=head-gate-missing-token", want: http.StatusNotFound},
		{name: "disabled share", path: "/c/?token=head-gate-disabled-token", want: http.StatusForbidden},
		{name: "free active", path: "/c/?token=head-gate-free-token", want: http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			get := gateRequest(t, http.MethodGet, tc.path, gateClashUA)
			head := gateRequest(t, http.MethodHead, tc.path, gateClashUA)

			if get.Code != tc.want {
				t.Fatalf("GET %s: got %d, want %d (body %q)", tc.path, get.Code, tc.want, get.Body.String())
			}
			if head.Code != get.Code {
				t.Fatalf("HEAD %s: got %d, GET got %d", tc.path, head.Code, get.Code)
			}
			if head.Body.Len() != 0 {
				t.Fatalf("HEAD %s: body must be empty, got %q", tc.path, head.Body.String())
			}
			if tc.want >= 400 {
				assertNoRedirect(t, head, "HEAD "+tc.path)
				assertNoSubscriptionLeak(t, head, "", "HEAD "+tc.path)
			}
		})
	}
}

func TestAccessGateSecurityHeaders(t *testing.T) {
	setupClientsAPITestDB(t)

	enabled := false
	newGateShare(t, gateShareOptions{Token: "headers-gate-free-token", LinkName: "Headers Free Node"})
	newGateShare(t, gateShareOptions{Token: "headers-gate-disabled-token", Enabled: &enabled, LinkName: "Headers Disabled Node"})

	cases := []struct {
		name string
		path string
	}{
		{name: "404", path: "/c/?token=headers-gate-missing-token"},
		{name: "403", path: "/c/?token=headers-gate-disabled-token"},
		{name: "200", path: "/c/?token=headers-gate-free-token&client=clash"},
	}

	for _, tc := range cases {
		for _, method := range gateMethods {
			t.Run(tc.name+"/"+method, func(t *testing.T) {
				recorder := gateRequest(t, method, tc.path, gateClashUA)
				label := method + " " + tc.path

				if got := recorder.Header().Get("Cache-Control"); got != "private, no-store" {
					t.Fatalf("%s: Cache-Control=%q, want %q", label, got, "private, no-store")
				}
				if got := recorder.Header().Get("Referrer-Policy"); got != "no-referrer" {
					t.Fatalf("%s: Referrer-Policy=%q, want %q", label, got, "no-referrer")
				}
				if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
					t.Fatalf("%s: X-Content-Type-Options=%q, want %q", label, got, "nosniff")
				}
				// gin 的 Header().Get 只取第一行 Vary；用 Values 合并检查。
				vary := strings.ToLower(strings.Join(recorder.Header().Values("Vary"), ","))
				if !strings.Contains(vary, "user-agent") || !strings.Contains(vary, "accept") {
					t.Fatalf("%s: Vary=%q, want it to contain User-Agent and Accept", label, recorder.Header().Values("Vary"))
				}
			})
		}
	}
}

func TestAccessGateMissingSubscription(t *testing.T) {
	setupClientsAPITestDB(t)
	const token = "gate-missing-sub-token"
	newGateShare(t, gateShareOptions{Token: token, SubName: "gate-missing-sub", LinkName: "Gate Missing Node"})
	deleteClientSubscriptionByToken(t, token)

	for _, agent := range gateUserAgents {
		for _, method := range gateMethods {
			label := fmt.Sprintf("%s UA=%s share without subscription", method, agent.name)
			t.Run(agent.name+"/"+method, func(t *testing.T) {
				recorder := gateRequest(t, method, "/c/?token="+token, agent.ua)

				if recorder.Code != http.StatusNotFound {
					t.Fatalf("%s: got %d, want 404 (body %q)", label, recorder.Code, recorder.Body.String())
				}
				assertNoRedirect(t, recorder, label)
				assertHTMLContentType(t, recorder, label)
				assertNoSubscriptionLeak(t, recorder, token, label)
				if method == http.MethodHead && recorder.Body.Len() != 0 {
					t.Fatalf("%s: HEAD body must be empty, got %q", label, recorder.Body.String())
				}
			})
		}
	}
}
