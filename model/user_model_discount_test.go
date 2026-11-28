package model

import (
	"strings"
	"testing"
)

func TestClampDiscountRatio(t *testing.T) {
	cases := []struct {
		in   float64
		want float64
	}{
		{-0.5, 0},
		{0, 0},
		{0.56, 0.56},
		{1, 1},
		{1.2, 1},
		{2, 1},
	}
	for _, c := range cases {
		if got := clampDiscountRatio(c.in); got != c.want {
			t.Fatalf("clampDiscountRatio(%v)=%v, want %v", c.in, got, c.want)
		}
	}
}

func TestNormalizeUserModelDiscount(t *testing.T) {
	// 空模型名
	if _, err := normalizeUserModelDiscount(3, UserModelDiscount{ModelName: "   "}); err == nil {
		t.Fatal("expected error for empty model name")
	}

	// 通配 "*" 允许
	row, err := normalizeUserModelDiscount(3, UserModelDiscount{
		ModelName:     " * ",
		DiscountRatio: 0.8,
		Remark:        "  代理价  ",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if row.UserId != 3 || row.ModelName != "*" {
		t.Fatalf("unexpected user/model: %d %q", row.UserId, row.ModelName)
	}
	if row.DiscountRatio != 0.8 {
		t.Fatalf("ratio=%v, want 0.8", row.DiscountRatio)
	}
	if row.Remark != "代理价" {
		t.Fatalf("remark=%q, want trimmed", row.Remark)
	}

	// 备注超长按字符截断到 255
	long := strings.Repeat("折", 300)
	row, err = normalizeUserModelDiscount(3, UserModelDiscount{
		ModelName: "deepseek-v4-1-flash",
		Remark:    long,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len([]rune(row.Remark)) != 255 {
		t.Fatalf("remark rune len=%d, want 255", len([]rune(row.Remark)))
	}

	// 加价被压回 1，负数按免费
	row, _ = normalizeUserModelDiscount(3, UserModelDiscount{ModelName: "m", DiscountRatio: 1.5})
	if row.DiscountRatio != 1 {
		t.Fatalf("ratio=%v, want 1", row.DiscountRatio)
	}
	row, _ = normalizeUserModelDiscount(3, UserModelDiscount{ModelName: "m", DiscountRatio: -1})
	if row.DiscountRatio != 0 {
		t.Fatalf("ratio=%v, want 0", row.DiscountRatio)
	}
}
