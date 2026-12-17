package api

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"sublink/database"
	"sublink/models"
	"sublink/payment/epayv2"

	"github.com/gin-gonic/gin"
)

var submitFieldPattern = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)"`)

func setupPayFlowTest(t *testing.T) {
	t.Helper()
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
}

func performPaymentRouteRequest(t *testing.T, handler gin.HandlerFunc, method, target string, params gin.Params) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequestWithContext(t.Context(), method, target, nil)
	ginContext.Params = params
	handler(ginContext)
	return recorder
}

func payStartParams(order *models.SubscriptionOrder, returnToken string) gin.Params {
	return gin.Params{
		{Key: "out_trade_no", Value: order.OutTradeNo},
		{Key: "return_token", Value: returnToken},
	}
}

// parseSubmitFields 解析自动提交表单的隐藏字段。
//
// html/template 会对属性值做 HTML 实体转义（例如 base64 签名里的 "+" 变成
// "&#43;"），这里是读取页面的一方，必须先还原实体再验签。
func parseSubmitFields(t *testing.T, body string) url.Values {
	t.Helper()

	values := url.Values{}
	for _, match := range submitFieldPattern.FindAllStringSubmatch(body, -1) {
		values.Set(html.UnescapeString(match[1]), html.UnescapeString(match[2]))
	}
	return values
}

func verifySubmitSignature(t *testing.T, values url.Values, publicKey *rsa.PublicKey) {
	t.Helper()

	signText := values.Get("sign")
	if signText == "" {
		t.Fatal("submit form has no sign")
	}
	signature, err := base64.StdEncoding.DecodeString(signText)
	if err != nil {
		t.Fatalf("decode sign: %v", err)
	}

	unsigned := url.Values{}
	for key, list := range values {
		if key == "sign" || key == "sign_type" {
			continue
		}
		for _, value := range list {
			unsigned.Add(key, value)
		}
	}
	digest := sha256.Sum256([]byte(epayv2.CanonicalString(unsigned)))
	if err := rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature); err != nil {
		t.Fatalf("submit signature does not verify: %v", err)
	}
}

func TestPayStartBuildsSignedSubmitForm(t *testing.T) {
	setupPayFlowTest(t)
	merchant, _ := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-start-form", 1990, 30*24*60*60, nil)
	recorder := payStartFormRequest(t, share.Token)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertHTMLContentType(t, recorder, "pay start")
	if got := recorder.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy=%q", got)
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `action="https://pay.example.com/api/pay/submit"`) {
		t.Fatalf("form action missing: %q", body)
	}
	if !strings.Contains(body, "document.forms[0].submit()") {
		t.Fatalf("form is not auto-submitting: %q", body)
	}
	if strings.Contains(body, share.Token) {
		t.Fatal("submit form leaks the subscription token")
	}

	order := mustPendingGateOrder(t, share.ID)
	returnToken := returnTokenFromSubmitBody(t, body)
	values := parseSubmitFields(t, body)
	for _, key := range []string{"pid", "out_trade_no", "notify_url", "return_url", "name", "money", "timestamp", "sign_type", "sign"} {
		if values.Get(key) == "" {
			t.Fatalf("submit form missing %s: %q", key, values)
		}
	}
	if values.Get("pid") != "1001" {
		t.Fatalf("pid=%q", values.Get("pid"))
	}
	if values.Get("out_trade_no") != order.OutTradeNo {
		t.Fatalf("out_trade_no=%q", values.Get("out_trade_no"))
	}
	if values.Get("money") != "19.90" {
		t.Fatalf("money=%q", values.Get("money"))
	}
	if values.Get("sign_type") != "RSA" {
		t.Fatalf("sign_type=%q", values.Get("sign_type"))
	}
	if values.Get("notify_url") != "https://sub.example.com/api/v1/public/payments/epay/notify" {
		t.Fatalf("notify_url=%q", values.Get("notify_url"))
	}
	wantReturn := "https://sub.example.com/pay/return/" + order.OutTradeNo + "/" + returnToken
	if values.Get("return_url") != wantReturn {
		t.Fatalf("return_url=%q, want %q", values.Get("return_url"), wantReturn)
	}
	if len(values.Get("timestamp")) != 10 {
		t.Fatalf("timestamp=%q, want 10 digits", values.Get("timestamp"))
	}
	verifySubmitSignature(t, values, merchant.PublicKey)

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.CheckoutAt == nil {
		t.Fatal("pay start did not record checkout_at")
	}
	if !stored.VerifyReturnToken(returnToken) {
		t.Fatal("submit return token does not match stored hash")
	}
}

