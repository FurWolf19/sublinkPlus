package api

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strconv"
	"testing"
	"time"

	"sublink/models"
	"sublink/payment/epayv2"
)

// 对应 spec.md AC24、AC25：通知里的 type 与订单方式不一致或缺 type 时，
// 只要签名、pid、金额、状态通过，就必须确认到账并回 success。
// 实现不存在时无法编译（订单 PaymentType）。

func signedNotifyValuesWithType(t *testing.T, platformKey *rsa.PrivateKey, order *models.SubscriptionOrder, money, tradeStatus, tradeNo, paymentType string, timestamp int64) url.Values {
	t.Helper()

	values := url.Values{}
	values.Set("pid", "1001")
	values.Set("trade_no", tradeNo)
	values.Set("out_trade_no", order.OutTradeNo)
	if paymentType != "" {
		values.Set("type", paymentType)
	}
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

func newMethodNotifyOrder(t *testing.T, token, paymentType string) (*models.SubscriptionShare, *models.SubscriptionOrder) {
	t.Helper()

	share := newPaidGateShare(t, token, 500, 24*60*60, nil)
	order, _, err := models.CreateSubscriptionOrderWithPaymentType(share, models.OrderSourcePublic, 0, paymentType)
	if err != nil {
		t.Fatalf("create order with method %q: %v", paymentType, err)
	}
	return share, order
}

func assertNotifyOrderPaid(t *testing.T, share *models.SubscriptionShare, order *models.SubscriptionOrder) {
	t.Helper()

	reloaded, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if reloaded.Status != models.OrderStatusPaid {
		t.Fatalf("order status=%q, want paid", reloaded.Status)
	}
	freshShare, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if freshShare.PaidUntil == nil || !freshShare.PaidUntil.After(time.Now()) {
		t.Fatalf("entitlement not granted: paid_until=%v", freshShare.PaidUntil)
	}
}

func TestNotifyMethodMismatchStillGrants(t *testing.T) {
	setupPayFlowTest(t)
	if recorder := savePaymentSettingsWithMethods(t, "", paymentMethodList("alipay", "支付宝", "wxpay", "微信支付")); recorder.Code != 200 {
		t.Fatalf("configure status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	_, platform := loadPaymentTestKeys(t)

	share, order := newMethodNotifyOrder(t, "notify-method-mismatch", "alipay")
	values := signedNotifyValuesWithType(t, platform.PrivateKey, order, "5.00", "TRADE_SUCCESS", "trade-mismatch", "wxpay", time.Now().Unix())

	recorder := deliverNotify(t, values)
	assertNotifySuccess(t, recorder)
	assertNotifyOrderPaid(t, share, order)
}

func TestNotifyWithoutTypeStillGrants(t *testing.T) {
	setupPayFlowTest(t)
	if recorder := savePaymentSettingsWithMethods(t, "", paymentMethodList("alipay", "支付宝", "wxpay", "微信支付")); recorder.Code != 200 {
		t.Fatalf("configure status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	_, platform := loadPaymentTestKeys(t)

	share, order := newMethodNotifyOrder(t, "notify-method-absent", "alipay")
	values := signedNotifyValuesWithType(t, platform.PrivateKey, order, "5.00", "TRADE_SUCCESS", "trade-absent", "", time.Now().Unix())

	recorder := deliverNotify(t, values)
	assertNotifySuccess(t, recorder)
	assertNotifyOrderPaid(t, share, order)
}

func TestNotifyMatchingTypeStillGrants(t *testing.T) {
	setupPayFlowTest(t)
	if recorder := savePaymentSettingsWithMethods(t, "", paymentMethodList("alipay", "支付宝", "wxpay", "微信支付")); recorder.Code != 200 {
		t.Fatalf("configure status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	_, platform := loadPaymentTestKeys(t)

	share, order := newMethodNotifyOrder(t, "notify-method-match", "wxpay")
	values := signedNotifyValuesWithType(t, platform.PrivateKey, order, "5.00", "TRADE_SUCCESS", "trade-match", "wxpay", time.Now().Unix())

	recorder := deliverNotify(t, values)
	assertNotifySuccess(t, recorder)
	assertNotifyOrderPaid(t, share, order)
}
