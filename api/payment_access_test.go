package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sublink/database"
	"sublink/models"

	"github.com/gin-gonic/gin"
)

func payStartFormRequest(t *testing.T, token string) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	form := url.Values{"token": {token}}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/pay/start", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = request
	PayStart(ginContext)
	return recorder
}

func returnTokenFromSubmitBody(t *testing.T, body string) string {
	t.Helper()

	returnURL := parseSubmitFields(t, body).Get("return_url")
	index := strings.LastIndex(returnURL, "/")
	if index < 0 || index == len(returnURL)-1 {
		t.Fatalf("submit form has no return_url token: %q", returnURL)
	}
	return returnURL[index+1:]
}

func newPaidGateShare(t *testing.T, token string, priceCents, durationSeconds int64, paidUntil *time.Time) *models.SubscriptionShare {
	t.Helper()

	newGateShare(t, gateShareOptions{Token: token, LinkName: token + " node"})
	return setShareBillingFields(t, token, models.BillingModePaid, priceCents, durationSeconds, paidUntil)
}

func countGateOrders(t *testing.T, shareID int) int64 {
	t.Helper()

	var count int64
	if err := database.DB.Model(&models.SubscriptionOrder{}).Where("share_id = ?", shareID).Count(&count).Error; err != nil {
		t.Fatalf("count orders: %v", err)
	}
	return count
}

func mustPendingGateOrder(t *testing.T, shareID int) *models.SubscriptionOrder {
	t.Helper()

	order, err := models.GetPendingSubscriptionOrderByShareID(shareID)
	if err != nil {
		t.Fatalf("load pending order: %v", err)
	}
	return order
}

func assertGateSecurityHeaders(t *testing.T, recorder *httptest.ResponseRecorder, label string) {
	t.Helper()

	if got := recorder.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("%s: Cache-Control=%q", label, got)
	}
	if got := recorder.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("%s: Referrer-Policy=%q", label, got)
	}
	if got := recorder.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("%s: X-Content-Type-Options=%q", label, got)
	}
	if got := recorder.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("%s: X-Frame-Options=%q", label, got)
	}
	if got := recorder.Header().Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
		t.Fatalf("%s: Content-Security-Policy=%q", label, got)
	}
}

func TestPaidGateActiveBeatsConfigError(t *testing.T) {
	setupClientsAPITestDB(t)

	token := "paid-gate-active-no-config"
	paidUntil := time.Now().Add(time.Hour)
	share := newPaidGateShare(t, token, 100, 30*24*60*60, &paidUntil)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateClashUA)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "proxies:") {
		t.Fatalf("active paid share did not render nodes: %q", recorder.Body.String())
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("active paid share created %d order(s)", count)
	}
}

func TestPaidGateActiveIgnoresLegacyExpireAt(t *testing.T) {
	setupClientsAPITestDB(t)

	legacyExpiredAt := time.Now().Add(-time.Hour)
	paidUntil := time.Now().Add(time.Hour)

	uniformToken := "paid-gate-legacy-expire-unlimited"
	newGateShare(t, gateShareOptions{Token: uniformToken, ExpireAt: &legacyExpiredAt, LinkName: "Legacy Expire Unlimited"})
	uniformShare := setShareBillingFields(t, uniformToken, models.BillingModePaid, 100, 30*24*60*60, &paidUntil)
	recorder := gateRequest(t, http.MethodGet, "/c/?token="+uniformToken, gateClashUA)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unlimited status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "proxies:") {
		t.Fatalf("active paid share did not render nodes: %q", recorder.Body.String())
	}

	limitedToken := "paid-gate-legacy-expire-limited"
	limitedShare := newGateShare(t, gateShareOptions{Token: limitedToken, ExpireAt: &legacyExpiredAt, MaxDevices: 1, LinkName: "Legacy Expire Limited"})
	setShareBillingFields(t, limitedToken, models.BillingModePaid, 100, 30*24*60*60, &paidUntil)
	limited := deviceRequest(http.MethodGet, "/c/?token="+limitedToken+"&client=clash", "paid-legacy-device", realKaringWindowsUA)
	if limited.Code != http.StatusOK {
		t.Fatalf("limited status=%d body=%s", limited.Code, limited.Body.String())
	}
	if !strings.Contains(limited.Body.String(), "proxies:") {
		t.Fatalf("limited paid share did not render nodes: %q", limited.Body.String())
	}
	if devices, err := models.ListShareDevices(limitedShare.ID); err != nil || len(devices) != 1 {
		t.Fatalf("limited paid share device bind count=%d err=%v", len(devices), err)
	}
	if count := countGateOrders(t, uniformShare.ID); count != 0 {
		t.Fatalf("active paid share created %d order(s)", count)
	}
}

