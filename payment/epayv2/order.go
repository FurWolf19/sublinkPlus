package epayv2

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const (
	outTradeNoPrefix      = "SL"
	outTradeNoMaxLength   = 150
	outTradeNoTimeLayout  = "20060102150405"
	outTradeNoRandomBytes = 12
)

var outTradeNoPattern = regexp.MustCompile(`^[a-zA-Z0-9._\-|]+$`)

// NewOutTradeNo 生成商户订单号：前缀 SL + UTC 时间（秒）+ 12 字节加密随机串（hex）。
//
// 订单号只用于网关对账，不包含订阅 token。
func NewOutTradeNo() (string, error) {
	return newOutTradeNo(time.Now(), rand.Reader)
}

// newOutTradeNo 是 NewOutTradeNo 的注入版本，便于测试固定时间与随机源。
func newOutTradeNo(now time.Time, random io.Reader) (string, error) {
	if random == nil {
		return "", fmt.Errorf("%w: 随机源不能为空", ErrInvalidOutTradeNo)
	}

	buffer := make([]byte, outTradeNoRandomBytes)
	if _, err := io.ReadFull(random, buffer); err != nil {
		return "", fmt.Errorf("epayv2: 读取订单号随机源失败: %w", err)
	}

	outTradeNo := outTradeNoPrefix + now.UTC().Format(outTradeNoTimeLayout) + hex.EncodeToString(buffer)
	if err := validateOutTradeNo(outTradeNo); err != nil {
		return "", err
	}

	return outTradeNo, nil
}

// validateOutTradeNo 校验调用方给定的订单号：非空、不超过 150 字符、
// 只含字母数字与 . _ - |。
func validateOutTradeNo(value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%w: out_trade_no", ErrMissingField)
	}
	if value != strings.TrimSpace(value) {
		return fmt.Errorf("%w: 不能包含首尾空白 %q", ErrInvalidOutTradeNo, value)
	}
	if len(value) > outTradeNoMaxLength {
		return fmt.Errorf("%w: 长度 %d 超过 %d", ErrInvalidOutTradeNo, len(value), outTradeNoMaxLength)
	}
	if !outTradeNoPattern.MatchString(value) {
		return fmt.Errorf("%w: 只允许字母、数字与 . _ - | %q", ErrInvalidOutTradeNo, value)
	}

	return nil
}
