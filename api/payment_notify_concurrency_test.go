package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"sublink/database"
	"sublink/internal/testutil"
	"sublink/models"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// setupNotifyConcurrencyDB 打开一个文件型 SQLite 测试库，并使用与生产一致的
// busy_timeout / WAL 设置。内存 shared-cache 库在并发写时行为不同，无法复现
// 连接级锁冲突。
func setupNotifyConcurrencyDB(t *testing.T) {
	t.Helper()

	oldDB := database.DB
	oldDialect := database.Dialect
	oldInitialized := database.IsInitialized

	params := url.Values{}
	for _, pragma := range []string{
		"busy_timeout(5000)",
		"journal_mode(WAL)",
		"synchronous(NORMAL)",
		"cache_size(-64000)",
	} {
		params.Add("_pragma", pragma)
	}
	dsn := "file:" + filepath.Join(t.TempDir(), "notify-concurrency.db") + "?" + params.Encode()

	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite file db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxIdleConns(8)
	sqlDB.SetMaxOpenConns(8)
	sqlDB.SetConnMaxLifetime(0)

	if err := db.AutoMigrate(
		&models.SubscriptionShare{},
		&models.SubscriptionOrder{},
		&models.SystemSetting{},
	); err != nil {
		t.Fatalf("auto migrate notify tables: %v", err)
	}

	database.DB = db
	database.Dialect = database.DialectSQLite
	database.IsInitialized = true

	if err := models.InitSubscriptionShareCache(); err != nil {
		t.Fatalf("init subscription share cache: %v", err)
	}
	if err := models.InitSettingCache(); err != nil {
		t.Fatalf("init setting cache: %v", err)
	}

	t.Cleanup(func() {
		database.DB = oldDB
		database.Dialect = oldDialect
		database.IsInitialized = oldInitialized
		testutil.CloseDB(t, db)
	})
}

func TestNotifyConcurrentSQLiteNotificationsCommitOnce(t *testing.T) {
	setupNotifyConcurrencyDB(t)
	usePaymentTestEncryptionKey(t)
	_, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	const (
		notifications = 8
		duration      = 30 * 24 * time.Hour
	)
	share := &models.SubscriptionShare{
		Token:           "notify-concurrent",
		Name:            "notify concurrent",
		ExpireType:      models.ExpireTypeNever,
		Enabled:         true,
		BillingMode:     models.BillingModePaid,
		PriceCents:      1990,
		DurationSeconds: int64(duration / time.Second),
	}
	if err := share.Add(); err != nil {
		t.Fatalf("create share: %v", err)
	}
	order, _, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	tradeNos := make(map[string]bool, notifications)
	values := make([]url.Values, notifications)
	for i := range values {
		tradeNo := fmt.Sprintf("trade-concurrent-%d", i)
		tradeNos[tradeNo] = true
		values[i] = signedNotifyValues(t, platform.PrivateKey, order, "19.90", "TRADE_SUCCESS", tradeNo, time.Now().Unix())
	}

	startedAt := time.Now()
	gin.SetMode(gin.TestMode)
	recorders := make([]*httptest.ResponseRecorder, notifications)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range values {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start

			recorder := httptest.NewRecorder()
			ginContext, _ := gin.CreateTestContext(recorder)
			ginContext.Request = httptest.NewRequestWithContext(
				t.Context(), http.MethodGet,
				"/api/v1/public/payments/epay/notify?"+values[i].Encode(), nil)
			EpayNotify(ginContext)
			recorders[i] = recorder
		}(i)
	}
	close(start)
	wg.Wait()

	for i, recorder := range recorders {
		if recorder == nil {
			t.Fatalf("notification %d returned no response", i)
		}
		assertNotifySuccess(t, recorder)
	}

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPaid {
		t.Fatalf("order status=%q, want paid", stored.Status)
	}
	if stored.PaidAt == nil {
		t.Fatal("paid_at not set")
	}
	if !tradeNos[stored.TradeNo] {
		t.Fatalf("order trade_no=%q, want one of the notifications", stored.TradeNo)
	}

	reloaded, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloaded.PaidUntil == nil {
		t.Fatal("paid_until not set")
	}
	// 只有一个事务能提交延期：paid_until 必须等于 paid_at + 单次时长，
	// 而不是被并发通知叠加成多倍。
	if diff := reloaded.PaidUntil.Sub(*stored.PaidAt); diff < duration-time.Second || diff > duration+time.Second {
		t.Fatalf("paid_until - paid_at=%v, want about %v", diff, duration)
	}
	if stored.ExpiresAt == nil || !stored.ExpiresAt.Equal(*reloaded.PaidUntil) {
		t.Fatalf("order expires_at=%v, share paid_until=%v", stored.ExpiresAt, reloaded.PaidUntil)
	}
	if doubled := startedAt.Add(2 * duration); !reloaded.PaidUntil.Before(doubled) {
		t.Fatalf("paid_until=%v extended more than once (start=%v)", reloaded.PaidUntil, startedAt)
	}
}
