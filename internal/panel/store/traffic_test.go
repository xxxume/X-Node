package store

import (
	"context"
	"path/filepath"
	"testing"
)

// trafficFixture 构造一套可用于流量扣减测试的最小数据。
type trafficFixture struct {
	st       *Store
	serverID int64
	planID   int64
	userID   int64
	clientID int64
	now      int64
}

func newTrafficFixture(t *testing.T, limit int64) *trafficFixture {
	t.Helper()
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "traffic.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if err := st.EnsureDefaultCategory(ctx); err != nil {
		t.Fatalf("初始化默认分类失败: %v", err)
	}
	catID, err := st.DefaultNodeCategoryID(ctx)
	if err != nil {
		t.Fatalf("读取默认分类失败: %v", err)
	}
	plan := &Plan{Name: "测试套餐", TrafficLimitBytes: limit, DurationDays: 30, Enabled: true}
	if err := st.CreatePlan(ctx, plan); err != nil {
		t.Fatalf("创建套餐失败: %v", err)
	}
	user := &User{Username: "traffic-user", PasswordHash: "x", Role: "user", Status: "active"}
	if err := st.CreateUser(ctx, user); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	tpl := &Template{Name: "tpl", Protocol: "vless", Content: "{}", Enabled: true}
	if err := st.CreateTemplate(ctx, tpl); err != nil {
		t.Fatalf("创建模板失败: %v", err)
	}
	srv := &Server{Name: "srv", Address: "http://127.0.0.1:10086", PublicIP: "1.2.3.4", AgentSecretEnc: "enc", KeyVersion: 1}
	if err := st.CreateServer(ctx, srv); err != nil {
		t.Fatalf("创建机器失败: %v", err)
	}
	in := &Inbound{
		ServerID: srv.ID, TemplateID: tpl.ID, NodeCategoryID: catID, Name: "节点", Tag: "in1",
		Protocol: "vless", Listen: "::", ListenPort: 443, TLSMode: "tls", Params: "{}", Enabled: true,
	}
	if err := st.CreateInbound(ctx, in); err != nil {
		t.Fatalf("创建节点失败: %v", err)
	}
	now := Now()
	up := &UserPlan{
		UserID: user.ID, PlanID: plan.ID, Status: "active", TrafficLimitBytes: limit,
		PeriodStart: now - 3600, PeriodEnd: now + 86400*30, ExpiresAt: now + 86400*30, StartedAt: now - 3600,
	}
	clients := []*Client{{InboundID: in.ID, UserID: user.ID, EmailTag: "u1_i1", UUID: "uuid-1", Password: "pass-1"}}
	if err := st.AssignUserPlan(ctx, up, clients); err != nil {
		t.Fatalf("分配套餐失败: %v", err)
	}
	var clientID int64
	if err := st.DB().QueryRowContext(ctx, `SELECT id FROM clients WHERE email_tag = 'u1_i1'`).Scan(&clientID); err != nil {
		t.Fatalf("读取凭据失败: %v", err)
	}
	return &trafficFixture{st: st, serverID: srv.ID, planID: up.ID, userID: user.ID, clientID: clientID, now: now}
}

func (f *trafficFixture) apply(t *testing.T, up, down int64, block bool) *TrafficApplyResult {
	t.Helper()
	res, err := f.st.ApplyTraffic(context.Background(), f.serverID,
		[]TrafficCounter{{Email: "u1_i1", Uplink: up, Downlink: down}}, f.now, 0, block)
	if err != nil {
		t.Fatalf("应用流量失败: %v", err)
	}
	return res
}

func (f *trafficFixture) used(t *testing.T) int64 {
	t.Helper()
	p, err := f.st.GetUserPlan(context.Background(), f.planID)
	if err != nil {
		t.Fatalf("读取套餐分配失败: %v", err)
	}
	return p.TrafficUsedBytes
}

// TestApplyTrafficBaselineAndDelta 首报只建基线，后续按差值扣减且重复上报幂等。
func TestApplyTrafficBaselineAndDelta(t *testing.T) {
	f := newTrafficFixture(t, 10_000)

	res := f.apply(t, 1000, 2000, true)
	if res.Accepted != 1 || res.TotalDelta != 0 {
		t.Fatalf("首次上报应只建基线: %+v", res)
	}
	if got := f.used(t); got != 0 {
		t.Fatalf("首次上报不应扣费，实际已用 %d", got)
	}

	res = f.apply(t, 1500, 2600, true)
	if res.TotalDelta != 1100 {
		t.Fatalf("第二次上报差值应为 1100，实际 %d", res.TotalDelta)
	}
	if got := f.used(t); got != 1100 {
		t.Fatalf("已用流量应为 1100，实际 %d", got)
	}

	// 重复上报同一累计值，差值应为 0。
	res = f.apply(t, 1500, 2600, true)
	if res.TotalDelta != 0 {
		t.Fatalf("重复上报差值应为 0，实际 %d", res.TotalDelta)
	}
	if got := f.used(t); got != 1100 {
		t.Fatalf("重复上报不应重复扣费，实际 %d", got)
	}
}

