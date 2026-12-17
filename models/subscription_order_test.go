package models

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"sublink/database"
)

var orderNoPattern = regexp.MustCompile(`^[A-Za-z0-9._\-|]+$`)

func setupSubscriptionOrderTestDB(t *testing.T) {
	t.Helper()

	setupSubscriptionShareTestDB(t)
	if err := database.DB.AutoMigrate(&SubscriptionOrder{}); err != nil {
		t.Fatalf("auto migrate subscription_orders: %v", err)
	}
}

func addOrderTestShare(t *testing.T, mode string, priceCents, durationSeconds int64) *SubscriptionShare {
	t.Helper()

	share := &SubscriptionShare{
		SubscriptionID:  1,
		Name:            "order-test-" + mode,
		Enabled:         true,
		BillingMode:     mode,
		PriceCents:      priceCents,
		DurationSeconds: durationSeconds,
	}
	if err := share.Add(); err != nil {
		t.Fatalf("add share: %v", err)
	}
	return share
}

func TestCreateSubscriptionOrderSnapshotsBilling(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 1234, 30*24*60*60)

	order, returnToken, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("CreateSubscriptionOrder: %v", err)
	}

	if order.ID <= 0 {
		t.Fatal("order id not set")
	}
	if order.Status != OrderStatusPending {
		t.Fatalf("status=%q, want pending", order.Status)
	}
	if order.Provider != OrderProviderEpay {
		t.Fatalf("provider=%q, want epay", order.Provider)
	}
	if order.ShareID != share.ID {
		t.Fatalf("share_id=%d, want %d", order.ShareID, share.ID)
	}
	if order.AmountCents != 1234 || order.DurationSeconds != 30*24*60*60 {
		t.Fatalf("snapshot amount=%d duration=%d", order.AmountCents, order.DurationSeconds)
	}
	if order.Source != OrderSourcePublic {
		t.Fatalf("source=%q", order.Source)
	}
	if !strings.HasPrefix(order.OutTradeNo, "SL") || len(order.OutTradeNo) > 150 || !orderNoPattern.MatchString(order.OutTradeNo) {
		t.Fatalf("out_trade_no=%q 不满足订单号规则", order.OutTradeNo)
	}

	if len(returnToken) != 43 {
		t.Fatalf("return token length=%d, want 43", len(returnToken))
	}
	if order.ReturnTokenHash != HashOrderReturnToken(returnToken) {
		t.Fatal("返回票据哈希与明文不一致")
	}
	if order.ReturnToken != returnToken {
		t.Fatal("回跳票据明文未随订单落库")
	}
	if !order.VerifyReturnToken(returnToken) {
		t.Fatal("VerifyReturnToken 拒绝了正确票据")
	}
	if order.VerifyReturnToken(returnToken + "x") {
		t.Fatal("VerifyReturnToken 接受了错误票据")
	}

	byOutTradeNo, err := GetSubscriptionOrderByOutTradeNo(order.OutTradeNo)
	if err != nil {
		t.Fatalf("GetSubscriptionOrderByOutTradeNo: %v", err)
	}
	if byOutTradeNo.ID != order.ID {
		t.Fatalf("out_trade_no 查询到 id=%d, want %d", byOutTradeNo.ID, order.ID)
	}

	byID, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("GetSubscriptionOrderByID: %v", err)
	}
	if byID.OutTradeNo != order.OutTradeNo {
		t.Fatalf("id 查询到 out_trade_no=%q", byID.OutTradeNo)
	}

	pending, err := GetPendingSubscriptionOrderByShareID(share.ID)
	if err != nil {
		t.Fatalf("GetPendingSubscriptionOrderByShareID: %v", err)
	}
	if pending.ID != order.ID {
		t.Fatalf("pending id=%d, want %d", pending.ID, order.ID)
	}
}

