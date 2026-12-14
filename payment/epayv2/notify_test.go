package epayv2

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestParseNotificationValid(t *testing.T) {
	signer := newTestSigner(t)
	values := notifyValues(t, nil)

	notification, err := signer.ParseNotification(values)
	if err != nil {
		t.Fatalf("ParseNotification: %v", err)
	}

	fields := []struct {
		name string
		got  string
		want string
	}{
		{"PID", notification.PID, "1001"},
		{"TradeNo", notification.TradeNo, "2024010112345678901"},
		{"OutTradeNo", notification.OutTradeNo, "SL20240101000000a1b2c3d4e5f6a7b8"},
		{"Type", notification.Type, "alipay"},
		{"Name", notification.Name, "月付套餐"},
		{"Money", notification.Money, "12.34"},
		{"TradeStatus", notification.TradeStatus, "TRADE_SUCCESS"},
		{"APITradeNo", notification.APITradeNo, "4200001234202401011234567890"},
		{"Buyer", notification.Buyer, "buyer@example.com"},
		{"Param", notification.Param, "sub=abc"},
		{"Timestamp", notification.Timestamp, "1700000000"},
		{"SignType", notification.SignType, SignTypeRSA},
	}
	for _, field := range fields {
		if field.got != field.want {
			t.Fatalf("%s=%q, want %q", field.name, field.got, field.want)
		}
	}
	if notification.Sign == "" {
		t.Fatal("Sign 为空")
	}

	cents, err := notification.AmountCents()
	if err != nil {
		t.Fatalf("AmountCents: %v", err)
	}
	if cents != 1234 {
		t.Fatalf("AmountCents=%d, want 1234", cents)
	}

	seconds, err := notification.TimestampUnix()
	if err != nil {
		t.Fatalf("TimestampUnix: %v", err)
	}
	if seconds != 1700000000 {
		t.Fatalf("TimestampUnix=%d, want 1700000000", seconds)
	}
}

func TestParseNotificationRejectsMissingSign(t *testing.T) {
	signer := newTestSigner(t)
	values := notifyValues(t, nil)
	values.Del("sign")

	requireErrorIs(t, "缺失 sign", parseNotificationError(signer, values), ErrMissingSign)
}

func TestParseNotificationRejectsMissingSignType(t *testing.T) {
	signer := newTestSigner(t)
	values := notifyValues(t, func(values url.Values) {
		values.Del("sign_type")
	})

	requireErrorIs(t, "缺失 sign_type", parseNotificationError(signer, values), ErrMissingSignType)
}

func TestParseNotificationRejectsUnsupportedSignType(t *testing.T) {
	signer := newTestSigner(t)
	for _, signType := range []string{"MD5", "rsa", "RSA1"} {
		values := notifyValues(t, func(values url.Values) {
			values.Set("sign_type", signType)
		})
		requireErrorIs(t, "sign_type="+signType, parseNotificationError(signer, values), ErrUnsupportedSignType)
	}
}

func TestParseNotificationRejectsMissingRequiredFields(t *testing.T) {
	signer := newTestSigner(t)
	for _, field := range []string{"pid", "out_trade_no", "money"} {
		values := notifyValues(t, func(values url.Values) {
			values.Del(field)
		})
		requireErrorIs(t, "缺失 "+field, parseNotificationError(signer, values), ErrMissingField)
	}
}

func TestParseNotificationRejectsTamperedFields(t *testing.T) {
	signer := newTestSigner(t)

	cases := []struct {
		name   string
		mutate func(url.Values)
	}{
		{name: "篡改金额", mutate: func(values url.Values) { values.Set("money", "0.01") }},
		{name: "篡改订单号", mutate: func(values url.Values) { values.Set("out_trade_no", "SL-other") }},
		{name: "篡改状态", mutate: func(values url.Values) { values.Set("trade_status", "TRADE_CLOSED") }},
		{name: "追加字段", mutate: func(values url.Values) { values.Set("param", "tampered=1") }},
		{name: "追加未知字段", mutate: func(values url.Values) { values.Set("extra", "1") }},
		{name: "签名被截断", mutate: func(values url.Values) {
			sign := values.Get("sign")
			values.Set("sign", sign[:len(sign)-4])
		}},
		{name: "签名不是 base64", mutate: func(values url.Values) { values.Set("sign", "***") }},
		{name: "签名空白", mutate: func(values url.Values) { values.Set("sign", "   ") }},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			values := notifyValues(t, nil)
			testCase.mutate(values)

			err := parseNotificationError(signer, values)
			if testCase.name == "签名空白" {
				requireErrorIs(t, testCase.name, err, ErrMissingSign)
				return
			}
			requireErrorIs(t, testCase.name, err, ErrSignatureMismatch)
		})
	}
}

