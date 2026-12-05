package render

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// DefaultShareLink 在模板未提供 share_link 时按协议生成标准分享链接。
func DefaultShareLink(ctx *Context) (string, error) {
	proto := strings.ToLower(ctx.Inbound.Protocol)
	host := HostPort(ctx.Address, ctx.Port)
	name := url.QueryEscape(ctx.Name)
	sni := firstNonEmpty(ctx.SNI, ctx.Address)
	params := ctx.Params
	transport := params["transport"]
	if transport == "" {
		transport = "tcp"
	}
	switch proto {
	case "vless":
		q := url.Values{}
		q.Set("encryption", "none")
		q.Set("type", transport)
		switch strings.ToLower(ctx.Inbound.TLSMode) {
		case "reality":
			q.Set("security", "reality")
			q.Set("sni", sni)
			q.Set("fp", firstNonEmpty(params["fingerprint"], "chrome"))
			q.Set("pbk", ctx.PublicKey)
			q.Set("sid", ctx.ShortID)
		case "tls":
			q.Set("security", "tls")
			q.Set("sni", sni)
		default:
			q.Set("security", "none")
		}
		if ctx.Client.Flow != "" {
			q.Set("flow", ctx.Client.Flow)
		}
		applyTransportQuery(q, params, transport)
		return fmt.Sprintf("vless://%s@%s?%s#%s", url.PathEscape(firstNonEmpty(ctx.UUID, ctx.Password)), host, q.Encode(), name), nil
	case "vmess":
		m := map[string]any{
			"v": "2", "ps": ctx.Name, "add": ctx.Address, "port": strconv.Itoa(ctx.Port),
			"id": ctx.UUID, "aid": "0", "scy": "auto", "net": transport, "type": "none",
			"host": firstNonEmpty(params["host"], sni), "path": firstNonEmpty(params["path"], "/"),
			"tls": tlsFlag(ctx), "sni": sni,
		}
		b, _ := json.Marshal(m)
		return "vmess://" + base64.StdEncoding.EncodeToString(b), nil
	case "trojan":
		q := url.Values{}
		q.Set("security", "tls")
		q.Set("sni", sni)
		q.Set("type", transport)
		applyTransportQuery(q, params, transport)
		return fmt.Sprintf("trojan://%s@%s?%s#%s", url.QueryEscape(ctx.Password), host, q.Encode(), name), nil
	case "hysteria2":
		q := url.Values{}
		q.Set("sni", sni)
		if params["insecure"] == "true" {
			q.Set("insecure", "1")
		}
		if params["obfs"] != "" {
			q.Set("obfs", params["obfs"])
			q.Set("obfs-password", params["obfs_password"])
		}
		return fmt.Sprintf("hysteria2://%s@%s?%s#%s", url.QueryEscape(ctx.Password), host, q.Encode(), name), nil
	case "tuic":
		q := url.Values{}
		q.Set("sni", sni)
		q.Set("alpn", "h3")
		q.Set("congestion_control", firstNonEmpty(params["congestion_control"], "bbr"))
		return fmt.Sprintf("tuic://%s:%s@%s?%s#%s", ctx.UUID, url.QueryEscape(ctx.Password), host, q.Encode(), name), nil
	case "shadowsocks":
		method := firstNonEmpty(params["method"], "2022-blake3-aes-128-gcm")
		userinfo := base64.RawURLEncoding.EncodeToString([]byte(method + ":" + ctx.Password))
		return fmt.Sprintf("ss://%s@%s#%s", userinfo, host, name), nil
	case "anytls":
		q := url.Values{}
		q.Set("security", "tls")
		q.Set("sni", sni)
		return fmt.Sprintf("anytls://%s@%s?%s#%s", url.QueryEscape(ctx.Password), host, q.Encode(), name), nil
	}
	return "", fmt.Errorf("协议 %s 暂不支持默认分享链接，请为该模板配置 share_link", proto)
}

func tlsFlag(ctx *Context) string {
	if strings.ToLower(ctx.Inbound.TLSMode) == "none" {
		return ""
	}
	return "tls"
}

func applyTransportQuery(q url.Values, params map[string]string, transport string) {
	switch transport {
	case "ws":
		q.Set("path", firstNonEmpty(params["path"], "/"))
		if h := params["host"]; h != "" {
			q.Set("host", h)
		}
	case "grpc":
		q.Set("serviceName", firstNonEmpty(params["service_name"], "grpc"))
		q.Set("mode", "gun")
	}
}
