package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"sublink/models"

	"github.com/gin-gonic/gin"
)

func setupShareAdminTestDB(t *testing.T) *models.Subcription {
	t.Helper()

	setupClientsAPITestDB(t)
	sub := &models.Subcription{Name: "share-admin"}
	if err := sub.Add(); err != nil {
		t.Fatalf("add subscription: %v", err)
	}
	return sub
}

func decodeShareData(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()

	response := decodeAPIResponse(t, recorder)
	if response.Code != http.StatusOK {
		t.Fatalf("api code=%d msg=%q body=%s", response.Code, response.Msg, recorder.Body.String())
	}

	var data map[string]any
	if err := json.Unmarshal(response.Data, &data); err != nil {
		t.Fatalf("unmarshal share data: %v", err)
	}
	return data
}

func addShareForAdminTest(t *testing.T, sub *models.Subcription, payload gin.H) (int, map[string]any) {
	t.Helper()

	if _, ok := payload["subscription_id"]; !ok {
		payload["subscription_id"] = sub.ID
	}
	recorder := callShareJSON(t, ShareAdd, "/api/v1/shares/add", payload)
	data := decodeShareData(t, recorder)

	idValue, ok := data["id"].(float64)
	if !ok || idValue <= 0 {
		t.Fatalf("响应缺少有效 id: %v", data)
	}
	return int(idValue), data
}

func reloadAdminShare(t *testing.T, id int) *models.SubscriptionShare {
	t.Helper()

	share := &models.SubscriptionShare{ID: id}
	if err := share.Find(); err != nil {
		t.Fatalf("reload share %d: %v", id, err)
	}
	return share
}

func TestShareAdminAddDefaultsToFree(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	id, data := addShareForAdminTest(t, sub, gin.H{"name": "default-free", "token": "admin-free-token"})

	if data["billing_mode"] != models.BillingModeFree {
		t.Fatalf("billing_mode=%v, want free", data["billing_mode"])
	}
	if data["price_cents"] != float64(0) || data["duration_seconds"] != float64(0) {
		t.Fatalf("默认价格/时长不是 0: %v", data)
	}
	if paidUntil, ok := data["paid_until"]; !ok || paidUntil != nil {
		t.Fatalf("paid_until 字段缺失或非 null: %v", data)
	}

	stored := reloadAdminShare(t, id)
	if stored.BillingMode != models.BillingModeFree || stored.PriceCents != 0 || stored.DurationSeconds != 0 || stored.PaidUntil != nil {
		t.Fatalf("落库计费字段不对: %+v", stored)
	}
	if stored.Token != "admin-free-token" {
		t.Fatalf("token=%q", stored.Token)
	}
}

func TestShareAdminAddPaid(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	id, data := addShareForAdminTest(t, sub, gin.H{
		"name":             "paid-share",
		"billing_mode":     models.BillingModePaid,
		"price_cents":      990,
		"duration_seconds": 30 * 24 * 60 * 60,
	})

	if data["billing_mode"] != models.BillingModePaid {
		t.Fatalf("billing_mode=%v", data["billing_mode"])
	}
	if data["price_cents"] != float64(990) || data["duration_seconds"] != float64(30*24*60*60) {
		t.Fatalf("价格/时长不对: %v", data)
	}

	stored := reloadAdminShare(t, id)
	if stored.BillingMode != models.BillingModePaid || stored.PriceCents != 990 || stored.DurationSeconds != 30*24*60*60 {
		t.Fatalf("落库计费字段不对: %+v", stored)
	}
}

