package epayv2

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"strings"
	"testing"
)

func TestParseMerchantPrivateKeyFormats(t *testing.T) {
	merchant, _ := testKeyPair(t)
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(merchant)
	if err != nil {
		t.Fatalf("marshal PKCS#8: %v", err)
	}
	pkcs1DER := x509.MarshalPKCS1PrivateKey(merchant)
	pkcs8Base64Text := base64DER(pkcs8DER)

	cases := []struct {
		name string
		raw  string
	}{
		{name: "PKCS#8 base64", raw: pkcs8Base64Text},
		{name: "PKCS#8 base64 折行", raw: wrapLines(pkcs8Base64Text, 64)},
		{name: "PKCS#1 base64", raw: base64DER(pkcs1DER)},
		{name: "PKCS#8 PEM", raw: wrapPEM("PRIVATE KEY", pkcs8DER)},
		{name: "PKCS#1 PEM", raw: wrapPEM("RSA PRIVATE KEY", pkcs1DER)},
		{name: "首尾空白", raw: "\n  " + pkcs8Base64Text + "  \n"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			key, err := ParseMerchantPrivateKey(testCase.raw)
			if err != nil {
				t.Fatalf("ParseMerchantPrivateKey: %v", err)
			}
			if !key.Equal(merchant) {
				t.Fatal("解析出的私钥与原始私钥不一致")
			}
		})
	}
}

func TestParsePlatformPublicKeyFormats(t *testing.T) {
	_, platform := testKeyPair(t)
	publicKey := &platform.PublicKey
	pkixDER, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		t.Fatalf("marshal PKIX: %v", err)
	}
	pkcs1DER := x509.MarshalPKCS1PublicKey(publicKey)
	pkixBase64Text := base64DER(pkixDER)

	cases := []struct {
		name string
		raw  string
	}{
		{name: "PKIX base64", raw: pkixBase64Text},
		{name: "PKIX base64 折行", raw: wrapLines(pkixBase64Text, 64)},
		{name: "PKCS#1 base64", raw: pkcs1PublicBase64(t, publicKey)},
		{name: "PKIX PEM", raw: wrapPEM("PUBLIC KEY", pkixDER)},
		{name: "PKCS#1 PEM", raw: wrapPEM("RSA PUBLIC KEY", pkcs1DER)},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			key, err := ParsePlatformPublicKey(testCase.raw)
			if err != nil {
				t.Fatalf("ParsePlatformPublicKey: %v", err)
			}
			if !key.Equal(publicKey) {
				t.Fatal("解析出的公钥与原始公钥不一致")
			}
		})
	}
}

func TestParseKeysRejectInvalidMaterial(t *testing.T) {
	merchant, _ := testKeyPair(t)
	ecdsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	ecdsaDER, err := x509.MarshalPKCS8PrivateKey(ecdsaKey)
	if err != nil {
		t.Fatalf("marshal ecdsa key: %v", err)
	}
	ecdsaPublicDER, err := x509.MarshalPKIXPublicKey(&ecdsaKey.PublicKey)
	if err != nil {
		t.Fatalf("marshal ecdsa public key: %v", err)
	}

	cases := []struct {
		name string
		call func() error
	}{
		{name: "空私钥", call: func() error {
			_, err := ParseMerchantPrivateKey("   ")
			return err
		}},
		{name: "私钥不是 base64", call: func() error {
			_, err := ParseMerchantPrivateKey("not*base64*")
			return err
		}},
		{name: "私钥 PEM 损坏", call: func() error {
			_, err := ParseMerchantPrivateKey("-----BEGIN PRIVATE KEY-----\n")
			return err
		}},
		{name: "私钥是 ECDSA", call: func() error {
			_, err := ParseMerchantPrivateKey(base64DER(ecdsaDER))
			return err
		}},
		{name: "私钥是公钥 DER", call: func() error {
			pkcs1DER := x509.MarshalPKCS1PrivateKey(merchant)
			_, err := ParseMerchantPrivateKey(base64DER(pkcs1DER[1:]))
			return err
		}},
		{name: "公钥不是 base64", call: func() error {
			_, err := ParsePlatformPublicKey("$$$")
			return err
		}},
		{name: "公钥是 ECDSA", call: func() error {
			_, err := ParsePlatformPublicKey(base64DER(ecdsaPublicDER))
			return err
		}},
		{name: "公钥是私钥 DER", call: func() error {
			_, err := ParsePlatformPublicKey(pkcs1Base64(t, merchant))
			return err
		}},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			requireErrorIs(t, testCase.name, testCase.call(), ErrInvalidKey)
		})
	}
}

