package epayv2

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// SubmitRequest 描述一次收单请求的商户侧数据。时间戳为 0 时取当前 UTC 秒。
type SubmitRequest struct {
	OutTradeNo  string
	Name        string
	MoneyCents  int64
	NotifyPath  string
	ReturnPath  string
	PaymentType string
	Timestamp   int64
}

// BuildSubmitURL 返回网关收单地址。
func (s *Signer) BuildSubmitURL() (string, error) {
	if s == nil || s.apiBaseURL == "" {
		return "", ErrNotConfigured
	}

	return joinPath(s.apiBaseURL, SubmitPath)
}

// BuildNotifyURL 把调用方给定的路径接到 PublicBaseURL 上。
func (s *Signer) BuildNotifyURL(path string) (string, error) {
	if s == nil || s.publicBaseURL == "" {
		return "", ErrNotConfigured
	}

	return joinPath(s.publicBaseURL, path)
}

// BuildReturnURL 把调用方给定的路径接到 PublicBaseURL 上。
func (s *Signer) BuildReturnURL(path string) (string, error) {
	if s == nil || s.publicBaseURL == "" {
		return "", ErrNotConfigured
	}

	return joinPath(s.publicBaseURL, path)
}

// BuildSubmitParams 构建 api/pay/submit 的表单参数并完成签名。
//
// notify_url 与 return_url 只接受相对路径，服务端自行拼接到 PublicBaseURL，
// 调用方无法用请求输入覆盖它们。
func (s *Signer) BuildSubmitParams(request SubmitRequest) (url.Values, error) {
	if s == nil || s.privateKey == nil {
		return nil, ErrNotConfigured
	}
	if err := validateOutTradeNo(request.OutTradeNo); err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.Name) == "" {
		return nil, fmt.Errorf("%w: name", ErrMissingField)
	}
	if request.Timestamp < 0 {
		return nil, fmt.Errorf("%w: timestamp %d", ErrInvalidField, request.Timestamp)
	}

	money, err := FormatAmountCents(request.MoneyCents)
	if err != nil {
		return nil, err
	}
	notifyURL, err := s.BuildNotifyURL(request.NotifyPath)
	if err != nil {
		return nil, err
	}
	returnURL, err := s.BuildReturnURL(request.ReturnPath)
	if err != nil {
		return nil, err
	}

	timestamp := request.Timestamp
	if timestamp == 0 {
		timestamp = time.Now().Unix()
	}
	paymentType := strings.TrimSpace(request.PaymentType)
	if paymentType == "" {
		paymentType = s.paymentType
	}

	values := url.Values{}
	values.Set("pid", s.pid)
	if paymentType != "" {
		values.Set("type", paymentType)
	}
	values.Set("out_trade_no", request.OutTradeNo)
	values.Set("notify_url", notifyURL)
	values.Set("return_url", returnURL)
	values.Set("name", request.Name)
	values.Set("money", money)
	values.Set("timestamp", strconv.FormatInt(timestamp, 10))
	if err := s.SignValues(values); err != nil {
		return nil, err
	}

	return values, nil
}
