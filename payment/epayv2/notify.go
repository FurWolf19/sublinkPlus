package epayv2

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Notification 是网关通知或浏览器回跳携带的 v2 字段。
//
// 金额校验（与订单金额比对）由服务层负责，适配层只提供 AmountCents；
// timestamp 也不做硬性时效判定，需要时调用 TimestampUnix 自行判断。
type Notification struct {
	PID         string
	TradeNo     string
	OutTradeNo  string
	Type        string
	Name        string
	Money       string
	TradeStatus string
	APITradeNo  string
	Buyer       string
	Param       string
	Timestamp   string
	Sign        string
	SignType    string
}

// AmountCents 把通知里的金额字符串换算成分。
func (n Notification) AmountCents() (int64, error) {
	return ParseAmountCents(n.Money)
}

// TimestampUnix 把通知里的时间戳换算成 Unix 秒，供调用方判断时效。
func (n Notification) TimestampUnix() (int64, error) {
	raw := strings.TrimSpace(n.Timestamp)
	if raw == "" {
		return 0, fmt.Errorf("%w: timestamp", ErrMissingField)
	}
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: timestamp %q", ErrInvalidField, raw)
	}

	return seconds, nil
}

// 通知必须先通过这些字段的检查，才会进入验签；缺字段与验签失败因此可区分。
var notifyRequiredFields = []string{"pid", "out_trade_no", "money", "timestamp"}

// ParseNotification 解析并验证网关通知或浏览器回跳。
//
// 拒绝缺失 sign、缺失 sign_type、sign_type 不是 RSA 的参数；验签失败返回
// ErrSignatureMismatch。验签覆盖收到的全部非空字段。
func (s *Signer) ParseNotification(values url.Values) (Notification, error) {
	if s == nil || s.platformKey == nil {
		return Notification{}, ErrNotConfigured
	}
	if strings.TrimSpace(values.Get("sign")) == "" {
		return Notification{}, ErrMissingSign
	}
	signType := strings.TrimSpace(values.Get("sign_type"))
	if signType == "" {
		return Notification{}, ErrMissingSignType
	}
	if signType != SignTypeRSA {
		return Notification{}, fmt.Errorf("%w: %q", ErrUnsupportedSignType, signType)
	}
	for _, field := range notifyRequiredFields {
		if strings.TrimSpace(values.Get(field)) == "" {
			return Notification{}, fmt.Errorf("%w: %s", ErrMissingField, field)
		}
	}
	if _, err := strconv.ParseInt(strings.TrimSpace(values.Get("timestamp")), 10, 64); err != nil {
		return Notification{}, fmt.Errorf("%w: timestamp %q", ErrInvalidField, values.Get("timestamp"))
	}
	if err := s.Verify(values); err != nil {
		return Notification{}, err
	}

	return Notification{
		PID:         values.Get("pid"),
		TradeNo:     values.Get("trade_no"),
		OutTradeNo:  values.Get("out_trade_no"),
		Type:        values.Get("type"),
		Name:        values.Get("name"),
		Money:       values.Get("money"),
		TradeStatus: values.Get("trade_status"),
		APITradeNo:  values.Get("api_trade_no"),
		Buyer:       values.Get("buyer"),
		Param:       values.Get("param"),
		Timestamp:   values.Get("timestamp"),
		Sign:        values.Get("sign"),
		SignType:    values.Get("sign_type"),
	}, nil
}
