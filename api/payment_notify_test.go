package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"sublink/models"
	"sublink/payment/epayv2"

	"github.com/gin-gonic/gin"
)

func signedNotifyValues(t *testing.T, platformKey *rsa.PrivateKey, order *models.SubscriptionOrder, money, tradeStatus, tradeNo string, timestamp int64) url.Values {
	t.Helper()

	values := url.Values{}
	values.Set("pid", "1001")
	values.Set("trade_no", tradeNo)
	values.Set("out_trade_no", order.OutTradeNo)
	values.Set("type", "alipay")
	values.Set("name", "订阅服务")
	values.Set("money", money)
	values.Set("trade_status", tradeStatus)
	values.Set("timestamp", strconv.FormatInt(timestamp, 10))

	digest := sha256.Sum256([]byte(epayv2.CanonicalString(values)))
	signature, err := rsa.SignPKCS1v15(rand.Reader, platformKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign notification: %v", err)
	}
	values.Set("sign_type", "RSA")
	values.Set("sign", base64.StdEncoding.EncodeToString(signature))
	return values
}

func deliverNotify(t *testing.T, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequestWithContext(
		t.Context(), http.MethodGet,
		"/api/v1/public/payments/epay/notify?"+values.Encode(), nil)
	EpayNotify(ginContext)
	return recorder
}

func assertNotifySuccess(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()

	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%q", recorder.Code, recorder.Body.String())
	}
	if recorder.Body.String() != "success" {
		t.Fatalf("body=%q, want exact %q", recorder.Body.String(), "success")
	}
	if got := recorder.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("Content-Type=%q", got)
	}
}

func assertNotifyFail(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()

	if recorder.Body.String() == "success" {
		t.Fatalf("notification was accepted (status %d)", recorder.Code)
	}
}

func newNotifyPendingOrder(t *testing.T, token string, priceCents, durationSeconds int64) (*models.SubscriptionShare, *models.SubscriptionOrder) {
	t.Helper()

	share := newPaidGateShare(t, token, priceCents, durationSeconds, nil)
	order, _, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	return share, order
}

func TestNotifySuccessGrantsEntitlement(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share, order := newNotifyPendingOrder(t, "notify-success", 1990, 30*24*60*60)
	before := time.Now()
	values := signedNotifyValues(t, platform.PrivateKey, order, "19.90", "TRADE_SUCCESS", "trade-notify-1", before.Unix())

	recorder := deliverNotify(t, values)
	assertNotifySuccess(t, recorder)

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPaid || stored.TradeNo != "trade-notify-1" {
		t.Fatalf("order status=%q trade_no=%q", stored.Status, stored.TradeNo)
	}
	if stored.PaidAt == nil {
		t.Fatal("paid_at not set")
	}

	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.PaidUntil == nil {
		t.Fatal("paid_until not set")
	}
	want := before.Add(30 * 24 * time.Hour)
	if diff := reloaded.PaidUntil.Sub(want); diff < -5*time.Second || diff > 5*time.Second {
		t.Fatalf("paid_until=%v, want about %v", reloaded.PaidUntil, want)
	}

	// 通知提交后分享缓存必须立即可用，订阅链接不需要重启就能放行。
	gate := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateClashUA)
	if gate.Code != http.StatusOK {
		t.Fatalf("share not payable after notify: status=%d body=%s", gate.Code, gate.Body.String())
	}
}

func TestNotifyIdempotentSequential(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share, order := newNotifyPendingOrder(t, "notify-idempotent", 1990, 30*24*60*60)
	values := signedNotifyValues(t, platform.PrivateKey, order, "19.90", "TRADE_SUCCESS", "trade-notify-2", time.Now().Unix())

	assertNotifySuccess(t, deliverNotify(t, values))

	first, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	firstPaidUntil := *first.PaidUntil

	assertNotifySuccess(t, deliverNotify(t, values))
	second, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if !second.PaidUntil.Equal(firstPaidUntil) {
		t.Fatalf("duplicate notification extended paid_until: %v -> %v", firstPaidUntil, second.PaidUntil)
	}
}

