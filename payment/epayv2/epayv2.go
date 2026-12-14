// Package epayv2 实现易支付（epay）v2 的签名、验签、金额与订单号工具。
//
// 该包只做协议适配，不发网络请求、不读写数据库、不依赖第三方库：
// 后续服务层用 Configuration 构造 Signer，再用 BuildSubmitParams 取得表单参数，
// 用 ParseNotification 解析网关通知或浏览器回跳。
//
// 规范串按易支付 v2 约定构造：取全部非空参数，剔除 sign 与 sign_type，
// 按键的 ASCII 升序拼 k=v，用 & 连接；签名算法为 SHA256withRSA（PKCS#1 v1.5），
// 结果用标准 Base64 编码。
package epayv2

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

// 协议常量。
const (
	// SignTypeRSA 是易支付 v2 唯一支持的签名类型。
	SignTypeRSA = "RSA"
	// SubmitPath 是网关的收单入口路径。
	SubmitPath = "/api/pay/submit"
)

// 可判别的错误。调用方用 errors.Is 区分“缺字段”“密钥非法”“验签失败”等状态。
var (
	ErrMissingField        = errors.New("epayv2: 缺少必填字段")
	ErrInvalidField        = errors.New("epayv2: 字段格式无效")
	ErrInvalidKey          = errors.New("epayv2: 密钥格式无效")
	ErrInvalidAmount       = errors.New("epayv2: 金额格式无效")
	ErrInvalidOutTradeNo   = errors.New("epayv2: 订单号格式无效")
	ErrMissingSign         = errors.New("epayv2: 缺少 sign")
	ErrMissingSignType     = errors.New("epayv2: 缺少 sign_type")
	ErrUnsupportedSignType = errors.New("epayv2: 不支持的 sign_type")
	ErrSignatureMismatch   = errors.New("epayv2: 签名校验失败")
	ErrNotConfigured       = errors.New("epayv2: 签名器未初始化")
)

// Config 是易支付 v2 的商户配置。
//
// APIURL 与 PublicBaseURL 是基地址，允许带尾斜杠；PaymentType 可选，
// 用于在提交参数里附带默认支付方式（如 alipay、wxpay）。
type Config struct {
	APIURL             string
	PID                string
	MerchantPrivateKey string
	PlatformPublicKey  string
	PublicBaseURL      string
	PaymentType        string
}

// Validate 检查必填项与密钥格式之外的基本约束。
//
// 密钥能否解析由 NewSigner 判定，这里只校验非空与基地址是否可用。
func (c Config) Validate() error {
	required := []struct {
		field string
		value string
	}{
		{"api_url", c.APIURL},
		{"pid", c.PID},
		{"merchant_private_key", c.MerchantPrivateKey},
		{"platform_public_key", c.PlatformPublicKey},
		{"public_base_url", c.PublicBaseURL},
	}
	for _, item := range required {
		if strings.TrimSpace(item.value) == "" {
			return fmt.Errorf("%w: %s", ErrMissingField, item.field)
		}
	}

	for _, item := range []struct {
		field string
		value string
	}{
		{"api_url", c.APIURL},
		{"public_base_url", c.PublicBaseURL},
	} {
		if _, err := normalizeBaseURL(item.value); err != nil {
			return fmt.Errorf("%w: %s %v", ErrInvalidField, item.field, err)
		}
	}

	return nil
}

// Signer 持有解析后的密钥，提供签名、验签与请求参数构造能力。
type Signer struct {
	pid           string
	paymentType   string
	apiBaseURL    string
	publicBaseURL string
	privateKey    *rsa.PrivateKey
	platformKey   *rsa.PublicKey
}

