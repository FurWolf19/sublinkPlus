package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sublink/models"
)

// 对应 spec.md AC1–AC6、AC20 的设置 API 部分：读取始终是数组、
// 保存保序、缺省保留、显式清空、非法列表 400 且不产生部分写入。
// 实现不存在时无法编译（paymentSettingPaymentMethods / payment_methods 字段）。

type paymentMethodView struct {
	Type  string `json:"type"`
	Label string `json:"label"`
}

type paymentMethodsSettingsData struct {
	PaymentType    string              `json:"payment_type"`
	PaymentMethods []paymentMethodView `json:"payment_methods"`
}

func decodePaymentMethodsSettings(t *testing.T, recorder *httptest.ResponseRecorder) paymentMethodsSettingsData {
	t.Helper()

	var data paymentMethodsSettingsData
	response := decodeAPIResponse(t, recorder)
	if err := json.Unmarshal(response.Data, &data); err != nil {
		t.Fatalf("unmarshal payment settings: %v", err)
	}
	return data
}

func paymentMethodList(pairs ...string) []map[string]string {
	methods := make([]map[string]string, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		methods = append(methods, map[string]string{"type": pairs[i], "label": pairs[i+1]})
	}
	return methods
}

// paymentSettingsPayload 生成一份完整可保存的支付设置请求体。
// methods 为 nil 表示不提交 payment_methods（保留已存列表）。
func paymentSettingsPayload(t *testing.T, pid, legacyType string, methods any) map[string]any {
	t.Helper()

	merchant, platform := loadPaymentTestKeys(t)
	payload := map[string]any{
		"api_url":              "https://pay.example.com",
		"pid":                  pid,
		"merchant_private_key": merchant.PrivateBase64,
		"platform_public_key":  platform.PublicBase64,
		"public_base_url":      "https://sub.example.com",
		"payment_type":         legacyType,
	}
	if methods != nil {
		payload["payment_methods"] = methods
	}
	return payload
}

func savePaymentSettingsWithMethods(t *testing.T, legacyType string, methods any) *httptest.ResponseRecorder {
	t.Helper()

	return performJSONRequest(t, UpdatePaymentSettings, http.MethodPost,
		paymentSettingsPayload(t, "1001", legacyType, methods))
}