func TestSubscriptionOrderOutTradeNoIsUnique(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 100, MinPaidDurationSeconds)

	order, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("CreateSubscriptionOrder: %v", err)
	}

	duplicate := &SubscriptionOrder{
		ShareID:         share.ID + 100,
		OutTradeNo:      order.OutTradeNo,
		Provider:        OrderProviderEpay,
		Status:          OrderStatusPending,
		AmountCents:     100,
		DurationSeconds: MinPaidDurationSeconds,
		Source:          OrderSourcePublic,
	}
	if err := database.DB.Create(duplicate).Error; err == nil {
		t.Fatal("重复 out_trade_no 未被唯一约束拒绝")
	}
}

func TestSubscriptionOrderSinglePendingPerShare(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 100, MinPaidDurationSeconds)

	first, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("first CreateSubscriptionOrder: %v", err)
	}

	if _, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0); !errors.Is(err, ErrPendingOrderExists) {
		t.Fatalf("second pending order: %v, want ErrPendingOrderExists", err)
	}

	if err := first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}
	second, _, err := CreateSubscriptionOrder(share, OrderSourceAdminManual, 7)
	if err != nil {
		t.Fatalf("create after close: %v", err)
	}
	if second.Source != OrderSourceAdminManual || second.AdminID != 7 {
		t.Fatalf("source=%q admin=%d", second.Source, second.AdminID)
	}

	if err := second.MarkPaid("trade-second", time.Now().UTC()); err != nil {
		t.Fatalf("mark paid: %v", err)
	}
	// MarkPaid 只改订单状态，不动分享 paid_until；分享仍可重新下单。
	if _, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0); err != nil {
		t.Fatalf("create after paid: %v", err)
	}
}

func TestCreateSubscriptionOrderRejectsAlreadyPaidShare(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 100, MinPaidDurationSeconds)

	// 调用方持有的快照仍是未付费状态；事务内必须按最新 paid_until 拒绝建单。
	paidUntil := time.Now().Add(time.Hour).UTC()
	if err := database.DB.Model(&SubscriptionShare{}).
		Where("id = ?", share.ID).
		Update("paid_until", paidUntil).Error; err != nil {
		t.Fatalf("set paid_until: %v", err)
	}

	if _, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0); !errors.Is(err, ErrShareAlreadyPaid) {
		t.Fatalf("CreateSubscriptionOrder: %v, want ErrShareAlreadyPaid", err)
	}

	var count int64
	if err := database.DB.Model(&SubscriptionOrder{}).Where("share_id = ?", share.ID).Count(&count).Error; err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if count != 0 {
		t.Fatalf("已付费分享仍创建了 %d 张待支付订单", count)
	}
}

func TestSubscriptionOrderStateTransitions(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 500, 7*24*60*60)

	order, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("CreateSubscriptionOrder: %v", err)
	}

	paidAt := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := order.MarkPaid("trade-1", paidAt); err != nil {
		t.Fatalf("MarkPaid: %v", err)
	}
	if order.Status != OrderStatusPaid || order.TradeNo != "trade-1" {
		t.Fatalf("status=%q trade_no=%q", order.Status, order.TradeNo)
	}
	if order.PaidAt == nil || !order.PaidAt.Equal(paidAt) {
		t.Fatalf("paid_at=%v, want %v", order.PaidAt, paidAt)
	}
	wantExpires := paidAt.Add(7 * 24 * time.Hour)
	if order.ExpiresAt == nil || !order.ExpiresAt.Equal(wantExpires) {
		t.Fatalf("expires_at=%v, want %v", order.ExpiresAt, wantExpires)
	}

	stored, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != OrderStatusPaid || stored.TradeNo != "trade-1" || stored.PaidAt == nil {
		t.Fatalf("落库状态不对: %+v", stored)
	}

	if err := order.MarkPaid("trade-2", paidAt); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("重复 MarkPaid: %v, want ErrOrderStateConflict", err)
	}
	if err := order.Close(); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("关闭已支付订单: %v, want ErrOrderStateConflict", err)
	}

	pendingOrder, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create new pending order: %v", err)
	}
	if err := pendingOrder.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if pendingOrder.Status != OrderStatusClosed {
		t.Fatalf("status=%q, want closed", pendingOrder.Status)
	}
	if err := pendingOrder.MarkPaid("trade-3", paidAt); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("支付已关闭订单: %v, want ErrOrderStateConflict", err)
	}
	if err := pendingOrder.Close(); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("重复 Close: %v, want ErrOrderStateConflict", err)
	}
}

