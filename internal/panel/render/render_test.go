package render

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"xnode/internal/panel/store"
)

// mustBuiltin 按名称取出内置模板。
func mustBuiltin(t *testing.T, name string) *store.Template {
	t.Helper()
	list, err := AllBuiltins()
	if err != nil {
		t.Fatalf("加载内置模板失败: %v", err)
	}
	for _, tpl := range list {
		if tpl.Name == name {
			return tpl
		}
	}
	t.Fatalf("未找到内置模板 %s", name)
	return nil
}

// builtinParams 为各模板提供一份可用于渲染的参数。
func builtinParams(name string) string {
	switch name {
	case "vless-reality":
		return `{"sni":"reality.example.com","public_key":"PUBLICKEY","short_id":"abcd1234","private_key":"PRIVATEKEY"}`
	case "vless-ws-tls":
		return `{"sni":"ws.example.com","path":"/ws","host":"ws.example.com"}`
	case "vless-grpc-tls":
		return `{"sni":"grpc.example.com","service_name":"grpcsvc"}`
	case "vmess-ws-tls":
		return `{"sni":"vmess.example.com","path":"/vmess","host":"vmess.example.com"}`
	case "hysteria2":
		return `{"sni":"hy2.example.com","obfs":"salamander","obfs_password":"obfspass"}`
	case "tuic-v5":
		return `{"sni":"tuic.example.com","congestion_control":"bbr"}`
	case "shadowsocks-2022":
		return `{"method":"2022-blake3-aes-128-gcm"}`
	case "anytls":
		return `{"sni":"anytls.example.com"}`
	}
	return `{}`
}

func builtinTLSMode(name string) string {
	if name == "vless-reality" {
		return "reality"
	}
	if name == "shadowsocks-2022" {
		return "none"
	}
	return "tls"
}

func testServer() *store.Server {
	return &store.Server{ID: 1, Name: "hk-01", PublicIP: "203.0.113.10", Region: "HK"}
}

func testClients() []*store.Client {
	return []*store.Client{
		{ID: 1, UserID: 1, EmailTag: "u1_i1", UUID: "11111111-1111-1111-1111-111111111111", Password: "pass-one", Flow: "xtls-rprx-vision"},
		{ID: 2, UserID: 2, EmailTag: "u2_i1", UUID: "22222222-2222-2222-2222-222222222222", Password: "pass-two"},
	}
}

// TestBuiltinTemplatesRenderValidJSON 校验每个内置模板都能渲染为合法 JSON，
// 且包含 inbounds 与 v2ray 统计段。
func TestBuiltinTemplatesRenderValidJSON(t *testing.T) {
	for _, name := range BuiltinNames() {
		t.Run(name, func(t *testing.T) {
			tpl := mustBuiltin(t, name)
			in := &store.Inbound{
				ID: 10, Name: "节点-" + name, Tag: "tag-" + name, Protocol: tpl.Protocol,
				Listen: "::", ListenPort: 8443, TLSMode: builtinTLSMode(name), Params: builtinParams(name),
			}
			ctx := BuildServerContext(testServer(), in, testClients(), "127.0.0.1:10085")
			out, err := Execute(tpl.Name, tpl.Content, ctx)
			if err != nil {
				t.Fatalf("渲染失败: %v", err)
			}
			var obj map[string]any
			if err := json.Unmarshal([]byte(out), &obj); err != nil {
				t.Fatalf("渲染结果不是合法 JSON: %v\n%s", err, out)
			}
			inbounds, ok := obj["inbounds"].([]any)
			if !ok || len(inbounds) != 1 {
				t.Fatalf("inbounds 数量异常: %#v", obj["inbounds"])
			}
			exp, ok := obj["experimental"].(map[string]any)
			if !ok {
				t.Fatalf("缺少 experimental 段")
			}
			v2, ok := exp["v2ray_api"].(map[string]any)
			if !ok {
				t.Fatalf("缺少 experimental.v2ray_api 段")
			}
			stats, ok := v2["stats"].(map[string]any)
			if !ok || stats["enabled"] != true {
				t.Fatalf("v2ray stats 未启用: %#v", v2["stats"])
			}
			users, _ := stats["users"].([]any)
			if len(users) != 2 || users[0] != "u1_i1" {
				t.Fatalf("统计用户列表异常: %#v", stats["users"])
			}
		})
	}
}

