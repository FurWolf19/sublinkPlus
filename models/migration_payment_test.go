package models

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"sublink/database"
	"sublink/internal/testutil"

	"github.com/glebarez/sqlite"
	gmysql "gorm.io/driver/mysql"
	gpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openSQLitePaymentMigrationDB(t *testing.T) *gorm.DB {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(testutil.UniqueMemoryDSN(t, "payment_migration")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite payment migration db: %v", err)
	}
	t.Cleanup(func() { testutil.CloseDB(t, db) })

	return db
}

// usePaymentMigrationDB 把全局数据库句柄切到测试库，并重置初始化标志，
// 让 RunMigrations 走完整启动路径。清理时恢复原值。
func usePaymentMigrationDB(t *testing.T, db *gorm.DB, dialect string) {
	t.Helper()

	oldDB := database.DB
	oldDialect := database.Dialect
	oldInitialized := database.IsInitialized

	database.DB = db
	database.Dialect = dialect
	database.IsInitialized = false

	t.Cleanup(func() {
		database.DB = oldDB
		database.Dialect = oldDialect
		database.IsInitialized = oldInitialized
	})
}

// openExternalPaymentMigrationDB 打开 MySQL/Postgres 测试库。
//
// DSN 未设置时默认跳过；设置 SUBLINK_TEST_REQUIRE_EXTERNAL_DB=1 后改为失败，
// 便于 CI 强制要求真实数据库覆盖。
func openExternalPaymentMigrationDB(t *testing.T, label, env string, dialector func(string) gorm.Dialector) (*gorm.DB, string) {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv(env))
	if dsn == "" {
		if os.Getenv("SUBLINK_TEST_REQUIRE_EXTERNAL_DB") == "1" {
			t.Fatalf("%s 未设置，%s 迁移测试无法验证", env, label)
		}
		t.Skipf("%s 未设置，跳过 %s 迁移验证", env, label)
	}

	db, err := gorm.Open(dialector(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open %s payment migration db: %v", label, err)
	}
	t.Cleanup(func() { testutil.CloseDB(t, db) })

	dialect := database.DialectMySQL
	if label == "postgres" {
		dialect = database.DialectPostgres
	}

	return db, dialect
}

func TestPaymentMigrationFreshDatabase(t *testing.T) {
	db := openSQLitePaymentMigrationDB(t)
	usePaymentMigrationDB(t, db, database.DialectSQLite)

	if err := RunMigrations(); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	if !db.Migrator().HasTable(&SubscriptionOrder{}) {
		t.Fatal("SubscriptionOrder 表未创建")
	}
	for _, column := range []string{"billing_mode", "price_cents", "duration_seconds", "paid_until"} {
		if !db.Migrator().HasColumn(&SubscriptionShare{}, column) {
			t.Fatalf("SubscriptionShare 缺少列 %s", column)
		}
	}
	for _, column := range []string{"share_id", "out_trade_no", "provider", "status", "amount_cents", "duration_seconds", "return_token_hash", "source", "operator"} {
		if !db.Migrator().HasColumn(&SubscriptionOrder{}, column) {
			t.Fatalf("SubscriptionOrder 缺少列 %s", column)
		}
	}

	var migrated int64
	if err := db.Model(&database.Migration{}).
		Where("id = ?", "0039_backfill_share_billing").
		Count(&migrated).Error; err != nil {
		t.Fatalf("查询迁移记录: %v", err)
	}
	if migrated != 1 {
		t.Fatalf("0039 迁移记录 %d 条，want 1", migrated)
	}

	// 新分享使用结构体零值创建时应落到数据库默认值。
	share := &SubscriptionShare{Token: "fresh-defaults", Name: "fresh"}
	if err := share.Add(); err != nil {
		t.Fatalf("add share: %v", err)
	}
	stored, err := GetSubscriptionShareByToken("fresh-defaults")
	if err != nil {
		t.Fatalf("load share: %v", err)
	}
	if stored.BillingMode != BillingModeFree || stored.PriceCents != 0 || stored.DurationSeconds != 0 || stored.PaidUntil != nil {
		t.Fatalf("新分享默认计费字段不对: %+v", stored)
	}
}

