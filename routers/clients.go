package routers

import (
	"sublink/api"
	"sublink/middlewares"

	"github.com/gin-gonic/gin"
)

func Clients(r *gin.Engine) {
	ClientsGroup := r.Group("/c")
	ClientsGroup.Use(middlewares.GetIp)
	{
		// ClientsGroup.GET("/v2ray/:subname", api.GetV2ray)
		// ClientsGroup.GET("/clash/:subname", api.GetClash)
		// ClientsGroup.GET("/surge/:subname", api.GetSurge)
		// /c 与 /c/ 都要直接进订阅处理：只注册 /c/ 时 gin 会对 /c 发 301/307，
		// 订阅客户端因此拿到重定向而不是配置。
		ClientsGroup.GET("", api.GetClient)
		ClientsGroup.HEAD("", api.GetClient)
		ClientsGroup.GET("/", api.GetClient)
		ClientsGroup.HEAD("/", api.GetClient)
	}

}
