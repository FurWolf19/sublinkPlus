package models

import (
	"errors"
	"strings"
	"testing"
	"time"

	"sublink/database"
	"sublink/internal/testutil"
)

// 对应 spec.md AC21、AC22、AC23：订单新增 payment_type 列，
// 旧表升级后旧行为空，新订单持久化所选方式，旧调用方式保持可用。
// 实现不存在时本文件无法通过（列不存在、字段未定义）。

// legacySubscriptionOrder 复刻加入 payment_type 之前的 subscription_orders 结构，
// 用来模拟升级前的真实表。
type legacySubscriptionOrder struct {
	ID              int    `gorm:"primaryKey"`
	ShareID         int    `gorm:"not null;index"`
	OutTradeNo      string `gorm:"size:64;not null;uniqueIndex"`
	Provider        string `gorm:"size:32;not null;default:'epay'"`
	Status          string `gorm:"size:16;not null;default:'pending'"`
	AmountCents     int64  `gorm:"not null;default:0"`
	DurationSeconds int64  `gorm:"not null;default:0"`
	TradeNo         string `gorm:"size:128;not null;default:''"`
	PaidAt          *time.Time
	ExpiresAt       *time.Time
	CheckoutAt      *time.Time
	ReturnTokenHash string `gorm:"size:64;not null;default:''"`
	ReturnToken     string `gorm:"size:64;not null;default:''"`
	Source          string `gorm:"size:32;not null;default:'public'"`
	AdminID         int    `gorm:"not null;default:0"`
	Operator        string `gorm:"size:64;not null;default:''"`
	Note            string `gorm:"size:255;not null;default:''"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func (legacySubscriptionOrder) TableName() string { return "subscription_orders" }

func TestSubscriptionOrderAutoMigrateAddsPaymentTypeToLegacyTable(t *testing.T) {
	db := testutil.OpenMemoryDB(t, "order_payment_type_migrate")
	t.Cleanup(func() { testutil.CloseDB(t, db) })

	if err := db.AutoMigrate(&legacySubscriptionOrder{}); err != nil {
		t.Fatalf("create legacy table: %v", err)
	}
	if db.Migrator().HasColumn(&legacySubscriptionOrder{}, "payment_type") {
		t.Fatal("fixture already has payment_type, test cannot prove the upgrade")
	}
	if err := db.Create(&legacySubscriptionOrder{
		ShareID:         1,
		OutTradeNo:      "legacy-order-1",
		Provider:        OrderProviderEpay,
		Status:          OrderStatusPending,
		AmountCents:     500,
		DurationSeconds: 86400,
		Source:          OrderSourcePublic,
	}).Error; err != nil {
		t.Fatalf("insert legacy order: %v", err)
	}

	if err := db.AutoMigrate(&SubscriptionOrder{}); err != nil {
		t.Fatalf("upgrade table: %v", err)
	}
	if !db.Migrator().HasColumn(&SubscriptionOrder{}, "payment_type") {
		t.Fatal("payment_type column was not added by AutoMigrate")
	}

	var upgraded SubscriptionOrder
	if err := db.Where("out_trade_no = ?", "legacy-order-1").First(&upgraded).Error; err != nil {
		t.Fatalf("load upgraded order: %v", err)
	}
	if upgraded.PaymentType != "" {
		t.Fatalf("legacy row payment_type=%q, want empty", upgraded.PaymentType)
	}
}

// useOrderPaymentTypeTestDB 切到独立内存库，供订单写入用例使用。
func useOrderPaymentTypeTestDB(t *testing.T) {
	t.Helper()

	oldDB := database.DB
	oldDialect := database.Dialect
	oldInitialized := database.IsInitialized

	db := testutil.OpenMemoryDB(t, "order_payment_type")
	if err := db.AutoMigrate(&SubscriptionShare{}, &SubscriptionOrder{}); err != nil {
		t.Fatalf("auto migrate order tables: %v", err)
	}

	database.DB = db
	database.Dialect = database.DialectSQLite
	database.IsInitialized = false

	t.Cleanup(func() {
		database.DB = oldDB
		database.Dialect = oldDialect
		database.IsInitialized = oldInitialized
		testutil.CloseDB(t, db)
	})
}

func newOrderPaymentTypeShare(t *testing.T, token string) *SubscriptionShare {
	t.Helper()

	share := &SubscriptionShare{
		Token:           token,
		Name:            token,
		Enabled:         true,
		BillingMode:     BillingModePaid,
		PriceCents:      500,
		DurationSeconds: 24 * 60 * 60,
	}
	if err := database.DB.Create(share).Error; err != nil {
		t.Fatalf("create share %s: %v", token, err)
	}
	return share
}

func TestCreateSubscriptionOrderWithPaymentTypePersistsMethod(t *testing.T) {
	useOrderPaymentTypeTestDB(t)
	share := newOrderPaymentTypeShare(t, "order-method-persist")

	order, _, err := CreateSubscriptionOrderWithPaymentType(share, OrderSourcePublic, 0, " wxpay ")
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if order.PaymentType != "wxpay" {
		t.Fatalf("returned order payment_type=%q, want wxpay", order.PaymentType)
	}

	stored, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.PaymentType != "wxpay" {
		t.Fatalf("stored payment_type=%q, want wxpay", stored.PaymentType)
	}
}

func TestCreateSubscriptionOrderWithoutPaymentTypeKeepsColumnEmpty(t *testing.T) {
	useOrderPaymentTypeTestDB(t)
	share := newOrderPaymentTypeShare(t, "order-method-legacy")

	order, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	stored, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.PaymentType != "" {
		t.Fatalf("legacy create stored payment_type=%q, want empty", stored.PaymentType)
	}
}

func TestCreateSubscriptionOrderRejectsUnsafePaymentType(t *testing.T) {
	useOrderPaymentTypeTestDB(t)
	share := newOrderPaymentTypeShare(t, "order-method-invalid")

	for _, paymentType := range []string{"ali pay", "<script>", strings.Repeat("a", 33)} {
		t.Run(paymentType, func(t *testing.T) {
			if _, _, err := CreateSubscriptionOrderWithPaymentType(share, OrderSourcePublic, 0, paymentType); !errors.Is(err, ErrOrderPaymentTypeInvalid) {
				t.Fatalf("err=%v, want ErrOrderPaymentTypeInvalid", err)
			}
		})
	}

	var count int64
	if err := database.DB.Model(&SubscriptionOrder{}).Where("share_id = ?", share.ID).Count(&count).Error; err != nil {
		t.Fatalf("count orders: %v", err)
	}
	if count != 0 {
		t.Fatalf("invalid payment type left %d order(s)", count)
	}
}

func TestSetPaymentTypeIfEmpty(t *testing.T) {
	useOrderPaymentTypeTestDB(t)
	share := newOrderPaymentTypeShare(t, "order-method-backfill")
	order, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	if err := order.SetPaymentTypeIfEmpty("alipay"); err != nil {
		t.Fatalf("backfill payment type: %v", err)
	}
	reloaded, err := GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if reloaded.PaymentType != "alipay" {
		t.Fatalf("payment_type=%q, want alipay", reloaded.PaymentType)
	}

	if err := order.SetPaymentTypeIfEmpty("alipay"); err != nil {
		t.Fatalf("same value should be a no-op: %v", err)
	}
	if err := order.SetPaymentTypeIfEmpty("wxpay"); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("err=%v, want ErrOrderStateConflict when overwriting", err)
	}
	reloaded, err = GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if reloaded.PaymentType != "alipay" {
		t.Fatalf("payment_type changed to %q after conflict", reloaded.PaymentType)
	}

	if err := reloaded.Close(); err != nil {
		t.Fatalf("close order: %v", err)
	}
	if err := reloaded.SetPaymentTypeIfEmpty("wxpay"); !errors.Is(err, ErrOrderStateConflict) {
		t.Fatalf("err=%v, want ErrOrderStateConflict for closed order", err)
	}
}

func TestSetPaymentTypeIfEmptyValidatesFormat(t *testing.T) {
	useOrderPaymentTypeTestDB(t)
	share := newOrderPaymentTypeShare(t, "order-method-invalid-backfill")
	order, _, err := CreateSubscriptionOrder(share, OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	if err := order.SetPaymentTypeIfEmpty("bad type"); !errors.Is(err, ErrOrderPaymentTypeInvalid) {
		t.Fatalf("err=%v, want ErrOrderPaymentTypeInvalid", err)
	}
}