func TestNotifyRejectsBadSignature(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share, order := newNotifyPendingOrder(t, "notify-badsign", 1990, 30*24*60*60)
	values := signedNotifyValues(t, platform.PrivateKey, order, "19.90", "TRADE_SUCCESS", "trade-bad", time.Now().Unix())
	values.Set("money", "19.89")

	assertNotifyFail(t, deliverNotify(t, values))

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending {
		t.Fatalf("tampered notification changed order: %q", stored.Status)
	}
	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.PaidUntil != nil {
		t.Fatal("tampered notification granted entitlement")
	}
}

func TestNotifyRejectsWrongPID(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	_, order := newNotifyPendingOrder(t, "notify-wrong-pid", 1990, 30*24*60*60)
	values := url.Values{}
	values.Set("pid", "9999")
	values.Set("trade_no", "trade-pid")
	values.Set("out_trade_no", order.OutTradeNo)
	values.Set("money", "19.90")
	values.Set("trade_status", "TRADE_SUCCESS")
	values.Set("timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	digest := sha256.Sum256([]byte(epayv2.CanonicalString(values)))
	signature, err := rsa.SignPKCS1v15(rand.Reader, platform.PrivateKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	values.Set("sign_type", "RSA")
	values.Set("sign", base64.StdEncoding.EncodeToString(signature))

	assertNotifyFail(t, deliverNotify(t, values))
}

func TestNotifyRejectsAmountMismatch(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	t.Run("different amount", func(t *testing.T) {
		_, order := newNotifyPendingOrder(t, "notify-amount-bad", 1990, 30*24*60*60)
		values := signedNotifyValues(t, platform.PrivateKey, order, "19.89", "TRADE_SUCCESS", "trade-amount-bad", time.Now().Unix())
		assertNotifyFail(t, deliverNotify(t, values))
	})

	t.Run("equal amount different format", func(t *testing.T) {
		_, order := newNotifyPendingOrder(t, "notify-amount-ok", 1990, 30*24*60*60)
		values := signedNotifyValues(t, platform.PrivateKey, order, "19.9", "TRADE_SUCCESS", "trade-amount-ok", time.Now().Unix())
		assertNotifySuccess(t, deliverNotify(t, values))
	})

	t.Run("trailing zeros beyond cents", func(t *testing.T) {
		_, order := newNotifyPendingOrder(t, "notify-amount-trailing-zero", 1990, 30*24*60*60)
		values := signedNotifyValues(t, platform.PrivateKey, order, "19.900", "TRADE_SUCCESS", "trade-amount-trailing-zero", time.Now().Unix())
		assertNotifySuccess(t, deliverNotify(t, values))
	})
}

func TestNotifyRejectsUnknownOrder(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	order := &models.SubscriptionOrder{OutTradeNo: "SL-notify-unknown"}
	values := signedNotifyValues(t, platform.PrivateKey, order, "1.00", "TRADE_SUCCESS", "trade-unknown", time.Now().Unix())

	assertNotifyFail(t, deliverNotify(t, values))
}

func TestNotifyRejectsNonSuccessStatus(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	for _, status := range []string{"TRADE_CLOSED", "WAIT_BUYER_PAY"} {
		t.Run(status, func(t *testing.T) {
			_, order := newNotifyPendingOrder(t, "notify-status-"+status, 1990, 30*24*60*60)
			values := signedNotifyValues(t, platform.PrivateKey, order, "19.90", status, "trade-status", time.Now().Unix())
			assertNotifyFail(t, deliverNotify(t, values))
		})
	}
}

func TestNotifyRejectsMissingFields(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	for _, field := range []string{"pid", "money", "sign_type", "out_trade_no", "timestamp"} {
		t.Run(field, func(t *testing.T) {
			_, order := newNotifyPendingOrder(t, "notify-missing-"+field, 1990, 30*24*60*60)
			values := signedNotifyValues(t, platform.PrivateKey, order, "19.90", "TRADE_SUCCESS", "trade-missing", time.Now().Unix())
			values.Del(field)
			assertNotifyFail(t, deliverNotify(t, values))
		})
	}
}

func TestNotifyRejectsInvalidTimestamp(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	_, order := newNotifyPendingOrder(t, "notify-bad-timestamp", 1990, 30*24*60*60)
	values := url.Values{}
	values.Set("pid", "1001")
	values.Set("trade_no", "trade-bad-timestamp")
	values.Set("out_trade_no", order.OutTradeNo)
	values.Set("money", "19.90")
	values.Set("trade_status", "TRADE_SUCCESS")
	values.Set("timestamp", "not-a-number")
	digest := sha256.Sum256([]byte(epayv2.CanonicalString(values)))
	signature, err := rsa.SignPKCS1v15(rand.Reader, platform.PrivateKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	values.Set("sign_type", "RSA")
	values.Set("sign", base64.StdEncoding.EncodeToString(signature))

	assertNotifyFail(t, deliverNotify(t, values))
}

func TestNotifyAcceptsLateTimestamp(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share, order := newNotifyPendingOrder(t, "notify-late", 1990, 30*24*60*60)
	values := signedNotifyValues(t, platform.PrivateKey, order, "19.90", "TRADE_SUCCESS", "trade-late", time.Now().Add(-time.Hour).Unix())

	assertNotifySuccess(t, deliverNotify(t, values))

	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.PaidUntil == nil {
		t.Fatal("late notification did not grant entitlement")
	}
}

func TestNotifyClosedOrderStillGrants(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share, order := newNotifyPendingOrder(t, "notify-closed", 1990, 30*24*60*60)
	if err := order.Close(); err != nil {
		t.Fatalf("close order: %v", err)
	}
	before := time.Now()
	values := signedNotifyValues(t, platform.PrivateKey, order, "19.90", "TRADE_SUCCESS", "trade-closed", before.Unix())

	assertNotifySuccess(t, deliverNotify(t, values))

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPaid || stored.TradeNo != "trade-closed" {
		t.Fatalf("order status=%q trade_no=%q", stored.Status, stored.TradeNo)
	}
	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.PaidUntil == nil {
		t.Fatal("closed order notification did not grant entitlement")
	}
	want := before.Add(30 * 24 * time.Hour)
	if diff := reloaded.PaidUntil.Sub(want); diff < -5*time.Second || diff > 5*time.Second {
		t.Fatalf("paid_until=%v, want about %v", reloaded.PaidUntil, want)
	}
}

func TestNotifyClosedOrderAfterAdminRenewalGrantsOnce(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	oldShare, oldOrder := newNotifyPendingOrder(t, "notify-admin-renewal-old", 1990, 30*24*60*60)
	newOrder, err := models.CreateAdminRenewalOrder(oldShare, 500, 24*60*60, "管理员续费", 0)
	if err != nil {
		t.Fatalf("create renewal order: %v", err)
	}

	before := time.Now()
	values := signedNotifyValues(t, platform.PrivateKey, oldOrder, "19.90", "TRADE_SUCCESS", "trade-old-paid", before.Unix())
	assertNotifySuccess(t, deliverNotify(t, values))

	storedOld, err := models.GetSubscriptionOrderByID(oldOrder.ID)
	if err != nil {
		t.Fatalf("reload old order: %v", err)
	}
	if storedOld.Status != models.OrderStatusPaid || storedOld.TradeNo != "trade-old-paid" {
		t.Fatalf("old order status=%q trade_no=%q", storedOld.Status, storedOld.TradeNo)
	}
	share, err := models.GetSubscriptionShareByID(oldShare.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if share.PaidUntil == nil {
		t.Fatal("old closed order did not grant entitlement")
	}
	firstPaidUntil := *share.PaidUntil
	want := before.Add(30 * 24 * time.Hour)
	if diff := firstPaidUntil.Sub(want); diff < -5*time.Second || diff > 5*time.Second {
		t.Fatalf("paid_until=%v, want about %v", firstPaidUntil, want)
	}

	storedNew, err := models.GetSubscriptionOrderByID(newOrder.ID)
	if err != nil {
		t.Fatalf("reload renewal order: %v", err)
	}
	if storedNew.Status != models.OrderStatusPending {
		t.Fatalf("renewal order status=%q, want pending", storedNew.Status)
	}

	// 重复同 trade_no：幂等 success，不延期。
	assertNotifySuccess(t, deliverNotify(t, values))
	share, err = models.GetSubscriptionShareByID(oldShare.ID)
	if err != nil {
		t.Fatalf("reload share after duplicate: %v", err)
	}
	if !share.PaidUntil.Equal(firstPaidUntil) {
		t.Fatalf("duplicate notification extended paid_until: %v -> %v", firstPaidUntil, share.PaidUntil)
	}

	// 已支付订单收到不同 trade_no：安全回 success，不改时长与交易号。
	different := signedNotifyValues(t, platform.PrivateKey, oldOrder, "19.90", "TRADE_SUCCESS", "trade-old-other", time.Now().Unix())
	assertNotifySuccess(t, deliverNotify(t, different))
	share, err = models.GetSubscriptionShareByID(oldShare.ID)
	if err != nil {
		t.Fatalf("reload share after different trade_no: %v", err)
	}
	if !share.PaidUntil.Equal(firstPaidUntil) {
		t.Fatalf("different trade_no extended paid_until: %v -> %v", firstPaidUntil, share.PaidUntil)
	}
	storedOld, err = models.GetSubscriptionOrderByID(oldOrder.ID)
	if err != nil {
		t.Fatalf("reload old order after different trade_no: %v", err)
	}
	if storedOld.TradeNo != "trade-old-paid" {
		t.Fatalf("different trade_no overwrote trade_no: %q", storedOld.TradeNo)
	}
}

func TestNotifyOnlyAffectsTargetShare(t *testing.T) {
	setupPayFlowTest(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	shareA, orderA := newNotifyPendingOrder(t, "notify-target-a", 1990, 30*24*60*60)
	shareB, orderB := newNotifyPendingOrder(t, "notify-target-b", 990, 24*60*60)

	values := signedNotifyValues(t, platform.PrivateKey, orderA, "19.90", "TRADE_SUCCESS", "trade-target-a", time.Now().Unix())
	assertNotifySuccess(t, deliverNotify(t, values))

	reloadedB, err := models.GetSubscriptionShareByID(shareB.ID)
	if err != nil {
		t.Fatalf("reload share B: %v", err)
	}
	if reloadedB.PaidUntil != nil {
		t.Fatal("notification for share A also granted share B")
	}
	storedB, err := models.GetSubscriptionOrderByID(orderB.ID)
	if err != nil {
		t.Fatalf("reload order B: %v", err)
	}
	if storedB.Status != models.OrderStatusPending {
		t.Fatalf("order B status=%q", storedB.Status)
	}

	reloadedA, err := models.GetSubscriptionShareByID(shareA.ID)
	if err != nil {
		t.Fatalf("reload share A: %v", err)
	}
	if reloadedA.PaidUntil == nil {
		t.Fatal("share A was not granted")
	}
}

func TestNotifyConfigErrorFails(t *testing.T) {
	setupPayFlowTest(t)

	_, order := newNotifyPendingOrder(t, "notify-no-config", 1990, 30*24*60*60)
	values := url.Values{}
	values.Set("pid", "1001")
	values.Set("out_trade_no", order.OutTradeNo)
	values.Set("money", "19.90")
	values.Set("trade_status", "TRADE_SUCCESS")

	assertNotifyFail(t, deliverNotify(t, values))
}
