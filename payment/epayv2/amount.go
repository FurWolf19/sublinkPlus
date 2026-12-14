package epayv2

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ParseAmountCents 把元字符串转换为分。
//
// 接受 "1"、"1.0"、"1.00" 这类写法（统一得到 100 分），首尾空白会被忽略；
// 拒绝空值、负数、正号、非数字、超过两位小数与超出 int64 范围的金额。
// 全程按十进制整数处理，不经过 float。
func ParseAmountCents(raw string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, fmt.Errorf("%w: 空值", ErrInvalidAmount)
	}
	if strings.HasPrefix(trimmed, "-") {
		return 0, fmt.Errorf("%w: 不支持负数 %q", ErrInvalidAmount, raw)
	}
	if strings.HasPrefix(trimmed, "+") {
		return 0, fmt.Errorf("%w: 不支持正号 %q", ErrInvalidAmount, raw)
	}

	whole, fraction, hasFraction := strings.Cut(trimmed, ".")
	if !isASCIIDigits(whole) {
		return 0, fmt.Errorf("%w: 整数部分不是数字 %q", ErrInvalidAmount, raw)
	}
	if hasFraction && (fraction == "" || len(fraction) > 2 || !isASCIIDigits(fraction)) {
		return 0, fmt.Errorf("%w: 小数部分必须是 1 到 2 位数字 %q", ErrInvalidAmount, raw)
	}

	wholeValue, err := strconv.ParseInt(whole, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: 整数部分超出范围 %q", ErrInvalidAmount, raw)
	}
	if wholeValue > (math.MaxInt64-99)/100 {
		return 0, fmt.Errorf("%w: 金额超出范围 %q", ErrInvalidAmount, raw)
	}

	cents := wholeValue * 100
	if hasFraction {
		cents += int64(fraction[0]-'0') * 10
		if len(fraction) == 2 {
			cents += int64(fraction[1] - '0')
		}
	}

	return cents, nil
}

// FormatAmountCents 把分格式化为固定两位小数的元字符串，例如 100 → "1.00"。
func FormatAmountCents(cents int64) (string, error) {
	if cents < 0 {
		return "", fmt.Errorf("%w: 不支持负数 %d", ErrInvalidAmount, cents)
	}

	return fmt.Sprintf("%d.%02d", cents/100, cents%100), nil
}

func isASCIIDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}

	return true
}