func TestPayStartIncludesConfiguredPaymentType(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "alipay")

	share := newPaidGateShare(t, "pay-start-type", 500, 24*60*60, nil)
	recorder := payStartFormRequest(t, share.Token)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	values := parseSubmitFields(t, recorder.Body.String())
	if values.Get("type") != "alipay" {
		t.Fatalf("type=%q, want alipay", values.Get("type"))
	}
}

func TestPayStartRejectsWrongToken(t *testing.T) {
	setupPayFlowTest(t)

	cases := []struct {
		name   string
		token  string
		status int
	}{
		{name: "unknown token", token: "pay-start-unknown", status: http.StatusNotFound},
		{name: "missing token", token: "", status: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := payStartFormRequest(t, tc.token)
			if recorder.Code != tc.status {
				t.Fatalf("status=%d body=%s, want %d", recorder.Code, recorder.Body.String(), tc.status)
			}
			if strings.Contains(recorder.Body.String(), "merchant") {
				t.Fatal("error page leaks config")
			}
		})
	}
}

func TestPayStartLegacyRouteCompatibility(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-start-legacy-route", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	recorder := performPaymentRouteRequest(t, PayStart, http.MethodPost, "/pay/start", payStartParams(order, returnToken))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `action="https://pay.example.com/api/pay/submit"`) {
		t.Fatalf("legacy route did not return gateway form: %q", recorder.Body.String())
	}

	wrong := gin.Params{
		{Key: "out_trade_no", Value: order.OutTradeNo},
		{Key: "return_token", Value: returnToken + "x"},
	}
	recorder = performPaymentRouteRequest(t, PayStart, http.MethodPost, "/pay/start", wrong)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("wrong legacy token status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestPayStartPaidOrderShowsSuccessPage(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-start-paid", 500, 24*60*60, nil)
	order, _, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := order.ConfirmPaid("trade-paid", time.Now()); err != nil {
		t.Fatalf("confirm paid: %v", err)
	}

	recorder := payStartFormRequest(t, share.Token)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "https://sub.example.com/c?token="+share.Token) {
		t.Fatalf("success page missing subscription url: %q", body)
	}
	if strings.Contains(body, "/api/pay/submit") {
		t.Fatal("paid order still produced a submit form")
	}
}

func TestPayStartExpiredOrderShowsFailedPage(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-start-expired", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if err := databaseSetOrderCreatedAt(t, order.ID, time.Now().Add(-models.OrderTTL-time.Minute)); err != nil {
		t.Fatalf("expire order: %v", err)
	}

	recorder := performPaymentRouteRequest(t, PayStart, http.MethodPost, "/pay/start", payStartParams(order, returnToken))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "订单已过期") {
		t.Fatalf("body=%q", recorder.Body.String())
	}
	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusClosed {
		t.Fatalf("status=%q, want closed", stored.Status)
	}
}

func TestPayStartConfigErrorIs503(t *testing.T) {
	setupPayFlowTest(t)

	share := newPaidGateShare(t, "pay-start-no-config", 500, 24*60*60, nil)
	recorder := payStartFormRequest(t, share.Token)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("config error created %d order(s), want 0", count)
	}
}

func TestPayReturnPendingDoesNotGrant(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-return-pending", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	params := payStartParams(order, returnToken)
	recorder := performPaymentRouteRequest(t, PayReturn, http.MethodGet,
		"/pay/return?trade_status=TRADE_SUCCESS&money=0.01", params)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "等待支付确认") {
		t.Fatalf("body=%q, want pending page", body)
	}
	// 未付款返回后必须能继续支付：确认页给出 POST /pay/start 的表单。
	if !strings.Contains(body, `action="/pay/start"`) {
		t.Fatalf("pending return page has no resume payment form: %q", body)
	}
	if !strings.Contains(body, `name="token" value="`+share.Token+`"`) {
		t.Fatalf("resume payment form missing subscription token: %q", body)
	}
	if strings.Contains(body, "/api/pay/submit") {
		t.Fatal("pending return page rendered the gateway form instead of the resume page")
	}
	if !strings.Contains(body, `id="resume-payment"`) {
		t.Fatalf("resume payment entry missing stable id: %q", body)
	}
	if !strings.Contains(body, "/pay/status/") {
		t.Fatalf("pending return page has no status URL: %q", body)
	}
	if strings.Contains(body, "setInterval") {
		t.Fatalf("pending return page still auto-polls: %q", body)
	}
	if !strings.Contains(body, `id="refresh-button"`) {
		t.Fatalf("pending return page has no manual refresh button: %q", body)
	}
	assertGateSecurityHeaders(t, recorder, "pending return page")

	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.PaidUntil != nil {
		t.Fatalf("return callback granted entitlement: %v", reloaded.PaidUntil)
	}
	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending {
		t.Fatalf("status=%q, want pending", stored.Status)
	}
}

