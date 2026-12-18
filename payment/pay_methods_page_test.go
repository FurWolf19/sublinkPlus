package payment

import (
	"strings"
	"testing"
)

// 对应 spec.md AC7、AC8、AC19：付款页按配置渲染单选、单选回退、无配置兼容，
// 并对管理员填写的 label 做 HTML 转义。实现不存在时本文件无法编译
// （PageData.Methods 未定义）。

func renderPayPage(t *testing.T, methods []Method) string {
	t.Helper()

	body, err := Render("pay.html", PageData{
		Title:        "订阅付款",
		Heading:      "完成支付后订阅生效",
		Message:      "该链接需要付费订阅后使用。",
		Amount:       "19.90",
		DurationDays: 30,
		StartURL:     "/pay/start",
		StartToken:   "share-token",
		Methods:      methods,
	})
	if err != nil {
		t.Fatalf("render pay.html: %v", err)
	}
	return string(body)
}

func countOccurrences(body, needle string) int {
	return strings.Count(body, needle)
}

func TestPayPageRendersOneRadioPerMethod(t *testing.T) {
	body := renderPayPage(t, []Method{
		{Type: "alipay", Label: "支付宝"},
		{Type: "wxpay", Label: "微信支付"},
	})

	if got := countOccurrences(body, `name="payment_method"`); got != 2 {
		t.Fatalf("payment_method fields=%d, want 2: %q", got, body)
	}
	if got := countOccurrences(body, `type="radio"`); got != 2 {
		t.Fatalf("radio inputs=%d, want 2: %q", got, body)
	}
	for _, want := range []string{`value="alipay"`, `value="wxpay"`, "支付宝", "微信支付", `action="/pay/start"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("page missing %q: %q", want, body)
		}
	}
	if strings.Contains(body, "checked") {
		t.Fatalf("page preselects a method: %q", body)
	}
	if countOccurrences(body, "required") < 2 {
		t.Fatalf("radio group is not marked required: %q", body)
	}
}

func TestPayPageSingleMethodUsesHiddenField(t *testing.T) {
	body := renderPayPage(t, []Method{{Type: "wxpay", Label: "微信支付"}})

	if strings.Contains(body, `type="radio"`) {
		t.Fatalf("single option rendered as radio: %q", body)
	}
	if !strings.Contains(body, `name="payment_method" value="wxpay"`) {
		t.Fatalf("single option hidden field missing: %q", body)
	}
	if !strings.Contains(body, "微信支付") {
		t.Fatalf("single option label missing: %q", body)
	}
	if !strings.Contains(body, "前往支付") {
		t.Fatalf("submit button changed: %q", body)
	}
}

func TestPayPageWithoutMethodsKeepsGatewayDecisionPath(t *testing.T) {
	body := renderPayPage(t, nil)

	if strings.Contains(body, "payment_method") {
		t.Fatalf("page sends a method although none is configured: %q", body)
	}
	if !strings.Contains(body, "前往支付") {
		t.Fatalf("submit button missing: %q", body)
	}
	if !strings.Contains(body, "¥19.90") {
		t.Fatalf("amount missing: %q", body)
	}
}

func TestPayPageEscapesMethodLabels(t *testing.T) {
	body := renderPayPage(t, []Method{
		{Type: "alipay", Label: `<script>alert(1)</script>`},
		{Type: "wxpay", Label: `支付"方式`},
	})

	if strings.Contains(body, "<script>alert") {
		t.Fatalf("label was not escaped: %q", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("escaped label missing: %q", body)
	}
}

func TestPayPageMethodTypesStayInFormValues(t *testing.T) {
	body := renderPayPage(t, []Method{{Type: "wxpay", Label: "微信支付"}})

	if strings.Contains(body, `name="type"`) {
		t.Fatalf("page exposes a gateway type field: %q", body)
	}
	if !strings.Contains(body, `name="token" value="share-token"`) {
		t.Fatalf("share token field missing: %q", body)
	}
}
