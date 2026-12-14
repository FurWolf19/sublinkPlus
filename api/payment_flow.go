package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"sublink/models"
	"sublink/payment"
	"sublink/payment/epayv2"
	"sublink/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// errOrderReturnTokenMismatch 表示订单的返回票据不匹配。
// 与“订单不存在”分开，调用方可以统一按不可区分的方式回应。
var errOrderReturnTokenMismatch = errors.New("payment: 订单返回票据不匹配")

// loadOrderWithReturnToken 按订单号取单并校验一次性返回票据。
func loadOrderWithReturnToken(outTradeNo, returnToken string) (*models.SubscriptionOrder, error) {
	order, err := models.GetSubscriptionOrderByOutTradeNo(outTradeNo)
	if err != nil {
		return nil, err
	}
	if !order.VerifyReturnToken(returnToken) {
		return nil, errOrderReturnTokenMismatch
	}
	return order, nil
}

// writeOrderLoadError 统一订单查询失败时的响应：订单不存在或票据错误一律 404，
// 其它错误返回 503，避免把内部错误细节暴露给付款页。
func writeOrderLoadError(c *gin.Context, err error) {
	if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, errOrderReturnTokenMismatch) {
		writeAccessErrorPage(c, http.StatusNotFound, "订单不存在", "该订单不存在或链接已失效。")
		return
	}
	utils.Error("查询订单失败: %v", err)
	unavailablePaymentPage(c, "订单状态暂不可用，请稍后重试。")
}

// writeFailedPaymentPage 渲染支付未完成页。
func writeFailedPaymentPage(c *gin.Context, message string) {
	writePaymentPage(c, http.StatusOK, "failed.html", payment.PageData{
		Title:   "支付未完成",
		Heading: "支付未完成",
		Message: message,
	})
}

// paidShareToken 取订单关联分享的订阅 token。分享被删除时返回 not found。
func paidShareToken(shareID int) (string, error) {
	share, err := models.GetSubscriptionShareByID(shareID)
	if err != nil {
		return "", err
	}
	return share.Token, nil
}

// PayStart 处理付款页上的 POST：校验订单与票据，重新签名并输出自动提交表单。
// 表单只带订单相关字段，订阅 token 不出现在网关参数里。
func PayStart(c *gin.Context) {
	order, err := loadOrderWithReturnToken(c.Param("out_trade_no"), c.Param("return_token"))
	if err != nil {
		writeOrderLoadError(c, err)
		return
	}

	now := time.Now()
	switch order.Status {
	case models.OrderStatusPaid:
		token, err := paidShareToken(order.ShareID)
		if err != nil {
			writeOrderLoadError(c, err)
			return
		}
		writePaymentPage(c, http.StatusOK, "success.html", paidOrderPageData(token))
		return
	case models.OrderStatusPending:
		// 继续下面的签名流程。
	default:
		writeFailedPaymentPage(c, "订单已关闭，请重新打开订阅链接发起支付。")
		return
	}

	if order.IsExpired(now) {
		if closeErr := order.Close(); closeErr != nil && !errors.Is(closeErr, models.ErrOrderStateConflict) {
			utils.Warn("关闭过期待支付订单失败: %v", closeErr)
		}
		writeFailedPaymentPage(c, "订单已过期，请重新打开订阅链接发起支付。")
		return
	}

	signer, _, err := newEpaySigner()
	if err != nil {
		utils.Warn("支付配置不可用，无法发起支付: %v", err)
		unavailablePaymentPage(c, "支付功能尚未配置完成，请联系管理员。")
		return
	}

	params, err := signer.BuildSubmitParams(epayv2.SubmitRequest{
		OutTradeNo: order.OutTradeNo,
		Name:       fmt.Sprintf("订阅服务 %d 天", paymentDurationDays(order.DurationSeconds)),
		MoneyCents: order.AmountCents,
		NotifyPath: paymentNotifyPath,
		ReturnPath: paymentReturnPath(order.OutTradeNo, c.Param("return_token")),
	})
	if err != nil {
		utils.Error("构建支付表单失败: %v", err)
		unavailablePaymentPage(c, "支付请求构造失败，请联系管理员。")
		return
	}

	submitURL, err := signer.BuildSubmitURL()
	if err != nil {
		utils.Error("构建支付网关地址失败: %v", err)
		unavailablePaymentPage(c, "支付请求构造失败，请联系管理员。")
		return
	}

	// 记录进入收银台的时间，订阅链接再次打开时显示“确认中”而不是重复付款。
	if err := order.MarkCheckoutAt(now); err != nil && !errors.Is(err, models.ErrOrderStateConflict) {
		utils.Warn("记录收银台时间失败: %v", err)
	}

	writePaymentPage(c, http.StatusOK, "submit.html", payment.PageData{
		Title:      "正在前往支付",
		Heading:    "正在前往支付",
		Message:    "如果没有自动跳转，请点击下面的按钮。",
		FormAction: submitURL,
		Fields:     paymentSubmitFields(params),
	})
}

