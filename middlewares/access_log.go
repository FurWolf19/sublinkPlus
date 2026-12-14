package middlewares

import "github.com/gin-gonic/gin"

// AccessLogger 保留基础访问日志，但不记录 query string，
// 避免 /c?token= 与支付通知 ?sign= 等凭据写入日志。
func AccessLogger() gin.HandlerFunc {
	return gin.LoggerWithConfig(gin.LoggerConfig{SkipQueryString: true})
}