// TestBuiltinShareLinks 校验每个内置模板都能渲染出对应协议的分享链接。
func TestBuiltinShareLinks(t *testing.T) {
	cases := map[string]string{
		"vless-reality":    "vless://",
		"vless-ws-tls":     "vless://",
		"vless-grpc-tls":   "vless://",
		"vmess-ws-tls":     "vmess://",
		"trojan-tls":       "trojan://",
		"hysteria2":        "hysteria2://",
		"tuic-v5":          "tuic://",
		"shadowsocks-2022": "ss://",
		"anytls":           "anytls://",
	}
	tpls, err := AllBuiltins()
	if err != nil {
		t.Fatalf("加载内置模板失败: %v", err)
	}
	for _, tpl := range tpls {
		t.Run(tpl.Name, func(t *testing.T) {
			in := &store.Inbound{
				ID: 10, Name: "节点-" + tpl.Name, Tag: "tag-" + tpl.Name, Protocol: tpl.Protocol,
				Listen: "::", ListenPort: 8443, TLSMode: builtinTLSMode(tpl.Name), Params: builtinParams(tpl.Name),
			}
			ep := &store.Endpoint{ID: 1, Host: "1.2.3.4", Port: 443, Remark: "入口A"}
			client := testClients()[0]
			ctx := BuildShareContext(testServer(), in, ep, client)
			link, err := RenderShareLink(tpl, ctx)
			if err != nil {
				t.Fatalf("渲染分享链接失败: %v", err)
			}
			want := cases[tpl.Name]
			if !strings.HasPrefix(link, want) {
				t.Fatalf("分享链接前缀应为 %s，实际: %s", want, link)
			}
			// vmess 会把地址与名称编码进 base64，单独由 TestVMessShareLinkPayload 校验。
			if tpl.Name == "vmess-ws-tls" {
				return
			}
			decoded, err := url.QueryUnescape(link)
			if err != nil {
				t.Fatalf("分享链接无法解码: %v", err)
			}
			if !strings.Contains(decoded, "1.2.3.4:443") {
				t.Fatalf("分享链接应使用入口地址，实际: %s", link)
			}
			if !strings.Contains(decoded, "节点-"+tpl.Name+"-入口A") {
				t.Fatalf("分享链接应包含节点名与入口备注: %s", link)
			}
		})
	}
}

// TestVMessShareLinkPayload 校验 vmess 分享链接内的 base64 JSON。
func TestVMessShareLinkPayload(t *testing.T) {
	tpl := mustBuiltin(t, "vmess-ws-tls")
	in := &store.Inbound{ID: 1, Name: "vm", Tag: "vm", Protocol: "vmess", ListenPort: 8443, TLSMode: "tls", Params: builtinParams(tpl.Name)}
	ep := &store.Endpoint{ID: 1, Host: "vm.example.com", Port: 443}
	ctx := BuildShareContext(testServer(), in, ep, testClients()[0])
	link, err := RenderShareLink(tpl, ctx)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(link, "vmess://"))
	if err != nil {
		t.Fatalf("vmess 载荷不是合法 base64: %v", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("vmess 载荷不是合法 JSON: %v", err)
	}
	if obj["add"] != "vm.example.com" || obj["port"] != "443" {
		t.Fatalf("vmess 地址端口不正确: %#v", obj)
	}
	if obj["id"] != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("vmess uuid 不正确: %#v", obj["id"])
	}
}

// TestDefaultShareLink 校验模板未配置 share_link 时按协议兜底生成。
func TestDefaultShareLink(t *testing.T) {
	in := &store.Inbound{
		ID: 1, Name: "默认", Tag: "d", Protocol: "vless", ListenPort: 443, TLSMode: "reality",
		Params: `{"public_key":"PK","short_id":"SID","sni":"s.example.com"}`,
	}
	ep := &store.Endpoint{ID: 1, Host: "9.9.9.9", Port: 8443}
	ctx := BuildShareContext(testServer(), in, ep, testClients()[0])
	link, err := RenderShareLink(&store.Template{Name: "空", Protocol: "vless"}, ctx)
	if err != nil {
		t.Fatalf("兜底分享链接失败: %v", err)
	}
	if !strings.HasPrefix(link, "vless://") || !strings.Contains(link, "security=reality") {
		t.Fatalf("兜底链接不符合预期: %s", link)
	}

	// 不支持的协议应返回错误。
	bad := &store.Inbound{ID: 2, Name: "x", Protocol: "mixed", ListenPort: 1}
	ctx = BuildShareContext(testServer(), bad, ep, testClients()[0])
	if _, err := RenderShareLink(&store.Template{Name: "空"}, ctx); err == nil {
		t.Fatal("未知协议应返回错误")
	}
}

