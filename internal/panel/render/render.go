package render

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"text/template"

	"xnode/internal/panel/store"
)

// Funcs 是模板可用函数集合。
func Funcs() template.FuncMap {
	return template.FuncMap{
		"json": func(v any) string {
			b, err := json.Marshal(v)
			if err != nil {
				return `""`
			}
			return string(b)
		},
		"default": func(def, val any) any {
			if isEmpty(val) {
				return def
			}
			return val
		},
		"join":   strings.Join,
		"upper":  strings.ToUpper,
		"lower":  strings.ToLower,
		"b64":    func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) },
		"b64url": func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) },
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[fmt.Sprint(kv[i])] = kv[i+1]
			}
			return m
		},
	}
}

func isEmpty(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return rv.Len() == 0
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() == 0
	case reflect.Ptr, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// ValidateTemplate 校验模板语法。
func ValidateTemplate(text string) error {
	_, err := template.New("t").Funcs(Funcs()).Parse(text)
	return err
}

// Execute 渲染模板文本。
func Execute(name, text string, ctx *Context) (string, error) {
	t, err := template.New(name).Funcs(Funcs()).Parse(text)
	if err != nil {
		return "", fmt.Errorf("模板语法错误: %w", err)
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, ctx); err != nil {
		return "", fmt.Errorf("模板渲染失败: %w", err)
	}
	return buf.String(), nil
}

// InboundInput 是整机渲染所需的单个节点数据。
type InboundInput struct {
	Inbound  *store.Inbound
	Template *store.Template
	Clients  []*store.Client
}

// RenderedConfig 是整机渲染结果。
type RenderedConfig struct {
	JSON       []byte
	Hash       string
	Warnings   []string
	InboundIDs []int64
}

// RenderServer 把同一台机器上的多个节点渲染为一份完整 sing-box 配置：
// 每个模板独立渲染出完整 config，再合并 inbounds 与统计用户列表。
func RenderServer(srv *store.Server, inputs []InboundInput, statsListen string) (*RenderedConfig, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("机器 %s 没有启用的节点", srv.Name)
	}
	configs := make([]map[string]any, 0, len(inputs))
	ids := make([]int64, 0, len(inputs))
	warnings := []string{}
	for _, in := range inputs {
		if in.Template == nil {
			return nil, fmt.Errorf("节点 %s 缺少模板", in.Inbound.Name)
		}
		ctx := BuildServerContext(srv, in.Inbound, in.Clients, statsListen)
		out, err := Execute(in.Template.Name, in.Template.Content, ctx)
		if err != nil {
			return nil, fmt.Errorf("节点 %s 渲染失败: %w", in.Inbound.Name, err)
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(out), &obj); err != nil {
			return nil, fmt.Errorf("节点 %s 渲染结果不是合法 JSON: %w", in.Inbound.Name, err)
		}
		configs = append(configs, obj)
		ids = append(ids, in.Inbound.ID)
	}
	merged, warns := MergeConfigs(configs)
	warnings = append(warnings, warns...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	body, err := json.Marshal(merged)
	if err != nil {
		return nil, fmt.Errorf("序列化配置失败: %w", err)
	}
	sum := sha256.Sum256(body)
	return &RenderedConfig{JSON: body, Hash: hex.EncodeToString(sum[:]), Warnings: warnings, InboundIDs: ids}, nil
}

// MergeConfigs 合并多个完整配置：保留第一份的 log/dns/route/outbounds 等，
// 合并 inbounds 与 v2ray_api 统计用户；clash_api 地址不一致时给出警告。
func MergeConfigs(configs []map[string]any) (map[string]any, []string) {
	warnings := []string{}
	if len(configs) == 0 {
		return map[string]any{}, warnings
	}
	base := configs[0]
	inbounds := []any{}
	for _, cfg := range configs {
		if arr, ok := cfg["inbounds"].([]any); ok {
			inbounds = append(inbounds, arr...)
		}
	}
	base["inbounds"] = inbounds

	type statsInfo struct {
		listen string
		users  []string
		seen   map[string]bool
	}
	var stats *statsInfo
	var clash string
	for _, cfg := range configs {
		exp, ok := cfg["experimental"].(map[string]any)
		if !ok {
			continue
		}
		if v2, ok := exp["v2ray_api"].(map[string]any); ok {
			if stats == nil {
				stats = &statsInfo{seen: map[string]bool{}}
			}
			if l, ok := v2["listen"].(string); ok && stats.listen == "" {
				stats.listen = l
			}
			if st, ok := v2["stats"].(map[string]any); ok {
				if arr, ok := st["users"].([]any); ok {
					for _, u := range arr {
						name, _ := u.(string)
						if name != "" && !stats.seen[name] {
							stats.seen[name] = true
							stats.users = append(stats.users, name)
						}
					}
				}
			}
		}
		if ca, ok := exp["clash_api"].(map[string]any); ok {
			if c, ok := ca["external_controller"].(string); ok {
				if clash == "" {
					clash = c
				} else if clash != c {
					warnings = append(warnings, fmt.Sprintf("多个模板的 clash_api 地址不一致（%s / %s），已保留第一个", clash, c))
				}
			}
		}
	}
	if stats != nil {
		exp, ok := base["experimental"].(map[string]any)
		if !ok {
			exp = map[string]any{}
			base["experimental"] = exp
		}
		v2, ok := exp["v2ray_api"].(map[string]any)
		if !ok {
			v2 = map[string]any{}
			exp["v2ray_api"] = v2
		}
		if stats.listen != "" {
			v2["listen"] = stats.listen
		}
		userAny := make([]any, 0, len(stats.users))
		for _, u := range stats.users {
			userAny = append(userAny, u)
		}
		st, ok := v2["stats"].(map[string]any)
		if !ok {
			st = map[string]any{}
			v2["stats"] = st
		}
		st["enabled"] = true
		st["users"] = userAny
	}
	return base, warnings
}

// RenderShareLink 渲染单条分享链接；模板为空时按协议生成默认链接。
func RenderShareLink(tpl *store.Template, ctx *Context) (string, error) {
	if tpl != nil && strings.TrimSpace(tpl.ShareLink) != "" {
		out, err := Execute(tpl.Name+".share", tpl.ShareLink, ctx)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(out), nil
	}
	return DefaultShareLink(ctx)
}

// BuildClientOutbound 生成客户端出站配置（client_content 为空时兜底）。
func BuildClientOutbound(srv *store.Server, in *store.Inbound, c *store.Client) (map[string]any, error) {
	params := ParseParams(in.Params)
	out := map[string]any{
		"type":        in.Protocol,
		"tag":         in.Tag,
		"server":      srv.PublicIP,
		"server_port": in.ListenPort,
	}
	uuid := c.UUID
	password := c.Password
	if in.Protocol == "shadowsocks" {
		out["method"] = firstNonEmpty(params["method"], "2022-blake3-aes-128-gcm")
		out["password"] = firstNonEmpty(password, uuid)
		return out, nil
	}
	if uuid != "" {
		out["uuid"] = uuid
	}
	if password != "" {
		out["password"] = password
	}
	if c.Flow != "" {
		out["flow"] = c.Flow
	}
	switch in.Protocol {
	case "vmess":
		out["security"] = "auto"
		out["alter_id"] = 0
	case "tuic":
		out["congestion_control"] = firstNonEmpty(params["congestion_control"], "bbr")
	}
	tlsMode := strings.ToLower(in.TLSMode)
	if tlsMode == "tls" || tlsMode == "reality" || in.Protocol == "hysteria2" || in.Protocol == "tuic" || in.Protocol == "anytls" {
		tlsMap := map[string]any{
			"enabled":     true,
			"server_name": firstNonEmpty(params["sni"], params["server_name"], srv.PublicIP),
		}
		if tlsMode == "reality" {
			tlsMap["reality"] = map[string]any{
				"enabled":    true,
				"public_key": params["public_key"],
				"short_id":   params["short_id"],
			}
		}
		if in.Protocol == "hysteria2" || in.Protocol == "tuic" {
			tlsMap["alpn"] = []string{"h3"}
		}
		if params["insecure"] == "true" {
			tlsMap["insecure"] = true
		}
		out["tls"] = tlsMap
	}
	if transport := params["transport"]; transport != "" {
		tr := map[string]any{"type": transport}
		switch transport {
		case "ws":
			tr["path"] = firstNonEmpty(params["path"], "/")
			if h := params["host"]; h != "" {
				tr["headers"] = map[string]any{"Host": h}
			}
		case "grpc":
			tr["service_name"] = firstNonEmpty(params["service_name"], "grpc")
		}
		out["transport"] = tr
	}
	if in.Protocol == "hysteria2" && params["obfs"] != "" {
		out["obfs"] = map[string]any{"type": params["obfs"], "password": params["obfs_password"]}
	}
	return out, nil
}
