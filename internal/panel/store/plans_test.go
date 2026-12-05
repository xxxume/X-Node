package store

import (
	"context"
	"path/filepath"
	"testing"
)

// TestPlanRateLimitNullable 校验未设置限速（写入 NULL）的套餐仍可正常读取。
func TestPlanRateLimitNullable(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "plans.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()

	p := &Plan{Name: "无限速", TrafficLimitBytes: 1024, DurationDays: 30, Enabled: true}
	if err := st.CreatePlan(ctx, p); err != nil {
		t.Fatalf("创建套餐失败: %v", err)
	}
	got, err := st.GetPlan(ctx, p.ID)
	if err != nil {
		t.Fatalf("读取套餐失败: %v", err)
	}
	if got.RateLimitMbps != 0 {
		t.Fatalf("未设置限速时 RateLimitMbps 应为 0，实际 %d", got.RateLimitMbps)
	}
	list, err := st.ListPlans(ctx, true)
	if err != nil {
		t.Fatalf("列出套餐失败: %v", err)
	}
	if len(list) != 1 || list[0].RateLimitMbps != 0 {
		t.Fatalf("套餐列表读取异常: %#v", list)
	}
}