// insertLegacyShare 模拟 0038 状态下的分享行：计费字段为空/零。
func insertLegacyShare(t *testing.T, db *gorm.DB, token string, mode string, priceCents, durationSeconds int64, expireAt time.Time, enabled bool) *SubscriptionShare {
	t.Helper()

	if err := db.Exec(
		"INSERT INTO subscription_shares (token, expire_type, expire_at, enabled, billing_mode, price_cents, duration_seconds) VALUES (?, ?, ?, ?, ?, ?, ?)",
		token, ExpireTypeDateTime, expireAt.UTC(), enabled, mode, priceCents, durationSeconds,
	).Error; err != nil {
		t.Fatalf("insert legacy share %s: %v", token, err)
	}

	var share SubscriptionShare
	if err := db.Where("token = ?", token).First(&share).Error; err != nil {
		t.Fatalf("load legacy share %s: %v", token, err)
	}
	t.Cleanup(func() {
		if err := db.Where("token = ?", token).Delete(&SubscriptionShare{}).Error; err != nil {
			t.Errorf("cleanup share %s: %v", token, err)
		}
	})

	return &share
}

func assertShareBillingFree(t *testing.T, db *gorm.DB, token string) {
	t.Helper()

	var share SubscriptionShare
	if err := db.Where("token = ?", token).First(&share).Error; err != nil {
		t.Fatalf("reload share %s: %v", token, err)
	}
	if share.BillingMode != BillingModeFree {
		t.Fatalf("%s billing_mode=%q, want free", token, share.BillingMode)
	}
	if share.PriceCents != 0 || share.DurationSeconds != 0 {
		t.Fatalf("%s price=%d duration=%d, want 0/0", token, share.PriceCents, share.DurationSeconds)
	}
	if share.PaidUntil != nil {
		t.Fatalf("%s paid_until=%v, want nil", token, share.PaidUntil)
	}
}