func TestCreateSubscriptionOrderRejectsInvalidBilling(t *testing.T) {
	setupSubscriptionOrderTestDB(t)

	freeShare := addOrderTestShare(t, BillingModeFree, 0, 0)
	if _, _, err := CreateSubscriptionOrder(freeShare, OrderSourcePublic, 0); !errors.Is(err, ErrOrderBillingInvalid) {
		t.Fatalf("free share: %v, want ErrOrderBillingInvalid", err)
	}

	zeroPrice := addOrderTestShare(t, BillingModePaid, 0, MinPaidDurationSeconds)
	if _, _, err := CreateSubscriptionOrder(zeroPrice, OrderSourcePublic, 0); !errors.Is(err, ErrOrderBillingInvalid) {
		t.Fatalf("zero price: %v, want ErrOrderBillingInvalid", err)
	}

	zeroDuration := addOrderTestShare(t, BillingModePaid, 100, 0)
	if _, _, err := CreateSubscriptionOrder(zeroDuration, OrderSourcePublic, 0); !errors.Is(err, ErrOrderBillingInvalid) {
		t.Fatalf("zero duration: %v, want ErrOrderBillingInvalid", err)
	}

	paidShare := addOrderTestShare(t, BillingModePaid, 100, MinPaidDurationSeconds)
	if _, _, err := CreateSubscriptionOrder(paidShare, "unknown", 0); !errors.Is(err, ErrInvalidOrderSource) {
		t.Fatalf("invalid source: %v, want ErrInvalidOrderSource", err)
	}
	if _, _, err := CreateSubscriptionOrder(nil, OrderSourcePublic, 0); err == nil {
		t.Fatal("nil share 应当报错")
	}
}

func TestGenerateOrderReturnToken(t *testing.T) {
	raw, _, err := generateOrderReturnToken(bytes.NewReader(bytes.Repeat([]byte{0x42}, OrderReturnTokenBytes)))
	if err != nil {
		t.Fatalf("generateOrderReturnToken: %v", err)
	}
	const want = "QkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkJCQkI"
	if raw != want {
		t.Fatalf("token=%q, want %q", raw, want)
	}
	if HashOrderReturnToken(raw) != HashOrderReturnToken(want) {
		t.Fatal("哈希不稳定")
	}
	if len(HashOrderReturnToken(raw)) != 64 {
		t.Fatalf("哈希长度=%d, want 64", len(HashOrderReturnToken(raw)))
	}

	if _, _, err := generateOrderReturnToken(nil); err == nil {
		t.Fatal("nil 随机源应当报错")
	}
	if _, _, err := generateOrderReturnToken(bytes.NewReader([]byte{0x01})); err == nil {
		t.Fatal("随机源不足时应当报错")
	}

	first, _, err := GenerateOrderReturnToken()
	if err != nil {
		t.Fatalf("GenerateOrderReturnToken: %v", err)
	}
	second, _, err := GenerateOrderReturnToken()
	if err != nil {
		t.Fatalf("GenerateOrderReturnToken: %v", err)
	}
	if first == second {
		t.Fatal("两次生成的返回票据相同")
	}
	if HashOrderReturnToken(first) == HashOrderReturnToken(second) {
		t.Fatal("两个返回票据的哈希相同")
	}

	empty := &SubscriptionOrder{}
	if empty.VerifyReturnToken(first) {
		t.Fatal("空哈希订单接受了票据")
	}
}

