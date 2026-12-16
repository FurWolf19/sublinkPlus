package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"sublink/database"
	"sublink/models"

	"github.com/gin-gonic/gin"
)

// 订阅创建时直接设置支付信息，写入自动生成的默认分享。
// 这一组用例固定 form 字段名、默认分享的落库结果和列表接口的预填字段，
// 保证前端表单、SubAdd/SubUpdate 与默认分享之间不会各写一套字段。

type defaultShareBillingPayload struct {
	BillingMode     string     `json:"billing_mode"`
	PriceCents      int64      `json:"price_cents"`
	DurationSeconds int64      `json:"duration_seconds"`
	ExpireType      int        `json:"expire_type"`
	ExpireDays      int        `json:"expire_days"`
	ExpireAt        *time.Time `json:"expire_at"`
	PaidUntil       *time.Time `json:"paid_until"`
}

func postSubscriptionForm(t *testing.T, handler gin.HandlerFunc, path string, values url.Values) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(values.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = request
	handler(ginContext)
	return recorder
}

// apiRejected 接受两种既有返回习惯：直接写 HTTP 400，或 HTTP 200 + body.code=400。
// 服务器错误（code>=500）不算校验失败。
func apiRejected(t *testing.T, recorder *httptest.ResponseRecorder) bool {
	t.Helper()

	if recorder.Code == http.StatusBadRequest {
		return true
	}
	var response struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode rejection body: %v body=%s", err, recorder.Body.String())
	}
	return response.Code == http.StatusBadRequest
}

func requireSubscriptionFormOK(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()

	var response struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode subscription response: %v body=%s", err, recorder.Body.String())
	}
	if response.Code != http.StatusOK {
		t.Fatalf("subscription form failed: code=%d msg=%q body=%s", response.Code, response.Msg, recorder.Body.String())
	}
}

func subscriptionCount(t *testing.T) int64 {
	t.Helper()

	var count int64
	if err := database.DB.Model(&models.Subcription{}).Count(&count).Error; err != nil {
		t.Fatalf("count subscriptions: %v", err)
	}
	return count
}

func subscriptionByName(t *testing.T, name string) *models.Subcription {
	t.Helper()

	var sub models.Subcription
	if err := database.DB.Where("name = ?", name).First(&sub).Error; err != nil {
		t.Fatalf("load subscription %q: %v", name, err)
	}
	return &sub
}

func defaultShareOf(t *testing.T, subscriptionID int) *models.SubscriptionShare {
	t.Helper()

	shares := models.GetSharesBySubscriptionID(subscriptionID, "")
	if len(shares) != 1 {
		t.Fatalf("subscription %d has %d shares, want exactly 1 default share: %+v", subscriptionID, len(shares), shares)
	}
	if !shares[0].IsLegacy {
		t.Fatalf("默认分享未标记 IsLegacy: %+v", shares[0])
	}
	return &shares[0]
}

func fetchSubscriptionListEntry(t *testing.T, name string) map[string]json.RawMessage {
	t.Helper()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/subcription", nil)
	SubGet(ginContext)

	var response struct {
		Code int               `json:"code"`
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode subscription list: %v body=%s", err, recorder.Body.String())
	}
	if response.Code != http.StatusOK {
		t.Fatalf("list code=%d body=%s", response.Code, recorder.Body.String())
	}

	for _, raw := range response.Data {
		var entry map[string]json.RawMessage
		if err := json.Unmarshal(raw, &entry); err != nil {
			t.Fatalf("decode subscription entry: %v raw=%s", err, raw)
		}
		var entryName string
		if err := json.Unmarshal(entry["Name"], &entryName); err != nil {
			continue
		}
		if entryName == name {
			return entry
		}
	}
	t.Fatalf("subscription list has no entry named %q: %s", name, recorder.Body.String())
	return nil
}

func TestSubAddPaidAppliesBillingToDefaultShare(t *testing.T) {
	setupClientsAPITestDB(t)

	recorder := postSubscriptionForm(t, SubAdd, "/api/v1/subcription/add", url.Values{
		"name":                  {"billing-paid"},
		"groups":                {"billing-paid-group"},
		"BillingMode":           {models.BillingModePaid},
		"PriceCents":            {"990"},
		"DurationSeconds":       {"2592000"},
		"ExpireType":            {"1"},
		"ExpireDays":            {"30"},
		"RefreshUsageOnRequest": {"true"},
	})
	requireSubscriptionFormOK(t, recorder)

	sub := subscriptionByName(t, "billing-paid")
	share := defaultShareOf(t, sub.ID)
	if share.BillingMode != models.BillingModePaid {
		t.Fatalf("默认分享 billing_mode=%q, want paid", share.BillingMode)
	}
	if share.PriceCents != 990 || share.DurationSeconds != 2592000 {
		t.Fatalf("默认分享价格/时长 = %d/%d, want 990/2592000", share.PriceCents, share.DurationSeconds)
	}
	if share.PaidUntil != nil {
		t.Fatalf("新建默认分享不应带 paid_until: %v", share.PaidUntil)
	}
	// 付费分享只以 paid_until 为准，过期策略必须被清空。
	if share.ExpireType != models.ExpireTypeNever || share.ExpireDays != 0 || share.ExpireAt != nil {
		t.Fatalf("付费默认分享仍保留过期策略: type=%d days=%d at=%v", share.ExpireType, share.ExpireDays, share.ExpireAt)
	}
}

