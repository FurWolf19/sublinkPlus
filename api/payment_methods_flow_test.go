package api

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"sublink/database"
	"sublink/models"

	"github.com/gin-gonic/gin"
)

// 对应 spec.md AC7–AC19：付款页选项、建单前白名单校验、选择落库、
// 续付复用、过期重选、旧路由兼容与 XSS 转义。
// 实现不存在时无法编译（订单 PaymentType、CreateSubscriptionOrderWithPaymentType、
// PageData.Methods 等未定义）。

func payStartRequestWithMethod(t *testing.T, token, method string) *httptest.ResponseRecorder {
	t.Helper()

	gin.SetMode(gin.TestMode)
	form := url.Values{"token": {token}}
	if method != "" {
		form.Set("payment_method", method)
	}
	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/pay/start", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	ginContext, _ := gin.CreateTestContext(recorder)
	ginContext.Request = request
	PayStart(ginContext)
	return recorder
}

var (
	checkoutFormPattern      = regexp.MustCompile(`(?s)<form\b([^>]*)>(.*?)</form>`)
	checkoutInputPattern     = regexp.MustCompile(`(?s)<input\b([^>]*)>`)
	checkoutAttributePattern = regexp.MustCompile(`([a-zA-Z_:][-a-zA-Z0-9_:.]*)\s*=\s*"([^"]*)"`)
)

type checkoutForm struct {
	attrs  map[string]string
	inner  string
	inputs []map[string]string
}

func parseCheckoutAttributes(raw string) map[string]string {
	attrs := make(map[string]string)
	for _, match := range checkoutAttributePattern.FindAllStringSubmatch(raw, -1) {
		attrs[match[1]] = html.UnescapeString(match[2])
	}
	return attrs
}

func parseCheckoutForm(t *testing.T, body string) checkoutForm {
	t.Helper()

	forms := checkoutFormPattern.FindAllStringSubmatch(body, -1)
	if len(forms) != 1 {
		t.Fatalf("checkout forms=%d, want 1: %q", len(forms), body)
	}
	form := checkoutForm{
		attrs: parseCheckoutAttributes(forms[0][1]),
		inner: forms[0][2],
	}
	for _, match := range checkoutInputPattern.FindAllStringSubmatch(form.inner, -1) {
		form.inputs = append(form.inputs, parseCheckoutAttributes(match[1]))
	}
	return form
}

