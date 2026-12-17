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

	"sublink/database"
	"sublink/models"
	"sublink/payment"

	"github.com/gin-gonic/gin"
)

// 付款页点支付后未付款返回时，确认页必须能继续发起支付：
// 复用同一个待支付订单、重新提交网关、复用同一张回跳票据，不能新建订单也不能重复延期。
// 回跳链接在本次结账期间可重复打开；异步通知仍按订单号到账。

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
	returnedBody := returned.Body.String()
	assertResumePaymentMarkup(t, returnedBody, share.Token, "gateway return")
	if !strings.Contains(returnedBody, "/pay/status/"+order.OutTradeNo+"/"+returnToken) {
		t.Fatalf("确认页丢了手动刷新用的状态地址: %q", returnedBody)
	}
	if !strings.Contains(returnedBody, `id="refresh-button"`) {
		t.Fatalf("回跳确认页缺少手动刷新按钮: %q", returnedBody)
	}
	if !strings.Contains(returnedBody, "正在确认支付结果，请点击刷新查看最新状态") {
		t.Fatalf("回跳确认页缺少刷新状态文案: %q", returnedBody)
	}
	if strings.Contains(returnedBody, "setInterval") {
		t.Fatalf("回跳确认页出现自动轮询: %q", returnedBody)
	}

	gate := gateRequest(t, http.MethodGet, "/c/?token="+share.Token, gateBrowserUA)
	gateBody := gate.Body.String()
	assertResumePaymentMarkup(t, gateBody, share.Token, "share gate")
	if strings.Contains(gateBody, `id="refresh-button"`) {
		t.Fatalf("门禁等待页没有状态地址却渲染了刷新按钮: %q", gateBody)
	}
	if strings.Contains(gateBody, "点击刷新查看最新状态") || strings.Contains(gateBody, "此页面无法直接刷新") {
		t.Fatalf("门禁等待页文案承诺了不可用的刷新: %q", gateBody)
	}
	if !strings.Contains(gateBody, "继续支付") {
		t.Fatalf("门禁等待页缺少继续支付入口文案: %q", gateBody)
	}
	if !strings.Contains(gateBody, "重新打开订阅链接") {
		t.Fatalf("门禁等待页缺少重新打开订阅链接的提示: %q", gateBody)
	}
	if strings.Contains(gateBody, "setInterval") || strings.Contains(gateBody, "location.reload") {
		t.Fatalf("门禁等待页出现自动刷新或轮询: %q", gateBody)
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("确认页改变了订单数量: %d", count)
	}
}

