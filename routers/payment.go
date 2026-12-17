package routers

import (
	"sublink/api"
	"sublink/middlewares"

	"github.com/gin-gonic/gin"
)

// Payment 注册支付设置、公开支付流程与订单管理路由。
func Payment(r *gin.Engine) {
	settingsGroup := r.Group("/api/v1/settings")
	settingsGroup.Use(middlewares.AuthToken)
	{
		settingsGroup.GET("/payment", middlewares.DemoModeRestrict, api.GetPaymentSettings)
		settingsGroup.POST("/payment", middlewares.DemoModeRestrict, api.UpdatePaymentSettings)
	}

	// 公开支付流程：付款页提交、网关回跳与状态查询/手动刷新都不需要登录。
	// 新付款页用表单 token 在本地建单/复单；旧带票据路径保留兼容。
	r.POST("/pay/start", api.PayStart)
	r.POST("/pay/start/:out_trade_no/:return_token", api.PayStart)
	r.GET("/pay/return/:out_trade_no/:return_token", api.PayReturn)
	r.GET("/pay/status/:out_trade_no/:return_token", api.PayStatus)

	// 网关异步通知没有会话，验签与金额校验在处理器内完成。
	publicGroup := r.Group("/api/v1/public/payments")
	{
		publicGroup.GET("/epay/notify", api.EpayNotify)
	}

	// 订单管理：后台查看、管理员续费、人工补单与关闭。
	orderGroup := r.Group("/api/v1/orders")
	orderGroup.Use(middlewares.AuthToken, middlewares.DemoModeRestrict)
	{
		orderGroup.GET("", api.ListOrders)
		orderGroup.GET("/:id", api.GetOrder)
		orderGroup.POST("/renew", api.RenewOrder)
		orderGroup.POST("/:id/mark-paid", api.MarkOrderPaid)
		orderGroup.POST("/:id/close", api.CloseOrder)
	}
}