func checkoutSubmissionFields(form checkoutForm, selectedRadio string) url.Values {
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

// configureTwoMethods 配置 alipay + wxpay 两种方式，并返回商户密钥用于验签。
func configureTwoMethods(t *testing.T, legacyType string) paymentTestKeyPair {
	t.Helper()

	recorder := savePaymentSettingsWithMethods(t, legacyType, paymentMethodList(
		"alipay", "支付宝",
		"wxpay", "微信支付",
	))
	if recorder.Code != http.StatusOK {
		t.Fatalf("configure methods status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	merchant, _ := loadPaymentTestKeys(t)
	return merchant
}

func TestPayPageShowsMethodChoices(t *testing.T) {
	setupPayFlowTest(t)
	configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-page-multi", 100, 30*24*60*60, nil)
	recorder := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	body := recorder.Body.String()
	if got := strings.Count(body, `name="payment_method"`); got != 2 {
		t.Fatalf("payment_method inputs=%d, want 2: %q", got, body)
	}
	for _, want := range []string{`value="alipay"`, `value="wxpay"`, "支付宝", "微信支付", `action="/pay/start"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("payment page missing %q: %q", want, body)
		}
	}
	if strings.Contains(body, "checked") {
		t.Fatal("payment page preselects a method")
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("GET payment page created %d order(s), want 0", count)
	}

	form := parseCheckoutForm(t, body)
	if quote := `type="radio"`; strings.Count(form.inner, quote) != 2 {
		t.Fatalf("radios inside form=%d, want 2: %q", strings.Count(form.inner, quote), body)
	}
	if outside := strings.Replace(body, form.inner, "", 1); strings.Contains(outside, "payment_method") {
		t.Fatalf("payment_method control sits outside form: %q", body)
	}
	fields := checkoutSubmissionFields(form, "wxpay")
	if fields.Get("token") != share.Token || fields.Get("payment_method") != "wxpay" {
		t.Fatalf("form submission fields=%v, want token + payment_method=wxpay", fields)
	}
}

func TestPayPageSingleMethodAndLegacyFallback(t *testing.T) {
	t.Run("single configured method", func(t *testing.T) {
		setupPayFlowTest(t)
		recorder := savePaymentSettingsWithMethods(t, "", paymentMethodList("wxpay", "微信支付"))
		if recorder.Code != http.StatusOK {
			t.Fatalf("configure status=%d body=%s", recorder.Code, recorder.Body.String())
		}

		share := newPaidGateShare(t, "method-page-single", 100, 30*24*60*60, nil)
		body := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA).Body.String()
		if strings.Contains(body, `type="radio"`) {
			t.Fatalf("single method rendered as radio: %q", body)
		}
		if !strings.Contains(body, `name="payment_method" value="wxpay"`) {
			t.Fatalf("single method hidden field missing: %q", body)
		}
		if !strings.Contains(body, "微信支付") {
			t.Fatalf("single method label missing: %q", body)
		}
		form := parseCheckoutForm(t, body)
		fields := checkoutSubmissionFields(form, "")
		if fields.Get("token") != share.Token || fields.Get("payment_method") != "wxpay" {
			t.Fatalf("single method form fields=%v, want token + payment_method=wxpay", fields)
		}
	})

	t.Run("legacy payment type becomes one option", func(t *testing.T) {
		setupPayFlowTest(t)
		configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "alipay")

		share := newPaidGateShare(t, "method-page-legacy", 100, 30*24*60*60, nil)
		body := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA).Body.String()
		if !strings.Contains(body, `name="payment_method" value="alipay"`) {
			t.Fatalf("legacy payment type not rendered as an option: %q", body)
		}
		if strings.Contains(body, `type="radio"`) {
			t.Fatalf("legacy fallback rendered as radio: %q", body)
		}
		form := parseCheckoutForm(t, body)
		fields := checkoutSubmissionFields(form, "")
		if fields.Get("token") != share.Token || fields.Get("payment_method") != "alipay" {
			t.Fatalf("legacy fallback form fields=%v, want token + payment_method=alipay", fields)
		}
	})

	t.Run("nothing configured keeps gateway decision", func(t *testing.T) {
		setupPayFlowTest(t)
		configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

		share := newPaidGateShare(t, "method-page-none", 100, 30*24*60*60, nil)
		body := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA).Body.String()
		if strings.Contains(body, "payment_method") {
			t.Fatalf("page offers a method although none is configured: %q", body)
		}
		if !strings.Contains(body, "前往支付") {
			t.Fatalf("gateway decision button missing: %q", body)
		}
		form := parseCheckoutForm(t, body)
		fields := checkoutSubmissionFields(form, "")
		if fields.Get("token") != share.Token || fields.Has("payment_method") {
			t.Fatalf("gateway decision form fields=%v, want token only", fields)
		}
	})
}

func TestPayStartRequiresSelectionWithMultipleMethods(t *testing.T) {
	setupPayFlowTest(t)
	configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-start-missing", 500, 24*60*60, nil)
	recorder := payStartRequestWithMethod(t, share.Token, "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `name="payment_method"`) {
		t.Fatalf("missing-selection page does not offer methods: %q", body)
	}
	if strings.Contains(recorder.Body.String(), `action="https://pay.example.com`) {
		t.Fatal("missing selection still produced the gateway form")
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("missing selection created %d order(s), want 0", count)
	}
}

func TestPayStartRejectsUnconfiguredMethod(t *testing.T) {
	setupPayFlowTest(t)
	configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-start-unknown", 500, 24*60*60, nil)
	recorder := payStartRequestWithMethod(t, share.Token, "evil")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if strings.Contains(body, `action="https://pay.example.com`) {
		t.Fatal("invalid selection produced a gateway form")
	}
	if !strings.Contains(body, "支付方式") {
		t.Fatalf("invalid selection page is not readable: %q", body)
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("invalid selection created %d order(s), want 0", count)
	}
}

func TestPayStartRejectsSelectionWithoutConfiguredMethods(t *testing.T) {
	setupPayFlowTest(t)
	if recorder := savePaymentSettingsWithMethods(t, "", nil); recorder.Code != http.StatusOK {
		t.Fatalf("configure status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	share := newPaidGateShare(t, "method-start-noconfig", 500, 24*60*60, nil)
	recorder := payStartRequestWithMethod(t, share.Token, "alipay")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), `action="https://pay.example.com`) {
		t.Fatal("client-supplied method was signed although nothing is configured")
	}
	if count := countGateOrders(t, share.ID); count != 0 {
		t.Fatalf("selection without config created %d order(s), want 0", count)
	}
}

func TestPayStartUsesSelectedMethodInSignedForm(t *testing.T) {
	setupPayFlowTest(t)
	merchant := configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-start-selected", 500, 24*60*60, nil)
	recorder := payStartRequestWithMethod(t, share.Token, "wxpay")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	values := parseSubmitFields(t, recorder.Body.String())
	if values.Get("type") != "wxpay" {
		t.Fatalf("type=%q, want wxpay", values.Get("type"))
	}
	verifySubmitSignature(t, values, merchant.PublicKey)

	order := mustPendingGateOrder(t, share.ID)
	if order.PaymentType != "wxpay" {
		t.Fatalf("order payment_type=%q, want wxpay", order.PaymentType)
	}
}

func TestPayStartSingleMethodNeedsNoSelection(t *testing.T) {
	setupPayFlowTest(t)
	if recorder := savePaymentSettingsWithMethods(t, "", paymentMethodList("wxpay", "微信支付")); recorder.Code != http.StatusOK {
		t.Fatalf("configure status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	share := newPaidGateShare(t, "method-start-single", 500, 24*60*60, nil)
	recorder := payStartRequestWithMethod(t, share.Token, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	values := parseSubmitFields(t, recorder.Body.String())
	if values.Get("type") != "wxpay" {
		t.Fatalf("type=%q, want wxpay", values.Get("type"))
	}

	order := mustPendingGateOrder(t, share.ID)
	if order.PaymentType != "wxpay" {
		t.Fatalf("order payment_type=%q, want wxpay", order.PaymentType)
	}
}

func TestPayStartGatewayDecisionWhenNothingConfigured(t *testing.T) {
	t.Run("no list and no legacy type", func(t *testing.T) {
		setupPayFlowTest(t)
		configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

		share := newPaidGateShare(t, "method-start-gateway", 500, 24*60*60, nil)
		recorder := payStartRequestWithMethod(t, share.Token, "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		body := recorder.Body.String()
		if strings.Contains(body, `name="type"`) {
			t.Fatalf("gateway form contains a type field: %q", body)
		}
		order := mustPendingGateOrder(t, share.ID)
		if order.PaymentType != "" {
			t.Fatalf("order payment_type=%q, want empty", order.PaymentType)
		}
	})

	t.Run("legacy type only", func(t *testing.T) {
		setupPayFlowTest(t)
		configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "alipay")

		share := newPaidGateShare(t, "method-start-legacy", 500, 24*60*60, nil)
		recorder := payStartRequestWithMethod(t, share.Token, "")
		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		values := parseSubmitFields(t, recorder.Body.String())
		if values.Get("type") != "alipay" {
			t.Fatalf("type=%q, want alipay", values.Get("type"))
		}
		if order := mustPendingGateOrder(t, share.ID); order.PaymentType != "alipay" {
			t.Fatalf("order payment_type=%q, want alipay", order.PaymentType)
		}
	})
}

func TestPayStartResumeReusesStoredMethod(t *testing.T) {
	setupPayFlowTest(t)
	configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-start-resume", 500, 24*60*60, nil)
	first := payStartRequestWithMethod(t, share.Token, "alipay")
	if first.Code != http.StatusOK {
		t.Fatalf("first start status=%d body=%s", first.Code, first.Body.String())
	}
	order := mustPendingGateOrder(t, share.ID)

	second := payStartRequestWithMethod(t, share.Token, "")
	if second.Code != http.StatusOK {
		t.Fatalf("resume status=%d body=%s", second.Code, second.Body.String())
	}
	values := parseSubmitFields(t, second.Body.String())
	if values.Get("type") != "alipay" {
		t.Fatalf("resume type=%q, want the stored alipay", values.Get("type"))
	}

	reloaded := mustPendingGateOrder(t, share.ID)
	if reloaded.ID != order.ID {
		t.Fatalf("resume created a new order (%d -> %d)", order.ID, reloaded.ID)
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("order count=%d, want 1", count)
	}
}

func TestPayStartRejectsDifferentMethodOnPendingOrder(t *testing.T) {
	setupPayFlowTest(t)
	configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-start-conflict", 500, 24*60*60, nil)
	if recorder := payStartRequestWithMethod(t, share.Token, "alipay"); recorder.Code != http.StatusOK {
		t.Fatalf("seed start status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	order := mustPendingGateOrder(t, share.ID)

	recorder := payStartRequestWithMethod(t, share.Token, "wxpay")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), `action="https://pay.example.com`) {
		t.Fatal("conflicting selection produced a gateway form")
	}

	reloaded := mustPendingGateOrder(t, share.ID)
	if reloaded.PaymentType != "alipay" {
		t.Fatalf("order payment_type changed to %q after rejection", reloaded.PaymentType)
	}
	if reloaded.ID != order.ID {
		t.Fatalf("conflicting selection replaced the order (%d -> %d)", order.ID, reloaded.ID)
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("order count=%d, want 1", count)
	}
}

func TestPayStartExpiredOrderUsesNewSelection(t *testing.T) {
	setupPayFlowTest(t)
	configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-start-expired", 500, 24*60*60, nil)
	first := payStartRequestWithMethod(t, share.Token, "alipay")
	if first.Code != http.StatusOK {
		t.Fatalf("seed start status=%d body=%s", first.Code, first.Body.String())
	}
	oldOrder := mustPendingGateOrder(t, share.ID)
	if err := databaseSetOrderCreatedAt(t, oldOrder.ID, time.Now().Add(-models.OrderTTL-time.Minute)); err != nil {
		t.Fatalf("expire order: %v", err)
	}

	recorder := payStartRequestWithMethod(t, share.Token, "wxpay")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	values := parseSubmitFields(t, recorder.Body.String())
	if values.Get("type") != "wxpay" {
		t.Fatalf("type=%q, want wxpay", values.Get("type"))
	}

	closed, err := models.GetSubscriptionOrderByID(oldOrder.ID)
	if err != nil {
		t.Fatalf("reload old order: %v", err)
	}
	if closed.Status != models.OrderStatusClosed {
		t.Fatalf("old order status=%q, want closed", closed.Status)
	}
	fresh := mustPendingGateOrder(t, share.ID)
	if fresh.ID == oldOrder.ID {
		t.Fatal("expired order was reused")
	}
	if fresh.PaymentType != "wxpay" {
		t.Fatalf("new order payment_type=%q, want wxpay", fresh.PaymentType)
	}
	if count := countGateOrders(t, share.ID); count != 2 {
		t.Fatalf("order count=%d, want 2", count)
	}
}

func TestPayStartLegacyReturnRouteUsesStoredMethod(t *testing.T) {
	setupPayFlowTest(t)
	configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-legacy-route", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrderWithPaymentType(share, models.OrderSourcePublic, 0, "wxpay")
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	recorder := performPaymentRouteRequest(t, PayStart, http.MethodPost, "/pay/start", payStartParams(order, returnToken))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	values := parseSubmitFields(t, recorder.Body.String())
	if values.Get("type") != "wxpay" {
		t.Fatalf("type=%q, want wxpay", values.Get("type"))
	}
}

func TestPayStartLegacyReturnRouteWithAmbiguousConfigIs400(t *testing.T) {
	setupPayFlowTest(t)
	configureTwoMethods(t, "")

	share := newPaidGateShare(t, "method-legacy-ambiguous", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	recorder := performPaymentRouteRequest(t, PayStart, http.MethodPost, "/pay/start", payStartParams(order, returnToken))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `name="payment_method"`) {
		t.Fatalf("ambiguous route does not offer methods: %q", body)
	}
	if strings.Contains(body, `action="https://pay.example.com`) {
		t.Fatal("ambiguous route produced a gateway form")
	}

	reloaded, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if reloaded.PaymentType != "" {
		t.Fatalf("ambiguous route wrote payment_type=%q", reloaded.PaymentType)
	}
	if reloaded.Status != models.OrderStatusPending {
		t.Fatalf("ambiguous route changed order status to %q", reloaded.Status)
	}
}

func TestPayPageEscapesConfiguredMethodLabels(t *testing.T) {
	setupPayFlowTest(t)
	recorder := savePaymentSettingsWithMethods(t, "", paymentMethodList(
		"alipay", `<script>alert(1)</script>`,
		"wxpay", "微信支付",
	))
	if recorder.Code != http.StatusOK {
		t.Fatalf("configure status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	share := newPaidGateShare(t, "method-page-xss", 100, 30*24*60*60, nil)
	body := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA).Body.String()
	if strings.Contains(body, "<script>alert") {
		t.Fatalf("label was not escaped: %q", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("escaped label missing: %q", body)
	}
}

func TestPayPageToleratesCorruptStoredMethods(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "alipay")

	if err := models.SetSetting(paymentSettingPaymentMethods, "not-json"); err != nil {
		t.Fatalf("corrupt stored methods: %v", err)
	}

	share := newPaidGateShare(t, "method-page-corrupt", 100, 30*24*60*60, nil)
	recorder := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s, want 403 payment page", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if !strings.Contains(body, `name="payment_method" value="alipay"`) {
		t.Fatalf("corrupt list did not fall back to the legacy type: %q", body)
	}
	if !strings.Contains(body, "前往支付") {
		t.Fatalf("payment page missing submit button: %q", body)
	}
}

func TestPayStartRejectsInvalidLegacyPaymentTypeWithActionableError(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "ali pay")

	share := newPaidGateShare(t, "method-start-invalid-legacy", 500, 24*60*60, nil)
	page := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA)
	if page.Code != http.StatusForbidden {
		t.Fatalf("GET payment page status=%d body=%s", page.Code, page.Body.String())
	}
	if body := page.Body.String(); strings.Contains(body, `name="payment_method"`) || strings.Contains(body, "ali pay") {
		t.Fatalf("invalid legacy payment type was rendered: %q", body)
	}

	for _, selected := range []string{"", "ali pay"} {
		name := "without selection"
		if selected != "" {
			name = "with forged selection"
		}
		t.Run(name, func(t *testing.T) {
			recorder := payStartRequestWithMethod(t, share.Token, selected)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
			}
			body := recorder.Body.String()
			if strings.Contains(body, `action="https://pay.example.com`) {
				t.Fatalf("invalid legacy config still produced a gateway form: %q", body)
			}
			if strings.Contains(body, "ali pay") {
				t.Fatalf("invalid legacy value leaked into error page: %q", body)
			}
			for _, want := range []string{"支付方式", "管理员"} {
				if !strings.Contains(body, want) {
					t.Fatalf("error page missing actionable text %q: %q", want, body)
				}
			}
			if count := countGateOrders(t, share.ID); count != 0 {
				t.Fatalf("invalid legacy config created %d order(s), want 0", count)
			}
		})
	}

	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create legacy order: %v", err)
	}
	recorder := performPaymentRouteRequest(t, PayStart, http.MethodPost, "/pay/start", payStartParams(order, returnToken))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("legacy route status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
	}
	if body := recorder.Body.String(); strings.Contains(body, `action="https://pay.example.com`) || strings.Contains(body, "ali pay") {
		t.Fatalf("legacy route signed invalid legacy type: %q", body)
	}
	reloaded, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if reloaded.Status != models.OrderStatusPending || reloaded.PaymentType != "" {
		t.Fatalf("legacy route changed order: status=%q payment_type=%q", reloaded.Status, reloaded.PaymentType)
	}
}

func TestPayStartRejectsInvalidStoredOrderPaymentTypeBeforeSigning(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "method-start-invalid-stored", 500, 24*60*60, nil)
	order, returnToken, err := models.CreateSubscriptionOrder(share, models.OrderSourcePublic, 0)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if err := database.DB.Model(&models.SubscriptionOrder{}).
		Where("id = ?", order.ID).
		Update("payment_type", "bad type").Error; err != nil {
		t.Fatalf("corrupt stored payment_type: %v", err)
	}

	recorder := payStartRequestWithMethod(t, share.Token, "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s, want 400", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if strings.Contains(body, `action="https://pay.example.com`) {
		t.Fatalf("invalid stored payment_type was signed into gateway form: %q", body)
	}
	if strings.Contains(body, "bad type") {
		t.Fatalf("invalid stored payment_type leaked into error page: %q", body)
	}
	for _, want := range []string{"支付方式", "管理员"} {
		if !strings.Contains(body, want) {
			t.Fatalf("error page missing actionable text %q: %q", want, body)
		}
	}

	legacy := performPaymentRouteRequest(t, PayStart, http.MethodPost, "/pay/start", payStartParams(order, returnToken))
	if legacy.Code != http.StatusBadRequest {
		t.Fatalf("legacy route status=%d body=%s, want 400", legacy.Code, legacy.Body.String())
	}
	if strings.Contains(legacy.Body.String(), `action="https://pay.example.com`) {
		t.Fatalf("legacy route signed invalid stored payment_type: %q", legacy.Body.String())
	}
}
