package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"sublink/models"

	"github.com/gin-gonic/gin"
)

// 付款页点支付后未付款返回时，确认页必须能继续发起支付：
// 复用同一个待支付订单、重新提交网关、换发返回票据，不能新建订单也不能重复延期。
// 旧回跳链接换票据后失效；异步通知仍按订单号到账，所以这里只验证票据与订单状态。

var backToSubscriptionAnchor = regexp.MustCompile(`<a[^>]*>\s*返回订阅页面\s*</a>`)

func htmlSnippet(body string) string {
	main := body
	if index := strings.Index(body, "<main>"); index >= 0 {
		main = body[index:]
	}
	if index := strings.Index(main, "</main>"); index >= 0 {
		main = main[:index+len("</main>")]
	}
	if len(main) > 600 {
		main = main[:600] + "…"
	}
	return main
}

func assertResumePaymentMarkup(t *testing.T, body, shareToken, label string) {
	t.Helper()

	if !strings.Contains(body, "等待支付确认") {
		t.Fatalf("%s: 不是确认页: %q", label, htmlSnippet(body))
	}
	if !strings.Contains(body, `id="resume-payment"`) {
		t.Fatalf("%s: 确认页缺少继续支付入口 id=\"resume-payment\": %q", label, htmlSnippet(body))
	}
	if !strings.Contains(body, `action="/pay/start"`) {
		t.Fatalf("%s: 继续支付没有 POST 到 /pay/start: %q", label, htmlSnippet(body))
	}
	if !strings.Contains(body, `name="token" value="`+shareToken+`"`) {
		t.Fatalf("%s: 继续支付表单缺少订阅 token: %q", label, htmlSnippet(body))
	}
	if backToSubscriptionAnchor.MatchString(body) {
		t.Fatalf("%s: 确认页仍显示无效的「返回订阅页面」入口: %q", label, htmlSnippet(body))
	}
}

func TestPendingPaymentPageOffersResumePayment(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-resume-page", 500, 24*60*60, nil)
	first := payStartFormRequest(t, share.Token)
	if first.Code != http.StatusOK {
		t.Fatalf("first POST status=%d body=%s", first.Code, first.Body.String())
	}
	order := mustPendingGateOrder(t, share.ID)
	returnToken := returnTokenFromSubmitBody(t, first.Body.String())

	returned := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(order, returnToken))
	assertResumePaymentMarkup(t, returned.Body.String(), share.Token, "gateway return")
	if !strings.Contains(returned.Body.String(), "/pay/status/"+order.OutTradeNo+"/"+returnToken) {
		t.Fatalf("确认页丢了手动刷新用的状态地址: %q", returned.Body.String())
	}

	gate := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA)
	assertResumePaymentMarkup(t, gate.Body.String(), share.Token, "share gate")
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("确认页改变了订单数量: %d", count)
	}
}

func TestResumePaymentResubmitsGatewayAndRotatesReturnToken(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-resume-rotate", 990, 30*24*60*60, nil)
	first := payStartFormRequest(t, share.Token)
	if first.Code != http.StatusOK {
		t.Fatalf("first POST status=%d body=%s", first.Code, first.Body.String())
	}
	order := mustPendingGateOrder(t, share.ID)
	firstToken := returnTokenFromSubmitBody(t, first.Body.String())
	if !order.VerifyReturnToken(firstToken) {
		t.Fatal("首次提交表单的票据与订单不符")
	}

	second := payStartFormRequest(t, share.Token)
	if second.Code != http.StatusOK {
		t.Fatalf("第二次 POST status=%d body=%s", second.Code, second.Body.String())
	}
	if !strings.Contains(second.Body.String(), `action="https://pay.example.com/api/pay/submit"`) {
		t.Fatalf("继续支付没有重新提交网关: %q", second.Body.String())
	}
	secondFields := parseSubmitFields(t, second.Body.String())
	if secondFields.Get("out_trade_no") != order.OutTradeNo {
		t.Fatalf("继续支付换了订单号: %q, want %q", secondFields.Get("out_trade_no"), order.OutTradeNo)
	}
	secondToken := returnTokenFromSubmitBody(t, second.Body.String())
	if secondToken == firstToken {
		t.Fatal("继续支付复用了旧返回票据，旧回跳链接仍然可用")
	}

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending {
		t.Fatalf("订单状态 = %q, want pending", stored.Status)
	}
	if !stored.VerifyReturnToken(secondToken) {
		t.Fatal("新返回票据未落库")
	}
	if stored.VerifyReturnToken(firstToken) {
		t.Fatal("旧返回票据在轮换后仍然有效")
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("继续支付创建了额外订单: %d", count)
	}
	reloadedShare, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloadedShare.PaidUntil != nil {
		t.Fatalf("继续支付提前发放了有效期: %v", reloadedShare.PaidUntil)
	}

	oldReturn := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(order, firstToken))
	if oldReturn.Code != http.StatusNotFound {
		t.Fatalf("旧回跳链接 status=%d body=%s, want 404", oldReturn.Code, oldReturn.Body.String())
	}

	newReturn := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(order, secondToken))
	if newReturn.Code != http.StatusOK {
		t.Fatalf("新回跳链接 status=%d body=%s", newReturn.Code, newReturn.Body.String())
	}
	assertResumePaymentMarkup(t, newReturn.Body.String(), share.Token, "new return token")
	if !strings.Contains(newReturn.Body.String(), "/pay/status/"+stored.OutTradeNo+"/"+secondToken) {
		t.Fatalf("新回跳确认页使用了旧票据: %q", newReturn.Body.String())
	}
}