func TestPaidGateExpiredPaidRejectsLegacyFutureExpireAt(t *testing.T) {
	setupClientsAPITestDB(t)

	futureExpireAt := time.Now().Add(24 * time.Hour)
	paidUntil := time.Now().Add(-time.Hour)
	token := "paid-gate-expired-legacy-future"
	newGateShare(t, gateShareOptions{Token: token, ExpireAt: &futureExpireAt, LinkName: "Paid Expired Legacy Future"})
	share := setShareBillingFields(t, token, models.BillingModePaid, 100, 30*24*60*60, &paidUntil)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "已到期") {
		t.Fatalf("body=%q, want expired page", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "proxies:") {
		t.Fatal("expired paid share leaked nodes because legacy expire_at is in the future")
	}
	assertGateSecurityHeaders(t, recorder, "expired payment page")
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("expired paid share created %d order(s)", count)
	}
}

func TestPaidGateUnpaidShowsPaymentPage(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-unpaid-page"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, nil)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertHTMLContentType(t, recorder, "unpaid payment page")
	assertNoRedirect(t, recorder, "unpaid payment page")
	assertGateSecurityHeaders(t, recorder, "unpaid payment page")

	body := recorder.Body.String()
	for _, want := range []string{"¥1.00", "30 天", `method="post"`, `action="/pay/start"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("payload missing %q: %q", want, body)
		}
	}
	if !strings.Contains(body, `name="token" value="`+token+`"`) {
		t.Fatalf("payment page missing hidden token field: %q", body)
	}
	if strings.Contains(body, "ss://") {
		t.Fatal("payment page leaks nodes")
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("GET payment page created %d order(s), want 0", count)
	}
}

func TestPaidGateGetAndHeadDoNotCreateOrder(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-render-no-write"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, nil)

	for range 2 {
		recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("GET status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		assertHTMLContentType(t, recorder, "GET payment page")
	}
	head := gateRequest(t, http.MethodHead, "/c/?token="+token, gateBrowserUA)
	if head.Code != http.StatusForbidden || head.Body.Len() != 0 {
		t.Fatalf("HEAD status=%d body=%q", head.Code, head.Body.String())
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("GET/HEAD /c created %d order(s), want 0", count)
	}
	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.AccessCount != 0 {
		t.Fatalf("unpaid GET/HEAD updated access_count=%d", reloaded.AccessCount)
	}

	started := payStartFormRequest(t, token)
	if started.Code != http.StatusOK {
		t.Fatalf("POST /pay/start status=%d body=%s", started.Code, started.Body.String())
	}
	if !strings.Contains(started.Body.String(), `action="https://pay.example.com/api/pay/submit"`) {
		t.Fatalf("POST /pay/start did not return gateway form: %q", started.Body.String())
	}
	if strings.Contains(started.Body.String(), token) {
		t.Fatal("submit form leaks the subscription token")
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("order count=%d, want 1", count)
	}
	order := mustPendingGateOrder(t, share.ID)
	if order.Source != models.OrderSourcePublic {
		t.Fatalf("source=%q", order.Source)
	}
	if order.AmountCents != 100 || order.DurationSeconds != 30*24*60*60 {
		t.Fatalf("snapshot amount=%d duration=%d", order.AmountCents, order.DurationSeconds)
	}
	if order.CheckoutAt == nil {
		t.Fatal("POST /pay/start did not set checkout_at")
	}
	fields := parseSubmitFields(t, started.Body.String())
	if fields.Get("out_trade_no") != order.OutTradeNo {
		t.Fatalf("out_trade_no=%q, want %q", fields.Get("out_trade_no"), order.OutTradeNo)
	}
	returnToken := returnTokenFromSubmitBody(t, started.Body.String())
	if !order.VerifyReturnToken(returnToken) {
		t.Fatal("submit return token does not match the stored hash")
	}
}

func TestPaidGateUnpaidResumesPayment(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-reuse-pending"
	share := newPaidGateShare(t, token, 990, 30*24*60*60, nil)

	first := payStartFormRequest(t, token)
	if first.Code != http.StatusOK {
		t.Fatalf("first POST status=%d body=%s", first.Code, first.Body.String())
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("order count=%d, want 1", count)
	}
	order := mustPendingGateOrder(t, share.ID)
	firstToken := returnTokenFromSubmitBody(t, first.Body.String())
	if !order.VerifyReturnToken(firstToken) {
		t.Fatal("first return token does not verify")
	}
	if order.CheckoutAt == nil {
		t.Fatal("first POST did not set checkout_at")
	}
	checkoutAt := *order.CheckoutAt
	hashBefore := order.ReturnTokenHash

	get := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if get.Code != http.StatusForbidden {
		t.Fatalf("GET status=%d body=%s", get.Code, get.Body.String())
	}
	if !strings.Contains(get.Body.String(), "等待支付确认") {
		t.Fatalf("GET body=%q, want pending page", get.Body.String())
	}
	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.ReturnTokenHash != hashBefore {
		t.Fatal("GET /c rotated the return token")
	}
	if stored.CheckoutAt == nil || !stored.CheckoutAt.Equal(checkoutAt) {
		t.Fatalf("GET /c changed checkout_at: %v -> %v", checkoutAt, stored.CheckoutAt)
	}

	// 继续支付：复用同一订单重新提交网关，回跳票据保持不变。
	second := payStartFormRequest(t, token)
	if second.Code != http.StatusOK {
		t.Fatalf("second POST status=%d body=%s", second.Code, second.Body.String())
	}
	if !strings.Contains(second.Body.String(), "/api/pay/submit") {
		t.Fatalf("second POST body=%q, want gateway form", second.Body.String())
	}
	secondFields := parseSubmitFields(t, second.Body.String())
	if secondFields.Get("out_trade_no") != order.OutTradeNo {
		t.Fatalf("second POST created another order: %q", secondFields.Get("out_trade_no"))
	}
	secondToken := returnTokenFromSubmitBody(t, second.Body.String())
	if secondToken != firstToken {
		t.Fatal("repeated POST rotated the return token")
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("order count=%d, want 1", count)
	}
	stored, err = models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order after second POST: %v", err)
	}
	if stored.ReturnTokenHash != hashBefore {
		t.Fatal("repeated POST rotated the return token hash")
	}
	if stored.ReturnToken != firstToken {
		t.Fatal("repeated POST did not keep the plaintext return token")
	}
	if !stored.VerifyReturnToken(firstToken) {
		t.Fatal("reused return token does not verify")
	}

	params := payStartParams(order, firstToken)
	returned := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", params)
	if returned.Code != http.StatusOK {
		t.Fatalf("PayReturn status=%d body=%s", returned.Code, returned.Body.String())
	}
	if !strings.Contains(returned.Body.String(), "等待支付确认") {
		t.Fatalf("PayReturn body=%q, want pending page", returned.Body.String())
	}
	if !strings.Contains(returned.Body.String(), "/pay/status/"+order.OutTradeNo+"/"+secondToken) {
		t.Fatalf("PayReturn pending page missing status path: %q", returned.Body.String())
	}

	status := performPaymentRouteRequest(t, PayStatus, http.MethodGet, "/pay/status", params)
	if status.Code != http.StatusOK {
		t.Fatalf("PayStatus status=%d body=%s", status.Code, status.Body.String())
	}
	var pending struct {
		Status string `json:"status"`
		Paid   bool   `json:"paid"`
	}
	decodePayStatus(t, status.Body.Bytes(), &pending)
	if pending.Status != models.OrderStatusPending || pending.Paid {
		t.Fatalf("pending status=%+v", pending)
	}
}

func TestPaidGateExpiredPendingOrderIsRecreated(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-expired-pending"
	share := newPaidGateShare(t, token, 500, 24*60*60, nil)

	first := payStartFormRequest(t, token)
	if first.Code != http.StatusOK {
		t.Fatalf("first POST status=%d body=%s", first.Code, first.Body.String())
	}
	oldOrder := mustPendingGateOrder(t, share.ID)

	if err := database.DB.Model(&models.SubscriptionOrder{}).
		Where("id = ?", oldOrder.ID).
		Update("created_at", time.Now().Add(-models.OrderTTL-time.Minute)).Error; err != nil {
		t.Fatalf("expire order: %v", err)
	}

	get := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if get.Code != http.StatusForbidden {
		t.Fatalf("GET status=%d body=%s", get.Code, get.Body.String())
	}
	if !strings.Contains(get.Body.String(), "前往支付") {
		t.Fatalf("GET body=%q, want payment page", get.Body.String())
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("GET /c changed order count to %d", count)
	}
	storedOld, err := models.GetSubscriptionOrderByID(oldOrder.ID)
	if err != nil {
		t.Fatalf("reload old order after GET: %v", err)
	}
	if storedOld.Status != models.OrderStatusPending {
		t.Fatalf("GET /c mutated expired order status to %q", storedOld.Status)
	}

	second := payStartFormRequest(t, token)
	if second.Code != http.StatusOK {
		t.Fatalf("second POST status=%d body=%s", second.Code, second.Body.String())
	}
	if count := countGateOrders(t, share.ID); count != 2 {
		t.Fatalf("order count=%d, want 2", count)
	}

	stored, err := models.GetSubscriptionOrderByID(oldOrder.ID)
	if err != nil {
		t.Fatalf("reload old order: %v", err)
	}
	if stored.Status != models.OrderStatusClosed {
		t.Fatalf("old order status=%q, want closed", stored.Status)
	}
	newOrder := mustPendingGateOrder(t, share.ID)
	if newOrder.ID == oldOrder.ID {
		t.Fatal("expired pending order was reused")
	}
	if newOrder.CheckoutAt == nil {
		t.Fatal("new order did not record checkout_at")
	}
}

func TestPaidGateConfirmingOrderShowsPendingPage(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-confirming"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, nil)

	order, _, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	checkedAt := time.Now().Add(-11 * time.Minute)
	if err := order.MarkCheckoutAt(checkedAt); err != nil {
		t.Fatalf("mark checkout: %v", err)
	}
	hashBefore := order.ReturnTokenHash

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "等待支付确认") {
		t.Fatalf("body=%q, want pending page", body)
	}
	// 新需求：确认页提供 POST /pay/start 的继续支付表单，但不得直接输出网关表单或价格。
	if !strings.Contains(body, `id="resume-payment"`) || !strings.Contains(body, `action="/pay/start"`) {
		t.Fatalf("pending page has no resume payment form: %q", body)
	}
	if strings.Contains(body, "/api/pay/submit") || strings.Contains(body, "¥") {
		t.Fatalf("pending page shows gateway payment affordance: %q", body)
	}
	if strings.Contains(body, `id="refresh-button"`) {
		t.Fatalf("gate pending page without status URL rendered a refresh button: %q", body)
	}
	if strings.Contains(body, "点击刷新查看最新状态") || strings.Contains(body, "此页面无法直接刷新") {
		t.Fatalf("gate pending page promises a refresh it cannot perform: %q", body)
	}
	if !strings.Contains(body, "重新打开订阅链接") {
		t.Fatalf("gate pending page has no reopen-link guidance: %q", body)
	}
	if strings.Contains(body, "setInterval") {
		t.Fatalf("pending page still auto-polls: %q", body)
	}

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending {
		t.Fatalf("status=%q, want pending", stored.Status)
	}
	if stored.CheckoutAt == nil || !stored.CheckoutAt.Equal(checkedAt.UTC()) {
		t.Fatalf("checkout_at changed: %v", stored.CheckoutAt)
	}
	if stored.ReturnTokenHash != hashBefore {
		t.Fatal("GET /c rotated the return token")
	}
}

func TestPaidGatePaidExpiredWithoutRenewalShowsExpiredPage(t *testing.T) {
	setupClientsAPITestDB(t)
	// 配置缺失也必须先给出已到期说明，而不是 503。
	paidUntil := time.Now().Add(-time.Hour)
	token := "paid-gate-expired-no-renewal"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, &paidUntil)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "已到期") {
		t.Fatalf("body=%q, want expired page", body)
	}
	if strings.Contains(body, `action="/pay/start"`) {
		t.Fatal("expired page has a payment button")
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("order count=%d, want 0", count)
	}
}

func TestPaidGatePaidExpiredWithPublicPendingStillExpired(t *testing.T) {
	setupClientsAPITestDB(t)

	paidUntil := time.Now().Add(-time.Hour)
	token := "paid-gate-expired-public-pending"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, &paidUntil)
	if _, _, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0); err != nil {
		t.Fatalf("create public pending: %v", err)
	}

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "已到期") {
		t.Fatalf("body=%q, want expired page", recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), `action="/pay/start"`) {
		t.Fatal("public pending order unlocked the payment page for an expired share")
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("order count=%d, want 1", count)
	}
}

func TestPaidGatePaidExpiredWithAdminRenewalShowsPaymentPage(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	paidUntil := time.Now().Add(-time.Hour)
	token := "paid-gate-expired-admin-renewal"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, &paidUntil)

	renewal, err := models.CreateAdminRenewalOrder(share, 500, 24*60*60, "", 0)
	if err != nil {
		t.Fatalf("create renewal: %v", err)
	}

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{"¥5.00", "1 天", `action="/pay/start"`, `name="token" value="` + token + `"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q: %q", want, body)
		}
	}

	reloaded, err := models.GetSubscriptionShareByToken(token)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.Token != share.Token {
		t.Fatal("renewal payment page rotation changed the share token")
	}
	order, err := models.GetSubscriptionOrderByID(renewal.ID)
	if err != nil {
		t.Fatalf("reload renewal: %v", err)
	}
	if order.Status != models.OrderStatusPending || order.Source != models.OrderSourceAdminRenewal {
		t.Fatalf("order status=%q source=%q", order.Status, order.Source)
	}
	if order.CheckoutAt != nil || order.ReturnTokenHash != "" {
		t.Fatalf("GET /c mutated renewal order: checkout_at=%v hash=%q", order.CheckoutAt, order.ReturnTokenHash)
	}
}