func TestNewSignerValidatesConfig(t *testing.T) {
	merchant, platform := testKeyPair(t)

	cases := []struct {
		name   string
		mutate func(*Config)
		want   error
	}{
		{name: "缺少 APIURL", mutate: func(cfg *Config) { cfg.APIURL = " " }, want: ErrMissingField},
		{name: "缺少 PID", mutate: func(cfg *Config) { cfg.PID = "" }, want: ErrMissingField},
		{name: "缺少商户私钥", mutate: func(cfg *Config) { cfg.MerchantPrivateKey = "" }, want: ErrMissingField},
		{name: "缺少平台公钥", mutate: func(cfg *Config) { cfg.PlatformPublicKey = "" }, want: ErrMissingField},
		{name: "缺少 PublicBaseURL", mutate: func(cfg *Config) { cfg.PublicBaseURL = "" }, want: ErrMissingField},
		{name: "商户私钥非法", mutate: func(cfg *Config) { cfg.MerchantPrivateKey = "not-a-key" }, want: ErrInvalidKey},
		{name: "平台公钥非法", mutate: func(cfg *Config) { cfg.PlatformPublicKey = "!!!" }, want: ErrInvalidKey},
		{name: "APIURL 协议非法", mutate: func(cfg *Config) { cfg.APIURL = "ftp://pay.example.com" }, want: ErrInvalidField},
		{name: "APIURL 缺少主机", mutate: func(cfg *Config) { cfg.APIURL = "https://" }, want: ErrInvalidField},
		{name: "PublicBaseURL 是相对路径", mutate: func(cfg *Config) { cfg.PublicBaseURL = "/c" }, want: ErrInvalidField},
		{name: "PublicBaseURL 带查询串", mutate: func(cfg *Config) { cfg.PublicBaseURL = "https://sub.example.com?x=1" }, want: ErrInvalidField},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := testConfig(t, merchant, &platform.PublicKey)
			testCase.mutate(&cfg)

			_, err := NewSigner(cfg)
			requireErrorIs(t, testCase.name, err, testCase.want)
		})
	}
}

func TestSignerNormalizesBaseURLs(t *testing.T) {
	signer := newSigner(t, func(cfg *Config) {
		cfg.APIURL = "https://pay.example.com///"
		cfg.PublicBaseURL = "https://sub.example.com/"
	})

	submitURL, err := signer.BuildSubmitURL()
	if err != nil {
		t.Fatalf("BuildSubmitURL: %v", err)
	}
	if submitURL != "https://pay.example.com/api/pay/submit" {
		t.Fatalf("submit url=%q", submitURL)
	}

	notifyURL, err := signer.BuildNotifyURL("api/pay/notify")
	if err != nil {
		t.Fatalf("BuildNotifyURL: %v", err)
	}
	if notifyURL != "https://sub.example.com/api/pay/notify" {
		t.Fatalf("notify url=%q", notifyURL)
	}
}

func TestNilSignerReturnsError(t *testing.T) {
	var signer *Signer

	if _, err := signer.BuildSubmitParams(SubmitRequest{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("BuildSubmitParams: %v", err)
	}
	if _, err := signer.Sign(nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Sign: %v", err)
	}
	if err := signer.Verify(nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Verify: %v", err)
	}
	if _, err := signer.ParseNotification(nil); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("ParseNotification: %v", err)
	}
	if _, err := signer.BuildSubmitURL(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("BuildSubmitURL: %v", err)
	}
}

func TestParseKeysAcceptRSAKeyMaterialIsRejectedByWrongParser(t *testing.T) {
	merchant, _ := testKeyPair(t)

	// 私钥 DER 不能当公钥解析，反之亦然：两条解析路径必须按各自格式拒绝。
	if _, err := ParsePlatformPublicKey(pkcs8Base64(t, merchant)); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("私钥 DER 被当作公钥接受: %v", err)
	}
	if _, err := ParseMerchantPrivateKey(pkixBase64(t, &merchant.PublicKey)); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("公钥 DER 被当作私钥接受: %v", err)
	}
}

// wrapLines 按固定宽度插入换行，模拟控制台或配置文件里的折行密钥。
func wrapLines(value string, width int) string {
	var builder strings.Builder
	for index := 0; index < len(value); index += width {
		end := index + width
		if end > len(value) {
			end = len(value)
		}
		builder.WriteString(value[index:end])
		builder.WriteByte('\n')
	}

	return builder.String()
}
