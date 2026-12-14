package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sublink/config"
	"sublink/models"
)

type paymentSettingsData struct {
	APIURL            string `json:"api_url"`
	PID               string `json:"pid"`
	HasPrivateKey     bool   `json:"has_private_key"`
	MaskedPrivateKey  string `json:"masked_private_key"`
	PlatformPublicKey string `json:"platform_public_key"`
	PublicBaseURL     string `json:"public_base_url"`
	PaymentType       string `json:"payment_type"`
}

func decodePaymentSettings(t *testing.T, recorder *httptest.ResponseRecorder) paymentSettingsData {
	t.Helper()

	var data paymentSettingsData
	response := decodeAPIResponse(t, recorder)
	if err := json.Unmarshal(response.Data, &data); err != nil {
		t.Fatalf("unmarshal payment settings: %v", err)
	}
	return data
}

func TestGetPaymentSettingsEmpty(t *testing.T) {
	setupSettingAPITestDB(t)

	recorder := performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	data := decodePaymentSettings(t, recorder)
	if data.HasPrivateKey || data.MaskedPrivateKey != "" || data.APIURL != "" || data.PID != "" {
		t.Fatalf("empty settings returned data: %+v", data)
	}
}

func TestUpdatePaymentSettingsEncryptsPrivateKey(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	merchant, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "alipay")

	stored := mustPaymentSettingsValue(t, paymentSettingMerchantPrivateKey)
	if stored == merchant.PrivateBase64 {
		t.Fatal("private key stored in plaintext")
	}
	if !strings.HasPrefix(stored, "v1:") {
		t.Fatalf("stored ciphertext format=%q", stored)
	}
	plain, err := models.DecryptLocalSecret(stored)
	if err != nil {
		t.Fatalf("decrypt stored private key: %v", err)
	}
	if plain != merchant.PrivateBase64 {
		t.Fatal("decrypted private key differs from submitted value")
	}

	recorder := performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil)
	data := decodePaymentSettings(t, recorder)
	if !data.HasPrivateKey {
		t.Fatal("has_private_key should be true")
	}
	if data.MaskedPrivateKey == "" || data.MaskedPrivateKey == merchant.PrivateBase64 {
		t.Fatalf("masked_private_key=%q", data.MaskedPrivateKey)
	}
	body := recorder.Body.String()
	assertNoPlainSecret(t, body, merchant.PrivateBase64, "GetPaymentSettings")
	if data.APIURL != "https://pay.example.com" || data.PID != "1001" || data.PaymentType != "alipay" {
		t.Fatalf("unexpected settings: %+v", data)
	}
	if data.PlatformPublicKey != platform.PublicBase64 || data.PublicBaseURL != "https://sub.example.com" {
		t.Fatalf("platform settings not saved: %+v", data)
	}
}

func TestUpdatePaymentSettingsKeepsExistingPrivateKey(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	merchant, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")
	storedBefore := mustPaymentSettingsValue(t, paymentSettingMerchantPrivateKey)

	payload := map[string]any{
		"api_url":              "https://pay2.example.com",
		"pid":                  "2002",
		"merchant_private_key": "",
		"platform_public_key":  platform.PublicBase64,
		"public_base_url":      "https://sub2.example.com",
		"payment_type":         "wxpay",
	}
	recorder := performJSONRequest(t, UpdatePaymentSettings, http.MethodPost, payload)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	if got := mustPaymentSettingsValue(t, paymentSettingMerchantPrivateKey); got != storedBefore {
		t.Fatal("empty private key overwrote the stored ciphertext")
	}

	cfg, err := GetEpayConfig()
	if err != nil {
		t.Fatalf("GetEpayConfig: %v", err)
	}
	if cfg.MerchantPrivateKey != merchant.PrivateBase64 {
		t.Fatal("kept private key is not the original one")
	}
	if cfg.APIURL != "https://pay2.example.com" || cfg.PID != "2002" || cfg.PaymentType != "wxpay" {
		t.Fatalf("other settings not updated: %+v", cfg)
	}
}