func TestPaidGatePaidExpiredRenewalWithInvalidConfigIs503(t *testing.T) {
	setupClientsAPITestDB(t)

	paidUntil := time.Now().Add(-time.Hour)
	token := "paid-gate-expired-renewal-bad-config"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, &paidUntil)
	renewal, err := models.CreateAdminRenewalOrder(share, 500, 24*60*60, "", 0)
	if err != nil {
		t.Fatalf("create renewal: %v", err)
	}

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertNoSubscriptionLeak(t, recorder, token, "expired renewal bad config")
	if strings.Contains(recorder.Body.String(), `action="/pay/start"`) || strings.Contains(recorder.Body.String(), `name="token"`) {
		t.Fatal("503 page leaked a payment link")
	}
	order, err := models.GetSubscriptionOrderByID(renewal.ID)
	if err != nil {
		t.Fatalf("reload renewal: %v", err)
	}
	if order.Status != models.OrderStatusPending {
		t.Fatalf("status=%q, want pending", order.Status)
	}
}

func TestPaidGateUnpaidInvalidConfigIs503WithoutOrder(t *testing.T) {
	setupClientsAPITestDB(t)

	token := "paid-gate-unpaid-bad-config"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, nil)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertHTMLContentType(t, recorder, "payment config error")
	assertGateSecurityHeaders(t, recorder, "payment config error")
	body := recorder.Body.String()
	for _, forbidden := range []string{"api_url", "merchant_private_key", "epay", "panic"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("503 body leaks %q: %q", forbidden, body)
		}
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("invalid config created %d order(s)", count)
	}
}