func TestShareAdminAddRejectsInvalidBilling(t *testing.T) {
	sub := setupShareAdminTestDB(t)

	cases := []struct {
		name    string
		payload gin.H
	}{
		{name: "未知模式", payload: gin.H{"billing_mode": "trial"}},
		{name: "paid 价格为零", payload: gin.H{"billing_mode": models.BillingModePaid, "price_cents": 0, "duration_seconds": 86400}},
		{name: "paid 时长不足一天", payload: gin.H{"billing_mode": models.BillingModePaid, "price_cents": 100, "duration_seconds": 86399}},
		{name: "paid 时长非整数天", payload: gin.H{"billing_mode": models.BillingModePaid, "price_cents": 100, "duration_seconds": 90000}},
		{name: "负价格", payload: gin.H{"billing_mode": models.BillingModeFree, "price_cents": -1}},
		{name: "负时长", payload: gin.H{"billing_mode": models.BillingModeFree, "duration_seconds": -1}},
		{name: "价格超上限", payload: gin.H{"billing_mode": models.BillingModePaid, "price_cents": models.MaxSharePriceCents + 1, "duration_seconds": 86400}},
		{name: "时长超上限", payload: gin.H{"billing_mode": models.BillingModePaid, "price_cents": 100, "duration_seconds": models.MaxShareDurationSeconds + 1}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			testCase.payload["name"] = "invalid-" + testCase.name
			// 带上真实订阅，避免请求先因订阅不存在返回 400，掩盖计费校验。
			testCase.payload["subscription_id"] = sub.ID
			recorder := callShareJSON(t, ShareAdd, "/api/v1/shares/add", testCase.payload)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
			}
		})
	}

	if shares := models.GetSharesBySubscriptionID(sub.ID); len(shares) != 0 {
		t.Fatalf("非法请求创建了分享: %d 条", len(shares))
	}
}

