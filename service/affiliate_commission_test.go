package service

import "testing"

func TestAffiliateCommissionQuotaFormula(t *testing.T) {
	// 提成 = 毛利 × 25% × (1 - 6.9%)，10000 quota 的毛利对应 2327.5，四舍五入 2328。
	cases := []struct {
		gross int64
		want  int64
	}{
		{0, 0},
		{-100, 0},
		{10000, 2328},
		{1000000, 232750},
	}
	for _, tc := range cases {
		if got := AffiliateCommissionQuota(tc.gross); got != tc.want {
			t.Fatalf("毛利 %d 的提成期望 %d，实际 %d", tc.gross, tc.want, got)
		}
	}
}
