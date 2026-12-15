package epayv2

import (
	"net/url"
	"testing"
)

func TestBuildSubmitParams(t *testing.T) {
	signer := newSelfSignedSigner(t)

	values, err := signer.BuildSubmitParams(SubmitRequest{
		OutTradeNo: "SL20240101000000a1b2c3d4e5f6a7b8",
		Name:       "月付套餐",
		MoneyCents: 1234,
		NotifyPath: "/api/pay/notify",
		ReturnPath: "pay/return",
		Timestamp:  1700000000,
	})
	if err != nil {
		t.Fatalf("BuildSubmitParams: %v", err)
	}

	expected := map[string]string{
		"pid":          "1001",
		"out_trade_no": "SL20240101000000a1b2c3d4e5f6a7b8",
		"notify_url":   "https://sub.example.com/api/pay/notify",
		"return_url":   "https://sub.example.com/pay/return",
		"name":         "月付套餐",
		"money":        "12.34",
		"timestamp":    "1700000000",
		"sign_type":    SignTypeRSA,
	}
	for key, want := range expected {
		if got := values.Get(key); got != want {
			t.Fatalf("%s=%q, want %q", key, got, want)
		}
	}
	if got := values.Get("sign"); got == "" {
		t.Fatal("缺少 sign")
	}
	if got := values.Get("type"); got != "" {
		t.Fatalf("未配置 PaymentType 时不应带 type，got %q", got)
	}

	allowed := map[string]struct{}{
		"pid": {}, "type": {}, "out_trade_no": {}, "notify_url": {}, "return_url": {},
		"name": {}, "money": {}, "timestamp": {}, "sign_type": {}, "sign": {},
	}
	for key := range values {
		if _, ok := allowed[key]; !ok {
			t.Fatalf("出现协议外的表单字段 %q", key)
		}
	}

	if err := signer.Verify(values); err != nil {
		t.Fatalf("提交参数验签失败: %v", err)
	}
}

func TestBuildSubmitParamsUsesConfiguredPaymentType(t *testing.T) {
	signer := newSigner(t, func(cfg *Config) {
		cfg.PaymentType = "alipay"
	})
	request := SubmitRequest{
		OutTradeNo: "SL20240101000000a1b2c3d4e5f6a7b8",
		Name:       "月付套餐",
		MoneyCents: 100,
		NotifyPath: "/api/pay/notify",
		ReturnPath: "/pay/return",
		Timestamp:  1700000000,
	}

	values, err := signer.BuildSubmitParams(request)
	if err != nil {
		t.Fatalf("BuildSubmitParams: %v", err)
	}
	if got := values.Get("type"); got != "alipay" {
		t.Fatalf("type=%q, want alipay", got)
	}

	request.PaymentType = "wxpay"
	overridden, err := signer.BuildSubmitParams(request)
	if err != nil {
		t.Fatalf("BuildSubmitParams with override: %v", err)
	}
	if got := overridden.Get("type"); got != "wxpay" {
		t.Fatalf("type=%q, want wxpay", got)
	}
}

func TestBuildSubmitParamsErrors(t *testing.T) {
	signer := newTestSigner(t)
	valid := SubmitRequest{
		OutTradeNo: "SL20240101000000a1b2c3d4e5f6a7b8",
		Name:       "月付套餐",
		MoneyCents: 100,
		NotifyPath: "/api/pay/notify",
		ReturnPath: "/pay/return",
		Timestamp:  1700000000,
	}

	cases := []struct {
		name    string
		mutate  func(*SubmitRequest)
		wantErr error
	}{
		{name: "空订单号", mutate: func(r *SubmitRequest) { r.OutTradeNo = "" }, wantErr: ErrMissingField},
		{name: "订单号含空格", mutate: func(r *SubmitRequest) { r.OutTradeNo = "SL 2024" }, wantErr: ErrInvalidOutTradeNo},
		{name: "空商品名", mutate: func(r *SubmitRequest) { r.Name = "  " }, wantErr: ErrMissingField},
		{name: "负金额", mutate: func(r *SubmitRequest) { r.MoneyCents = -1 }, wantErr: ErrInvalidAmount},
		{name: "空 notify 路径", mutate: func(r *SubmitRequest) { r.NotifyPath = "" }, wantErr: ErrMissingField},
		{name: "空 return 路径", mutate: func(r *SubmitRequest) { r.ReturnPath = "" }, wantErr: ErrMissingField},
		{name: "绝对 notify 地址", mutate: func(r *SubmitRequest) { r.NotifyPath = "https://evil.example.com/notify" }, wantErr: ErrInvalidField},
		{name: "协议相对 notify 地址", mutate: func(r *SubmitRequest) { r.NotifyPath = "//evil.example.com/notify" }, wantErr: ErrInvalidField},
		{name: "负时间戳", mutate: func(r *SubmitRequest) { r.Timestamp = -1 }, wantErr: ErrInvalidField},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request := valid
			testCase.mutate(&request)
			_, err := signer.BuildSubmitParams(request)
			requireErrorIs(t, testCase.name, err, testCase.wantErr)
		})
	}
}

