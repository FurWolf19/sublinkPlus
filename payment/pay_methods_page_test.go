package payment

import (
	"html"
	"net/url"
	"regexp"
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

var (
	formElementPattern     = regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`)
	inputElementPattern    = regexp.MustCompile(`(?s)<input\b([^>]*)>`)
	fieldsetElementPattern = regexp.MustCompile(`(?s)<fieldset\b[^>]*>.*?</fieldset>`)
	inputAttributePattern  = regexp.MustCompile(`([a-zA-Z_:][-a-zA-Z0-9_:.]*)(?:\s*=\s*"([^"]*)")?`)
)

type parsedPayForm struct {
	attrs  map[string]string
	inner  string
	inputs []map[string]string
}

func parseHTMLAttributes(raw string) map[string]string {
	attrs := make(map[string]string)
	for _, match := range inputAttributePattern.FindAllStringSubmatch(raw, -1) {
		attrs[match[1]] = html.UnescapeString(match[2])
	}
	return attrs
}

func parseSubmittedPayForm(t *testing.T, body string) parsedPayForm {
	t.Helper()

	forms := formElementPattern.FindAllStringSubmatch(body, -1)
	if len(forms) != 1 {
		t.Fatalf("forms=%d, want 1: %q", len(forms), body)
	}
	form := parsedPayForm{
		attrs: parseHTMLAttributes(forms[0][1]),
		inner: forms[0][2],
	}
	for _, match := range inputElementPattern.FindAllStringSubmatch(form.inner, -1) {
		form.inputs = append(form.inputs, parseHTMLAttributes(match[1]))
	}
	return form
}

// browserFormFields 只取实际会随表单提交的字段：radio 仅在选中时提交。
func browserFormFields(form parsedPayForm, selectedRadio string) url.Values {
	values := url.Values{}
	for _, input := range form.inputs {
		name := input["name"]
		if name == "" {
			continue
		}
		switch input["type"] {
		case "submit", "button", "reset", "image":
			continue
		case "radio":
			if selectedRadio != "" && input["value"] == selectedRadio {
				values.Add(name, input["value"])
			}
			continue
		default:
			values.Add(name, input["value"])
		}
	}
	return values
}

func TestPayPageMethodControlsInsideSubmittedForm(t *testing.T) {
	cases := []struct {
		name         string
		methods      []Method
		selectRadio  string
		wantMethod   string
		wantRadios   int
		wantFieldSet bool
	}{
		{
			name: "multiple methods post selected radio",
			methods: []Method{
				{Type: "alipay", Label: "支付宝"},
				{Type: "wxpay", Label: "微信支付"},
			},
			selectRadio:  "wxpay",
			wantMethod:   "wxpay",
			wantRadios:   2,
			wantFieldSet: true,
		},
		{
			name:         "single method posts hidden field",
			methods:      []Method{{Type: "wxpay", Label: "微信支付"}},
			wantMethod:   "wxpay",
			wantRadios:   0,
			wantFieldSet: true,
		},
		{
			name:         "no methods keeps token-only form",
			methods:      nil,
			wantMethod:   "",
			wantRadios:   0,
			wantFieldSet: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := renderPayPage(t, tc.methods)
			form := parseSubmittedPayForm(t, body)
			if form.attrs["method"] != "post" {
				t.Fatalf("form method=%q: %q", form.attrs["method"], body)
			}
			if form.attrs["action"] != "/pay/start" {
				t.Fatalf("form action=%q: %q", form.attrs["action"], body)
			}

			radioCount := 0
			for _, input := range form.inputs {
				if input["type"] == "radio" && input["name"] == "payment_method" {
					radioCount++
					if _, ok := input["required"]; !ok {
						t.Fatalf("radio missing required inside form: %q", body)
					}
				}
			}
			if radioCount != tc.wantRadios {
				t.Fatalf("radios inside form=%d, want %d: %q", radioCount, tc.wantRadios, body)
			}

			fieldsets := fieldsetElementPattern.FindAllString(body, -1)
			if tc.wantFieldSet {
				if len(fieldsets) != 1 || !strings.Contains(form.inner, fieldsets[0]) {
					t.Fatalf("payment method fieldset is not inside submitted form: %q", body)
				}
			} else if len(fieldsets) != 0 {
				t.Fatalf("unexpected method fieldset: %q", body)
			}

			// 表单外的 payment_method 不会随提交发送，必须不存在。
			if outside := strings.Replace(body, form.inner, "", 1); strings.Contains(outside, "payment_method") {
				t.Fatalf("payment_method control sits outside the form: %q", body)
			}

			values := browserFormFields(form, tc.selectRadio)
			if values.Get("token") != "share-token" {
				t.Fatalf("submitted token=%q, fields=%v", values.Get("token"), values)
			}
			if values.Get("payment_method") != tc.wantMethod {
				t.Fatalf("submitted payment_method=%q, want %q, fields=%v, body=%q",
					values.Get("payment_method"), tc.wantMethod, values, body)
			}
			if tc.wantMethod == "" && len(values) != 1 {
				t.Fatalf("token-only form submitted extra fields: %v", values)
			}

			if tc.wantRadios > 0 {
				unselected := browserFormFields(form, "")
				if unselected.Get("payment_method") != "" {
					t.Fatalf("unselected radio group submits payment_method: %v", unselected)
				}
			}
		})
	}
}
