package epayv2

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestNewOutTradeNoFormat(t *testing.T) {
	outTradeNo, err := NewOutTradeNo()
	if err != nil {
		t.Fatalf("NewOutTradeNo: %v", err)
	}
	if !strings.HasPrefix(outTradeNo, "SL") {
		t.Fatalf("订单号 %q 缺少 SL 前缀", outTradeNo)
	}
	if len(outTradeNo) > outTradeNoMaxLength {
		t.Fatalf("订单号长度 %d 超过 %d", len(outTradeNo), outTradeNoMaxLength)
	}
	if !outTradeNoPattern.MatchString(outTradeNo) {
		t.Fatalf("订单号 %q 含非法字符", outTradeNo)
	}
	if err := validateOutTradeNo(outTradeNo); err != nil {
		t.Fatalf("validateOutTradeNo: %v", err)
	}
	if _, err := time.Parse(outTradeNoTimeLayout, outTradeNo[len(outTradeNoPrefix):len(outTradeNoPrefix)+len(outTradeNoTimeLayout)]); err != nil {
		t.Fatalf("订单号 %q 的时间段不可解析: %v", outTradeNo, err)
	}
}

func TestNewOutTradeNoIsUnique(t *testing.T) {
	seen := make(map[string]struct{}, 16)
	for range 16 {
		outTradeNo, err := NewOutTradeNo()
		if err != nil {
			t.Fatalf("NewOutTradeNo: %v", err)
		}
		if _, ok := seen[outTradeNo]; ok {
			t.Fatalf("订单号重复: %q", outTradeNo)
		}
		seen[outTradeNo] = struct{}{}
	}
}

func TestNewOutTradeNoInjectedSources(t *testing.T) {
	const want = "SL20240506070809" + "abababababababababababab"

	fixedTime := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	got, err := newOutTradeNo(fixedTime, bytes.NewReader(bytes.Repeat([]byte{0xAB}, outTradeNoRandomBytes)))
	if err != nil {
		t.Fatalf("newOutTradeNo: %v", err)
	}
	if got != want {
		t.Fatalf("newOutTradeNo()=%q, want %q", got, want)
	}

	// 非 UTC 时区也必须按 UTC 输出，避免同一订单在不同机器上换前缀。
	shifted := time.Date(2024, 5, 6, 15, 8, 9, 0, time.FixedZone("UTC+8", 8*60*60))
	gotShifted, err := newOutTradeNo(shifted, bytes.NewReader(bytes.Repeat([]byte{0xAB}, outTradeNoRandomBytes)))
	if err != nil {
		t.Fatalf("newOutTradeNo shifted: %v", err)
	}
	if gotShifted != want {
		t.Fatalf("newOutTradeNo(UTC+8)=%q, want %q", gotShifted, want)
	}

	if _, err := newOutTradeNo(fixedTime, nil); !errors.Is(err, ErrInvalidOutTradeNo) {
		t.Fatalf("nil 随机源: %v", err)
	}
	if _, err := newOutTradeNo(fixedTime, bytes.NewReader([]byte{0x01})); err == nil {
		t.Fatal("随机源不足时应当报错")
	}
	if _, err := newOutTradeNo(fixedTime, failingReader{}); err == nil {
		t.Fatal("随机源读取失败时应当报错")
	}
}

func TestValidateOutTradeNo(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantErr error
	}{
		{name: "合法", value: "SL20240506070809abababababababababababab"},
		{name: "允许 . _ - |", value: "SL2024.05-06_07|08"},
		{name: "空值", value: "", wantErr: ErrMissingField},
		{name: "只有空白", value: "   ", wantErr: ErrMissingField},
		{name: "含空格", value: "SL 2024", wantErr: ErrInvalidOutTradeNo},
		{name: "含首尾空白", value: " SL2024", wantErr: ErrInvalidOutTradeNo},
		{name: "含斜杠", value: "SL/2024", wantErr: ErrInvalidOutTradeNo},
		{name: "含中文", value: "SL订单", wantErr: ErrInvalidOutTradeNo},
		{name: "超长", value: "SL" + strings.Repeat("a", outTradeNoMaxLength), wantErr: ErrInvalidOutTradeNo},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := validateOutTradeNo(testCase.value)
			if testCase.wantErr == nil {
				if err != nil {
					t.Fatalf("validateOutTradeNo(%q): %v", testCase.value, err)
				}
				return
			}
			requireErrorIs(t, testCase.name, err, testCase.wantErr)
		})
	}
}

func TestOutTradeNoUsesOnlyAllowedCharacters(t *testing.T) {
	for range 8 {
		outTradeNo, err := NewOutTradeNo()
		if err != nil {
			t.Fatalf("NewOutTradeNo: %v", err)
		}
		for _, char := range outTradeNo {
			allowed := (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') ||
				(char >= '0' && char <= '9') || char == '.' || char == '_' || char == '-' || char == '|'
			if !allowed {
				t.Fatalf("订单号 %q 含非法字符 %q", outTradeNo, char)
			}
		}
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, fmt.Errorf("读取失败")
}
