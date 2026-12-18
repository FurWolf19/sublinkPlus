// Package payment 嵌入面向订阅用户的最小付款页面。
//
// 页面与样式独立于前端构建产物：没有 webs 构建时也必须可用。
// 这里只做模板渲染，不读写数据库、不签名、不发网络请求。
package payment

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"sync"
)

//go:embed pages/*.html
var pageFS embed.FS

// FormField 是自动提交表单里的一个隐藏字段。
type FormField struct {
	Name  string
	Value string
}

// PageData 是付款/确认/成功等页面共用的渲染数据。
type PageData struct {
	Title           string
	Heading         string
	Message         string
	Amount          string
	DurationDays    int64
	StartURL        string
	StartToken      string
	StatusURL       string
	SubscriptionURL string
	FormAction      string
	Fields          []FormField
	// Methods 是付款页可选的支付方式；空表示由网关决定，不显示支付方式区块。
	Methods []Method
}

var (
	pageTemplatesOnce sync.Once
	pageTemplates     *template.Template
	pageTemplatesErr  error
)

func loadPageTemplates() (*template.Template, error) {
	pageTemplatesOnce.Do(func() {
		pageTemplates, pageTemplatesErr = template.ParseFS(pageFS, "pages/*.html")
	})
	return pageTemplates, pageTemplatesErr
}

// Render 执行指定模板并返回 HTML 字节。
// 模板名是 pages 目录下的文件名，例如 "pay.html"。
func Render(name string, data PageData) ([]byte, error) {
	templates, err := loadPageTemplates()
	if err != nil {
		return nil, fmt.Errorf("payment: 解析页面模板失败: %w", err)
	}

	var buffer bytes.Buffer
	if err := templates.ExecuteTemplate(&buffer, name, data); err != nil {
		return nil, fmt.Errorf("payment: 渲染页面 %s 失败: %w", name, err)
	}
	return buffer.Bytes(), nil
}