func TestBuildSubmitParamsCannotOverrideNotifyOrReturn(t *testing.T) {
	signer := newTestSigner(t)

	// SubmitRequest 没有接收完整 URL 的字段，传绝对地址只能得到错误，
	// 请求参数因此无法覆盖服务端决定的通知/回跳地址。
	_, err := signer.BuildSubmitParams(SubmitRequest{
		OutTradeNo: "SL20240101000000a1b2c3d4e5f6a7b8",
		Name:       "月付套餐",
		MoneyCents: 100,
		NotifyPath: "https://attacker.example.com/notify",
		ReturnPath: "/pay/return",
		Timestamp:  1700000000,
	})
	requireErrorIs(t, "绝对 notify 地址", err, ErrInvalidField)
}

func TestBuildURLs(t *testing.T) {
	signer := newSigner(t, func(cfg *Config) {
		cfg.APIURL = "https://pay.example.com"
		cfg.PublicBaseURL = "https://sub.example.com/base"
	})

	submitURL, err := signer.BuildSubmitURL()
	if err != nil {
		t.Fatalf("BuildSubmitURL: %v", err)
	}
	if submitURL != "https://pay.example.com/api/pay/submit" {
		t.Fatalf("submit url=%q", submitURL)
	}

	notifyURL, err := signer.BuildNotifyURL("/api/pay/notify")
	if err != nil {
		t.Fatalf("BuildNotifyURL: %v", err)
	}
	if notifyURL != "https://sub.example.com/base/api/pay/notify" {
		t.Fatalf("notify url=%q", notifyURL)
	}

	returnURL, err := signer.BuildReturnURL("pay/return")
	if err != nil {
		t.Fatalf("BuildReturnURL: %v", err)
	}
	if returnURL != "https://sub.example.com/base/pay/return" {
		t.Fatalf("return url=%q", returnURL)
	}

	for _, path := range []string{"", "https://evil.example.com/x", "//evil.example.com/x"} {
		if _, err := signer.BuildNotifyURL(path); err == nil {
			t.Fatalf("BuildNotifyURL(%q) 应当报错", path)
		}
	}
}

func TestBuildSubmitParamsTimestampDefaultsToNow(t *testing.T) {
	signer := newTestSigner(t)
	values, err := signer.BuildSubmitParams(SubmitRequest{
		OutTradeNo: "SL20240101000000a1b2c3d4e5f6a7b8",
		Name:       "月付套餐",
		MoneyCents: 100,
		NotifyPath: "/api/pay/notify",
		ReturnPath: "/pay/return",
	})
	if err != nil {
		t.Fatalf("BuildSubmitParams: %v", err)
	}
	timestamp := values.Get("timestamp")
	if timestamp == "" || timestamp == "0" {
		t.Fatalf("timestamp=%q，未取当前时间", timestamp)
	}
	if !isASCIIDigits(timestamp) {
		t.Fatalf("timestamp=%q 不是十进制数字", timestamp)
	}
}

func TestBuildSubmitParamsKeepsSpecialCharactersRaw(t *testing.T) {
	signer := newSelfSignedSigner(t)
	values, err := signer.BuildSubmitParams(SubmitRequest{
		OutTradeNo: "SL20240101000000a1b2c3d4e5f6a7b8",
		Name:       "套餐 A+B 100%&=",
		MoneyCents: 1,
		NotifyPath: "/api/pay/notify",
		ReturnPath: "/pay/return",
		Timestamp:  1700000000,
	})
	if err != nil {
		t.Fatalf("BuildSubmitParams: %v", err)
	}
	if got := values.Get("name"); got != "套餐 A+B 100%&=" {
		t.Fatalf("name=%q，值被改写", got)
	}
	if got := CanonicalString(values); !containsAll(got, "name=套餐 A+B 100%&=") {
		t.Fatalf("规范串 %q 未包含解码后的商品名", got)
	}
	// 表单编码再解析后仍可验签。
	parsed, err := url.ParseQuery(values.Encode())
	if err != nil {
		t.Fatalf("ParseQuery: %v", err)
	}
	if err := signer.Verify(parsed); err != nil {
		t.Fatalf("Verify parsed form: %v", err)
	}
}

func containsAll(value, substring string) bool {
	return len(value) >= len(substring) && indexOf(value, substring) >= 0
}

func indexOf(value, substring string) int {
	for index := 0; index+len(substring) <= len(value); index++ {
		if value[index:index+len(substring)] == substring {
			return index
		}
	}

	return -1
}