// TestApplyTrafficRestart 累计值回退视为 sing-box 重启，按当前值重新计费。
func TestApplyTrafficRestart(t *testing.T) {
	f := newTrafficFixture(t, 10_000)
	f.apply(t, 1000, 2000, true) // 基线
	f.apply(t, 1500, 2600, true) // 扣 1100

	// 累计值小于基线，说明 sing-box 重启过，本次累计 100+200 全部计入。
	res := f.apply(t, 100, 200, true)
	if res.TotalDelta != 300 {
		t.Fatalf("重启后差值应为 300，实际 %d", res.TotalDelta)
	}
	if got := f.used(t); got != 1400 {
		t.Fatalf("重启后已用流量应为 1400，实际 %d", got)
	}
}

// TestApplyTrafficQuotaBlock 超额且策略为停用时，分配置为 depleted 并停用凭据。
func TestApplyTrafficQuotaBlock(t *testing.T) {
	f := newTrafficFixture(t, 100)
	f.apply(t, 0, 0, true) // 基线

	res := f.apply(t, 60, 60, true)
	if len(res.DepletedPlans) != 1 || res.DepletedPlans[0] != f.planID {
		t.Fatalf("应记录超额分配: %+v", res)
	}
	if len(res.QuotaHits) != 1 || res.QuotaHits[0] != "u1_i1" {
		t.Fatalf("应记录超额凭据: %+v", res.QuotaHits)
	}
	p, err := f.st.GetUserPlan(context.Background(), f.planID)
	if err != nil {
		t.Fatalf("读取分配失败: %v", err)
	}
	if p.Status != "depleted" {
		t.Fatalf("分配状态应为 depleted，实际 %s", p.Status)
	}
	n, err := f.st.CountClientsByPlan(context.Background(), f.planID)
	if err != nil {
		t.Fatalf("统计凭据失败: %v", err)
	}
	if n != 0 {
		t.Fatalf("超额后启用凭据应为 0，实际 %d", n)
	}
}

// TestApplyTrafficQuotaWarn 超额但策略为仅告警时，不改变分配与凭据状态。
func TestApplyTrafficQuotaWarn(t *testing.T) {
	f := newTrafficFixture(t, 100)
	f.apply(t, 0, 0, false) // 基线

	res := f.apply(t, 60, 60, false)
	if len(res.QuotaHits) != 0 {
		t.Fatalf("仅告警策略不应记录超额命中: %+v", res.QuotaHits)
	}
	p, err := f.st.GetUserPlan(context.Background(), f.planID)
	if err != nil {
		t.Fatalf("读取分配失败: %v", err)
	}
	if p.Status != "active" {
		t.Fatalf("仅告警时分配应保持 active，实际 %s", p.Status)
	}
	if p.TrafficUsedBytes != 120 {
		t.Fatalf("已用流量应为 120，实际 %d", p.TrafficUsedBytes)
	}
}

// TestApplyTrafficUnknownClient 未知 email_tag 应被忽略并回报。
func TestApplyTrafficUnknownClient(t *testing.T) {
	f := newTrafficFixture(t, 10_000)
	res, err := f.st.ApplyTraffic(context.Background(), f.serverID,
		[]TrafficCounter{{Email: "not-exist", Uplink: 1, Downlink: 1}}, f.now, 0, true)
	if err != nil {
		t.Fatalf("未知凭据不应报错: %v", err)
	}
	if res.Accepted != 0 || len(res.Unknown) != 1 || res.Unknown[0] != "not-exist" {
		t.Fatalf("未知凭据处理不正确: %+v", res)
	}
}

// TestRolloverPeriod 周期滚动后用量归零，新周期首报不会重复计费。
func TestRolloverPeriod(t *testing.T) {
	ctx := context.Background()
	f := newTrafficFixture(t, 10_000)
	f.apply(t, 0, 0, true)   // 基线
	f.apply(t, 500, 0, true) // 扣 500
	if got := f.used(t); got != 500 {
		t.Fatalf("滚动前已用流量应为 500，实际 %d", got)
	}

	newStart := f.now + 86400*30
	newEnd := newStart + 86400*30
	if err := f.st.RolloverPeriod(ctx, f.planID, newStart, newEnd, f.now); err != nil {
		t.Fatalf("周期滚动失败: %v", err)
	}
	p, err := f.st.GetUserPlan(ctx, f.planID)
	if err != nil {
		t.Fatalf("读取分配失败: %v", err)
	}
	if p.TrafficUsedBytes != 0 {
		t.Fatalf("滚动后用量应归零，实际 %d", p.TrafficUsedBytes)
	}
	if p.PeriodStart != newStart {
		t.Fatalf("周期起点应为 %d，实际 %d", newStart, p.PeriodStart)
	}

	// 新周期沿用上一周期最后累计值作为基线：首次上报不扣费。
	res := f.apply(t, 500, 0, true)
	if res.TotalDelta != 0 {
		t.Fatalf("新周期首报不应扣费，实际 %d", res.TotalDelta)
	}
	// 之后增量正常扣减。
	res = f.apply(t, 800, 0, true)
	if res.TotalDelta != 300 {
		t.Fatalf("新周期增量应为 300，实际 %d", res.TotalDelta)
	}
	if got := f.used(t); got != 300 {
		t.Fatalf("新周期已用流量应为 300，实际 %d", got)
	}
}
