package epayv2

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"net/url"
	"sync"
	"testing"
)

var (
	testKeysOnce    sync.Once
	testMerchant    *rsa.PrivateKey
	testPlatform    *rsa.PrivateKey
	testKeysFailure error
)

// testKeyPair 返回本包测试共用的商户私钥与平台私钥，避免每个用例重复生成 RSA 密钥。
func testKeyPair(t *testing.T) (*rsa.PrivateKey, *rsa.PrivateKey) {
	t.Helper()

	testKeysOnce.Do(func() {
		testMerchant, testKeysFailure = rsa.GenerateKey(rand.Reader, 2048)
		if testKeysFailure != nil {
			return
		}
		testPlatform, testKeysFailure = rsa.GenerateKey(rand.Reader, 2048)
	})
	if testKeysFailure != nil {
		t.Fatalf("generate test keys: %v", testKeysFailure)
	}

	return testMerchant, testPlatform
}

func base64DER(der []byte) string {
	return base64.StdEncoding.EncodeToString(der)
}

func wrapPEM(blockType string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}))
}

func pkcs8Base64(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal PKCS#8: %v", err)
	}

	return base64DER(der)
}

func pkcs1Base64(t *testing.T, key *rsa.PrivateKey) string {
	t.Helper()

	return base64DER(x509.MarshalPKCS1PrivateKey(key))
}

func pkixBase64(t *testing.T, key *rsa.PublicKey) string {
	t.Helper()

	der, err := x509.MarshalPKIXPublicKey(key)
	if err != nil {
		t.Fatalf("marshal PKIX: %v", err)
	}

	return base64DER(der)
}

func pkcs1PublicBase64(t *testing.T, key *rsa.PublicKey) string {
	t.Helper()

	return base64DER(x509.MarshalPKCS1PublicKey(key))
}

func testConfig(t *testing.T, merchant *rsa.PrivateKey, platform *rsa.PublicKey) Config {
	t.Helper()

	return Config{
		APIURL:             "https://pay.example.com/",
		PID:                "1001",
		MerchantPrivateKey: pkcs8Base64(t, merchant),
		PlatformPublicKey:  pkixBase64(t, platform),
		PublicBaseURL:      "https://sub.example.com/",
	}
}

func newSigner(t *testing.T, mutate func(*Config)) *Signer {
	t.Helper()

	merchant, platform := testKeyPair(t)
	cfg := testConfig(t, merchant, &platform.PublicKey)
	if mutate != nil {
		mutate(&cfg)
	}
	signer, err := NewSigner(cfg)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}

	return signer
}

func newTestSigner(t *testing.T) *Signer {
	t.Helper()

	return newSigner(t, nil)
}

// newSelfSignedSigner 让商户私钥与平台公钥来自同一对密钥，用于本包内的签名→验签往返。
// 真实部署里两者不同：商户签请求、平台签通知。
func newSelfSignedSigner(t *testing.T) *Signer {
	t.Helper()

	_, platform := testKeyPair(t)

	return newSigner(t, func(cfg *Config) {
		cfg.MerchantPrivateKey = pkcs8Base64(t, platform)
		cfg.PlatformPublicKey = pkixBase64(t, &platform.PublicKey)
	})
}

// signWithKey 用标准库直接签名，作为适配层之外的独立参照实现。
func signWithKey(t *testing.T, key *rsa.PrivateKey, values url.Values) string {
	t.Helper()

	digest := sha256.Sum256([]byte(CanonicalString(values)))
	raw, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign with standard library: %v", err)
	}

	return base64.StdEncoding.EncodeToString(raw)
}

// notifyValues 构造一条由平台私钥签名的 v2 通知；mutate 在签名前执行。
func notifyValues(t *testing.T, mutate func(url.Values)) url.Values {
	t.Helper()

	_, platform := testKeyPair(t)
	values := url.Values{
		"pid":          {"1001"},
		"trade_no":     {"2024010112345678901"},
		"out_trade_no": {"SL20240101000000a1b2c3d4e5f6a7b8"},
		"type":         {"alipay"},
		"name":         {"月付套餐"},
		"money":        {"12.34"},
		"trade_status": {"TRADE_SUCCESS"},
		"api_trade_no": {"4200001234202401011234567890"},
		"buyer":        {"buyer@example.com"},
		"param":        {"sub=abc"},
		"timestamp":    {"1700000000"},
		"sign_type":    {"RSA"},
	}
	if mutate != nil {
		mutate(values)
	}
	values.Set("sign", signWithKey(t, platform, values))

	return values
}

func requireErrorIs(t *testing.T, label string, err, want error) {
	t.Helper()

	if !errors.Is(err, want) {
		t.Fatalf("%s: got %v, want error %v", label, err, want)
	}
}