func TestPaymentMigrationBackfillFrom0038(t *testing.T) {
	db := openSQLitePaymentMigrationDB(t)
	usePaymentMigrationDB(t, db, database.DialectSQLite)

	// 0038 状态：只有 AutoMigrate 后的表，没有 0039 记录。
	if err := db.AutoMigrate(&SubscriptionShare{}, &SubscriptionOrder{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}

	expireAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	legacy := insertLegacyShare(t, db, "legacy-free", "", 0, 0, expireAt, true)
	insertLegacyShare(t, db, "legacy-paid", BillingModePaid, 500, MinPaidDurationSeconds, expireAt, false)

	if err := database.RunCustomMigration("0039_backfill_share_billing", func() error {
		return backfillSubscriptionShareBilling(db)
	}); err != nil {
		t.Fatalf("run 0039: %v", err)
	}
	// 迁移记录存在后再次执行必须直接跳过，且数据不变。
	if err := database.RunCustomMigration("0039_backfill_share_billing", func() error {
		return backfillSubscriptionShareBilling(db)
	}); err != nil {
		t.Fatalf("run 0039 second time: %v", err)
	}
	if err := backfillSubscriptionShareBilling(db); err != nil {
		t.Fatalf("backfill directly: %v", err)
	}

	assertShareBillingFree(t, db, "legacy-free")

	var reloaded SubscriptionShare
	if err := db.Where("token = ?", "legacy-free").First(&reloaded).Error; err != nil {
		t.Fatalf("reload legacy share: %v", err)
	}
	if reloaded.Token != legacy.Token {
		t.Fatalf("token=%q, want %q", reloaded.Token, legacy.Token)
	}
	if reloaded.ExpireType != ExpireTypeDateTime || reloaded.ExpireAt == nil || !reloaded.ExpireAt.Equal(expireAt) {
		t.Fatalf("回填改动了过期设置: type=%d at=%v", reloaded.ExpireType, reloaded.ExpireAt)
	}
	if !reloaded.Enabled {
		t.Fatal("回填改动了启用状态")
	}

	// 已有计费配置的分享必须保留原值，避免重复执行时被归零。
	var preserved SubscriptionShare
	if err := db.Where("token = ?", "legacy-paid").First(&preserved).Error; err != nil {
		t.Fatalf("reload paid share: %v", err)
	}
	if preserved.BillingMode != BillingModePaid || preserved.PriceCents != 500 || preserved.DurationSeconds != MinPaidDurationSeconds {
		t.Fatalf("已有计费配置被覆盖: %+v", preserved)
	}
	if preserved.Enabled {
		t.Fatal("回填改动了付费分享的启用状态")
	}
	if preserved.ExpireAt == nil || !preserved.ExpireAt.Equal(expireAt) {
		t.Fatalf("回填改动了付费分享的过期时间: %v", preserved.ExpireAt)
	}

	var count int64
	if err := db.Model(&database.Migration{}).
		Where("id = ?", "0039_backfill_share_billing").
		Count(&count).Error; err != nil {
		t.Fatalf("count migration: %v", err)
	}
	if count != 1 {
		t.Fatalf("0039 记录 %d 条，want 1", count)
	}
}

func TestPaymentSchemaMySQL(t *testing.T) {
	db, dialect := openExternalPaymentMigrationDB(t, "mysql", "SUBLINK_TEST_MYSQL_DSN", func(dsn string) gorm.Dialector {
		return gmysql.Open(dsn)
	})
	usePaymentMigrationDB(t, db, dialect)
	runExternalPaymentSchemaChecks(t, db, "mysql")
}

func TestPaymentSchemaPostgres(t *testing.T) {
	db, dialect := openExternalPaymentMigrationDB(t, "postgres", "SUBLINK_TEST_POSTGRES_DSN", func(dsn string) gorm.Dialector {
		return gpostgres.Open(dsn)
	})
	usePaymentMigrationDB(t, db, dialect)
	runExternalPaymentSchemaChecks(t, db, "postgres")
}

// runExternalPaymentSchemaChecks 在外部数据库上验证迁移后的 schema、默认值、
// 回填语义与订单号唯一约束。数据用随机 token 隔离并在结束时清理。
func runExternalPaymentSchemaChecks(t *testing.T, db *gorm.DB, label string) {
	t.Helper()

	if err := db.AutoMigrate(&SubscriptionShare{}, &SubscriptionOrder{}); err != nil {
		t.Fatalf("%s auto migrate: %v", label, err)
	}
	if !db.Migrator().HasColumn(&SubscriptionShare{}, "billing_mode") {
		t.Fatalf("%s missing billing_mode column", label)
	}
	if !db.Migrator().HasColumn(&SubscriptionOrder{}, "out_trade_no") {
		t.Fatalf("%s missing out_trade_no column", label)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	token := "migration-" + label + "-" + suffix
	expireAt := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	insertLegacyShare(t, db, token, "", 0, 0, expireAt, true)
	if err := backfillSubscriptionShareBilling(db); err != nil {
		t.Fatalf("%s backfill: %v", label, err)
	}
	assertShareBillingFree(t, db, token)

	var stored SubscriptionShare
	if err := db.Where("token = ?", token).First(&stored).Error; err != nil {
		t.Fatalf("%s reload share: %v", label, err)
	}
	if stored.ExpireAt == nil || !stored.ExpireAt.Equal(expireAt) || !stored.Enabled {
		t.Fatalf("%s backfill changed token/expire/enabled: %+v", label, stored)
	}

	outTradeNo := "SL" + suffix
	order := &SubscriptionOrder{
		ShareID:         stored.ID,
		OutTradeNo:      outTradeNo,
		Provider:        OrderProviderEpay,
		Status:          OrderStatusPending,
		AmountCents:     100,
		DurationSeconds: MinPaidDurationSeconds,
		Source:          OrderSourcePublic,
	}
	if err := db.Create(order).Error; err != nil {
		t.Fatalf("%s create order: %v", label, err)
	}
	t.Cleanup(func() {
		if err := db.Where("id = ?", order.ID).Delete(&SubscriptionOrder{}).Error; err != nil {
			t.Errorf("%s cleanup order: %v", label, err)
		}
	})

	duplicate := &SubscriptionOrder{
		ShareID:         stored.ID,
		OutTradeNo:      outTradeNo,
		Provider:        OrderProviderEpay,
		Status:          OrderStatusPending,
		AmountCents:     100,
		DurationSeconds: MinPaidDurationSeconds,
		Source:          OrderSourcePublic,
	}
	if err := db.Create(duplicate).Error; err == nil {
		t.Fatalf("%s duplicate out_trade_no was accepted", label)
	}
}
