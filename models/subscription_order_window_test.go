package models

import (
	"errors"
	"testing"
	"time"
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

func TestRotateReturnToken(t *testing.T) {
	setupSubscriptionOrderTestDB(t)
	share := addOrderTestShare(t, BillingModePaid, 500, MinPaidDurationSeconds)

	order, firstToken, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("CreateSubscriptionOrder: %v", err)
	}
	if !order.VerifyReturnToken(firstToken) {
		t.Fatal("initial token does not verify")
	}

	rotated, err := order.RotateReturnToken()
	if err != nil {
		t.Fatalf("RotateReturnToken: %v", err)
	}
	if rotated == firstToken {
		t.Fatal("rotate returned the same token")
	}
	if !order.VerifyReturnToken(rotated) {
		t.Fatal("rotated token does not verify")
	}
	if order.VerifyReturnToken(firstToken) {
		t.Fatal("old token still verifies after rotation")
	}

	stored, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.ReturnTokenHash != order.ReturnTokenHash {
		t.Fatal("rotated hash not persisted")
	}
	if stored.ReturnTokenHash == rotated {
		t.Fatal("plaintext token persisted")
	}

	if err := order.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := order.RotateReturnToken(); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("rotate closed order: %v, want ErrOrderStateConflict", err)
	}
}
