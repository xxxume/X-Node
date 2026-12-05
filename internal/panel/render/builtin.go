package render

import (
	"embed"
	"fmt"
	"strings"

	"xnode/internal/panel/store"
)

//go:embed builtin/*.tmpl
var builtinFS embed.FS

// Builtin 描述一个内置模板。
type Builtin struct {
	Name        string
	Protocol    string
	Description string
	File        string
}

// Builtins 是预置模板清单（sing-box 1.11+ schema，均带统计段）。
var Builtins = []Builtin{
	{Name: "vless-reality", Protocol: "vless", File: "vless-reality.tmpl", Description: "VLESS + Reality（Vision flow），无需证书"},
	{Name: "vless-ws-tls", Protocol: "vless", File: "vless-ws-tls.tmpl", Description: "VLESS + WebSocket + TLS"},
	{Name: "vless-grpc-tls", Protocol: "vless", File: "vless-grpc-tls.tmpl", Description: "VLESS + gRPC + TLS"},
	{Name: "vmess-ws-tls", Protocol: "vmess", File: "vmess-ws-tls.tmpl", Description: "VMess + WebSocket + TLS"},
	{Name: "trojan-tls", Protocol: "trojan", File: "trojan-tls.tmpl", Description: "Trojan + TLS"},
	{Name: "hysteria2", Protocol: "hysteria2", File: "hysteria2.tmpl", Description: "Hysteria2（QUIC），支持 salamander 混淆"},
	{Name: "tuic-v5", Protocol: "tuic", File: "tuic-v5.tmpl", Description: "TUIC v5（QUIC）"},
	{Name: "shadowsocks-2022", Protocol: "shadowsocks", File: "shadowsocks-2022.tmpl", Description: "Shadowsocks 2022 多用户"},
	{Name: "anytls", Protocol: "anytls", File: "anytls.tmpl", Description: "AnyTLS + TLS"},
}

// builtinLinks 是各内置模板的单条分享链接模板。
var builtinLinks = map[string]string{
	"vless-reality":    `vless://{{ .UUID }}@{{ .Address }}:{{ .Port }}?encryption=none&security=reality&sni={{ urlquery .SNI }}&fp=chrome&pbk={{ urlquery .PublicKey }}&sid={{ urlquery .ShortID }}&type=tcp&flow={{ urlquery .Client.Flow }}#{{ urlquery .Name }}`,
	"vless-ws-tls":     `vless://{{ .UUID }}@{{ .Address }}:{{ .Port }}?encryption=none&security=tls&sni={{ urlquery .SNI }}&type=ws&path={{ urlquery (default "/" .Params.path) }}&host={{ urlquery (default .SNI .Params.host) }}#{{ urlquery .Name }}`,
	"vless-grpc-tls":   `vless://{{ .UUID }}@{{ .Address }}:{{ .Port }}?encryption=none&security=tls&sni={{ urlquery .SNI }}&type=grpc&serviceName={{ urlquery (default "grpc" .Params.service_name) }}#{{ urlquery .Name }}`,
	"vmess-ws-tls":     `vmess://{{ b64 (json (dict "v" "2" "ps" .Name "add" .Address "port" (printf "%d" .Port) "id" .UUID "aid" "0" "scy" "auto" "net" "ws" "type" "none" "host" (default .SNI .Params.host) "path" (default "/" .Params.path) "tls" "tls" "sni" .SNI)) }}`,
	"trojan-tls":       `trojan://{{ urlquery .Password }}@{{ .Address }}:{{ .Port }}?security=tls&sni={{ urlquery .SNI }}&type=tcp#{{ urlquery .Name }}`,
	"hysteria2":        `hysteria2://{{ urlquery .Password }}@{{ .Address }}:{{ .Port }}?sni={{ urlquery .SNI }}{{ if .Params.obfs }}&obfs={{ urlquery .Params.obfs }}&obfs-password={{ urlquery .Params.obfs_password }}{{ end }}#{{ urlquery .Name }}`,
	"tuic-v5":          `tuic://{{ .UUID }}:{{ urlquery .Password }}@{{ .Address }}:{{ .Port }}?sni={{ urlquery .SNI }}&alpn=h3&congestion_control={{ default "bbr" .Params.congestion_control }}#{{ urlquery .Name }}`,
	"shadowsocks-2022": `ss://{{ b64url (printf "%s:%s" (default "2022-blake3-aes-128-gcm" .Params.method) .Password) }}@{{ .Address }}:{{ .Port }}#{{ urlquery .Name }}`,
	"anytls":           `anytls://{{ urlquery .Password }}@{{ .Address }}:{{ .Port }}?security=tls&sni={{ urlquery .SNI }}#{{ urlquery .Name }}`,
}

// AllBuiltins 返回全部内置模板（含模板全文与分享链接模板）。
func AllBuiltins() ([]*store.Template, error) {
	out := make([]*store.Template, 0, len(Builtins))
	for _, b := range Builtins {
		body, err := builtinFS.ReadFile("builtin/" + b.File)
		if err != nil {
			return nil, fmt.Errorf("读取内置模板 %s 失败: %w", b.Name, err)
		}
		out = append(out, &store.Template{
			Name:        b.Name,
			Protocol:    b.Protocol,
			Content:     strings.TrimSpace(string(body)) + "\n",
			ShareLink:   builtinLinks[b.Name],
			Description: b.Description,
			Enabled:     true,
			IsBuiltin:   true,
		})
	}
	return out, nil
}

// BuiltinNames 返回内置模板名称，便于测试与文档。
func BuiltinNames() []string {
	out := make([]string, 0, len(Builtins))
	for _, b := range Builtins {
		out = append(out, b.Name)
	}
	return out
}