func TestSubAddRejectsInvalidBillingWithoutCreatingSubscription(t *testing.T) {
	setupClientsAPITestDB(t)

	cases := []struct {
		name   string
		values url.Values
	}{
		{
			name: "未知计费模式",
			values: url.Values{
				"BillingMode": {"trial"}, "PriceCents": {"100"}, "DurationSeconds": {"86400"},
			},
		},
		{
			name: "付费价格为零",
			values: url.Values{
				"BillingMode": {models.BillingModePaid}, "PriceCents": {"0"}, "DurationSeconds": {"86400"},
			},
		},
		{
			name: "付费时长不足一天",
			values: url.Values{
				"BillingMode": {models.BillingModePaid}, "PriceCents": {"100"}, "DurationSeconds": {"86399"},
			},
		},
		{
			name: "负价格",
			values: url.Values{
				"BillingMode": {models.BillingModeFree}, "PriceCents": {"-1"},
			},
		},
		{
			name: "价格超上限",
			values: url.Values{
				"BillingMode": {models.BillingModePaid}, "PriceCents": {strconv.FormatInt(models.MaxSharePriceCents+1, 10)}, "DurationSeconds": {"86400"},
			},
		},
		{
			name: "时长超上限",
			values: url.Values{
				"BillingMode": {models.BillingModePaid}, "PriceCents": {"100"}, "DurationSeconds": {strconv.FormatInt(models.MaxShareDurationSeconds+1, 10)},
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			before := subscriptionCount(t)
			values := url.Values{
				"name":   {testCase.name},
				"groups": {"billing-invalid-group"},
			}
			for key, value := range testCase.values {
				values.Set(key, value[0])
			}
			recorder := postSubscriptionForm(t, SubAdd, "/api/v1/subcription/add", values)
			if !apiRejected(t, recorder) {
				t.Fatalf("非法计费没有被拒绝: status=%d body=%s", recorder.Code, recorder.Body.String())
			}
			if after := subscriptionCount(t); after != before {
				t.Fatalf("非法计费仍创建了订阅: %d -> %d", before, after)
			}
			var stored int64
			if err := database.DB.Model(&models.Subcription{}).Where("name = ?", testCase.name).Count(&stored).Error; err != nil {
				t.Fatalf("count rejected subscription: %v", err)
			}
			if stored != 0 {
				t.Fatalf("非法计费写入了订阅 %q", testCase.name)
			}
		})
	}
}

func TestSubAddFreeKeepsExpiryPolicy(t *testing.T) {
	setupClientsAPITestDB(t)

	recorder := postSubscriptionForm(t, SubAdd, "/api/v1/subcription/add", url.Values{
		"name":        {"billing-free-expiry"},
		"groups":      {"billing-free-group"},
		"BillingMode": {models.BillingModeFree},
		"ExpireType":  {"1"},
		"ExpireDays":  {"7"},
	})
	requireSubscriptionFormOK(t, recorder)

	share := defaultShareOf(t, subscriptionByName(t, "billing-free-expiry").ID)
	if share.BillingMode != models.BillingModeFree {
		t.Fatalf("billing_mode=%q, want free", share.BillingMode)
	}
	if share.PriceCents != 0 || share.DurationSeconds != 0 {
		t.Fatalf("免费分享不该带价格/时长: %d/%d", share.PriceCents, share.DurationSeconds)
	}
	if share.ExpireType != models.ExpireTypeDays || share.ExpireDays != 7 {
		t.Fatalf("免费分享过期策略 = type %d / %d 天, want 1/7", share.ExpireType, share.ExpireDays)
	}
}