func TestPayReturnPaidShowsSuccessPage(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-return-paid", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := order.ConfirmPaid("trade-return", time.Now()); err != nil {
		t.Fatalf("confirm paid: %v", err)
	}

	recorder := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(order, returnToken))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "https://sub.example.com/c?token="+share.Token) {
		t.Fatalf("success page missing subscription link: %q", body)
	}
	if !strings.Contains(body, `id="copy-button"`) {
		t.Fatalf("success page missing copy button: %q", body)
	}
	for _, forbidden := range []string{`http-equiv="refresh"`, "window.location", "location.href"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("success page auto-navigates: %q", body)
		}
	}
	assertGateSecurityHeaders(t, recorder, "success page")
}

func TestPayReturnClosedShowsFailedPage(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-return-closed", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if err := order.Close(); err != nil {
		t.Fatalf("close order: %v", err)
	}

	recorder := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(order, returnToken))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "支付未完成") {
		t.Fatalf("body=%q, want failed page", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "返回订阅页面") {
		t.Fatalf("closed order failed page still mentions returning to a subscription page: %q", recorder.Body.String())
	}
}

func TestPayReturnRejectsWrongToken(t *testing.T) {
	setupPayFlowTest(t)

	share := newPaidGateShare(t, "pay-return-wrong-token", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	params := gin.Params{
		{Key: "out_trade_no", Value: order.OutTradeNo},
		{Key: "return_token", Value: returnToken + "x"},
	}
	recorder := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", params)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), order.OutTradeNo) {
		t.Fatal("404 page echoes the order number")
	}
	if strings.Contains(recorder.Body.String(), "返回订阅页面") {
		t.Fatalf("404 page still mentions returning to a subscription page: %q", recorder.Body.String())
	}
}

func TestPayStatusMinimal(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-status", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	recorder := performPaymentRouteRequest(t, PayStatus, http.MethodGet, "/pay/status", payStartParams(order, returnToken))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
		t.Fatalf("Content-Type=%q", got)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q", got)
	}
	if got := recorder.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options=%q", got)
	}
	if got := recorder.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
		t.Fatalf("Content-Security-Policy=%q", got)
	}
	body := recorder.Body.String()
	for _, forbidden := range []string{order.OutTradeNo, "amount", "operator", share.Token} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("status body leaks %q: %q", forbidden, body)
		}
	}
	var pending struct {
		Status          string `json:"status"`
		Paid            bool   `json:"paid"`
		SubscriptionURL string `json:"subscription_url"`
	}
	decodePayStatus(t, []byte(body), &pending)
	if pending.Status != models.OrderStatusPending || pending.Paid || pending.SubscriptionURL != "" {
		t.Fatalf("pending status=%+v", pending)
	}

	if _, err := order.ConfirmPaid("trade-status", time.Now()); err != nil {
		t.Fatalf("confirm paid: %v", err)
	}
	recorder = performPaymentRouteRequest(t, PayStatus, http.MethodGet, "/pay/status", payStartParams(order, returnToken))
	if recorder.Code != http.StatusOK {
		t.Fatalf("paid status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var paid struct {
		Status          string `json:"status"`
		Paid            bool   `json:"paid"`
		SubscriptionURL string `json:"subscription_url"`
	}
	decodePayStatus(t, recorder.Body.Bytes(), &paid)
	if paid.Status != models.OrderStatusPaid || !paid.Paid {
		t.Fatalf("paid status=%+v", paid)
	}
	if paid.SubscriptionURL != "https://sub.example.com/c?token="+share.Token {
		t.Fatalf("subscription_url=%q", paid.SubscriptionURL)
	}
}

func TestPayStatusUnknownOrder404(t *testing.T) {
	setupPayFlowTest(t)

	params := gin.Params{
		{Key: "out_trade_no", Value: "SL-status-missing"},
		{Key: "return_token", Value: "missing"},
	}
	recorder := performPaymentRouteRequest(t, PayStatus, http.MethodGet, "/pay/status", params)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func databaseSetOrderCreatedAt(t *testing.T, orderID int, at time.Time) error {
	t.Helper()
	return database.DB.Model(&models.SubscriptionOrder{}).Where("id = ?", orderID).Update("created_at", at).Error
}

func decodePayStatus(t *testing.T, body []byte, target any) {
	t.Helper()
	if err := json.Unmarshal(body, target); err != nil {
		t.Fatalf("decode status body: %v", err)
	}
}
