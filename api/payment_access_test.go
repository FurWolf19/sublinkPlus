package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sublink/database"
	"sublink/models"
)

var payStartPathPattern = regexp.MustCompile(`/pay/start/([A-Za-z0-9._\-|]+)/([A-Za-z0-9_-]+)`)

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
	for _, want := range []string{"¥1.00", "30 天", `method="post"`, "/pay/start/"} {
		if !strings.Contains(body, want) {
			t.Fatalf("payload missing %q: %q", want, body)
		}
	}
	if strings.Contains(body, token) {
		t.Fatal("payment page echoes the subscription token")
	}
	if strings.Contains(body, "ss://") {
		t.Fatal("payment page leaks nodes")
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

	match := payStartPathPattern.FindStringSubmatch(body)
	if len(match) != 3 {
		t.Fatalf("payment page has no /pay/start path: %q", body)
	}
	if match[1] != order.OutTradeNo {
		t.Fatalf("start path order=%q, want %q", match[1], order.OutTradeNo)
	}
	if !order.VerifyReturnToken(match[2]) {
		t.Fatal("start path return token does not match the stored hash")
	}
}

func TestPaidGateUnpaidReusesPendingOrder(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-reuse-pending"
	share := newPaidGateShare(t, token, 990, 30*24*60*60, nil)

	first := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	second := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if first.Code != http.StatusForbidden || second.Code != http.StatusForbidden {
		t.Fatalf("status=%d/%d", first.Code, second.Code)
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("order count=%d, want 1", count)
	}

	order := mustPendingGateOrder(t, share.ID)
	firstMatch := payStartPathPattern.FindStringSubmatch(first.Body.String())
	secondMatch := payStartPathPattern.FindStringSubmatch(second.Body.String())
	if len(firstMatch) != 3 || len(secondMatch) != 3 {
		t.Fatal("payment page missing start path")
	}
	if firstMatch[1] != order.OutTradeNo || secondMatch[1] != order.OutTradeNo {
		t.Fatal("reused pending order changed out_trade_no")
	}
	if firstMatch[2] == secondMatch[2] {
		t.Fatal("expected the return token to be rotated on reuse")
	}
	if !order.VerifyReturnToken(secondMatch[2]) {
		t.Fatal("rotated return token does not match the stored hash")
	}
}

func TestPaidGateExpiredPendingOrderIsRecreated(t *testing.T) {
	setupClientsAPITestDB(t)
	usePaymentTestEncryptionKey(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	token := "paid-gate-expired-pending"
	share := newPaidGateShare(t, token, 500, 24*60*60, nil)

	first := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if first.Code != http.StatusForbidden {
		t.Fatalf("first status=%d body=%s", first.Code, first.Body.String())
	}
	oldOrder := mustPendingGateOrder(t, share.ID)

	if err := database.DB.Model(&models.SubscriptionOrder{}).
		Where("id = ?", oldOrder.ID).
		Update("created_at", time.Now().Add(-models.OrderTTL-time.Minute)).Error; err != nil {
		t.Fatalf("expire order: %v", err)
	}

	second := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if second.Code != http.StatusForbidden {
		t.Fatalf("second status=%d body=%s", second.Code, second.Body.String())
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
	checkedAt := time.Now().Add(-time.Minute)
	if err := order.MarkCheckoutAt(checkedAt); err != nil {
		t.Fatalf("mark checkout: %v", err)
	}

	recorder := gateRequest(t, http.MethodGet, "/c/?token="+token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, "等待支付确认") {
		t.Fatalf("body=%q, want pending page", body)
	}
	if strings.Contains(body, `method="post"`) || strings.Contains(body, "¥") {
		t.Fatalf("pending page shows payment affordance: %q", body)
	}
	if !strings.Contains(body, "/pay/status/") {
		t.Fatalf("pending page has no status poll URL: %q", body)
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
	if strings.Contains(body, "/pay/start/") {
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
	if strings.Contains(recorder.Body.String(), "/pay/start/") {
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
	for _, want := range []string{"¥5.00", "1 天", "/pay/start/"} {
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
	if strings.Contains(recorder.Body.String(), "/pay/start/") {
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
	assertNoSubscriptionLeak(t, recorder, token, "unpaid paid share")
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
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("order count=%d, want 1", count)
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
