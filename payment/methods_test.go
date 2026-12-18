package payment

import (
	"errors"
	"strings"
	"testing"
)

// 这些用例对应 spec.md 的 AC5、AC6、AC20 规则层部分：
// 管理员保存的支付方式必须被 trim、限量、去重并按白名单语义解析。
// 实现不存在时本文件无法编译（payment.Method / NormalizeMethods 等未定义），
// 这即是 TDD 的失败状态。

func validMethods(n int) []Method {
	methods := make([]Method, 0, n)
	for i := 0; i < n; i++ {
		methods = append(methods, Method{
			Type:  "method_" + string(rune('a'+i)),
			Label: "方式 " + string(rune('a'+i)),
		})
	}
	return methods
}

func TestNormalizeMethodsTrimsAndKeepsOrder(t *testing.T) {
	got, err := NormalizeMethods([]Method{
		{Type: " alipay ", Label: " 支付宝 "},
		{Type: "wxpay", Label: "微信支付"},
	})
	if err != nil {
		t.Fatalf("NormalizeMethods: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("len=%d, want 2", len(got))
	}
	if got[0].Type != "alipay" || got[0].Label != "支付宝" {
		t.Fatalf("first method not trimmed: %+v", got[0])
	}
	if got[1].Type != "wxpay" || got[1].Label != "微信支付" {
		t.Fatalf("order not preserved: %+v", got)
	}
}

func TestNormalizeMethodsAcceptsBoundaryValues(t *testing.T) {
	type32 := strings.Repeat("a", MaxMethodTypeLength)
	label40 := strings.Repeat("支", MaxMethodLabelRunes)

	got, err := NormalizeMethods([]Method{{Type: type32, Label: label40}})
	if err != nil {
		t.Fatalf("boundary values rejected: %v", err)
	}
	if got[0].Type != type32 || got[0].Label != label40 {
		t.Fatalf("boundary values changed: %+v", got[0])
	}

	if _, err := NormalizeMethods(validMethods(MaxPaymentMethods)); err != nil {
		t.Fatalf("%d methods rejected: %v", MaxPaymentMethods, err)
	}
}

func TestNormalizeMethodsRejectsInvalidEntries(t *testing.T) {
	cases := []struct {
		name    string
		methods []Method
	}{
		{name: "too many", methods: validMethods(MaxPaymentMethods + 1)},
		{name: "empty type", methods: []Method{{Type: "   ", Label: "支付宝"}}},
		{name: "space in type", methods: []Method{{Type: "ali pay", Label: "支付宝"}}},
		{name: "angle bracket in type", methods: []Method{{Type: "ali<script>", Label: "支付宝"}}},
		{name: "non ascii type", methods: []Method{{Type: "支付宝", Label: "支付宝"}}},
		{name: "type too long", methods: []Method{{Type: strings.Repeat("a", MaxMethodTypeLength+1), Label: "支付宝"}}},
		{name: "empty label", methods: []Method{{Type: "alipay", Label: "  "}}},
		{name: "label too long", methods: []Method{{Type: "alipay", Label: strings.Repeat("支", MaxMethodLabelRunes+1)}}},
		{name: "label control character", methods: []Method{{Type: "alipay", Label: "支付\n方式"}}},
		{name: "duplicate type", methods: []Method{{Type: "alipay", Label: "支付宝"}, {Type: " alipay ", Label: "重复"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NormalizeMethods(tc.methods); !errors.Is(err, ErrPaymentMethodInvalid) {
				t.Fatalf("err=%v, want ErrPaymentMethodInvalid", err)
			}
		})
	}
}

func TestParseMethodsHandlesStoredText(t *testing.T) {
	t.Run("empty means no list", func(t *testing.T) {
		methods, err := ParseMethods("")
		if err != nil {
			t.Fatalf("ParseMethods: %v", err)
		}
		if len(methods) != 0 {
			t.Fatalf("len=%d, want 0", len(methods))
		}
	})

	t.Run("empty json array", func(t *testing.T) {
		methods, err := ParseMethods("[]")
		if err != nil {
			t.Fatalf("ParseMethods: %v", err)
		}
		if len(methods) != 0 {
			t.Fatalf("len=%d, want 0", len(methods))
		}
	})

	t.Run("valid list", func(t *testing.T) {
		methods, err := ParseMethods(`[{"type":"alipay","label":"支付宝"},{"type":"wxpay","label":"微信支付"}]`)
		if err != nil {
			t.Fatalf("ParseMethods: %v", err)
		}
		if len(methods) != 2 || methods[0].Type != "alipay" || methods[1].Label != "微信支付" {
			t.Fatalf("unexpected methods: %+v", methods)
		}
	})

	t.Run("unknown fields ignored", func(t *testing.T) {
		methods, err := ParseMethods(`[{"type":"alipay","label":"支付宝","icon":"x"}]`)
		if err != nil {
			t.Fatalf("ParseMethods: %v", err)
		}
		if len(methods) != 1 || methods[0].Type != "alipay" {
			t.Fatalf("unexpected methods: %+v", methods)
		}
	})

	for _, raw := range []string{
		"not-json",
		`{"type":"alipay"}`,
		`[{"type":"alipay"}]`,
		`[{"type":"alipay","label":"支付宝"},{"type":"alipay","label":"重复"}]`,
	} {
		t.Run("rejects "+raw, func(t *testing.T) {
			if _, err := ParseMethods(raw); !errors.Is(err, ErrPaymentMethodInvalid) {
				t.Fatalf("err=%v, want ErrPaymentMethodInvalid", err)
			}
		})
	}
}

func TestSerializeMethodsRoundTrip(t *testing.T) {
	raw, err := SerializeMethods(nil)
	if err != nil {
		t.Fatalf("SerializeMethods(nil): %v", err)
	}
	if raw != "" {
		t.Fatalf("empty list stored as %q, want empty string", raw)
	}

	raw, err = SerializeMethods([]Method{{Type: "alipay", Label: "支付宝"}})
	if err != nil {
		t.Fatalf("SerializeMethods: %v", err)
	}
	if !strings.Contains(raw, `"type":"alipay"`) || !strings.Contains(raw, `"label":"支付宝"`) {
		t.Fatalf("serialized=%q", raw)
	}

	parsed, err := ParseMethods(raw)
	if err != nil {
		t.Fatalf("ParseMethods round trip: %v", err)
	}
	if len(parsed) != 1 || parsed[0].Label != "支付宝" {
		t.Fatalf("round trip lost data: %+v", parsed)
	}
}

func TestResolveMethodsPrefersListAndFallsBackToLegacy(t *testing.T) {
	t.Run("list wins over legacy", func(t *testing.T) {
		got, err := ResolveMethods([]Method{{Type: "wxpay", Label: "微信支付"}}, "alipay")
		if err != nil {
			t.Fatalf("ResolveMethods: %v", err)
		}
		if len(got) != 1 || got[0].Type != "wxpay" {
			t.Fatalf("got %+v, want wxpay only", got)
		}
	})

	t.Run("legacy becomes a single option", func(t *testing.T) {
		got, err := ResolveMethods(nil, " alipay ")
		if err != nil {
			t.Fatalf("ResolveMethods: %v", err)
		}
		if len(got) != 1 || got[0].Type != "alipay" || got[0].Label != "alipay" {
			t.Fatalf("got %+v, want single alipay option", got)
		}
	})

	t.Run("nothing configured", func(t *testing.T) {
		got, err := ResolveMethods(nil, "")
		if err != nil {
			t.Fatalf("ResolveMethods: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("got %+v, want empty", got)
		}
	})

	t.Run("invalid legacy is rejected", func(t *testing.T) {
		for _, legacy := range []string{"ali pay", "ali<script>", "支付宝", strings.Repeat("a", MaxMethodTypeLength+1)} {
			got, err := ResolveMethods(nil, legacy)
			if !errors.Is(err, ErrPaymentMethodInvalid) {
				t.Fatalf("legacy %q err=%v, want ErrPaymentMethodInvalid", legacy, err)
			}
			if len(got) != 0 {
				t.Fatalf("legacy %q resolved to %+v, want empty", legacy, got)
			}
		}
	})
}

func TestValidateMethodType(t *testing.T) {
	for _, valid := range []string{"", "alipay", "wx_pay", "method-1", strings.Repeat("a", MaxMethodTypeLength)} {
		if err := ValidateMethodType(valid); err != nil {
			t.Fatalf("ValidateMethodType(%q): %v", valid, err)
		}
	}
	for _, invalid := range []string{"ali pay", "ali<script>", "支付宝", strings.Repeat("a", MaxMethodTypeLength+1)} {
		if err := ValidateMethodType(invalid); !errors.Is(err, ErrPaymentMethodInvalid) {
			t.Fatalf("ValidateMethodType(%q) err=%v, want ErrPaymentMethodInvalid", invalid, err)
		}
	}
}

func TestResolveMethodsDoesNotMutateInput(t *testing.T) {
	configured := []Method{{Type: "alipay", Label: "支付宝"}}
	got, err := ResolveMethods(configured, "")
	if err != nil {
		t.Fatalf("ResolveMethods: %v", err)
	}
	got[0].Label = "changed"
	if configured[0].Label != "支付宝" {
		t.Fatal("ResolveMethods returned a slice sharing storage with the input")
	}
}