func TestParseNotificationAcceptsSpaceAsPlus(t *testing.T) {
	signer := newTestSigner(t)

	// 表单解码会把 base64 的 "+" 变成空格。找一个签名里确实含 "+" 的通知，
	// 把 "+" 换成空格后仍应验签通过。
	for offset := range 64 {
		values := notifyValues(t, func(values url.Values) {
			values.Set("timestamp", strconv.Itoa(1700000000+offset))
		})
		sign := values.Get("sign")
		if !strings.Contains(sign, "+") {
			continue
		}

		values.Set("sign", strings.ReplaceAll(sign, "+", " "))
		if _, err := signer.ParseNotification(values); err != nil {
			t.Fatalf("空格形式的 + 被拒绝: %v", err)
		}
		return
	}

	t.Fatal("64 次尝试内未生成含 + 的签名，测试无法覆盖空格场景")
}

func TestParseNotificationAcceptsOldTimestamp(t *testing.T) {
	signer := newTestSigner(t)
	values := notifyValues(t, func(values url.Values) {
		values.Set("timestamp", "1000000000")
	})

	notification, err := signer.ParseNotification(values)
	if err != nil {
		t.Fatalf("旧通知被拒绝: %v", err)
	}
	seconds, err := notification.TimestampUnix()
	if err != nil {
		t.Fatalf("TimestampUnix: %v", err)
	}
	if seconds != 1000000000 {
		t.Fatalf("TimestampUnix=%d, want 1000000000", seconds)
	}
}

func TestParseNotificationFormEncodedRoundTrip(t *testing.T) {
	signer := newTestSigner(t)

	for offset := range 16 {
		values := notifyValues(t, func(values url.Values) {
			values.Set("timestamp", strconv.Itoa(1700000000+offset))
			values.Set("name", "套餐 A+B 100%&=")
		})
		parsed, err := url.ParseQuery(values.Encode())
		if err != nil {
			t.Fatalf("ParseQuery: %v", err)
		}

		notification, err := signer.ParseNotification(parsed)
		if err != nil {
			t.Fatalf("表单编码往返后验签失败: %v", err)
		}
		if notification.Name != "套餐 A+B 100%&=" {
			t.Fatalf("name=%q，特殊字符被改写", notification.Name)
		}
	}
}

func TestNotificationAmountAndTimestampErrors(t *testing.T) {
	signer := newTestSigner(t)

	invalidMoney := notifyValues(t, func(values url.Values) {
		values.Set("money", "12.345")
	})
	notification, err := signer.ParseNotification(invalidMoney)
	if err != nil {
		t.Fatalf("ParseNotification: %v", err)
	}
	requireErrorIs(t, "三位小数金额", amountError(notification), ErrInvalidAmount)

	invalidTimestamp := notifyValues(t, func(values url.Values) {
		values.Set("timestamp", "not-a-number")
	})
	notification, err = signer.ParseNotification(invalidTimestamp)
	if err != nil {
		t.Fatalf("ParseNotification: %v", err)
	}
	requireErrorIs(t, "非法时间戳", timestampError(notification), ErrInvalidField)

	missingTimestamp := notifyValues(t, func(values url.Values) {
		values.Del("timestamp")
	})
	notification, err = signer.ParseNotification(missingTimestamp)
	if err != nil {
		t.Fatalf("ParseNotification: %v", err)
	}
	requireErrorIs(t, "缺失时间戳", timestampError(notification), ErrMissingField)
}

func TestParseNotificationRejectsMissingNotificationFields(t *testing.T) {
	signer := newTestSigner(t)

	if _, err := signer.ParseNotification(url.Values{}); err == nil {
		t.Fatal("空参数应当报错")
	}
	if _, err := signer.ParseNotification(nil); err == nil {
		t.Fatal("nil 参数应当报错")
	}
}

func parseNotificationError(signer *Signer, values url.Values) error {
	_, err := signer.ParseNotification(values)

	return err
}

func amountError(notification Notification) error {
	_, err := notification.AmountCents()

	return err
}

func timestampError(notification Notification) error {
	_, err := notification.TimestampUnix()

	return err
}
