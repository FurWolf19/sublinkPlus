package api

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"sublink/config"
	"sublink/models"
)

const paymentTestEncryptionKey = "payment-test-encryption-key-0123456789"

type paymentTestKeyPair struct {
	PrivateKey    *rsa.PrivateKey `json:"-"`
	PublicKey     *rsa.PublicKey  `json:"-"`
	PrivateBase64 string
	PublicBase64  string
}

var (
	paymentTestMerchantKeys paymentTestKeyPair
	paymentTestPlatformKeys paymentTestKeyPair
	paymentTestKeysOnce     sync.Once
	paymentTestKeysErr      error
)

func generatePaymentTestKeyPair() (paymentTestKeyPair, error) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return paymentTestKeyPair{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		return paymentTestKeyPair{}, err
	}
	publicDER, err := x509.MarshalPKIXPublicKey(&privateKey.PublicKey)
	if err != nil {
		return paymentTestKeyPair{}, err
	}
	return paymentTestKeyPair{
		PrivateKey:    privateKey,
		PublicKey:     &privateKey.PublicKey,
		PrivateBase64: base64.StdEncoding.EncodeToString(der),
		PublicBase64:  base64.StdEncoding.EncodeToString(publicDER),
	}, nil
}

func loadPaymentTestKeys(t *testing.T) (paymentTestKeyPair, paymentTestKeyPair) {
	t.Helper()
	paymentTestKeysOnce.Do(func() {
		paymentTestMerchantKeys, paymentTestKeysErr = generatePaymentTestKeyPair()
		if paymentTestKeysErr != nil {
			return
		}
		paymentTestPlatformKeys, paymentTestKeysErr = generatePaymentTestKeyPair()
	})
	if paymentTestKeysErr != nil {
		t.Fatalf("generate payment test keys: %v", paymentTestKeysErr)
	}
	return paymentTestMerchantKeys, paymentTestPlatformKeys
}

// usePaymentTestEncryptionKey 临时配置支付私钥加密用的主密钥。
func usePaymentTestEncryptionKey(t *testing.T) {
	t.Helper()
	oldKey := config.GetAPIEncryptionKey()
	config.UpdateConfig(func(cfg *config.AppConfig) {
		cfg.APIEncryptionKey = paymentTestEncryptionKey
	})
	t.Cleanup(func() {
		config.UpdateConfig(func(cfg *config.AppConfig) {
			cfg.APIEncryptionKey = oldKey
		})
	})
}

func configurePaymentTestSettings(t *testing.T, apiURL, publicBaseURL, paymentType string) (paymentTestKeyPair, paymentTestKeyPair) {
	t.Helper()
	merchant, platform := loadPaymentTestKeys(t)

	payload := map[string]any{
		"api_url":              apiURL,
		"pid":                  "1001",
		"merchant_private_key": merchant.PrivateBase64,
		"platform_public_key":  platform.PublicBase64,
		"public_base_url":      publicBaseURL,
		"payment_type":         nil,
	}
	if paymentType != "" {
		payload["payment_type"] = paymentType
	}
	recorder := performJSONRequest(t, UpdatePaymentSettings, http.MethodPost, payload)
	if recorder.Code != http.StatusOK {
		t.Fatalf("configure payment settings: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	return merchant, platform
}

// setShareBillingFields 直接把分享切换到指定计费状态，供门禁测试使用。
func setShareBillingFields(t *testing.T, token, billingMode string, priceCents, durationSeconds int64, paidUntil *time.Time) *models.SubscriptionShare {
	t.Helper()
	share, err := models.GetSubscriptionShareByToken(token)
	if err != nil {
		t.Fatalf("load share %s: %v", token, err)
	}
	if err := share.UpdateFields(map[string]any{
		"billing_mode":     billingMode,
		"price_cents":      priceCents,
		"duration_seconds": durationSeconds,
		"paid_until":       paidUntil,
	}); err != nil {
		t.Fatalf("update share billing %s: %v", token, err)
	}
	return share
}

func mustPaymentSettingsValue(t *testing.T, key string) string {
	t.Helper()
	value, err := models.GetSetting(key)
	if err != nil {
		t.Fatalf("read setting %s: %v", key, err)
	}
	return value
}

func assertNoPlainSecret(t *testing.T, body, secret, label string) {
	t.Helper()
	if secret != "" && strings.Contains(body, secret) {
		t.Fatalf("%s: body leaks plaintext secret", label)
	}
}
