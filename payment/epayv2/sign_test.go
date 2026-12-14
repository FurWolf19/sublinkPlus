package epayv2

import (
	"net/url"
	"testing"
)

func TestCanonicalString(t *testing.T) {
	cases := []struct {
		name   string
		values url.Values
		want   string
	}{
		{
			name:   "按 ASCII 升序",
			values: url.Values{"b": {"2"}, "a": {"1"}, "C": {"3"}},
			want:   "C=3&a=1&b=2",
		},
		{
			name:   "剔除 sign 与 sign_type",
			values: url.Values{"a": {"1"}, "sign": {"xyz"}, "sign_type": {"RSA"}},
			want:   "a=1",
		},
		{
			name:   "跳过空值",
			values: url.Values{"a": {"1"}, "b": {""}, "c": {"3"}},
			want:   "a=1&c=3",
		},
		{
			name:   "保留解码后的特殊字符",
			values: url.Values{"money": {"1.00"}, "name": {"套餐A+B 100%&="}},
			want:   "money=1.00&name=套餐A+B 100%&=",
		},
		{
			name:   "空参数",
			values: url.Values{},
			want:   "",
		},
		{
			name:   "同名键按传入顺序",
			values: url.Values{"a": {"1", "2"}},
			want:   "a=1&a=2",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := CanonicalString(testCase.values); got != testCase.want {
				t.Fatalf("CanonicalString()=%q, want %q", got, testCase.want)
			}
		})
	}
}

func TestSignMatchesStandardLibraryVector(t *testing.T) {
	signer := newTestSigner(t)
	merchant, _ := testKeyPair(t)

	values := url.Values{
		"pid":          {"1001"},
		"out_trade_no": {"SL20240101000000a1b2c3d4e5f6a7b8"},
		"notify_url":   {"https://sub.example.com/api/pay/notify"},
		"return_url":   {"https://sub.example.com/pay/return"},
		"name":         {"月付套餐"},
		"money":        {"1.00"},
		"timestamp":    {"1700000000"},
	}

	const wantCanonical = "money=1.00&name=月付套餐&notify_url=https://sub.example.com/api/pay/notify" +
		"&out_trade_no=SL20240101000000a1b2c3d4e5f6a7b8&pid=1001" +
		"&return_url=https://sub.example.com/pay/return&timestamp=1700000000"
	if got := CanonicalString(values); got != wantCanonical {
		t.Fatalf("CanonicalString()=%q, want %q", got, wantCanonical)
	}

	wantSignature := signWithKey(t, merchant, values)
	gotSignature, err := signer.Sign(values)
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	if gotSignature != wantSignature {
		t.Fatalf("Sign()=%q, want standard library result %q", gotSignature, wantSignature)
	}

	// 平台公钥就是商户公钥时，标准库签名必须能被适配层验签。
	selfSigned := newSigner(t, func(cfg *Config) {
		cfg.PlatformPublicKey = pkixBase64(t, &merchant.PublicKey)
	})
	values.Set("sign_type", SignTypeRSA)
	values.Set("sign", wantSignature)
	if err := selfSigned.Verify(values); err != nil {
		t.Fatalf("Verify standard library signature: %v", err)
	}
}

func TestSignValuesRoundTrip(t *testing.T) {
	signer := newSelfSignedSigner(t)
	values := url.Values{
		"pid":          {"1001"},
		"out_trade_no": {"SL20240101000000a1b2c3d4e5f6a7b8"},
		"money":        {"0.01"},
		"timestamp":    {"1700000000"},
	}

	if err := signer.SignValues(values); err != nil {
		t.Fatalf("SignValues: %v", err)
	}
	if got := values.Get("sign_type"); got != SignTypeRSA {
		t.Fatalf("sign_type=%q, want %q", got, SignTypeRSA)
	}
	if values.Get("sign") == "" {
		t.Fatal("SignValues 未写入 sign")
	}
	if err := signer.Verify(values); err != nil {
		t.Fatalf("Verify signed values: %v", err)
	}

	// 表单编码再解码（值里的 + % & = 会被编码）后仍应验签通过。
	parsed, err := url.ParseQuery(values.Encode())
	if err != nil {
		t.Fatalf("ParseQuery: %v", err)
	}
	if err := signer.Verify(parsed); err != nil {
		t.Fatalf("Verify form-encoded values: %v", err)
	}
}

