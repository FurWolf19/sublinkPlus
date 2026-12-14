package routers

import (
	"net/http"
	"strings"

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

const clientFallbackNotFoundHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head><meta charset="utf-8"><title>订阅链接无效</title></head>
<body><main><h1>订阅链接无效</h1><p>该订阅链接不存在或已被删除。</p></main></body>
</html>`

const clientFallbackMethodHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head><meta charset="utf-8"><title>请求方法不允许</title></head>
<body><main><h1>请求方法不允许</h1><p>该订阅链接只支持 GET 和 HEAD 请求。</p></main></body>
</html>`

func writeClientFallback(c *gin.Context, status int, body string) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Status(status)
	c.Writer.WriteHeaderNow()
	if c.Request.Method == http.MethodHead {
		return
	}
	_, _ = c.Writer.WriteString(body)
}

// HandleClientFallback 处理 /c 命名空间里未匹配到路由的请求：
// /c 与 /c/ 上非 GET/HEAD 返回 405，其余 /c/... 返回最小 HTML 404。
// 返回 true 表示已写出响应，调用方不要再走 SPA fallback。
func HandleClientFallback(c *gin.Context) bool {
	path := c.Request.URL.Path
	if path != "/c" && path != "/c/" && !strings.HasPrefix(path, "/c/") {
		return false
	}
	if path == "/c" || path == "/c/" {
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Header("Allow", "GET, HEAD")
			writeClientFallback(c, http.StatusMethodNotAllowed, clientFallbackMethodHTML)
			return true
		}
	}
	writeClientFallback(c, http.StatusNotFound, clientFallbackNotFoundHTML)
	return true
}
