package api

import (
	"encoding/json"
	"net/url"
	"testing"

	"sublink/models"
)

// TestSubUpdateBillingTargetsLegacyDefaultShareWhenDisabled 固定计费同步的定位规则：
// 默认分享被禁用后，SubUpdate 仍必须更新这条 legacy 默认分享，
// 不能回退到第一个启用的非默认分享，也不能静默跳过。
func TestSubUpdateBillingTargetsLegacyDefaultShareWhenDisabled(t *testing.T) {
	setupClientsAPITestDB(t)

	requireSubscriptionFormOK(t, postSubscriptionForm(t, SubAdd, "/api/v1/subcription/add", url.Values{
		"name":   {"billing-default-disabled"},
		"groups": {"billing-default-group"},
	}))

	sub := subscriptionByName(t, "billing-default-disabled")
	legacy := defaultShareOf(t, sub.ID)

	extra := &models.SubscriptionShare{
		SubscriptionID: sub.ID,
		Name:           "extra-enabled",
		Enabled:        true,
		BillingMode:    models.BillingModeFree,
	}
	if err := extra.Add(); err != nil {
		t.Fatalf("add non-default share: %v", err)
	}

	// 通过模型接口禁用默认分享：写入数据库并刷新缓存，
	// 复现 GetDefaultShareForSubscription 因 enabled 过滤而改到其它分享的旧缺陷。
	if err := legacy.UpdateFields(map[string]any{"enabled": false}); err != nil {
		t.Fatalf("disable default share: %v", err)
	}
	cachedDefault, err := models.GetDefaultShareForSubscription(sub.ID)
	if err != nil {
		t.Fatalf("load default share from cache: %v", err)
	}
	if cachedDefault.ID != extra.ID {
		t.Fatalf("缓存未按预期回退到非默认分享: got %d want %d", cachedDefault.ID, extra.ID)
	}

	requireSubscriptionFormOK(t, postSubscriptionForm(t, SubUpdate, "/api/v1/subcription/update", url.Values{
		"name":            {sub.Name},
		"oldname":         {sub.Name},
		"groups":          {"billing-default-group"},
		"BillingMode":     {models.BillingModePaid},
		"PriceCents":      {"1234"},
		"DurationSeconds": {"86400"},
	}))

	storedLegacy, err := models.GetSubscriptionShareByID(legacy.ID)
	if err != nil {
		t.Fatalf("reload default share: %v", err)
	}
	if storedLegacy.BillingMode != models.BillingModePaid || storedLegacy.PriceCents != 1234 || storedLegacy.DurationSeconds != 86400 {
		t.Fatalf("默认分享计费未同步: %+v", storedLegacy)
	}
	if storedLegacy.ExpireType != models.ExpireTypeNever || storedLegacy.ExpireDays != 0 || storedLegacy.ExpireAt != nil {
		t.Fatalf("付费默认分享仍保留过期策略: %+v", storedLegacy)
	}
	if storedLegacy.Enabled {
		t.Fatal("计费同步不应重新启用默认分享")
	}

	storedExtra, err := models.GetSubscriptionShareByID(extra.ID)
	if err != nil {
		t.Fatalf("reload non-default share: %v", err)
	}
	if storedExtra.BillingMode != models.BillingModeFree || storedExtra.PriceCents != 0 || storedExtra.DurationSeconds != 0 {
		t.Fatalf("计费同步改到了非默认分享: %+v", storedExtra)
	}

	entry := fetchSubscriptionListEntry(t, sub.Name)
	raw, ok := entry["DefaultShareBilling"]
	if !ok {
		t.Fatalf("列表缺少 DefaultShareBilling: %v", entry)
	}
	var billing defaultShareBillingPayload
	if err := json.Unmarshal(raw, &billing); err != nil {
		t.Fatalf("decode DefaultShareBilling: %v raw=%s", err, raw)
	}
	if billing.BillingMode != models.BillingModePaid || billing.PriceCents != 1234 || billing.DurationSeconds != 86400 {
		t.Fatalf("列表预填与落库不一致: %+v", billing)
	}
}

// TestSubUpdateBillingWithoutDefaultShareDoesNotTouchOtherShares 确认没有 legacy 默认分享时
// 保持既有语义（成功返回并跳过），绝不退化成更新其它分享。
func TestSubUpdateBillingWithoutDefaultShareDoesNotTouchOtherShares(t *testing.T) {
	setupClientsAPITestDB(t)

	sub := &models.Subcription{Name: "billing-no-default"}
	if err := sub.Add(); err != nil {
		t.Fatalf("add subscription: %v", err)
	}
	other := &models.SubscriptionShare{
		SubscriptionID: sub.ID,
		Name:           "only-share",
		Enabled:        true,
		BillingMode:    models.BillingModeFree,
	}
	if err := other.Add(); err != nil {
		t.Fatalf("add non-default share: %v", err)
	}

	requireSubscriptionFormOK(t, postSubscriptionForm(t, SubUpdate, "/api/v1/subcription/update", url.Values{
		"name":            {sub.Name},
		"oldname":         {sub.Name},
		"groups":          {"billing-no-default-group"},
		"BillingMode":     {models.BillingModePaid},
		"PriceCents":      {"500"},
		"DurationSeconds": {"86400"},
	}))

	stored, err := models.GetSubscriptionShareByID(other.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if stored.BillingMode != models.BillingModeFree || stored.PriceCents != 0 || stored.DurationSeconds != 0 {
		t.Fatalf("没有默认分享时误改了其它分享: %+v", stored)
	}

	entry := fetchSubscriptionListEntry(t, sub.Name)
	raw, ok := entry["DefaultShareBilling"]
	if !ok {
		t.Fatalf("列表缺少 DefaultShareBilling: %v", entry)
	}
	if string(raw) != "null" {
		t.Fatalf("无默认分享时 DefaultShareBilling 应为 null, got %s", raw)
	}
}
