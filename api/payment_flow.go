package api

import (
	"errors"
	"fmt"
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

// errOrderReturnTokenMismatch 表示订单的返回票据不匹配。
// 与“订单不存在”分开，调用方可以统一按不可区分的方式回应。
var errOrderReturnTokenMismatch = errors.New("payment: 订单返回票据不匹配")

// 收银台支付方式校验错误。调用方据此渲染 400 可重试页面，且不建单、不改单。
var (
	errPaymentMethodNotConfigured = errors.New("payment: 未配置支付方式")
	errPaymentMethodUnsupported   = errors.New("payment: 支付方式不在白名单")
	errPaymentMethodConflict      = errors.New("payment: 与订单已选支付方式冲突")
	errPaymentMethodRequired      = errors.New("payment: 需要选择支付方式")
	errPaymentMethodConfigInvalid = errors.New("payment: 支付方式配置无效")
)

// resolveCheckoutPaymentType 计算本次收银台使用的支付方式。
// selected 是请求里的 payment_method（已 trim），pending 是可复用的待支付订单（可为 nil）。
// 返回空串表示不带 type，交给网关决定。所有拒绝都发生在建单/改单之前。
func resolveCheckoutPaymentType(methods []payment.Method, selected string, pending *models.SubscriptionOrder) (string, error) {
	selected = strings.TrimSpace(selected)
	if selected != "" {
		if len(methods) == 0 {
			return "", errPaymentMethodNotConfigured
		}
		allowed := false
		for _, method := range methods {
			if method.Type == selected {
				allowed = true
				break
			}
		}
		if !allowed {
			return "", errPaymentMethodUnsupported
		}
	}

	if pending != nil && pending.PaymentType != "" {
		if err := payment.ValidateMethodType(pending.PaymentType); err != nil {
			return "", fmt.Errorf("%w: 订单 %s 的支付方式格式不正确", errPaymentMethodConfigInvalid, pending.OutTradeNo)
		}
		if selected != "" && selected != pending.PaymentType {
			return "", errPaymentMethodConflict
		}
		return pending.PaymentType, nil
	}

	if selected != "" {
		return selected, nil
	}
	switch len(methods) {
	case 0:
		return "", nil
	case 1:
		return methods[0].Type, nil
	default:
		return "", errPaymentMethodRequired
	}
}

func paymentMethodErrorMessage(err error) string {
	switch {
	case errors.Is(err, errPaymentMethodRequired):
		return "请选择支付方式后继续。"
	case errors.Is(err, errPaymentMethodConflict):
		return "该订单已使用其他支付方式，请重新打开订阅链接。"
	case errors.Is(err, errPaymentMethodConfigInvalid):
		return "支付方式配置格式不正确，请联系管理员在支付设置中重新选择支付方式。"
	default:
		return "支付方式无效，请重新选择。"
	}
}

// writePaymentMethodConfigInvalidPage 返回 400 可操作错误页：不建单、不改单、不输出网关表单。
func writePaymentMethodConfigInvalidPage(c *gin.Context) {
	writePaymentPage(c, http.StatusBadRequest, "unavailable.html", payment.PageData{
		Title:   "支付方式配置无效",
		Heading: "支付方式配置无效",
		Message: "支付方式配置格式不正确，请联系管理员在支付设置中重新选择支付方式。",
	})
}

// loadOrderWithReturnToken 按订单号取单并校验回跳票据哈希。
// 同一待支付订单续付复用同一张回跳票据，新结账才生成新票据。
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

// PayStart 处理付款页上的 POST。
// 新流程提交表单 token，由本地创建或复用订单后输出网关自动提交表单；
// 旧路径 /pay/start/:out_trade_no/:return_token 保留兼容。
func PayStart(c *gin.Context) {
	if c.Param("return_token") != "" || c.Param("out_trade_no") != "" {
		payStartWithReturnToken(c, c.Param("out_trade_no"), c.Param("return_token"))
		return
	}
	payStartWithShareToken(c)
}

func payStartWithShareToken(c *gin.Context) {
	token := strings.TrimSpace(c.PostForm("token"))
	if token == "" {
		writeAccessErrorPage(c, http.StatusBadRequest, "请求无效", "缺少订阅令牌。")
		return
	}
	share, err := models.GetSubscriptionShareByToken(token)
	if err != nil {
		if !models.IsShareNotFoundError(err) {
			writeShareAccessError(c, err)
			return
		}
		writeAccessErrorPage(c, http.StatusNotFound, "分享链接无效", "该订阅链接不存在或已被删除。")
		return
	}
	if !share.Enabled {
		writeAccessErrorPage(c, http.StatusForbidden, "分享链接已失效", "分享者已停用该订阅链接。")
		return
	}
	if share.BillingMode != models.BillingModePaid {
		writeAccessErrorPage(c, http.StatusNotFound, "分享链接无效", "该订阅链接不存在或已被删除。")
		return
	}

	now := time.Now()
	if share.PaidUntil != nil && share.PaidUntil.After(now) {
		writePaymentPage(c, http.StatusOK, "success.html", paidOrderPageData(share.Token))
		return
	}

	order, reusable, err := reusablePendingOrder(share.ID, now)
	if err != nil {
		utils.Error("查询待支付订单失败: %v", err)
		unavailablePaymentPage(c, "订单状态暂不可用，请稍后重试。")
		return
	}
	if share.PaidUntil != nil {
		if !reusable || order.Source != models.OrderSourceAdminRenewal {
			expirePaymentPage(c)
			return
		}
	}

	methods, configErr := configuredPaymentMethods()
	if configErr != nil {
		utils.Warn("支付配置不可用，无法校验支付方式: %v", configErr)
		if errors.Is(configErr, payment.ErrPaymentMethodInvalid) {
			writePaymentMethodConfigInvalidPage(c)
			return
		}
		unavailablePaymentPage(c, "支付功能尚未配置完成，请联系管理员。")
		return
	}
	selected := strings.TrimSpace(c.PostForm("payment_method"))
	var pendingForResolve *models.SubscriptionOrder
	if reusable {
		pendingForResolve = order
	}
	effectiveType, methodErr := resolveCheckoutPaymentType(methods, selected, pendingForResolve)
	if methodErr != nil {
		amountCents, durationSeconds := share.PriceCents, share.DurationSeconds
		if order != nil {
			amountCents, durationSeconds = order.AmountCents, order.DurationSeconds
		}
		utils.Warn("收银台支付方式校验失败 share_id=%d: %v", share.ID, methodErr)
		writePaymentMethodErrorPage(c, share.Token, amountCents, durationSeconds, paymentMethodErrorMessage(methodErr), methods)
		return
	}

	if !reusable {
		signer, _, signerErr := newEpaySigner()
		if signerErr != nil {
			utils.Warn("支付配置不可用，无法发起支付: %v", signerErr)
			unavailablePaymentPage(c, "支付功能尚未配置完成，请联系管理员。")
			return
		}
		if order != nil {
			if closeErr := order.Close(); closeErr != nil && !errors.Is(closeErr, models.ErrOrderStateConflict) {
				utils.Warn("关闭过期待支付订单失败: %v", closeErr)
			}
		}
		created, returnToken, createErr := models.CreateSubscriptionOrderWithPaymentType(share, models.OrderSourcePublic, 0, effectiveType)
		switch {
		case createErr == nil:
			if markErr := created.MarkCheckoutAt(now); markErr != nil && !errors.Is(markErr, models.ErrOrderStateConflict) {
				utils.Warn("记录收银台时间失败: %v", markErr)
			}
			writePayStartSubmit(c, signer, created, returnToken, effectiveType)
			return
		case errors.Is(createErr, models.ErrPendingOrderExists):
			pending, findErr := models.GetPendingSubscriptionOrderByShareID(share.ID)
			if findErr != nil {
				utils.Error("复用待支付订单失败: %v", findErr)
				unavailablePaymentPage(c, "订单状态暂不可用，请稍后重试。")
				return
			}
			// 建单与读取之间可能有并发请求落单：按落单后的方式重新校验，
			// 冲突时拒绝而不是静默改道。
			if racedType, resolveErr := resolveCheckoutPaymentType(methods, selected, pending); resolveErr != nil {
				utils.Warn("并发待支付订单的支付方式冲突 share_id=%d: %v", share.ID, resolveErr)
				writePaymentMethodErrorPage(c, share.Token, pending.AmountCents, pending.DurationSeconds, paymentMethodErrorMessage(resolveErr), methods)
				return
			} else {
				effectiveType = racedType
			}
			order = pending
		case errors.Is(createErr, models.ErrOrderBillingInvalid):
			unavailablePaymentPage(c, "该订阅的计费配置无效，请联系管理员。")
			return
		case errors.Is(createErr, models.ErrShareAlreadyPaid):
			// 通知在读取分享与建单之间落库：按已支付返回，不再输出网关表单。
			writePaymentPage(c, http.StatusOK, "success.html", paidOrderPageData(share.Token))
			return
		default:
			utils.Error("创建待支付订单失败: %v", createErr)
			unavailablePaymentPage(c, "订单状态暂不可用，请稍后重试。")
			return
		}
	}

	signer, _, signerErr := newEpaySigner()
	if signerErr != nil {
		utils.Warn("支付配置不可用，无法发起支付: %v", signerErr)
		unavailablePaymentPage(c, "支付功能尚未配置完成，请联系管理员。")
		return
	}
	returnToken, ensureErr := order.EnsureReturnToken()
	if ensureErr != nil {
		if errors.Is(ensureErr, models.ErrOrderStateConflict) {
			if freshest, findErr := models.GetSubscriptionOrderByID(order.ID); findErr == nil {
				switch freshest.Status {
				case models.OrderStatusPaid:
					writePaymentPage(c, http.StatusOK, "success.html", paidOrderPageData(share.Token))
					return
				case models.OrderStatusClosed:
					writeFailedPaymentPage(c, "订单已关闭，请重新打开订阅链接发起支付。")
					return
				}
			}
			if pending, findErr := models.GetPendingSubscriptionOrderByShareID(share.ID); findErr == nil {
				writePendingPaymentPage(c, share.Token, pending, "")
				return
			}
		}
		utils.Error("读取返回票据失败: %v", ensureErr)
		unavailablePaymentPage(c, "订单状态暂不可用，请稍后重试。")
		return
	}
	if order.PaymentType == "" && effectiveType != "" {
		if backfillErr := order.SetPaymentTypeIfEmpty(effectiveType); backfillErr != nil {
			if errors.Is(backfillErr, models.ErrOrderStateConflict) {
				if fresh, findErr := models.GetSubscriptionOrderByID(order.ID); findErr == nil && fresh.PaymentType != "" && fresh.PaymentType != effectiveType {
					utils.Warn("待支付订单已由其他方式占用，拒绝改道 out_trade_no=%s", order.OutTradeNo)
					writePaymentMethodErrorPage(c, share.Token, order.AmountCents, order.DurationSeconds, paymentMethodErrorMessage(errPaymentMethodConflict), methods)
					return
				}
			} else {
				utils.Warn("补写订单支付方式失败 out_trade_no=%s: %v", order.OutTradeNo, backfillErr)
			}
		}
	}
	if markErr := order.MarkCheckoutAt(now); markErr != nil && !errors.Is(markErr, models.ErrOrderStateConflict) {
		utils.Warn("记录收银台时间失败: %v", markErr)
	}
	writePayStartSubmit(c, signer, order, returnToken, effectiveType)
}

func payStartWithReturnToken(c *gin.Context, outTradeNo, returnToken string) {
	order, err := loadOrderWithReturnToken(outTradeNo, returnToken)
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
		// 继续下面的流程。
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
	if order.CheckoutAt != nil {
		token, shareErr := paidShareToken(order.ShareID)
		if shareErr != nil {
			writeOrderLoadError(c, shareErr)
			return
		}
		writePendingPaymentPage(c, token, order, returnToken)
		return
	}

	signer, _, err := newEpaySigner()
	if err != nil {
		utils.Warn("支付配置不可用，无法发起支付: %v", err)
		unavailablePaymentPage(c, "支付功能尚未配置完成，请联系管理员。")
		return
	}

	methods, configErr := configuredPaymentMethods()
	if configErr != nil {
		utils.Warn("支付配置不可用，无法校验支付方式: %v", configErr)
		if errors.Is(configErr, payment.ErrPaymentMethodInvalid) {
			writePaymentMethodConfigInvalidPage(c)
			return
		}
		unavailablePaymentPage(c, "支付功能尚未配置完成，请联系管理员。")
		return
	}
	// 旧票据路由没有选择字段：优先复用订单已存方式，即使它已不在当前白名单。
	effectiveType, methodErr := resolveCheckoutPaymentType(methods, "", order)
	if methodErr != nil {
		token, shareErr := paidShareToken(order.ShareID)
		if shareErr != nil {
			writeOrderLoadError(c, shareErr)
			return
		}
		writePaymentMethodErrorPage(c, token, order.AmountCents, order.DurationSeconds, paymentMethodErrorMessage(methodErr), methods)
		return
	}
	if order.PaymentType == "" && effectiveType != "" {
		if backfillErr := order.SetPaymentTypeIfEmpty(effectiveType); backfillErr != nil && !errors.Is(backfillErr, models.ErrOrderStateConflict) {
			utils.Warn("补写订单支付方式失败 out_trade_no=%s: %v", order.OutTradeNo, backfillErr)
		}
	}
	if err := order.MarkCheckoutAt(now); err != nil && !errors.Is(err, models.ErrOrderStateConflict) {
		utils.Warn("记录收银台时间失败: %v", err)
	}
	writePayStartSubmit(c, signer, order, returnToken, effectiveType)
}

func writePayStartSubmit(c *gin.Context, signer *epayv2.Signer, order *models.SubscriptionOrder, returnToken, paymentType string) {
	if err := payment.ValidateMethodType(paymentType); err != nil {
		utils.Warn("拒绝签名非法的支付方式 out_trade_no=%s: %v", order.OutTradeNo, err)
		writePaymentMethodConfigInvalidPage(c)
		return
	}
	params, err := signer.BuildSubmitParams(epayv2.SubmitRequest{
		OutTradeNo:  order.OutTradeNo,
		Name:        fmt.Sprintf("订阅服务 %d 天", paymentDurationDays(order.DurationSeconds)),
		MoneyCents:  order.AmountCents,
		NotifyPath:  paymentNotifyPath,
		ReturnPath:  paymentReturnPath(order.OutTradeNo, returnToken),
		PaymentType: paymentType,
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
		shareToken, _ := paidShareToken(order.ShareID)
		writePendingPaymentPageWithStatus(c, http.StatusOK, shareToken, order, c.Param("return_token"))
	default:
		writeFailedPaymentPage(c, "订单已关闭，未完成支付。")
	}
}

// PayStatus 返回订单状态的 JSON。只有票据正确且已支付时才返回订阅链接。
func PayStatus(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Frame-Options", "DENY")
	c.Header("Content-Security-Policy", "frame-ancestors 'none'")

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