func TestUpdatePaymentSettingsPaymentTypePreserveAndClear(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	merchant, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "alipay")

	payload := map[string]any{
		"api_url":              "https://pay.example.com",
		"pid":                  "1001",
		"merchant_private_key": merchant.PrivateBase64,
		"platform_public_key":  platform.PublicBase64,
		"public_base_url":      "https://sub.example.com",
	}
	recorder := performJSONRequest(t, UpdatePaymentSettings, http.MethodPost, payload)
	if recorder.Code != http.StatusOK {
		t.Fatalf("omitted payment_type status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	data := decodePaymentSettings(t, performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil))
	if data.PaymentType != "alipay" {
		t.Fatalf("omitted payment_type cleared value: %q", data.PaymentType)
	}

	payload["payment_type"] = ""
	recorder = performJSONRequest(t, UpdatePaymentSettings, http.MethodPost, payload)
	if recorder.Code != http.StatusOK {
		t.Fatalf("explicit empty payment_type status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	data = decodePaymentSettings(t, performJSONRequest(t, GetPaymentSettings, http.MethodGet, nil))
	if data.PaymentType != "" {
		t.Fatalf("explicit empty payment_type did not clear value: %q", data.PaymentType)
	}
}

func TestUpdatePaymentSettingsRejectsInvalidWithoutPartialWrite(t *testing.T) {
	setupSettingAPITestDB(t)
	usePaymentTestEncryptionKey(t)

	merchant, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")
	storedBefore := mustPaymentSettingsValue(t, paymentSettingMerchantPrivateKey)

	cases := []struct {
		name    string
		payload map[string]any
	}{
		{
			name: "invalid platform key",
			payload: map[string]any{
				"api_url":              "https://pay2.example.com",
				"pid":                  "2002",
				"merchant_private_key": "",
				"platform_public_key":  "not-a-key",
				"public_base_url":      "https://sub2.example.com",
			},
		},
		{
			name: "invalid api url",
			payload: map[string]any{
				"api_url":              "ftp://pay.example.com",
				"pid":                  "2002",
				"merchant_private_key": merchant.PrivateBase64,
				"platform_public_key":  platform.PublicBase64,
				"public_base_url":      "https://sub2.example.com",
			},
		},
		{
			name: "missing pid",
			payload: map[string]any{
				"api_url":              "https://pay2.example.com",
				"pid":                  "",
				"merchant_private_key": merchant.PrivateBase64,
				"platform_public_key":  platform.PublicBase64,
				"public_base_url":      "https://sub2.example.com",
			},
		},
		{
			name: "missing private key and none stored",
			payload: map[string]any{
				"api_url":              "https://pay2.example.com",
				"pid":                  "2002",
				"merchant_private_key": "",
				"platform_public_key":  platform.PublicBase64,
				"public_base_url":      "https://sub2.example.com",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "missing private key and none stored" {
				if err := models.SetSetting(paymentSettingMerchantPrivateKey, ""); err != nil {
					t.Fatalf("reset merchant key: %v", err)
				}
				defer func() {
					if err := models.SetSetting(paymentSettingMerchantPrivateKey, storedBefore); err != nil {
						t.Fatalf("restore merchant key: %v", err)
					}
				}()
			}

			before := mustPaymentSettingsValue(t, paymentSettingPID)
			beforeCipher := mustPaymentSettingsValue(t, paymentSettingMerchantPrivateKey)

			recorder := performJSONRequest(t, UpdatePaymentSettings, http.MethodPost, tc.payload)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
			}

			if got := mustPaymentSettingsValue(t, paymentSettingPID); got != before {
				t.Fatalf("pid changed after rejected request: %q -> %q", before, got)
			}
			if got := mustPaymentSettingsValue(t, paymentSettingMerchantPrivateKey); got != beforeCipher {
				t.Fatal("stored private key changed after rejected request")
			}
		})
	}
}

func TestUpdatePaymentSettingsRejectsShortMasterKey(t *testing.T) {
	setupSettingAPITestDB(t)

	merchant, platform := loadPaymentTestKeys(t)
	oldKey := config.GetAPIEncryptionKey()
	config.UpdateConfig(func(cfg *config.AppConfig) {
		cfg.APIEncryptionKey = "short"
	})
	t.Cleanup(func() {
		config.UpdateConfig(func(cfg *config.AppConfig) {
			cfg.APIEncryptionKey = oldKey
		})
	})

	payload := map[string]any{
		"api_url":              "https://pay.example.com",
		"pid":                  "1001",
		"merchant_private_key": merchant.PrivateBase64,
		"platform_public_key":  platform.PublicBase64,
		"public_base_url":      "https://sub.example.com",
	}
	recorder := performJSONRequest(t, UpdatePaymentSettings, http.MethodPost, payload)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
	}

	values, err := models.GetSettings(paymentSettingKeys())
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	for key, value := range values {
		if value != "" {
			t.Fatalf("rejected request wrote %s=%q", key, value)
		}
	}
}

func TestGetEpayConfigErrors(t *testing.T) {
	t.Run("incomplete", func(t *testing.T) {
		setupSettingAPITestDB(t)

		if _, err := GetEpayConfig(); !errors.Is(err, ErrPaymentConfigIncomplete) {
			t.Fatalf("err=%v, want ErrPaymentConfigIncomplete", err)
		}
	})

	t.Run("decrypt failure", func(t *testing.T) {
		setupSettingAPITestDB(t)
		usePaymentTestEncryptionKey(t)

		if err := models.SetSetting(paymentSettingMerchantPrivateKey, "v1:not-base64!!"); err != nil {
			t.Fatalf("set ciphertext: %v", err)
		}
		if _, err := GetEpayConfig(); !errors.Is(err, ErrPaymentConfigDecrypt) {
			t.Fatalf("err=%v, want ErrPaymentConfigDecrypt", err)
		}
	})

	t.Run("invalid platform key", func(t *testing.T) {
		setupSettingAPITestDB(t)
		usePaymentTestEncryptionKey(t)

		merchant, _ := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")
		if err := models.SetSetting(paymentSettingPlatformPublicKey, merchant.PrivateBase64); err != nil {
			t.Fatalf("set platform key: %v", err)
		}
		if _, err := GetEpayConfig(); !errors.Is(err, ErrPaymentConfigInvalid) {
			t.Fatalf("err=%v, want ErrPaymentConfigInvalid", err)
		}
	})

	t.Run("valid", func(t *testing.T) {
		setupSettingAPITestDB(t)
		usePaymentTestEncryptionKey(t)

		merchant, platform := configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "wxpay")
		cfg, err := GetEpayConfig()
		if err != nil {
			t.Fatalf("GetEpayConfig: %v", err)
		}
		if cfg.APIURL != "https://pay.example.com" || cfg.PublicBaseURL != "https://sub.example.com" {
			t.Fatalf("base urls not returned: %+v", cfg)
		}
		if cfg.MerchantPrivateKey != merchant.PrivateBase64 || cfg.PlatformPublicKey != platform.PublicBase64 {
			t.Fatal("keys not returned")
		}
		if cfg.PID != "1001" || cfg.PaymentType != "wxpay" {
			t.Fatalf("config=%+v", cfg)
		}
	})
}