// NewSigner 解析配置里的商户私钥与平台公钥。
func NewSigner(cfg Config) (*Signer, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	privateKey, err := ParseMerchantPrivateKey(cfg.MerchantPrivateKey)
	if err != nil {
		return nil, fmt.Errorf("merchant_private_key: %w", err)
	}
	platformKey, err := ParsePlatformPublicKey(cfg.PlatformPublicKey)
	if err != nil {
		return nil, fmt.Errorf("platform_public_key: %w", err)
	}

	apiBaseURL, err := normalizeBaseURL(cfg.APIURL)
	if err != nil {
		return nil, fmt.Errorf("%w: api_url %v", ErrInvalidField, err)
	}
	publicBaseURL, err := normalizeBaseURL(cfg.PublicBaseURL)
	if err != nil {
		return nil, fmt.Errorf("%w: public_base_url %v", ErrInvalidField, err)
	}

	return &Signer{
		pid:           strings.TrimSpace(cfg.PID),
		paymentType:   strings.TrimSpace(cfg.PaymentType),
		apiBaseURL:    apiBaseURL,
		publicBaseURL: publicBaseURL,
		privateKey:    privateKey,
		platformKey:   platformKey,
	}, nil
}

// ParseMerchantPrivateKey 解析商户私钥，支持 base64 DER 的 PKCS#8 与 PKCS#1，
// 以及带 PEM 头的形式。PEM 头可省略。
func ParseMerchantPrivateKey(raw string) (*rsa.PrivateKey, error) {
	der, err := decodeKeyMaterial(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: 商户私钥 %v", ErrInvalidKey, err)
	}

	if parsed, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		key, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("%w: 商户私钥不是 RSA 私钥", ErrInvalidKey)
		}
		return key, nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key, nil
	}

	return nil, fmt.Errorf("%w: 商户私钥既不是 PKCS#8 也不是 PKCS#1", ErrInvalidKey)
}

// ParsePlatformPublicKey 解析平台公钥，支持 base64 DER 的 PKIX 与 PKCS#1，
// 以及带 PEM 头的形式。PEM 头可省略。
func ParsePlatformPublicKey(raw string) (*rsa.PublicKey, error) {
	der, err := decodeKeyMaterial(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: 平台公钥 %v", ErrInvalidKey, err)
	}

	if parsed, err := x509.ParsePKIXPublicKey(der); err == nil {
		key, ok := parsed.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("%w: 平台公钥不是 RSA 公钥", ErrInvalidKey)
		}
		return key, nil
	}
	if key, err := x509.ParsePKCS1PublicKey(der); err == nil {
		return key, nil
	}

	return nil, fmt.Errorf("%w: 平台公钥既不是 PKIX 也不是 PKCS#1", ErrInvalidKey)
}

// decodeKeyMaterial 把可选的 PEM 头剥离，再按 base64 解出 DER。
func decodeKeyMaterial(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: 空值", ErrMissingField)
	}

	if strings.Contains(trimmed, "-----BEGIN") {
		block, _ := pem.Decode([]byte(trimmed))
		if block == nil {
			return nil, fmt.Errorf("%w: PEM 解析失败", ErrInvalidKey)
		}
		return block.Bytes, nil
	}

	compact := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, trimmed)
	if der, err := base64.StdEncoding.DecodeString(compact); err == nil {
		return der, nil
	}
	if der, err := base64.RawStdEncoding.DecodeString(compact); err == nil {
		return der, nil
	}

	return nil, fmt.Errorf("%w: 不是合法的 base64 或 PEM", ErrInvalidKey)
}

// normalizeBaseURL 校验并规范化基地址：只接受 http/https 绝对地址，去掉尾斜杠。
func normalizeBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: 无法解析 %q", ErrInvalidField, raw)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("%w: 只支持 http/https %q", ErrInvalidField, raw)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("%w: 缺少主机 %q", ErrInvalidField, raw)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", fmt.Errorf("%w: 不能带查询串或片段 %q", ErrInvalidField, raw)
	}

	return strings.TrimRight(trimmed, "/"), nil
}

// joinPath 把服务端给定的相对路径接到基地址上。
//
// 调用方只允许传路径，不允许传完整 URL：通知与回跳地址必须由服务端决定，
// 不能被请求参数覆盖。
func joinPath(base, path string) (string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", fmt.Errorf("%w: 路径", ErrMissingField)
	}
	if strings.Contains(trimmed, "://") || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("%w: 只接受相对路径 %q", ErrInvalidField, path)
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}

	return base + trimmed, nil
}