func TestResumePaymentResubmitsGatewayAndReusesReturnToken(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-resume-reuse", 990, 30*24*60*60, nil)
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
	if secondToken != firstToken {
		t.Fatal("继续支付换发了回跳票据，用户手里的旧链接会失效")
	}

	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending {
		t.Fatalf("订单状态 = %q, want pending", stored.Status)
	}
	if !stored.VerifyReturnToken(firstToken) {
		t.Fatal("复用的回跳票据未落库")
	}
	if stored.ReturnToken != firstToken {
		t.Fatal("订单没有保留回跳票据明文")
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

	// 同一票据在本次结账期间可重复打开，读取不消费。
	for attempt := 0; attempt < 2; attempt++ {
		returned := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(order, firstToken))
		if returned.Code != http.StatusOK {
			t.Fatalf("第 %d 次回跳 status=%d body=%s", attempt+1, returned.Code, returned.Body.String())
		}
		assertResumePaymentMarkup(t, returned.Body.String(), share.Token, "reused return token")
		if !strings.Contains(returned.Body.String(), "/pay/status/"+stored.OutTradeNo+"/"+firstToken) {
			t.Fatalf("回跳确认页没有使用复用的票据: %q", returned.Body.String())
		}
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

func TestPayStartAfterSharePaidShowsSuccessInsteadOfGateway(t *testing.T) {
	setupPayFlowTest(t)
	configurePaymentTestSettings(t, "https://pay.example.com", "https://sub.example.com", "")

	share := newPaidGateShare(t, "pay-start-paid-race", 500, 24*60*60, nil)
	first := payStartFormRequest(t, share.Token)
	if first.Code != http.StatusOK {
		t.Fatalf("first POST status=%d body=%s", first.Code, first.Body.String())
	}
	order := mustPendingGateOrder(t, share.ID)
	firstToken := returnTokenFromSubmitBody(t, first.Body.String())

	// 模拟支付通知在上一次读取分享之后落库：直接改库让 /pay/start 读到最新 paid_until。
	paidUntil := time.Now().Add(24 * time.Hour).UTC()
	if err := database.DB.Model(&models.SubscriptionShare{}).
		Where("id = ?", share.ID).
		Update("paid_until", paidUntil).Error; err != nil {
		t.Fatalf("set paid_until: %v", err)
	}

	second := payStartFormRequest(t, share.Token)
	if second.Code != http.StatusOK {
		t.Fatalf("second POST status=%d body=%s", second.Code, second.Body.String())
	}
	body := second.Body.String()
	if strings.Contains(body, "/api/pay/submit") {
		t.Fatal("分享已付费后仍输出了网关表单")
	}
	if !strings.Contains(body, "https://sub.example.com/c?token="+share.Token) {
		t.Fatalf("已付费分享没有返回订阅链接: %q", htmlSnippet(body))
	}
	if count := countGateOrders(t, share.ID); count != 1 {
		t.Fatalf("已付费分享新建了订单: %d", count)
	}
	stored, err := models.GetSubscriptionOrderByID(order.ID)
	if err != nil {
		t.Fatalf("reload order: %v", err)
	}
	if stored.Status != models.OrderStatusPending || stored.ReturnToken != firstToken {
		t.Fatalf("待支付订单被意外改写: status=%q token=%q", stored.Status, stored.ReturnToken)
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

// TestResumePaymentConcurrentRequestsReuseSameTicket 覆盖同一待支付订单被并发续付的场景。
// 多个 POST /pay/start 必须都返回同一张已落库的票据，先返回的链接不会因为后续请求失效；
// 不能产生额外订单，也不能提前发放有效期。
func TestResumePaymentConcurrentRequestsReuseSameTicket(t *testing.T) {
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
	firstToken := returnTokenFromSubmitBody(t, first.Body.String())
	if !order.VerifyReturnToken(firstToken) {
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

	for slot, out := range outcomes {
		if out.code != http.StatusOK {
			t.Fatalf("并发请求 #%d status=%d body=%s", slot, out.code, htmlSnippet(out.body))
		}
		if strings.Contains(out.body, "返回订阅页面") {
			t.Fatalf("并发请求 #%d 仍提示返回不存在的订阅页面", slot)
		}
		token := returnTokenFromSubmitBody(t, out.body)
		if token != firstToken {
			t.Fatalf("并发请求 #%d 返回了不同的票据: %q, want %q", slot, token, firstToken)
		}
	}
	if !stored.VerifyReturnToken(firstToken) {
		t.Fatal("并发续付后首次票据不再匹配订单")
	}
	if stored.ReturnToken != firstToken {
		t.Fatal("并发续付改变了订单里保存的票据明文")
	}

	// 同一票据可重复打开，读取不消费。
	for attempt := 0; attempt < 2; attempt++ {
		returned := performPaymentRouteRequest(t, PayReturn, http.MethodGet, "/pay/return", payStartParams(stored, firstToken))
		if returned.Code != http.StatusOK {
			t.Fatalf("第 %d 次回跳 status=%d body=%s", attempt+1, returned.Code, returned.Body.String())
		}
		assertResumePaymentMarkup(t, returned.Body.String(), share.Token, "concurrent reused return token")
		if !strings.Contains(returned.Body.String(), "/pay/status/"+stored.OutTradeNo+"/"+firstToken) {
			t.Fatalf("并发后的确认页状态地址不是同一票据: %q", returned.Body.String())
		}
	}
}

// TestPendingPageWithoutStatusURLDoesNotReload 确认没有状态地址时不会触发整页刷新。
// 该页可能由 POST 返回，刷新等于重复提交续付请求。
func TestPendingPageWithoutStatusURLDoesNotReload(t *testing.T) {
	body, err := payment.Render("pending.html", payment.PageData{
		Title:   "等待支付确认",
		Heading: "等待支付确认",
		Message: "正在确认支付结果。",
	})
	if err != nil {
		t.Fatalf("render pending page: %v", err)
	}
	page := string(body)
	if strings.Contains(page, "location.reload") {
		t.Fatal("没有状态地址时确认页仍会整页刷新，POST 返回的页面会重复提交")
	}
	if !strings.Contains(page, "请重新打开订阅链接") {
		t.Fatalf("没有状态地址时确认页缺少提示: %q", htmlSnippet(page))
	}
	if !strings.Contains(page, "继续支付") {
		t.Fatalf("没有状态地址时确认页缺少继续支付提示: %q", htmlSnippet(page))
	}
	if strings.Contains(page, `id="refresh-button"`) || strings.Contains(page, "点击刷新查看最新状态") {
		t.Fatalf("没有状态地址时确认页仍渲染可刷新入口: %q", htmlSnippet(page))
	}
	if strings.Contains(page, "fetch(") {
		t.Fatalf("没有状态地址时确认页仍包含刷新脚本: %q", htmlSnippet(page))
	}
}