func TestGetPaymentSettingsReturnsEmptyMethodsArray(t *testing.T) {
	setupSettingAPITestDB(t)

	recorder := performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"payment_methods":[]`) {
		t.Fatalf("empty list is not a JSON array: %s", recorder.Body.String())
	}
	data := decodePaymentMethodsSettings(t, recorder)
	if len(data.PaymentMethods) != 0 {
		t.Fatalf("payment_methods=%+v, want empty", data.PaymentMethods)
	}
	if data.PaymentType != "" {
		t.Fatalf("payment_type=%q, want empty", data.PaymentType)
	}
}

func TestUpdatePaymentSettingsSavesMethodsInOrder(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	recorder := savePaymentSettingsWithMethods(t, "alipay", paymentMethodList(
		"alipay", "支付宝",
		"wxpay", "微信支付",
	))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	data := decodePaymentMethodsSettings(t, performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil))
	if len(data.PaymentMethods) != 2 {
		t.Fatalf("payment_methods=%+v, want 2", data.PaymentMethods)
	}
	if data.PaymentMethods[0].Type != "alipay" || data.PaymentMethods[0].Label != "支付宝" {
		t.Fatalf("first method changed: %+v", data.PaymentMethods[0])
	}
	if data.PaymentMethods[1].Type != "wxpay" || data.PaymentMethods[1].Label != "微信支付" {
		t.Fatalf("order not preserved: %+v", data.PaymentMethods)
	}
	if data.PaymentType != "alipay" {
		t.Fatalf("legacy payment_type=%q, want alipay", data.PaymentType)
	}
}

func TestUpdatePaymentSettingsKeepsMethodsWhenOmitted(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	if recorder := savePaymentSettingsWithMethods(t, "alipay", paymentMethodList("alipay", "支付宝")); recorder.Code != http.StatusOK {
		t.Fatalf("seed methods status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder := savePaymentSettingsWithMethods(t, "wxpay", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("omit methods status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	data := decodePaymentMethodsSettings(t, performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil))
	if len(data.PaymentMethods) != 1 || data.PaymentMethods[0].Type != "alipay" {
		t.Fatalf("omitting payment_methods changed the list: %+v", data.PaymentMethods)
	}
	if data.PaymentType != "wxpay" {
		t.Fatalf("legacy payment_type=%q, want wxpay (independent field)", data.PaymentType)
	}
}

func TestUpdatePaymentSettingsClearsMethodsWithEmptyArray(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	if recorder := savePaymentSettingsWithMethods(t, "alipay", paymentMethodList("wxpay", "微信支付")); recorder.Code != http.StatusOK {
		t.Fatalf("seed methods status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	recorder := savePaymentSettingsWithMethods(t, "alipay", []map[string]string{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("clear methods status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	raw := performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil)
	if !strings.Contains(raw.Body.String(), `"payment_methods":[]`) {
		t.Fatalf("cleared list is not an empty array: %s", raw.Body.String())
	}
	data := decodePaymentMethodsSettings(t, raw)
	if len(data.PaymentMethods) != 0 {
		t.Fatalf("payment_methods=%+v, want empty", data.PaymentMethods)
	}
	if data.PaymentType != "alipay" {
		t.Fatalf("clearing the list changed payment_type to %q", data.PaymentType)
	}
}

func TestUpdatePaymentSettingsTrimsMethodFields(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	type32 := strings.Repeat("a", 32)
	label40 := strings.Repeat("支", 40)
	recorder := savePaymentSettingsWithMethods(t, "", []map[string]string{
		{"type": " alipay ", "label": " 支付宝 "},
		{"type": type32, "label": label40},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	data := decodePaymentMethodsSettings(t, performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil))
	if len(data.PaymentMethods) != 2 {
		t.Fatalf("payment_methods=%+v, want 2", data.PaymentMethods)
	}
	if data.PaymentMethods[0].Type != "alipay" || data.PaymentMethods[0].Label != "支付宝" {
		t.Fatalf("values not trimmed: %+v", data.PaymentMethods[0])
	}
	if data.PaymentMethods[1].Type != type32 || data.PaymentMethods[1].Label != label40 {
		t.Fatalf("boundary values changed: %+v", data.PaymentMethods[1])
	}
}

func TestUpdatePaymentSettingsRejectsInvalidMethodsWithoutPartialWrite(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	if recorder := savePaymentSettingsWithMethods(t, "alipay", paymentMethodList("alipay", "支付宝")); recorder.Code != http.StatusOK {
		t.Fatalf("seed status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	tooMany := make([]map[string]string, 0, 11)
	for i := 0; i < 11; i++ {
		tooMany = append(tooMany, map[string]string{
			"type":  "method_" + string(rune('a'+i)),
			"label": "方式",
		})
	}

	cases := []struct {
		name    string
		methods []map[string]string
	}{
		{name: "too many", methods: tooMany},
		{name: "duplicate type", methods: paymentMethodList("alipay", "支付宝", "alipay", "重复")},
		{name: "space in type", methods: paymentMethodList("ali pay", "支付宝")},
		{name: "angle bracket in type", methods: paymentMethodList("ali<script>", "支付宝")},
		{name: "type too long", methods: paymentMethodList(strings.Repeat("a", 33), "支付宝")},
		{name: "empty label", methods: paymentMethodList("wxpay", "  ")},
		{name: "label too long", methods: paymentMethodList("wxpay", strings.Repeat("支", 41))},
		{name: "label newline", methods: paymentMethodList("wxpay", "支付\n方式")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := performJSONRequest(t, UpdatePaymentSettings, http.MethodPost,
				paymentSettingsPayload(t, "2002", "wxpay", tc.methods))
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
			}

			data := decodePaymentMethodsSettings(t, performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil))
			if len(data.PaymentMethods) != 1 || data.PaymentMethods[0].Type != "alipay" {
				t.Fatalf("rejected request changed the list: %+v", data.PaymentMethods)
			}
			if data.PaymentType != "alipay" {
				t.Fatalf("rejected request changed payment_type to %q", data.PaymentType)
			}
			if got := mustPaymentSettingsValue(t, paymentSettingPID); got != "1001" {
				t.Fatalf("rejected request wrote pid=%q", got)
			}
		})
	}
}

func TestGetPaymentSettingsToleratesCorruptStoredMethods(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	if recorder := savePaymentSettingsWithMethods(t, "alipay", paymentMethodList("wxpay", "微信支付")); recorder.Code != http.StatusOK {
		t.Fatalf("seed status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if err := models.SetSetting(paymentSettingPaymentMethods, "not-json"); err != nil {
		t.Fatalf("corrupt stored methods: %v", err)
	}

	recorder := performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("corrupt config made settings unreadable: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"payment_methods":[]`) {
		t.Fatalf("corrupt config is not reported as empty list: %s", recorder.Body.String())
	}
	data := decodePaymentMethodsSettings(t, recorder)
	if data.PaymentType != "alipay" {
		t.Fatalf("legacy payment_type lost: %q", data.PaymentType)
	}
}
