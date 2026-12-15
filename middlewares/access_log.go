package middlewares

import (
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const redactedPaymentPathSegment = "[redacted]"

// 支付回跳与状态接口把订单号和返回票据放在路径段里，访问日志必须去掉这两段。
var redactedPaymentPathPrefixes = []string{
	"/pay/return/",
	"/pay/status/",
	"/pay/start/",
}

// AccessLogger 保留基础访问日志，但不记录 query string，
// 避免 /c?token= 与支付通知 ?sign= 等凭据写入日志；
// 同时脱敏支付回跳与状态接口路径中的订单号和返回票据。
func AccessLogger() gin.HandlerFunc {
	return gin.LoggerWithConfig(gin.LoggerConfig{
		SkipQueryString: true,
		Formatter:       accessLogFormatter,
	})
}

// accessLogFormatter 保持与 gin v1.12.0 默认 formatter 相同的输出格式，
// 仅在格式化前替换 Path。gin 未导出默认 formatter，升级 gin 时需同步此处格式。
func accessLogFormatter(param gin.LogFormatterParams) string {
	param.Path = redactPaymentPath(param.Path)

	var statusColor, methodColor, resetColor, latencyColor string
	if param.IsOutputColor() {
		statusColor = param.StatusCodeColor()
		methodColor = param.MethodColor()
		resetColor = param.ResetColor()
		latencyColor = param.LatencyColor()
	}

	switch {
	case param.Latency > time.Minute:
		param.Latency = param.Latency.Truncate(time.Second * 10)
	case param.Latency > time.Second:
		param.Latency = param.Latency.Truncate(time.Millisecond * 10)
	case param.Latency > time.Millisecond:
		param.Latency = param.Latency.Truncate(time.Microsecond * 10)
	}

	return fmt.Sprintf("[GIN] %v |%s %3d %s|%s %8v %s| %15s |%s %-7s %s %#v\n%s",
		param.TimeStamp.Format("2006/01/02 - 15:04:05"),
		statusColor, param.StatusCode, resetColor,
		latencyColor, param.Latency, resetColor,
		param.ClientIP,
		methodColor, param.Method, resetColor,
		param.Path,
		param.ErrorMessage,
	)
}

// redactPaymentPath 只处理支付回跳、状态与兼容启动路径，
// 保留静态前缀，丢弃其后的全部动态段。
func redactPaymentPath(path string) string {
	for _, prefix := range redactedPaymentPathPrefixes {
		if strings.HasPrefix(path, prefix) {
			return prefix + redactedPaymentPathSegment
		}
	}
	return path
}