func TestResumePaymentAfterPaidShowsSuccess(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-resume-paid", 500, 24*60*60, nil)
	first := payStartFormRequest(t, share.Token)
	if first.Code != http.StatusOK {
		t.Fatalf("first POST status=%d body=%s", first.Code, first.Body.String())
	}
	order := mustPendingGateOrder(t, share.ID)
	if _, err := order.ConfirmPaid("trade-resume-paid", time.Now()); err != nil {
		t.Fatalf("confirm paid: %v", err)
	}

	second := payStartFormRequest(t, share.Token)
	if second.Code != http.StatusOK {
		t.Fatalf("second POST status=%d body=%s", second.Code, second.Body.String())
	}
	body := second.Body.String()
	if !strings.Contains(body, "https://sub.example.com/c?token="+share.Token) {
		t.Fatalf("已支付后继续支付没有展示订阅入口: %q", body)
	}
	if strings.Contains(body, "/api/pay/submit") {
		t.Fatal("已支付订单仍生成了网关表单")
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("已支付后继续支付创建了订单: %d", count)
	}
}

func TestResumePaymentAfterTTLClosesOldOrderAndCreatesNew(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-resume-expired", 500, 24*60*60, nil)
	first := payStartFormRequest(t, share.Token)
	if first.Code != http.StatusOK {
		t.Fatalf("first POST status=%d body=%s", first.Code, first.Body.String())
	}
	oldOrder := mustPendingGateOrder(t, share.ID)
	oldToken := returnTokenFromSubmitBody(t, first.Body.String())
	if err := databaseSetOrderCreatedAt(t, oldOrder.ID, time.Now().Add(-models.OrderTTL-time.Minute)); err != nil {
		t.Fatalf("expire order: %v", err)
	}

	second := payStartFormRequest(t, share.Token)
	if second.Code != http.StatusOK {
		t.Fatalf("second POST status=%d body=%s", second.Code, second.Body.String())
	}
	if !strings.Contains(second.Body.String(), `action="https://pay.example.com/api/pay/submit"`) {
		t.Fatalf("过期后继续支付没有生成网关表单: %q", second.Body.String())
	}
	newFields := parseSubmitFields(t, second.Body.String())
	if newFields.Get("out_trade_no") == oldOrder.OutTradeNo {
		t.Fatal("过期订单被复用，未创建新订单")
	}
	if count := countGateOrders(t, share.ID); count != 2 {
		t.Fatalf("订单数量 = %d, want 2（旧单关闭 + 新单）", count)
	}

	storedOld, err := models.GetSubscriptionOrderByID(oldOrder.ID)
	if err != nil {
		t.Fatalf("reload old order: %v", err)
	}
	if storedOld.Status != models.OrderStatusClosed {
		t.Fatalf("旧订单状态 = %q, want closed", storedOld.Status)
	}
	newOrder, err := models.GetPendingSubscriptionOrderByShareID(share.ID)
	if err != nil {
		t.Fatalf("load new pending order: %v", err)
	}
	if newOrder.OutTradeNo != newFields.Get("out_trade_no") {
		t.Fatalf("新订单号 = %q, 表单 = %q", newOrder.OutTradeNo, newFields.Get("out_trade_no"))
	}

	oldReturn := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(oldOrder, oldToken))
	if oldReturn.Code != http.StatusOK || !strings.Contains(oldReturn.Body.String(), "订单已关闭") {
		t.Fatalf("旧订单回跳 status=%d body=%s, want failed page", oldReturn.Code, oldReturn.Body.String())
	}
	if strings.Contains(oldReturn.Body.String(), "支付成功") {
		t.Fatal("过期订单回跳显示了支付成功")
	}
}

