package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"sublink/models"
	"sublink/payment"
	"sublink/payment/epayv2"
	"sublink/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// writePaymentPage 渲染内嵌公共页。HEAD 只回状态与 Content-Type。
func writePaymentPage(c *gin.Context, status int, templateName string, data payment.PageData) {
	body, err := payment.Render(templateName, data)
	if err != nil {
		utils.Error("渲染支付页面失败: %v", err)
		writeAccessErrorPage(c, http.StatusInternalServerError, "页面暂不可用", "请稍后重试。")
		return
	}

	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Content-Security-Policy", "frame-ancestors 'none'")
	c.Status(status)
	if c.Request.Method == http.MethodHead {
		c.Writer.WriteHeaderNow()
		return
	}
	_, _ = c.Writer.Write(body)
}

func paymentDurationDays(seconds int64) int64 {
	if seconds <= 0 {
		return 0
	}
	day := int64(24 * 60 * 60)
	return (seconds + day - 1) / day
}

// subscriptionPageURL 生成订阅入口链接。优先拼 public_base_url，
// 配置不可用时退回同源相对路径，保证回跳页不会因支付配置损坏而失败。
func subscriptionPageURL(shareToken string) string {
	token := url.QueryEscape(strings.TrimSpace(shareToken))
	cfg, err := GetEpayConfig()
	if err == nil && strings.TrimSpace(cfg.PublicBaseURL) != "" {
		return strings.TrimRight(cfg.PublicBaseURL, "/") + "/c?token=" + token
	}
	return "/c?token=" + token
}

func paymentReturnPath(outTradeNo, returnToken string) string {
	return "/pay/return/" + url.PathEscape(outTradeNo) + "/" + url.PathEscape(returnToken)
}

func paymentStatusPath(outTradeNo, returnToken string) string {
	return "/pay/status/" + url.PathEscape(outTradeNo) + "/" + url.PathEscape(returnToken)
}

