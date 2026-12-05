package sub

import (
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"xnode/internal/panel/render"
	"xnode/internal/panel/secrets"
	"xnode/internal/panel/settings"
	"xnode/internal/panel/store"
)

// fixture 是一套订阅测试数据。
type fixture struct {
	st     *store.Store
	set    *settings.Center
	svc    *Service
	token  string
	userID int64
	planID int64
	plan   *store.UserPlan
}

// newFixture 建立一个用户、套餐、机器、节点、入口与凭据都齐全的订阅环境。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "sub.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	box, err := secrets.New("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("初始化主密钥失败: %v", err)
	}
	set := settings.New(st, box)
	if err := set.EnsureDefaults(ctx); err != nil {
		t.Fatalf("初始化设置失败: %v", err)
	}
	if err := st.EnsureDefaultCategory(ctx); err != nil {
		t.Fatalf("初始化默认分类失败: %v", err)
	}
	catID, err := st.DefaultNodeCategoryID(ctx)
	if err != nil {
		t.Fatalf("读取默认分类失败: %v", err)
	}

	user := &store.User{Username: "sub-user", PasswordHash: "x", Role: "user", Status: "active"}
	if err := st.CreateUser(ctx, user); err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	token := "test-sub-token"
	if err := st.SetSubTokenHash(ctx, user.ID, TokenHash(token), ""); err != nil {
		t.Fatalf("写入订阅 token 失败: %v", err)
	}

	plan := &store.Plan{Name: "订阅套餐", TrafficLimitBytes: 1 << 30, DurationDays: 30, Enabled: true}
	if err := st.CreatePlan(ctx, plan); err != nil {
		t.Fatalf("创建套餐失败: %v", err)
	}

	tpls, err := render.AllBuiltins()
	if err != nil {
		t.Fatalf("加载内置模板失败: %v", err)
	}
	var tpl *store.Template
	for _, item := range tpls {
		if item.Name == "vless-reality" {
			tpl = item
		}
	}
	if tpl == nil {
		t.Fatal("未找到 vless-reality 内置模板")
	}
	if err := st.CreateTemplate(ctx, tpl); err != nil {
		t.Fatalf("创建模板失败: %v", err)
	}

	srv := &store.Server{Name: "srv", Address: "http://127.0.0.1:10086", PublicIP: "1.2.3.4", AgentSecretEnc: "enc", KeyVersion: 1}
	if err := st.CreateServer(ctx, srv); err != nil {
		t.Fatalf("创建机器失败: %v", err)
	}
	in := &store.Inbound{
		ServerID: srv.ID, TemplateID: tpl.ID, NodeCategoryID: catID, Name: "香港节点", Tag: "hk",
		Protocol: "vless", Listen: "::", ListenPort: 443, TLSMode: "reality",
		Params: `{"sni":"reality.example.com","public_key":"PK","short_id":"abcd1234"}`, Enabled: true,
	}
	if err := st.CreateInbound(ctx, in); err != nil {
		t.Fatalf("创建节点失败: %v", err)
	}
	if err := st.CreateEndpoint(ctx, &store.Endpoint{InboundID: in.ID, Host: "hk.example.com", Port: 8443, Enabled: true}); err != nil {
		t.Fatalf("创建入口失败: %v", err)
	}

	now := store.Now()
	up := &store.UserPlan{
		UserID: user.ID, PlanID: plan.ID, Status: "active", TrafficLimitBytes: plan.TrafficLimitBytes,
		PeriodStart: now - 3600, PeriodEnd: now + 86400*30, ExpiresAt: now + 86400*30, StartedAt: now - 3600,
	}
	clients := []*store.Client{{
		InboundID: in.ID, UserID: user.ID, EmailTag: "u1_i1",
		UUID: "11111111-1111-1111-1111-111111111111", Password: "pass-1", Flow: "xtls-rprx-vision",
	}}
	if err := st.AssignUserPlan(ctx, up, clients); err != nil {
		t.Fatalf("分配套餐失败: %v", err)
	}
	if err := st.SetUserCategories(ctx, user.ID, []int64{catID}); err != nil {
		t.Fatalf("设置用户分类失败: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &fixture{
		st: st, set: set, svc: New(st, set, logger), token: token,
		userID: user.ID, planID: up.ID, plan: up,
	}
}

// patchPlan 读取并更新分配，避免覆盖未修改字段。
func (f *fixture) patchPlan(t *testing.T, fn func(p *store.UserPlan)) {
	t.Helper()
	ctx := context.Background()
	p, err := f.st.GetUserPlan(ctx, f.planID)
	if err != nil {
		t.Fatalf("读取分配失败: %v", err)
	}
	fn(p)
	if err := f.st.UpdateUserPlan(ctx, p); err != nil {
		t.Fatalf("更新分配失败: %v", err)
	}
}

func (f *fixture) build(t *testing.T, ua string) *Result {
	t.Helper()
	res, err := f.svc.Build(context.Background(), f.token, ua)
	if err != nil {
		t.Fatalf("构建订阅发生系统错误: %v", err)
	}
	return res
}