// TestResumePaymentConcurrentRequestsKeepLatestTicket 覆盖同一待支付订单被并发续付的场景。
// 多个 POST /pay/start 同时换发票据时，返回给用户的票据里必须有一张仍是最后落库的那张；
// 已被后续请求替换的旧票据必须 404，且不能产生额外订单或提前发放有效期。
func TestResumePaymentConcurrentRequestsKeepLatestTicket(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-resume-concurrent", 800, 24*60*60, nil)
	first := payStartFormRequest(t, share.Token)
	if first.Code != http.StatusOK {
		t.Fatalf("first POST status=%d body=%s", first.Code, first.Body.String())
	}
	order := mustPendingGateOrder(t, share.ID)
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("初始订单数量 = %d, want 1", count)
	}
	if !order.VerifyReturnToken(returnTokenFromSubmitBody(t, first.Body.String())) {
		t.Fatal("首次提交表单的票据与订单不符")
	}

	const workers = 6
	type outcome struct {
		code int
		body string
	}
	outcomes := make([]outcome, workers)
	requestCtx := t.Context()
	gin.SetMode(gin.TestMode)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for index := 0; index < workers; index++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			<-start
			form := url.Values{"token": {share.Token}}
			request := httptest.NewRequestWithContext(requestCtx, http.MethodPost, "/pay/start", strings.NewReader(form.Encode()))
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			recorder := httptest.NewRecorder()
			ginContext, _ := gin.CreateTestContext(recorder)
			ginContext.Request = request
			PayStart(ginContext)
			outcomes[slot] = outcome{code: recorder.Code, body: recorder.Body.String()}
		}(index)
	}
	close(start)
	wg.Wait()

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending {
		t.Fatalf("订单状态 = %q, want pending", stored.Status)
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("并发续付创建了额外订单: %d", count)
	}
	reloadedShare, err := models.GetSubscriptionShareByID(share.ID)
	if err != nil {
		t.Fatalf("reload share: %v", err)
	}
	if reloadedShare.PaidUntil != nil {
		t.Fatalf("并发续付提前发放了有效期: %v", reloadedShare.PaidUntil)
	}

	successTokens := make([]string, 0, workers)
	failedStatuses := make([]int, 0, workers)
	for _, out := range outcomes {
		if out.code != http.StatusOK {
			failedStatuses = append(failedStatuses, out.code)
			continue
		}
		successTokens = append(successTokens, returnTokenFromSubmitBody(t, out.body))
	}
	if len(successTokens) == 0 {
		t.Fatalf("并发续付没有成功响应, 非 200 状态码: %v", failedStatuses)
	}

	validToken := ""
	for _, token := range successTokens {
		if !stored.VerifyReturnToken(token) {
			continue
		}
		if validToken != "" {
			t.Fatalf("并发响应里出现了不止一张最新票据: %q 与 %q", validToken, token)
		}
		validToken = token
	}
	if validToken == "" {
		t.Fatalf("并发续付返回的 %d 张票据全部失效, 最后落库的票据没有交给任何客户端", len(successTokens))
	}

	for _, token := range successTokens {
		if token == validToken {
			continue
		}
		stale := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(stored, token))
		if stale.Code != http.StatusNotFound {
			t.Fatalf("被后续请求替换的票据仍可回跳: status=%d body=%s", stale.Code, stale.Body.String())
		}
	}

	returned := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(stored, validToken))
	if returned.Code != http.StatusOK {
		t.Fatalf("最后落库的票据回跳 status=%d body=%s", returned.Code, returned.Body.String())
	}
	assertResumePaymentMarkup(t, returned.Body.String(), share.Token, "concurrent latest return token")
	if !strings.Contains(returned.Body.String(), "/pay/status/"+stored.OutTradeNo+"/"+validToken) {
		t.Fatalf("并发后的确认页状态地址不是最新票据: %q", returned.Body.String())
	}
	if strings.Contains(returned.Body.String(), "返回订阅页面") {
		t.Fatalf("确认页仍提示返回不存在的订阅页面: %q", returned.Body.String())
	}
}