// TestMergeConfigs 校验多节点合并：inbounds 累加、统计用户去重、clash 地址冲突告警。
func TestMergeConfigs(t *testing.T) {
	cfg1 := map[string]any{
		"inbounds": []any{map[string]any{"tag": "a"}},
		"experimental": map[string]any{
			"v2ray_api": map[string]any{
				"listen": "127.0.0.1:10085",
				"stats":  map[string]any{"enabled": true, "users": []any{"u1", "u2"}},
			},
			"clash_api": map[string]any{"external_controller": "127.0.0.1:9090"},
		},
	}
	cfg2 := map[string]any{
		"inbounds": []any{map[string]any{"tag": "b"}},
		"experimental": map[string]any{
			"v2ray_api": map[string]any{
				"listen": "127.0.0.1:10085",
				"stats":  map[string]any{"enabled": true, "users": []any{"u2", "u3"}},
			},
			"clash_api": map[string]any{"external_controller": "127.0.0.1:9091"},
		},
	}
	merged, warns := MergeConfigs([]map[string]any{cfg1, cfg2})
	inbounds, _ := merged["inbounds"].([]any)
	if len(inbounds) != 2 {
		t.Fatalf("合并后 inbounds 应为 2 个，实际 %d", len(inbounds))
	}
	exp := merged["experimental"].(map[string]any)
	v2 := exp["v2ray_api"].(map[string]any)
	stats := v2["stats"].(map[string]any)
	users, _ := stats["users"].([]any)
	if len(users) != 3 {
		t.Fatalf("统计用户应去重为 3 个，实际 %#v", users)
	}
	if len(warns) == 0 {
		t.Fatal("clash_api 地址不一致应产生告警")
	}
}

// TestRenderServerStableHash 校验同一输入多次渲染得到相同 hash。
func TestRenderServerStableHash(t *testing.T) {
	reality := mustBuiltin(t, "vless-reality")
	trojan := mustBuiltin(t, "trojan-tls")
	in1 := &store.Inbound{ID: 1, Name: "r", Tag: "r", Protocol: "vless", Listen: "::", ListenPort: 443, TLSMode: "reality", Params: builtinParams("vless-reality")}
	in2 := &store.Inbound{ID: 2, Name: "t", Tag: "t", Protocol: "trojan", Listen: "::", ListenPort: 8443, TLSMode: "tls", Params: `{"sni":"t.example.com"}`}
	inputs := []InboundInput{
		{Inbound: in1, Template: reality, Clients: []*store.Client{testClients()[0]}},
		{Inbound: in2, Template: trojan, Clients: []*store.Client{testClients()[1]}},
	}
	first, err := RenderServer(testServer(), inputs, "127.0.0.1:10085")
	if err != nil {
		t.Fatalf("首次渲染失败: %v", err)
	}
	second, err := RenderServer(testServer(), inputs, "127.0.0.1:10085")
	if err != nil {
		t.Fatalf("再次渲染失败: %v", err)
	}
	if first.Hash != second.Hash {
		t.Fatalf("相同输入 hash 应一致: %s != %s", first.Hash, second.Hash)
	}
	if len(first.InboundIDs) != 2 {
		t.Fatalf("应记录 2 个节点 ID: %#v", first.InboundIDs)
	}
	var obj map[string]any
	if err := json.Unmarshal(first.JSON, &obj); err != nil {
		t.Fatalf("整机配置不是合法 JSON: %v", err)
	}
	inbounds := obj["inbounds"].([]any)
	if len(inbounds) != 2 {
		t.Fatalf("整机配置应包含 2 个 inbound，实际 %d", len(inbounds))
	}

	// 参数变化应导致 hash 变化。
	in2.ListenPort = 9443
	third, err := RenderServer(testServer(), inputs, "127.0.0.1:10085")
	if err != nil {
		t.Fatalf("修改后渲染失败: %v", err)
	}
	if third.Hash == first.Hash {
		t.Fatal("参数变化后 hash 应变化")
	}
}

// TestExecuteSyntaxError 校验模板语法错误会被发现。
func TestExecuteSyntaxError(t *testing.T) {
	if err := ValidateTemplate("{{ .Foo "); err == nil {
		t.Fatal("非法模板应返回错误")
	}
	if _, err := Execute("bad", "{{ .Foo ", &Context{}); err == nil {
		t.Fatal("渲染非法模板应返回错误")
	}
}
