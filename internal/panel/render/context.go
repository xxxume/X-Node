package render

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"

	"xnode/internal/panel/store"
	"xnode/internal/version"
)

// ServerView 是模板中的 .Server。
type ServerView struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	PublicIP string `json:"public_ip"`
	Region   string `json:"region"`
}

// InboundView 是模板中的 .Inbound。
type InboundView struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Tag        string `json:"tag"`
	Protocol   string `json:"protocol"`
	Listen     string `json:"listen"`
	ListenPort int    `json:"listen_port"`
	TLSMode    string `json:"tls_mode"`
}

// EndpointView 是模板中的 .Endpoint。
type EndpointView struct {
	ID     int64  `json:"id"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Remark string `json:"remark"`
}

// ClientView 是模板中的 .Client / .Clients 元素。
type ClientView struct {
	ID       int64  `json:"id"`
	UserID   int64  `json:"user_id"`
	Email    string `json:"email"`
	UUID     string `json:"uuid"`
	Password string `json:"password"`
	Flow     string `json:"flow"`
}

// StatsView 是模板中的 .Stats。
type StatsView struct {
	Listen string `json:"listen"`
}

// Context 是模板渲染上下文。服务端配置与分享链接共用同一结构。
type Context struct {
	Server       ServerView
	Inbound      InboundView
	Endpoint     EndpointView
	Client       ClientView
	Clients      []ClientView
	Stats        StatsView
	Params       map[string]string
	GeneratedAt  string
	PanelVersion string

	// 分享链接便捷变量（与需求中的变量名保持一致）
	Address   string
	Port      int
	Name      string
	UUID      string
	Password  string
	PublicKey string
	ShortID   string
	SNI       string
}

// ParseParams 把节点参数 JSON 解析为字符串 map。数字/布尔会转成字符串。
func ParseParams(raw string) map[string]string {
	out := map[string]string{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return out
	}
	for k, v := range m {
		switch x := v.(type) {
		case string:
			out[k] = x
		case float64:
			out[k] = strconv.FormatFloat(x, 'f', -1, 64)
		case bool:
			out[k] = strconv.FormatBool(x)
		case nil:
			out[k] = ""
		default:
			b, _ := json.Marshal(x)
			out[k] = string(b)
		}
	}
	return out
}

func clientView(c *store.Client) ClientView {
	return ClientView{ID: c.ID, UserID: c.UserID, Email: c.EmailTag, UUID: c.UUID, Password: c.Password, Flow: c.Flow}
}

// BuildServerContext 构造整机配置渲染上下文。
func BuildServerContext(srv *store.Server, in *store.Inbound, clients []*store.Client, statsListen string) *Context {
	params := ParseParams(in.Params)
	views := make([]ClientView, 0, len(clients))
	for _, c := range clients {
		views = append(views, clientView(c))
	}
	return &Context{
		Server: ServerView{ID: srv.ID, Name: srv.Name, PublicIP: srv.PublicIP, Region: srv.Region},
		Inbound: InboundView{
			ID: in.ID, Name: in.Name, Tag: in.Tag, Protocol: in.Protocol,
			Listen: in.Listen, ListenPort: in.ListenPort, TLSMode: in.TLSMode,
		},
		Clients:      views,
		Stats:        StatsView{Listen: statsListen},
		Params:       params,
		GeneratedAt:  "",
		PanelVersion: version.Version,
		Address:      srv.PublicIP,
		Port:         in.ListenPort,
		Name:         in.Name,
		SNI:          firstNonEmpty(params["sni"], params["server_name"], srv.PublicIP),
		PublicKey:    params["public_key"],
		ShortID:      params["short_id"],
	}
}

// BuildShareContext 构造单条分享链接渲染上下文。
func BuildShareContext(srv *store.Server, in *store.Inbound, ep *store.Endpoint, c *store.Client) *Context {
	base := BuildServerContext(srv, in, []*store.Client{c}, "")
	base.Endpoint = EndpointView{ID: ep.ID, Host: ep.Host, Port: ep.Port, Remark: ep.Remark}
	base.Client = clientView(c)
	base.Clients = []ClientView{clientView(c)}
	base.Address = ep.Host
	base.Port = ep.Port
	base.Name = ShareName(in, ep)
	base.UUID = c.UUID
	base.Password = c.Password
	if base.SNI == "" {
		base.SNI = ep.Host
	}
	if base.UUID == "" {
		base.UUID = c.Password
	}
	return base
}

// ShareName 生成分享链接显示名：节点名 + 入口备注。
func ShareName(in *store.Inbound, ep *store.Endpoint) string {
	if ep != nil && strings.TrimSpace(ep.Remark) != "" {
		return in.Name + "-" + strings.TrimSpace(ep.Remark)
	}
	return in.Name
}

// HostPort 返回适合拼进 URI 的 host:port（IPv6 自动加方括号）。
func HostPort(host string, port int) string {
	if ip := net.ParseIP(host); ip != nil && strings.Contains(host, ":") {
		return "[" + host + "]:" + strconv.Itoa(port)
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