func TestPaidGateInvalidBillingIs503WithoutOrder(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-invalid-billing"
	share := newPaidGateShare(t, token, 0, 30*24*60*60, nil)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "计费配置无效") {
		t.Fatalf("body=%q", recorder.Body.String())
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("invalid billing created %d order(s)", count)
	}
}

func TestPaidGateUnpaidDoesNotCallSubStore(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"par_res":""}}`))
	}))
	defer server.Close()
	saveSubStoreSettings(t, server.URL, []string{"loon"})

	token := "paid-gate-no-substore"
	newPaidGateShare(t, token, 100, 30*24*60*60, nil)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token+"&client=loon", gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("unpaid paid share reached Sub-Store %d time(s)", got)
	}
	body := recorder.Body.String()
	for _, marker := range []string{"ss://", "proxies:", "[Proxy]"} {
		if strings.Contains(body, marker) {
			t.Fatalf("unpaid paid share leaked %q: %q", marker, body)
		}
	}
	for _, header := range []string{"subscription-userinfo", "profile-update-interval", "Content-Disposition"} {
		if value := recorder.Header().Get(header); value != "" {
			t.Fatalf("unpaid paid share leaked header %s=%q", header, value)
		}
	}
}

func TestPaidGateDisabledShareCreatesNoOrder(t *testing.T) {
	setupClientsAPITestDB(t)

	disabled := false
	token := "paid-gate-disabled"
	newGateShare(t, gateShareOptions{Token: token, Enabled: &disabled, LinkName: "Paid Disabled Node"})
	share := setShareBillingFields(t, token, models.BillingModePaid, 100, 30*24*60*60, nil)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertNoSubscriptionLeak(t, recorder, token, "disabled paid share")
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("disabled share created %d order(s)", count)
	}
}

func TestPaidGateMissingSubscription404(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-missing-sub"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, nil)
	deleteClientSubscriptionByToken(t, token)

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertNoSubscriptionLeak(t, recorder, token, "paid share without subscription")
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("missing subscription created %d order(s)", count)
	}
}

func TestPaidGateHeadHasNoBody(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-head"
	share := newPaidGateShare(t, token, 100, 30*24*60*60, nil)

	head := gateRequest(t, http.MethodHead, "/c/?token="+token, gateBrowserUA)
	if head.Code != http.StatusForbidden {
		t.Fatalf("HEAD status=%d", head.Code)
	}
	if head.Body.Len() != 0 {
		t.Fatalf("HEAD body=%q, want empty", head.Body.String())
	}
	assertHTMLContentType(t, head, "HEAD payment page")
	assertGateSecurityHeaders(t, head, "HEAD payment page")

	get := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if get.Code != head.Code {
		t.Fatalf("GET status=%d, HEAD status=%d", get.Code, head.Code)
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("GET/HEAD order count=%d, want 0", count)
	}
}

func TestPaidGatePaymentPageLoadsNoExternalResources(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	for _, price := range []struct {
		cents int64
		want  string
	}{
		{cents: 1, want: "¥0.01"},
		{cents: 100, want: "¥1.00"},
		{cents: 12345, want: "¥123.45"},
		{cents: 1000000, want: "¥10000.00"},
	} {
		t.Run(fmt.Sprintf("price_%d", price.cents), func(t *testing.T) {
			token := fmt.Sprintf("paid-gate-price-%d", price.cents)
			newPaidGateShare(t, token, price.cents, 30*24*60*60, nil)

			recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			body := recorder.Body.String()
			if !strings.Contains(body, price.want) {
				t.Fatalf("body missing %q: %q", price.want, body)
			}
			if strings.Contains(body, "http://") || strings.Contains(body, "https://") || strings.Contains(body, "src=") {
				t.Fatalf("payment page loads external resources: %q", body)
			}
		})
	}
}