// reusablePendingOrder 读取当前待支付订单，并判断是否仍在 OrderTTL 内。
func reusablePendingOrder(shareID int, now time.Time) (*models.SubscriptionOrder, bool, error) {
	order, err := models.GetPendingSubscriptionOrderByShareID(shareID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if order.IsExpired(now) {
		return order, false, nil
	}
	return order, true, nil
}

func writePendingPaymentPageWithStatus(c *gin.Context, status int, shareToken string, order *models.SubscriptionOrder, returnToken string) {
	data := payment.PageData{
		Title:           "等待支付确认",
		Heading:         "等待支付确认",
		Message:         "正在确认支付结果，请点击刷新查看最新状态。",
		SubscriptionURL: subscriptionPageURL(shareToken),
	}
	if token := strings.TrimSpace(shareToken); token != "" {
		data.StartURL = "/pay/start"
		data.StartToken = token
	}
	if returnToken != "" {
		data.StatusURL = paymentStatusPath(order.OutTradeNo, returnToken)
	} else {
		data.Message = "订单等待支付确认。"
	}
	writePaymentPage(c, status, "pending.html", data)
}

func writePendingPaymentPage(c *gin.Context, shareToken string, order *models.SubscriptionOrder, returnToken string) {
	writePendingPaymentPageWithStatus(c, http.StatusForbidden, shareToken, order, returnToken)
}

func writeCheckoutPaymentPage(c *gin.Context, shareToken string, amountCents, durationSeconds int64, message string) {
	amount, err := epayv2.FormatAmountCents(amountCents)
	if err != nil {
		utils.Error("格式化订单金额失败: %v", err)
		writePaymentPage(c, http.StatusServiceUnavailable, "unavailable.html", payment.PageData{
			Title:   "支付暂不可用",
			Heading: "支付暂不可用",
			Message: "订单金额异常，请稍后重试或联系管理员。",
		})
		return
	}

	if _, err := GetEpayConfig(); err != nil {
		utils.Warn("支付配置不可用，无法发起付款: %v", err)
		writePaymentPage(c, http.StatusServiceUnavailable, "unavailable.html", payment.PageData{
			Title:   "支付暂不可用",
			Heading: "支付暂不可用",
			Message: "支付功能尚未配置完成，请联系管理员。",
		})
		return
	}

	methods, err := configuredPaymentMethods()
	if err != nil {
		utils.Warn("读取支付方式失败，按未配置展示付款页: %v", err)
		methods = nil
	}

	writePaymentPage(c, http.StatusForbidden, "pay.html", payment.PageData{
		Title:        "订阅付款",
		Heading:      "完成支付后订阅生效",
		Message:      message,
		Amount:       amount,
		DurationDays: paymentDurationDays(durationSeconds),
		StartURL:     "/pay/start",
		StartToken:   strings.TrimSpace(shareToken),
		Methods:      methods,
	})
}

// writePaymentMethodErrorPage 渲染 400 可重试页面：带可选方式与金额，
// 表单重新 POST 到 /pay/start。调用前不得建单、改单或输出网关表单。
func writePaymentMethodErrorPage(c *gin.Context, shareToken string, amountCents, durationSeconds int64, message string, methods []payment.Method) {
	amount, err := epayv2.FormatAmountCents(amountCents)
	if err != nil {
		amount = ""
	}
	writePaymentPage(c, http.StatusBadRequest, "pay.html", payment.PageData{
		Title:        "订阅付款",
		Heading:      "请选择支付方式",
		Message:      message,
		Amount:       amount,
		DurationDays: paymentDurationDays(durationSeconds),
		StartURL:     "/pay/start",
		StartToken:   strings.TrimSpace(shareToken),
		Methods:      methods,
	})
}

func expirePaymentPage(c *gin.Context) {
	writePaymentPage(c, http.StatusForbidden, "expired.html", payment.PageData{
		Title:   "订阅已到期",
		Heading: "订阅已到期",
		Message: "该订阅已到期，请联系管理员续费。",
	})
}

func unavailablePaymentPage(c *gin.Context, message string) {
	writePaymentPage(c, http.StatusServiceUnavailable, "unavailable.html", payment.PageData{
		Title:   "支付暂不可用",
		Heading: "支付暂不可用",
		Message: message,
	})
}

// paymentConfigured 确认支付配置可用。不可用时写 503，调用方不得继续建单，
// 避免配置缺失留下无法支付的待支付订单。
func paymentConfigured(c *gin.Context) bool {
	if _, err := GetEpayConfig(); err != nil {
		utils.Warn("支付配置不可用，无法展示付款页: %v", err)
		unavailablePaymentPage(c, "支付功能尚未配置完成，请联系管理员。")
		return false
	}
	return true
}

// showPaymentOrder 按订单是否进入过收银台显示确认中页或付款页。
// 只读：不得建单、换发返回票据或写入 checkout_at；付款页需要可用配置。
func showPaymentOrder(c *gin.Context, share *models.SubscriptionShare, order *models.SubscriptionOrder, message string) bool {
	if order.IsCheckoutFresh(time.Now()) {
		writePendingPaymentPage(c, share.Token, order, "")
		return false
	}
	if !paymentConfigured(c) {
		return false
	}
	writeCheckoutPaymentPage(c, share.Token, order.AmountCents, order.DurationSeconds, message)
	return false
}

// authorizePaidShareAccess 按 paid_until 与待支付订单判定付费分享的访问。
// GET/HEAD 只读：不创建或修改订单、不换发票据，也不更新访问统计。
// 返回 true 表示可以继续渲染订阅；false 表示已经写出页面。
func authorizePaidShareAccess(c *gin.Context, share *models.SubscriptionShare) bool {
	now := time.Now()

	// 已付费且未过期：优先放行，不读取支付配置，也不检查待支付订单。
	if share.PaidUntil != nil && share.PaidUntil.After(now) {
		return true
	}

	order, reusable, err := reusablePendingOrder(share.ID, now)
	if err != nil {
		utils.Error("查询待支付订单失败: %v", err)
		unavailablePaymentPage(c, "订单状态暂不可用，请稍后重试。")
		return false
	}

	if share.PaidUntil != nil {
		// 已到期：只有未过期的管理员续费订单才进入付款流程。
		if !reusable || order.Source != models.OrderSourceAdminRenewal {
			expirePaymentPage(c)
			return false
		}
		return showPaymentOrder(c, share, order, "订阅已到期，完成续费后继续使用。")
	}

	// 从未支付：有可复用的待支付订单时按其状态展示；否则只渲染付款页，
	// 真正的订单创建留给 POST /pay/start。
	if reusable {
		return showPaymentOrder(c, share, order, "该链接需要付费订阅后使用。")
	}
	if err := models.ValidateShareBilling(share.BillingMode, share.PriceCents, share.DurationSeconds); err != nil {
		utils.Warn("分享计费配置无效，无法展示付款页: %v", err)
		unavailablePaymentPage(c, "该订阅的计费配置无效，请联系管理员。")
		return false
	}
	if !paymentConfigured(c) {
		return false
	}
	writeCheckoutPaymentPage(c, share.Token, share.PriceCents, share.DurationSeconds, "该链接需要付费订阅后使用。")
	return false
}

// paidOrderPageData 填充成功页需要的数据。
func paidOrderPageData(shareToken string) payment.PageData {
	return payment.PageData{
		Title:           "支付成功",
		Heading:         "支付成功",
		Message:         "订阅已生效，请保存下面的订阅链接。",
		SubscriptionURL: subscriptionPageURL(shareToken),
	}
}
