package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"sublink/models"
	"sublink/utils"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// epayNotifyTradeSuccess 是网关表示支付成功的唯一状态值。
const epayNotifyTradeSuccess = "TRADE_SUCCESS"

// epayNotifyFail 是网关重试的响应体：除 success 外都会被当作失败重试。
func epayNotifyFail(c *gin.Context) {
	c.String(http.StatusOK, "fail")
}

// EpayNotify 处理易支付 v2 异步通知。
//
// 只有验签通过、pid 与金额匹配、且本地未支付订单（pending 或已关闭）成功
// 转成已支付并提交事务后才回 "success"；任何拒绝都回 "fail" 让网关重试。
// 重复通知是幂等的：已支付订单不会再延长 paid_until，不同 trade_no 也安全回 success。
func EpayNotify(c *gin.Context) {
	values := c.Request.URL.Query()

	signer, cfg, err := newEpaySigner()
	if err != nil {
		utils.Error("epay 通知：支付配置不可用: %v", err)
		epayNotifyFail(c)
		return
	}

	notification, err := signer.ParseNotification(values)
	if err != nil {
		utils.Warn("epay 通知：字段或签名校验失败: %v", err)
		epayNotifyFail(c)
		return
	}
	if notification.PID != cfg.PID {
		utils.Warn("epay 通知：pid 不匹配 out_trade_no=%s", notification.OutTradeNo)
		epayNotifyFail(c)
		return
	}
	if notification.TradeStatus != epayNotifyTradeSuccess {
		utils.Warn("epay 通知：非成功交易状态 out_trade_no=%s status=%s", notification.OutTradeNo, notification.TradeStatus)
		epayNotifyFail(c)
		return
	}

	amountCents, err := notification.AmountCents()
	if err != nil {
		utils.Warn("epay 通知：金额格式无效 out_trade_no=%s", notification.OutTradeNo)
		epayNotifyFail(c)
		return
	}

	order, err := models.GetSubscriptionOrderByOutTradeNo(notification.OutTradeNo)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			utils.Error("epay 通知：查询订单失败: %v", err)
		}
		utils.Warn("epay 通知：未知订单 out_trade_no=%s", notification.OutTradeNo)
		epayNotifyFail(c)
		return
	}
	if amountCents != order.AmountCents {
		utils.Warn("epay 通知：金额与订单不一致 out_trade_no=%s", notification.OutTradeNo)
		epayNotifyFail(c)
		return
	}
	if notifyType := strings.TrimSpace(notification.Type); notifyType != "" && order.PaymentType != "" && notifyType != order.PaymentType {
		// 网关回传的 type 与订单记录不一致时只记录，不拒绝真实到账。
		utils.Warn("epay 通知：支付方式与订单不一致，按已签名到账继续 out_trade_no=%s order_type=%s notify_type=%s",
			notification.OutTradeNo, order.PaymentType, notifyType)
	}

	alreadyPaid, err := order.ConfirmPaid(notification.TradeNo, time.Now())
	if err != nil {
		if errors.Is(err, models.ErrOrderStateConflict) {
			// 并发请求可能已经把它标成已支付；重新读取后按幂等处理。
			if fresh, reloadErr := models.GetSubscriptionOrderByID(order.ID); reloadErr == nil && fresh.Status == models.OrderStatusPaid {
				c.String(http.StatusOK, "success")
				return
			}
		}
		utils.Warn("epay 通知：确认支付失败 out_trade_no=%s: %v", notification.OutTradeNo, err)
		epayNotifyFail(c)
		return
	}

	if alreadyPaid {
		if order.TradeNo != "" && order.TradeNo != strings.TrimSpace(notification.TradeNo) {
			utils.Warn("epay 通知：订单已由其他交易号支付，忽略重复通知 out_trade_no=%s order_trade_no=%s notify_trade_no=%s",
				notification.OutTradeNo, order.TradeNo, notification.TradeNo)
		} else {
			utils.Info("epay 通知：订单已支付，忽略重复通知 out_trade_no=%s", notification.OutTradeNo)
		}
	} else {
		utils.Info("epay 通知：订单已支付 out_trade_no=%s", notification.OutTradeNo)
	}
	c.String(http.StatusOK, "success")
}
