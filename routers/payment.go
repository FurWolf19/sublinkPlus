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
}