func TestShareUpdateFieldsRefreshesBillingCache(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModeFree, 0, 0)
	originalToken := share.Token

	paidUntil := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	if err := share.UpdateFields(map[string]any{
		"billing_mode":     BillingModePaid,
		"price_cents":      int64(990),
		"duration_seconds": int64(30 * 24 * 60 * 60),
		"paid_until":       &paidUntil,
	}); err != nil {
		t.Fatalf("UpdateFields: %v", err)
	}

	if share.BillingMode != BillingModePaid || share.PriceCents != 990 || share.DurationSeconds != 30*24*60*60 {
		t.Fatalf("返回的分享没有更新计费字段: %+v", share)
	}
	if share.PaidUntil == nil || !share.PaidUntil.Equal(paidUntil) {
		t.Fatalf("paid_until=%v, want %v", share.PaidUntil, paidUntil)
	}
	if share.Token != originalToken {
		t.Fatal("更新计费字段改动了 token")
	}

	cached, ok := subscriptionShareCache.Get(share.ID)
	if !ok {
		t.Fatal("缓存中没有分享")
	}
	if cached.PaidUntil == nil || !cached.PaidUntil.Equal(paidUntil) || cached.PriceCents != 990 || cached.BillingMode != BillingModePaid {
		t.Fatalf("缓存未刷新计费字段: %+v", cached)
	}

	var stored SubscriptionShare
	if err := database.DB.First(&stored, share.ID).Error; err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if stored.PaidUntil == nil || !stored.PaidUntil.Equal(paidUntil) {
		t.Fatalf("数据库 paid_until=%v", stored.PaidUntil)
	}
}

func TestValidateShareBilling(t *testing.T) {
	cases := []struct {
		name            string
		mode            string
		priceCents      int64
		durationSeconds int64
		wantErr         bool
	}{
		{name: "free 零值", mode: BillingModeFree},
		{name: "free 带正数也允许", mode: BillingModeFree, priceCents: 100, durationSeconds: MinPaidDurationSeconds},
		{name: "paid 合法", mode: BillingModePaid, priceCents: 1, durationSeconds: MinPaidDurationSeconds},
		{name: "paid 上限", mode: BillingModePaid, priceCents: MaxSharePriceCents, durationSeconds: MaxShareDurationSeconds},
		{name: "paid 价格为 0", mode: BillingModePaid, priceCents: 0, durationSeconds: MinPaidDurationSeconds, wantErr: true},
		{name: "paid 时长不足一天", mode: BillingModePaid, priceCents: 100, durationSeconds: MinPaidDurationSeconds - 1, wantErr: true},
		{name: "paid 时长非整数天", mode: BillingModePaid, priceCents: 100, durationSeconds: 25 * 60 * 60, wantErr: true},
		{name: "未知模式", mode: "trial", wantErr: true},
		{name: "空模式", mode: "", wantErr: true},
		{name: "负价格", mode: BillingModeFree, priceCents: -1, wantErr: true},
		{name: "负时长", mode: BillingModeFree, durationSeconds: -1, wantErr: true},
		{name: "价格超限", mode: BillingModePaid, priceCents: MaxSharePriceCents + 1, durationSeconds: MinPaidDurationSeconds, wantErr: true},
		{name: "时长超限", mode: BillingModePaid, priceCents: 100, durationSeconds: MaxShareDurationSeconds + 1, wantErr: true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := ValidateShareBilling(testCase.mode, testCase.priceCents, testCase.durationSeconds)
			if testCase.wantErr && err == nil {
				t.Fatal("期望校验失败，实际通过")
			}
			if !testCase.wantErr && err != nil {
				t.Fatalf("期望校验通过，实际失败: %v", err)
			}
		})
	}
}