// TestBuildOK 校验正常订阅返回 base64 编码的分享链接。
func TestBuildOK(t *testing.T) {
	f := newFixture(t)
	res := f.build(t, "sing-box/1.11")
	if res.Result != ResultOK {
		t.Fatalf("订阅应成功，实际 %s", res.Result)
	}
	if len(res.Links) != 1 || !strings.HasPrefix(res.Links[0], "vless://") {
		t.Fatalf("分享链接不正确: %#v", res.Links)
	}
	if !strings.Contains(res.Links[0], "hk.example.com:8443") {
		t.Fatalf("分享链接应使用入口地址: %s", res.Links[0])
	}
	decoded, err := base64.StdEncoding.DecodeString(string(res.Body))
	if err != nil {
		t.Fatalf("订阅内容不是合法 base64: %v", err)
	}
	if string(decoded) != strings.Join(res.Links, "\n") {
		t.Fatalf("订阅正文与链接列表不一致: %s", decoded)
	}
}

// TestBuildInvalidToken 无效 token 返回 invalid_token。
func TestBuildInvalidToken(t *testing.T) {
	f := newFixture(t)
	res, err := f.svc.Build(context.Background(), "wrong-token", "sing-box")
	if err != nil {
		t.Fatalf("无效 token 不应返回系统错误: %v", err)
	}
	if res.Result != ResultInvalid {
		t.Fatalf("无效 token 结果应为 %s，实际 %s", ResultInvalid, res.Result)
	}
}

// TestBuildSubscriptionDisabled 关闭订阅后任何 token 都不可用。
func TestBuildSubscriptionDisabled(t *testing.T) {
	f := newFixture(t)
	if err := f.set.Update(context.Background(), map[string]string{"sub.enabled": "false"}); err != nil {
		t.Fatalf("关闭订阅失败: %v", err)
	}
	if res := f.build(t, "sing-box"); res.Result != ResultInvalid {
		t.Fatalf("订阅关闭时应返回 invalid_token，实际 %s", res.Result)
	}
}

// TestBuildUserDisabled 用户停用返回 disabled。
func TestBuildUserDisabled(t *testing.T) {
	f := newFixture(t)
	if err := f.st.UpdateUser(context.Background(), f.userID, "user", "disabled", "", ""); err != nil {
		t.Fatalf("停用用户失败: %v", err)
	}
	if res := f.build(t, "sing-box"); res.Result != ResultDisabled {
		t.Fatalf("用户停用时应返回 disabled，实际 %s", res.Result)
	}
}

// TestBuildExpired 过期返回 expired。
func TestBuildExpired(t *testing.T) {
	f := newFixture(t)
	f.patchPlan(t, func(p *store.UserPlan) {
		p.ExpiresAt = store.Now() - 60
	})
	if res := f.build(t, "sing-box"); res.Result != ResultExpired {
		t.Fatalf("套餐过期时应返回 expired，实际 %s", res.Result)
	}
}

// TestBuildDepletedBlock 超额且策略为 block 时返回 depleted。
func TestBuildDepletedBlock(t *testing.T) {
	f := newFixture(t)
	f.patchPlan(t, func(p *store.UserPlan) {
		p.TrafficLimitBytes = 100
		p.TrafficUsedBytes = 100
	})
	if err := f.set.Update(context.Background(), map[string]string{"plan.over_quota_policy": "block"}); err != nil {
		t.Fatalf("设置超额策略失败: %v", err)
	}
	if res := f.build(t, "sing-box"); res.Result != ResultDepleted {
		t.Fatalf("超额停用时应返回 depleted，实际 %s", res.Result)
	}
}

// TestBuildDepletedWarn 超额但策略为 warn 时照常返回订阅。
func TestBuildDepletedWarn(t *testing.T) {
	f := newFixture(t)
	f.patchPlan(t, func(p *store.UserPlan) {
		p.TrafficLimitBytes = 100
		p.TrafficUsedBytes = 100
	})
	if err := f.set.Update(context.Background(), map[string]string{"plan.over_quota_policy": "warn"}); err != nil {
		t.Fatalf("设置超额策略失败: %v", err)
	}
	if res := f.build(t, "sing-box"); res.Result != ResultOK {
		t.Fatalf("仅告警时订阅应正常返回，实际 %s", res.Result)
	}
}

// TestBuildUARestriction 配置 UA 白名单后不匹配的 UA 被拒绝。
func TestBuildUARestriction(t *testing.T) {
	f := newFixture(t)
	if err := f.set.Update(context.Background(), map[string]string{"sub.ua_allow": "clash,sing-box"}); err != nil {
		t.Fatalf("设置 UA 白名单失败: %v", err)
	}
	if res := f.build(t, "ClashForWindows/0.20"); res.Result != ResultOK {
		t.Fatalf("命中 UA 关键词应放行，实际 %s", res.Result)
	}
	if res := f.build(t, "curl/8.0"); res.Result != ResultUABlocked {
		t.Fatalf("未命中 UA 关键词应拒绝，实际 %s", res.Result)
	}
}
