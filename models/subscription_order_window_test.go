package models

import (
	"errors"
	"testing"
	"time"

	"sublink/database"
)

func TestSubscriptionOrderWindowHelpers(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 500, MinPaidDurationSeconds)

	order, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("CreateSubscriptionOrder: %v", err)
	}

	now := time.Now().UTC()
	if order.IsExpired(now) {
		t.Fatal("fresh order reported as expired")
	}
	if !order.IsExpired(now.Add(OrderTTL)) {
		t.Fatal("order not expired at TTL boundary")
	}
	if !order.IsExpired(now.Add(OrderTTL + time.Minute)) {
		t.Fatal("order not expired after TTL")
	}

	order.Status = OrderStatusPaid
	if order.IsExpired(now.Add(OrderTTL * 3)) {
		t.Fatal("paid order must not be treated as TTL-expired")
	}
	order.Status = OrderStatusPending

	if order.IsCheckoutFresh(now) {
		t.Fatal("order without checkout_at reported as awaiting confirmation")
	}
	if err := order.MarkCheckoutAt(now); err != nil {
		t.Fatalf("MarkCheckoutAt: %v", err)
	}
	if !order.IsCheckoutFresh(now.Add(11 * time.Minute)) {
		t.Fatal("order must stay in confirmation state past the old 10 minute window")
	}
	if !order.IsCheckoutFresh(now.Add(OrderTTL - time.Second)) {
		t.Fatal("order must stay in confirmation state until its TTL expires")
	}

	if err := order.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := order.MarkCheckoutAt(now); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("MarkCheckoutAt on closed order: %v, want ErrOrderStateConflict", err)
	}
}

func TestEnsureReturnTokenReusesPersistedToken(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 500, MinPaidDurationSeconds)

	order, firstToken, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("CreateSubscriptionOrder: %v", err)
	}
	if !order.VerifyReturnToken(firstToken) {
		t.Fatal("initial token does not verify")
	}
	if order.ReturnToken != firstToken {
		t.Fatal("创建订单时没有落库回跳票据明文")
	}

	reused, err := order.EnsureReturnToken()
	if err != nil {
		t.Fatalf("EnsureReturnToken: %v", err)
	}
	if reused != firstToken {
		t.Fatal("续付换发了回跳票据")
	}
	if !order.VerifyReturnToken(firstToken) {
		t.Fatal("复用后原票据不再匹配")
	}

	stored, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.ReturnToken != firstToken || stored.ReturnTokenHash != order.ReturnTokenHash {
		t.Fatal("回跳票据明文或哈希未落库")
	}

	if err := order.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := order.EnsureReturnToken(); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("ensure closed order: %v, want ErrOrderStateConflict", err)
	}
}

func TestEnsureReturnTokenBackfillsLegacyOrder(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 500, MinPaidDurationSeconds)

	order, firstToken, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("CreateSubscriptionOrder: %v", err)
	}

	// 模拟升级前的订单：只有哈希，没有明文。
	if err := database.DB.Model(&SubscriptionOrder{}).
		Where("id = ?", order.ID).
		Update("return_token", "").Error; err != nil {
		t.Fatalf("clear plaintext token: %v", err)
	}
	legacy, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload legacy order: %v", err)
	}

	backfilled, err := legacy.EnsureReturnToken()
	if err != nil {
		t.Fatalf("EnsureReturnToken legacy: %v", err)
	}
	if backfilled == "" {
		t.Fatal("legacy order 没有补生成回跳票据")
	}
	if backfilled == firstToken {
		t.Fatal("legacy order 复用了被清除的旧票据")
	}
	if !legacy.VerifyReturnToken(backfilled) {
		t.Fatal("补生成的票据与哈希不匹配")
	}

	stored, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.ReturnToken != backfilled {
		t.Fatal("补生成的明文未落库")
	}

	again, err := legacy.EnsureReturnToken()
	if err != nil {
		t.Fatalf("EnsureReturnToken again: %v", err)
	}
	if again != backfilled {
		t.Fatal("补生成后再次续付又换发了票据")
	}
}
