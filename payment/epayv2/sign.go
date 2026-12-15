package epayv2

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// CanonicalString 按易支付 v2 规则拼出待签名串。
//
// 规则：取全部非空参数，剔除 sign 与 sign_type，按键的 ASCII 升序拼 k=v，
// 用 & 连接并去掉末尾 &。值使用调用方给出的解码后原文，不做 URL 二次编码。
// 同名键出现多次时按传入顺序各拼一段，保证结果确定。
func CanonicalString(values url.Values) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		if key == "" || key == "sign" || key == "sign_type" {
			continue
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)

	var builder strings.Builder
	for _, key := range keys {
		for _, value := range values[key] {
			if value == "" {
				continue
			}
			if builder.Len() > 0 {
				builder.WriteByte('&')
			}
			builder.WriteString(key)
			builder.WriteByte('=')
			builder.WriteString(value)
		}
	}

	return builder.String()
}

// Sign 用商户私钥对参数签名，返回标准 Base64 的 SHA256withRSA 结果。
// 该方法不修改入参；需要写回参数请用 SignValues。
func (s *Signer) Sign(values url.Values) (string, error) {
	if s == nil || s.privateKey == nil {
		return "", ErrNotConfigured
	}

	digest := sha256.Sum256([]byte(CanonicalString(values)))
	signature, err := rsa.SignPKCS1v15(rand.Reader, s.privateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("epayv2: 生成请求签名失败: %w", err)
	}

	return base64.StdEncoding.EncodeToString(signature), nil
}

// SignValues 计算签名并写入 sign_type=RSA 与 sign。
func (s *Signer) SignValues(values url.Values) error {
	if values == nil {
		return fmt.Errorf("%w: 参数不能为空", ErrMissingField)
	}

	values.Set("sign_type", SignTypeRSA)
	signature, err := s.Sign(values)
	if err != nil {
		return err
	}
	values.Set("sign", signature)

	return nil
}

// Verify 用平台公钥校验收到的参数。
//
// 验签覆盖收到的全部非空字段（sign 与 sign_type 按协议剔除）。timestamp 只参与
// 验签，不做 ±300 秒的时效判定：是否接受旧通知由调用方决定。
func (s *Signer) Verify(values url.Values) error {
	if s == nil || s.platformKey == nil {
		return ErrNotConfigured
	}

	signText := strings.TrimSpace(values.Get("sign"))
	if signText == "" {
		return ErrMissingSign
	}
	if signType := strings.TrimSpace(values.Get("sign_type")); signType != "" && signType != SignTypeRSA {
		return fmt.Errorf("%w: %q", ErrUnsupportedSignType, signType)
	}

	// 表单解码会把 base64 里的 "+" 还原成空格；空格不是合法 base64 字符，
	// 这里还原后再解码，既兼容真实网关也不放行篡改。
	signature, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(signText, " ", "+"))
	if err != nil {
		return fmt.Errorf("%w: sign 不是合法 base64", ErrSignatureMismatch)
	}

	digest := sha256.Sum256([]byte(CanonicalString(values)))
	if err := rsa.VerifyPKCS1v15(s.platformKey, crypto.SHA256, digest[:], signature); err != nil {
		return ErrSignatureMismatch
	}

	return nil
}
