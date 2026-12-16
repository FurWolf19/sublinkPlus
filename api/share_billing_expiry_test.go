package api

import (
	"net/http"
	"testing"
	"time"

	"sublink/models"

	"github.com/gin-gonic/gin"
)

// 付费分享只以 paid_until 判定有效期；过期策略只服务于免费分享。
// 这组用例固定后端强制规则，避免前端隐藏字段后旧数据或直接调用 API 留下两套有效期。

func TestShareAddPaidClearsExpiryPolicy(t *testing.T) {
	sub := setupShareAdminTestDB(t)

	id, data := addShareForAdminTest(t, sub, gin.H{
		"name":             "paid-with-days",
		"billing_mode":     models.BillingModePaid,
		"price_cents":      990,
		"duration_seconds": 30 * 24 * 60 * 60,
		"expire_type":      models.ExpireTypeDays,
		"expire_days":      30,
	})
	if data["billing_mode"] != models.BillingModePaid {
		t.Fatalf("billing_mode=%v", data["billing_mode"])
	}

	stored := reloadAdminShare(t, id)
	if stored.ExpireType != models.ExpireTypeNever {
		t.Fatalf("付费分享 expire_type=%d, want Never", stored.ExpireType)
	}
	if stored.ExpireDays != 0 || stored.ExpireAt != nil {
		t.Fatalf("付费分享仍保留过期策略: days=%d at=%v", stored.ExpireDays, stored.ExpireAt)
	}

	expireAt := time.Now().Add(48 * time.Hour).Format(time.RFC3339)
	idAt, _ := addShareForAdminTest(t, sub, gin.H{
		"name":             "paid-with-datetime",
		"billing_mode":     models.BillingModePaid,
		"price_cents":      990,
		"duration_seconds": 86400,
		"expire_type":      models.ExpireTypeDateTime,
		"expire_at":        expireAt,
	})
	stored = reloadAdminShare(t, idAt)
	if stored.ExpireType != models.ExpireTypeNever || stored.ExpireAt != nil {
		t.Fatalf("付费分享保留了指定时间过期: type=%d at=%v", stored.ExpireType, stored.ExpireAt)
	}
}

func TestShareUpdateFreeToPaidClearsExpiryFields(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	id, _ := addShareForAdminTest(t, sub, gin.H{
		"name":        "free-to-paid",
		"expire_type": models.ExpireTypeDays,
		"expire_days": 10,
	})
	if stored := reloadAdminShare(t, id); stored.ExpireType != models.ExpireTypeDays || stored.ExpireDays != 10 {
		t.Fatalf("前置条件不成立: type=%d days=%d", stored.ExpireType, stored.ExpireDays)
	}

	expireAt := time.Now().Add(72 * time.Hour).Format(time.RFC3339)
	recorder := callShareJSON(t, ShareUpdate, "/api/v1/shares/update", gin.H{
		"id":               id,
		"billing_mode":     models.BillingModePaid,
		"price_cents":      800,
		"duration_seconds": 7 * 24 * 60 * 60,
		"expire_type":      models.ExpireTypeDateTime,
		"expire_at":        expireAt,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	stored := reloadAdminShare(t, id)
	if stored.BillingMode != models.BillingModePaid || stored.PriceCents != 800 {
		t.Fatalf("切换 paid 后计费不对: %+v", stored)
	}
	if stored.ExpireType != models.ExpireTypeNever || stored.ExpireDays != 0 || stored.ExpireAt != nil {
		t.Fatalf("切换 paid 后仍保留过期策略: type=%d days=%d at=%v", stored.ExpireType, stored.ExpireDays, stored.ExpireAt)
	}
}

func TestShareUpdatePaidPriceChangeKeepsExpiryDisabled(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	id, _ := addShareForAdminTest(t, sub, gin.H{
		"name":             "paid-price-change",
		"billing_mode":     models.BillingModePaid,
		"price_cents":      500,
		"duration_seconds": 86400,
	})

	recorder := callShareJSON(t, ShareUpdate, "/api/v1/shares/update", gin.H{
		"id":          id,
		"price_cents": 600,
		"expire_type": models.ExpireTypeDays,
		"expire_days": 3,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	stored := reloadAdminShare(t, id)
	if stored.PriceCents != 600 {
		t.Fatalf("price_cents=%d", stored.PriceCents)
	}
	if stored.ExpireType != models.ExpireTypeNever || stored.ExpireDays != 0 || stored.ExpireAt != nil {
		t.Fatalf("付费分享改价后又写入过期策略: type=%d days=%d at=%v", stored.ExpireType, stored.ExpireDays, stored.ExpireAt)
	}
}

func TestShareUpdatePaidToFreeAllowsExpiryPolicy(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	id, data := addShareForAdminTest(t, sub, gin.H{
		"name":             "paid-to-free",
		"billing_mode":     models.BillingModePaid,
		"price_cents":      300,
		"duration_seconds": 86400,
	})

	recorder := callShareJSON(t, ShareUpdate, "/api/v1/shares/update", gin.H{
		"id":           id,
		"billing_mode": models.BillingModeFree,
		"expire_type":  models.ExpireTypeDays,
		"expire_days":  5,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	stored := reloadAdminShare(t, id)
	if stored.BillingMode != models.BillingModeFree {
		t.Fatalf("billing_mode=%q", stored.BillingMode)
	}
	if stored.PriceCents != 0 || stored.DurationSeconds != 0 {
		t.Fatalf("切回 free 残留价格/时长: %d/%d", stored.PriceCents, stored.DurationSeconds)
	}
	if stored.ExpireType != models.ExpireTypeDays || stored.ExpireDays != 5 {
		t.Fatalf("免费分享过期策略 = type %d / %d 天, want 1/5", stored.ExpireType, stored.ExpireDays)
	}
	if stored.Token != data["token"] {
		t.Fatal("切换模式换掉了 token")
	}
}
