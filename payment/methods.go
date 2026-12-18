package payment

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Method 是一个可由付款人选择的支付方式。
//
// Type 是网关渠道代码，由管理员按网关已开通的通道填写；Label 是付款页上
// 展示的显示名。两者都由管理员配置，因此渲染时必须走 html/template 转义。
type Method struct {
	Type  string `json:"type"`
	Label string `json:"label"`
}

const (
	// MaxPaymentMethods 是管理员可配置的支付方式上限。
	MaxPaymentMethods = 10
	// MaxMethodTypeLength 是渠道代码的最大长度。
	MaxMethodTypeLength = 32
	// MaxMethodLabelRunes 是显示名的最大字符数（按 Unicode 字符计）。
	MaxMethodLabelRunes = 40
)

// ErrPaymentMethodInvalid 表示支付方式配置不合法。
// 调用方可用 errors.Is 区分“配置非法”和“读取失败”。
var ErrPaymentMethodInvalid = errors.New("payment: 支付方式配置无效")

var paymentMethodTypePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// NormalizeMethods 校验并规范化支付方式列表：去首尾空白、限量、去重检查、
// 字符集与显示名校验，返回新的切片，不修改调用方传入的数据。
func NormalizeMethods(methods []Method) ([]Method, error) {
	if len(methods) > MaxPaymentMethods {
		return nil, fmt.Errorf("%w: 最多 %d 项，收到 %d 项", ErrPaymentMethodInvalid, MaxPaymentMethods, len(methods))
	}

	normalized := make([]Method, 0, len(methods))
	seen := make(map[string]struct{}, len(methods))
	for index, method := range methods {
		paymentType := strings.TrimSpace(method.Type)
		label := strings.TrimSpace(method.Label)

		if !paymentMethodTypePattern.MatchString(paymentType) {
			return nil, fmt.Errorf("%w: 第 %d 项 type 不合法", ErrPaymentMethodInvalid, index+1)
		}
		if _, exists := seen[paymentType]; exists {
			return nil, fmt.Errorf("%w: 第 %d 项 type 重复", ErrPaymentMethodInvalid, index+1)
		}
		if err := validateMethodLabel(label); err != nil {
			return nil, fmt.Errorf("%w: 第 %d 项 %v", ErrPaymentMethodInvalid, index+1, err)
		}

		seen[paymentType] = struct{}{}
		normalized = append(normalized, Method{Type: paymentType, Label: label})
	}
	return normalized, nil
}

func validateMethodLabel(label string) error {
	runes := []rune(label)
	if len(runes) == 0 {
		return errors.New("label 不能为空")
	}
	if len(runes) > MaxMethodLabelRunes {
		return fmt.Errorf("label 最多 %d 个字符，收到 %d 个", MaxMethodLabelRunes, len(runes))
	}
	for _, r := range runes {
		if unicode.IsControl(r) {
			return errors.New("label 不能包含控制字符")
		}
	}
	return nil
}

// ParseMethods 解析库内保存的 JSON 文本。
// 空字符串表示没有配置列表，返回 (nil, nil)；损坏 JSON 或非法内容返回
// ErrPaymentMethodInvalid，调用方应回退到旧的单值配置并记 warn。
func ParseMethods(raw string) ([]Method, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}

	var methods []Method
	if err := json.Unmarshal([]byte(raw), &methods); err != nil {
		return nil, fmt.Errorf("%w: 解析失败: %v", ErrPaymentMethodInvalid, err)
	}
	return NormalizeMethods(methods)
}

// SerializeMethods 把支付方式序列化为紧凑 JSON；空列表存成空字符串，
// 与“未配置”共用同一种表示，避免读写时出现 "[]" 与 "" 两种空值。
func SerializeMethods(methods []Method) (string, error) {
	if len(methods) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(methods)
	if err != nil {
		return "", fmt.Errorf("%w: 序列化失败: %v", ErrPaymentMethodInvalid, err)
	}
	return string(raw), nil
}

// ValidateMethodType 校验渠道代码是否满足签名字段约束；空串合法，表示交给网关决定。
func ValidateMethodType(paymentType string) error {
	trimmed := strings.TrimSpace(paymentType)
	if trimmed == "" {
		return nil
	}
	if !paymentMethodTypePattern.MatchString(trimmed) {
		return fmt.Errorf("%w: type 只能包含 1-%d 位字母、数字、下划线或连字符", ErrPaymentMethodInvalid, MaxMethodTypeLength)
	}
	return nil
}

// ResolveMethods 计算付款页与建单使用的有效方式：配置列表优先；
// 列表为空且旧单值非空时，校验旧单值后视为唯一一项（旧配置没有显示名，用 type 原文）；
// 两者都空时返回 nil，交给网关决定。旧单值格式非法时返回 ErrPaymentMethodInvalid，
// 避免未经校验的值进入签名表单。
func ResolveMethods(configured []Method, legacyType string) ([]Method, error) {
	if len(configured) > 0 {
		resolved := make([]Method, len(configured))
		copy(resolved, configured)
		return resolved, nil
	}

	legacy := strings.TrimSpace(legacyType)
	if legacy == "" {
		return nil, nil
	}
	if !paymentMethodTypePattern.MatchString(legacy) {
		return nil, fmt.Errorf("%w: 旧配置 payment_type 格式不正确（仅允许 1-%d 位字母、数字、下划线或连字符）", ErrPaymentMethodInvalid, MaxMethodTypeLength)
	}
	return []Method{{Type: legacy, Label: legacy}}, nil
}