func TestSignaturesCoverSpecialCharacters(t *testing.T) {
	signer := newSelfSignedSigner(t)
	values := url.Values{
		"pid":   {"1001"},
		"money": {"1.00"},
		"name":  {"套餐 A+B 100%&="},
	}
	if err := signer.SignValues(values); err != nil {
		t.Fatalf("SignValues: %v", err)
	}
	const wantCanonical = "money=1.00&name=套餐 A+B 100%&=&pid=1001"
	if got := CanonicalString(values); got != wantCanonical {
		t.Fatalf("CanonicalString()=%q, want %q", got, wantCanonical)
	}
	if err := signer.Verify(values); err != nil {
		t.Fatalf("Verify: %v", err)
	}
}

func TestVerifyRejectsTamperedValues(t *testing.T) {
	signer := newSelfSignedSigner(t)

	cases := []struct {
		name   string
		mutate func(url.Values)
	}{
		{name: "篡改金额", mutate: func(values url.Values) { values.Set("money", "0.01") }},
		{name: "追加字段", mutate: func(values url.Values) { values.Set("param", "tampered") }},
		{name: "追加备注字段", mutate: func(values url.Values) { values.Set("name", "另一个套餐") }},
		{name: "签名被截断", mutate: func(values url.Values) {
			values.Set("sign", values.Get("sign")[:len(values.Get("sign"))-4])
		}},
		{name: "签名不是 base64", mutate: func(values url.Values) { values.Set("sign", "***") }},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			values := url.Values{
				"pid":          {"1001"},
				"out_trade_no": {"SL20240101000000a1b2c3d4e5f6a7b8"},
				"money":        {"12.34"},
				"timestamp":    {"1700000000"},
			}
			if err := signer.SignValues(values); err != nil {
				t.Fatalf("SignValues: %v", err)
			}
			testCase.mutate(values)

			requireErrorIs(t, testCase.name, signer.Verify(values), ErrSignatureMismatch)
		})
	}
}

func TestVerifyIgnoresEmptyExtraField(t *testing.T) {
	signer := newSelfSignedSigner(t)
	values := url.Values{"pid": {"1001"}, "money": {"1.00"}}
	if err := signer.SignValues(values); err != nil {
		t.Fatalf("SignValues: %v", err)
	}
	values.Set("param", "")
	if err := signer.Verify(values); err != nil {
		t.Fatalf("Verify with empty extra field: %v", err)
	}
}

func TestVerifyRejectsWrongPublicKey(t *testing.T) {
	merchant, platform := testKeyPair(t)
	values := url.Values{
		"pid":          {"1001"},
		"money":        {"1.00"},
		"out_trade_no": {"SL20240101000000a1b2c3d4e5f6a7b8"},
		"sign_type":    {SignTypeRSA},
	}
	// 用平台私钥签名，但配置里放的是商户公钥，验签必须失败。
	values.Set("sign", signWithKey(t, platform, values))

	signer := newSigner(t, func(cfg *Config) {
		cfg.PlatformPublicKey = pkixBase64(t, &merchant.PublicKey)
	})
	requireErrorIs(t, "用错公钥验签", signer.Verify(values), ErrSignatureMismatch)
}

func TestVerifyRejectsMissingOrUnsupportedSign(t *testing.T) {
	signer := newTestSigner(t)

	missingSign := url.Values{"pid": {"1001"}, "money": {"1.00"}, "sign_type": {SignTypeRSA}}
	requireErrorIs(t, "缺少 sign", signer.Verify(missingSign), ErrMissingSign)

	unsupported := url.Values{"pid": {"1001"}, "money": {"1.00"}, "sign": {"abc"}, "sign_type": {"MD5"}}
	requireErrorIs(t, "sign_type 非 RSA", signer.Verify(unsupported), ErrUnsupportedSignType)
}