func TestSubUpdateAppliesBillingToDefaultShare(t *testing.T) {
	setupClientsAPITestDB(t)

	base := url.Values{
		"name":   {"billing-update"},
		"groups": {"billing-update-group"},
	}
	requireSubscriptionFormOK(t, postSubscriptionForm(t, SubAdd, "/api/v1/subcription/add", base))
	sub := subscriptionByName(t, "billing-update")
	originalToken := defaultShareOf(t, sub.ID).Token

	update := url.Values{
		"name":            {"billing-update"},
		"oldname":         {"billing-update"},
		"groups":          {"billing-update-group"},
		"BillingMode":     {models.BillingModePaid},
		"PriceCents":      {"1500"},
		"DurationSeconds": {"86400"},
		"ExpireType":      {"1"},
		"ExpireDays":      {"14"},
	}
	requireSubscriptionFormOK(t, postSubscriptionForm(t, SubUpdate, "/api/v1/subcription/update", update))

	share := defaultShareOf(t, sub.ID)
	if share.BillingMode != models.BillingModePaid || share.PriceCents != 1500 || share.DurationSeconds != 86400 {
		t.Fatalf("更新后默认分享计费 = %q %d %d", share.BillingMode, share.PriceCents, share.DurationSeconds)
	}
	if share.ExpireType != models.ExpireTypeNever || share.ExpireDays != 0 {
		t.Fatalf("付费开关仍保留过期策略: type=%d days=%d", share.ExpireType, share.ExpireDays)
	}
	if share.Token != originalToken {
		t.Fatalf("修改计费换掉了默认分享 token: %q -> %q", originalToken, share.Token)
	}

	// 切回 free 必须同时把价格与时长清零，否则旧价格会残留。
	update.Set("BillingMode", models.BillingModeFree)
	update.Del("PriceCents")
	update.Del("DurationSeconds")
	requireSubscriptionFormOK(t, postSubscriptionForm(t, SubUpdate, "/api/v1/subcription/update", update))

	share = defaultShareOf(t, sub.ID)
	if share.BillingMode != models.BillingModeFree || share.PriceCents != 0 || share.DurationSeconds != 0 {
		t.Fatalf("切回 free 后残留计费: %q %d %d", share.BillingMode, share.PriceCents, share.DurationSeconds)
	}
	if share.Token != originalToken {
		t.Fatalf("切回 free 换掉了 token: %q", share.Token)
	}
}

func TestSubGetExposesDefaultShareBilling(t *testing.T) {
	setupClientsAPITestDB(t)

	requireSubscriptionFormOK(t, postSubscriptionForm(t, SubAdd, "/api/v1/subcription/add", url.Values{
		"name":            {"billing-list-paid"},
		"groups":          {"billing-list-group"},
		"BillingMode":     {models.BillingModePaid},
		"PriceCents":      {"2500"},
		"DurationSeconds": {"604800"},
	}))
	requireSubscriptionFormOK(t, postSubscriptionForm(t, SubAdd, "/api/v1/subcription/add", url.Values{
		"name":        {"billing-list-free"},
		"groups":      {"billing-list-group"},
		"BillingMode": {models.BillingModeFree},
		"ExpireType":  {"1"},
		"ExpireDays":  {"3"},
	}))

	entry := fetchSubscriptionListEntry(t, "billing-list-paid")
	raw, ok := entry["DefaultShareBilling"]
	if !ok {
		t.Fatalf("订阅列表缺少 DefaultShareBilling 字段: %v", entry)
	}
	var paid defaultShareBillingPayload
	if err := json.Unmarshal(raw, &paid); err != nil {
		t.Fatalf("decode DefaultShareBilling: %v raw=%s", err, raw)
	}
	if paid.BillingMode != models.BillingModePaid || paid.PriceCents != 2500 || paid.DurationSeconds != 604800 {
		t.Fatalf("列表预填付费计费 = %+v", paid)
	}
	if paid.ExpireType != models.ExpireTypeNever || paid.ExpireDays != 0 || paid.PaidUntil != nil {
		t.Fatalf("列表预填付费过期状态 = %+v", paid)
	}

	entry = fetchSubscriptionListEntry(t, "billing-list-free")
	raw, ok = entry["DefaultShareBilling"]
	if !ok {
		t.Fatalf("订阅列表缺少 DefaultShareBilling 字段: %v", entry)
	}
	var free defaultShareBillingPayload
	if err := json.Unmarshal(raw, &free); err != nil {
		t.Fatalf("decode DefaultShareBilling: %v raw=%s", err, raw)
	}
	if free.BillingMode != models.BillingModeFree || free.PriceCents != 0 || free.DurationSeconds != 0 {
		t.Fatalf("列表预填免费计费 = %+v", free)
	}
	if free.ExpireType != models.ExpireTypeDays || free.ExpireDays != 3 {
		t.Fatalf("列表预填免费过期策略 = %+v", free)
	}
}
