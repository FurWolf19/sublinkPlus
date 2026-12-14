package epayv2

import (
	"errors"
	"testing"
)

func TestParseAmountCents(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int64
	}{
		{name: "整数元", raw: "1", want: 100},
		{name: "一位小数", raw: "1.0", want: 100},
		{name: "两位小数", raw: "1.00", want: 100},
		{name: "一分", raw: "0.01", want: 1},
		{name: "零", raw: "0", want: 0},
		{name: "零元零角", raw: "0.00", want: 0},
		{name: "整数分多余尾零三位", raw: "19.900", want: 1990},
		{name: "三位尾零", raw: "19.000", want: 1900},
		{name: "四位尾零", raw: "1.0000", want: 100},
		{name: "零多余尾零", raw: "0.000", want: 0},
		{name: "首尾空白", raw: " 2.5 ", want: 250},
		{name: "前导零", raw: "001.20", want: 120},
		{name: "较大金额", raw: "1234567.89", want: 123456789},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := ParseAmountCents(testCase.raw)
			if err != nil {
				t.Fatalf("ParseAmountCents(%q): %v", testCase.raw, err)
			}
			if got != testCase.want {
				t.Fatalf("ParseAmountCents(%q)=%d, want %d", testCase.raw, got, testCase.want)
			}
		})
	}
}

func TestParseAmountCentsRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{name: "空值", raw: ""},
		{name: "只有空白", raw: "   "},
		{name: "负数", raw: "-1"},
		{name: "负小数", raw: "-0.01"},
		{name: "正号", raw: "+1"},
		{name: "三位小数", raw: "1.001"},
		{name: "非零三位小数", raw: "19.901"},
		{name: "非零四位小数", raw: "19.9001"},
		{name: "多余小数点", raw: "1.2.3"},
		{name: "小数点为结尾", raw: "1."},
		{name: "缺少整数部分", raw: ".5"},
		{name: "非数字", raw: "abc"},
		{name: "千分位", raw: "1,000.00"},
		{name: "货币符号", raw: "¥1.00"},
		{name: "科学计数法", raw: "1e3"},
		{name: "整数部分溢出", raw: "999999999999999999999"},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := ParseAmountCents(testCase.raw); !isInvalidAmount(err) {
				t.Fatalf("ParseAmountCents(%q) 未返回金额错误: %v", testCase.raw, err)
			}
		})
	}
}

func TestFormatAmountCents(t *testing.T) {
	cases := []struct {
		cents int64
		want  string
	}{
		{cents: 0, want: "0.00"},
		{cents: 1, want: "0.01"},
		{cents: 100, want: "1.00"},
		{cents: 1234, want: "12.34"},
		{cents: 123456789, want: "1234567.89"},
	}

	for _, testCase := range cases {
		t.Run(testCase.want, func(t *testing.T) {
			got, err := FormatAmountCents(testCase.cents)
			if err != nil {
				t.Fatalf("FormatAmountCents(%d): %v", testCase.cents, err)
			}
			if got != testCase.want {
				t.Fatalf("FormatAmountCents(%d)=%q, want %q", testCase.cents, got, testCase.want)
			}
		})
	}
}

func TestFormatAmountCentsRejectsNegative(t *testing.T) {
	if _, err := FormatAmountCents(-1); !isInvalidAmount(err) {
		t.Fatalf("FormatAmountCents(-1) 未返回金额错误: %v", err)
	}
}

func TestAmountRoundTrip(t *testing.T) {
	for _, cents := range []int64{0, 1, 99, 100, 101, 1234, 999999999} {
		formatted, err := FormatAmountCents(cents)
		if err != nil {
			t.Fatalf("FormatAmountCents(%d): %v", cents, err)
		}
		parsed, err := ParseAmountCents(formatted)
		if err != nil {
			t.Fatalf("ParseAmountCents(%q): %v", formatted, err)
		}
		if parsed != cents {
			t.Fatalf("round trip %d → %q → %d", cents, formatted, parsed)
		}
	}
}

func isInvalidAmount(err error) bool {
	return errors.Is(err, ErrInvalidAmount)
}