// paymentSubmitFieldOrder 固定表单字段顺序，便于阅读与调试。
var paymentSubmitFieldOrder = []string{
	"pid", "type", "out_trade_no", "notify_url", "return_url",
	"name", "money", "timestamp", "sign_type", "sign",
}

func paymentSubmitFields(params url.Values) []payment.FormField {
	fields := make([]payment.FormField, 0, len(paymentSubmitFieldOrder))
	for _, name := range paymentSubmitFieldOrder {
		value := params.Get(name)
		if value == "" {
			continue
		}
		fields = append(fields, payment.FormField{Name: name, Value: value})
	}
	return fields
}

// PayReturn 处理网关浏览器回跳。只读本地订单，不信任回跳参数：
// 是否到账由异步通知写入，回跳参数里的金额与状态一律忽略。
func PayReturn(c *gin.Context) {
	order, err := loadOrderWithReturnToken(c.Param("out_trade_no"), c.Param("return_token"))
	if err != nil {
		writeOrderLoadError(c, err)
		return
	}

	now := time.Now()
	switch order.Status {
	case models.OrderStatusPaid:
		token, err := paidShareToken(order.ShareID)
		if err != nil {
			writeOrderLoadError(c, err)
			return
		}
		writePaymentPage(c, http.StatusOK, "success.html", paidOrderPageData(token))
	case models.OrderStatusPending:
		if order.IsExpired(now) {
			writeFailedPaymentPage(c, "订单已过期，请重新打开订阅链接发起支付。")
			return
		}
		writePaymentPage(c, http.StatusOK, "pending.html", payment.PageData{
			Title:     "等待支付确认",
			Heading:   "等待支付确认",
			Message:   "正在确认支付结果，请稍候。",
			StatusURL: paymentStatusPath(order.OutTradeNo, c.Param("return_token")),
		})
	default:
		writeFailedPaymentPage(c, "订单已关闭，未完成支付。")
	}
}

// PayStatus 返回订单状态的 JSON。只有票据正确且已支付时才返回订阅链接。
func PayStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")

	order, err := loadOrderWithReturnToken(c.Param("out_trade_no"), c.Param("return_token"))
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) || errors.Is(err, errOrderReturnTokenMismatch) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		utils.Error("查询订单状态失败: %v", err)
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "unavailable"})
		return
	}

	status := order.Status
	if order.Status == models.OrderStatusPending && order.IsExpired(time.Now()) {
		// 待支付订单超过 TTL 后对客户端表现为已过期，但不改动数据库状态。
		status = "expired"
	}
	paid := order.Status == models.OrderStatusPaid

	response := gin.H{"status": status, "paid": paid}
	if paid {
		token, err := paidShareToken(order.ShareID)
		if err != nil {
			utils.Error("查询订单关联分享失败: %v", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "unavailable"})
			return
		}
		response["subscription_url"] = subscriptionPageURL(token)
	}
	c.JSON(http.StatusOK, response)
}