func TestShareAdminUpdateBillingKeepsToken(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	id, data := addShareForAdminTest(t, sub, gin.H{"name": "update-billing", "token": "keep-this-token"})
	originalToken := data["token"]

	recorder := callShareJSON(t, ShareUpdate, "/api/v1/shares/update", gin.H{
		"id":               id,
		"billing_mode":     models.BillingModePaid,
		"price_cents":      500,
		"duration_seconds": 7 * 24 * 60 * 60,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	stored := reloadAdminShare(t, id)
	if stored.BillingMode != models.BillingModePaid || stored.PriceCents != 500 || stored.DurationSeconds != 7*24*60*60 {
		t.Fatalf("更新后计费字段不对: %+v", stored)
	}
	if stored.Token != originalToken {
		t.Fatalf("token 被改动: %q → %q", originalToken, stored.Token)
	}

	// 只改价格时也必须满足 paid 的最低价。
	recorder = callShareJSON(t, ShareUpdate, "/api/v1/shares/update", gin.H{"id": id, "price_cents": 0})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("price=0 status=%d, want 400", recorder.Code)
	}
	if stored = reloadAdminShare(t, id); stored.PriceCents != 500 {
		t.Fatalf("非法更新写入了数据: price=%d", stored.PriceCents)
	}

	// 切回 free 不要求价格/时长，token 仍不变。
	recorder = callShareJSON(t, ShareUpdate, "/api/v1/shares/update", gin.H{"id": id, "billing_mode": models.BillingModeFree})
	if recorder.Code != http.StatusOK {
		t.Fatalf("switch to free status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	stored = reloadAdminShare(t, id)
	if stored.BillingMode != models.BillingModeFree {
		t.Fatalf("billing_mode=%q, want free", stored.BillingMode)
	}
	if stored.Token != originalToken {
		t.Fatalf("切换 free 改动了 token: %q", stored.Token)
	}
}

func TestShareAdminBatchUpdateBilling(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	firstID, firstData := addShareForAdminTest(t, sub, gin.H{"name": "batch-1", "token": "batch-token-1"})
	secondID, secondData := addShareForAdminTest(t, sub, gin.H{"name": "batch-2", "token": "batch-token-2"})

	recorder := callShareJSON(t, ShareBatchUpdate, "/api/v1/shares/batch-update", gin.H{
		"ids":              []int{firstID, secondID},
		"billing_mode":     models.BillingModePaid,
		"price_cents":      300,
		"duration_seconds": 2 * 24 * 60 * 60,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	for _, id := range []int{firstID, secondID} {
		stored := reloadAdminShare(t, id)
		if stored.BillingMode != models.BillingModePaid || stored.PriceCents != 300 || stored.DurationSeconds != 2*24*60*60 {
			t.Fatalf("批量更新后 id=%d 字段不对: %+v", id, stored)
		}
	}
	if reloadAdminShare(t, firstID).Token != firstData["token"] || reloadAdminShare(t, secondID).Token != secondData["token"] {
		t.Fatal("批量更新改动了 token")
	}

	// 一条非法配置应拒绝整批，且不写入任何分享。
	recorder = callShareJSON(t, ShareBatchUpdate, "/api/v1/shares/batch-update", gin.H{
		"ids":         []int{firstID, secondID},
		"price_cents": 0,
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("price=0 status=%d, want 400", recorder.Code)
	}
	for _, id := range []int{firstID, secondID} {
		if stored := reloadAdminShare(t, id); stored.PriceCents != 300 {
			t.Fatalf("非法批量更新写入了 id=%d price=%d", id, stored.PriceCents)
		}
	}
}

func TestShareAdminListSerializesBillingFields(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	id, _ := addShareForAdminTest(t, sub, gin.H{
		"name":             "list-paid",
		"billing_mode":     models.BillingModePaid,
		"price_cents":      1200,
		"duration_seconds": 31 * 24 * 60 * 60,
	})

	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("/?subId=%d", sub.ID), nil)
	ShareGet(ginContext)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	response := decodeAPIResponse(t, recorder)
	var shares []map[string]any
	if err := json.Unmarshal(response.Data, &shares); err != nil {
		t.Fatalf("unmarshal share list: %v", err)
	}
	if len(shares) != 1 {
		t.Fatalf("分享数量=%d, want 1", len(shares))
	}

	item := shares[0]
	itemID, ok := item["id"].(float64)
	if !ok || int(itemID) != id {
		t.Fatalf("分享 id=%v, want %d", item["id"], id)
	}
	if item["billing_mode"] != models.BillingModePaid {
		t.Fatalf("billing_mode=%v", item["billing_mode"])
	}
	if item["price_cents"] != float64(1200) || item["duration_seconds"] != float64(31*24*60*60) {
		t.Fatalf("价格/时长字段不对: %v", item)
	}
	if paidUntil, ok := item["paid_until"]; !ok || paidUntil != nil {
		t.Fatalf("paid_until 字段缺失或非 null: %v", item)
	}
}

func TestShareAdminRefreshTokenKeepsBilling(t *testing.T) {
	sub := setupShareAdminTestDB(t)
	id, data := addShareForAdminTest(t, sub, gin.H{
		"name":             "refresh-billing",
		"billing_mode":     models.BillingModePaid,
		"price_cents":      800,
		"duration_seconds": 3 * 24 * 60 * 60,
	})
	originalToken := data["token"]

	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, fmt.Sprintf("/?id=%d", id), nil)
	ShareRefreshToken(ginContext)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	response := decodeAPIResponse(t, recorder)
	var tokenData map[string]any
	if err := json.Unmarshal(response.Data, &tokenData); err != nil {
		t.Fatalf("unmarshal refresh data: %v", err)
	}
	if tokenData["token"] == originalToken {
		t.Fatal("刷新后 token 未变化")
	}

	stored := reloadAdminShare(t, id)
	if stored.Token != tokenData["token"] {
		t.Fatalf("响应 token 与落库不一致: %v vs %q", tokenData["token"], stored.Token)
	}
	if stored.BillingMode != models.BillingModePaid || stored.PriceCents != 800 || stored.DurationSeconds != 3*24*60*60 {
		t.Fatalf("刷新 token 改动了计费字段: %+v", stored)
	}
}
