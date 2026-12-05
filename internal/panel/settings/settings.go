package settings

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"xnode/internal/panel/cronx"
	"xnode/internal/panel/secrets"
	"xnode/internal/panel/store"
)

// 设置分组：站点、认证与安全、用户与套餐、节点与推送、备份、订阅、日志清理。
const (
	GroupSite     = "site"
	GroupAuth     = "auth"
	GroupUserPlan = "user_plan"
	GroupNodePush = "node_push"
	GroupBackup   = "backup"
	GroupSub      = "subscription"
	GroupLogs     = "logs"
)

// GroupLabels 是分组展示名。
var GroupLabels = map[string]string{
	GroupSite:     "站点",
	GroupAuth:     "认证与安全",
	GroupUserPlan: "用户与套餐",
	GroupNodePush: "节点与推送",
	GroupBackup:   "备份",
	GroupSub:      "订阅",
	GroupLogs:     "日志清理",
}

// Def 描述一个可配置项。所有阈值都必须在此登记，代码中不得硬编码。
type Def struct {
	Key     string
	Group   string
	Label   string
	Type    string // bool / int / string / secret
	Default string
	Min     int64
	Max     int64
	Options []string
	Hint    string
}

// Defs 是按分组排列的全部设置项。
var Defs = []Def{
	// 站点
	{Key: "site.name", Group: GroupSite, Label: "站点名称", Type: "string", Default: "X-Node", Hint: "展示在页面标题与订阅信息中"},
	{Key: "site.url", Group: GroupSite, Label: "站点地址", Type: "string", Default: "", Hint: "面板对外访问地址，如 https://panel.example.com"},
	{Key: "site.timezone", Group: GroupSite, Label: "时区", Type: "string", Default: "Asia/Shanghai", Hint: "用于展示与流量周期计算"},
	{Key: "auth.allow_register", Group: GroupAuth, Label: "允许注册", Type: "bool", Default: "true", Hint: "关闭后普通用户只能由管理员创建"},
	{Key: "auth.invite_required", Group: GroupAuth, Label: "注册需要邀请码", Type: "bool", Default: "false", Hint: "开启后注册必须携带有效邀请码"},
	// 认证与安全
	{Key: "auth.jwt_ttl_hours", Group: GroupAuth, Label: "JWT 有效期（小时）", Type: "int", Default: "12", Min: 1, Max: 720},
	{Key: "auth.password_min_length", Group: GroupAuth, Label: "密码最小长度", Type: "int", Default: "8", Min: 6, Max: 64},
	{Key: "auth.login_max_failures", Group: GroupAuth, Label: "登录失败锁定阈值", Type: "int", Default: "5", Min: 1, Max: 100, Hint: "同一用户名连续失败达到该次数后锁定"},
	{Key: "auth.login_lock_minutes", Group: GroupAuth, Label: "锁定时长（分钟）", Type: "int", Default: "15", Min: 1, Max: 1440},
	{Key: "auth.login_rate_per_min", Group: GroupAuth, Label: "登录限流（次/分/IP）", Type: "int", Default: "10", Min: 1, Max: 1000},
	{Key: "auth.register_rate_per_min", Group: GroupAuth, Label: "注册限流（次/分/IP）", Type: "int", Default: "3", Min: 1, Max: 100},

	// 用户与套餐
	{Key: "plan.traffic_grace_bytes", Group: GroupUserPlan, Label: "超额宽限字节", Type: "int", Default: "0", Min: 0, Max: 1 << 40, Hint: "已用流量达到 额度+宽限 才判定超额"},
	{Key: "plan.over_quota_policy", Group: GroupUserPlan, Label: "超额策略", Type: "string", Default: "block", Options: []string{"block", "warn"}, Hint: "block=停用并返回 403；warn=仅提示，照常返回订阅"},
	{Key: "plan.traffic_reset_mode", Group: GroupUserPlan, Label: "流量重置方式", Type: "string", Default: "monthly", Options: []string{"monthly", "assign_day", "fixed_days"}, Hint: "monthly=每月 1 号；assign_day=按分配日；fixed_days=固定天数"},
	{Key: "plan.traffic_reset_days", Group: GroupUserPlan, Label: "固定重置天数", Type: "int", Default: "30", Min: 1, Max: 3650, Hint: "仅 fixed_days 模式使用"},
	{Key: "plan.expire_check_interval_sec", Group: GroupUserPlan, Label: "过期检查间隔（秒）", Type: "int", Default: "60", Min: 10, Max: 3600},

	// 节点与推送
	{Key: "node.offline_threshold_sec", Group: GroupNodePush, Label: "离线判定阈值（秒）", Type: "int", Default: "180", Min: 30, Max: 86400},
	{Key: "node.push_timeout_sec", Group: GroupNodePush, Label: "推送超时（秒）", Type: "int", Default: "15", Min: 1, Max: 300},
	{Key: "node.push_max_retry", Group: GroupNodePush, Label: "推送最大重试次数", Type: "int", Default: "5", Min: 0, Max: 100},
	{Key: "node.push_retry_backoff", Group: GroupNodePush, Label: "重试退避（秒，逗号分隔）", Type: "string", Default: "30,120,600,1800,3600", Hint: "次数超过列表长度时使用最后一档"},
	{Key: "node.push_debounce_sec", Group: GroupNodePush, Label: "推送合并窗口（秒）", Type: "int", Default: "5", Min: 0, Max: 300, Hint: "同一机器短时间内的多次变更合并为一次推送"},
	{Key: "node.push_tls_skip_verify", Group: GroupNodePush, Label: "跳过 Agent 证书校验", Type: "bool", Default: "false", Hint: "仅自签证书且个人内网使用时开启"},
	{Key: "node.agent_signature_window_sec", Group: GroupNodePush, Label: "Agent 签名时间窗（秒）", Type: "int", Default: "300", Min: 30, Max: 900, Hint: "面板校验 Agent 回调时允许的时钟偏差"},
	{Key: "node.stats_listen", Group: GroupNodePush, Label: "v2ray 统计监听地址", Type: "string", Default: "127.0.0.1:10085", Hint: "渲染进模板 .Stats.Listen，Agent 按此地址读取 user>>> 统计"},

	// 备份
	{Key: "backup.schedule", Group: GroupBackup, Label: "自动备份 cron", Type: "string", Default: "0 3 * * *", Hint: "5 段 cron：分 时 日 月 周"},
	{Key: "backup.retention", Group: GroupBackup, Label: "本地保留份数", Type: "int", Default: "7", Min: 1, Max: 90},
	{Key: "backup.encrypt", Group: GroupBackup, Label: "加密备份", Type: "bool", Default: "true", Hint: "AES-256-GCM，密钥由备份密码派生"},
	{Key: "backup.password", Group: GroupBackup, Label: "备份密码", Type: "secret", Default: "", Hint: "用于加密与签名备份；留空表示不修改"},
	{Key: "backup.webdav_allow_private", Group: GroupBackup, Label: "允许 WebDAV 访问内网", Type: "bool", Default: "false", Hint: "默认禁止解析到内网地址的 WebDAV，防止 SSRF"},
	{Key: "backup.webdav_timeout_sec", Group: GroupBackup, Label: "WebDAV 超时（秒）", Type: "int", Default: "60", Min: 5, Max: 600},

	// 订阅
	{Key: "sub.enabled", Group: GroupSub, Label: "启用订阅", Type: "bool", Default: "true"},
	{Key: "sub.domain", Group: GroupSub, Label: "订阅域名", Type: "string", Default: "", Hint: "生成订阅地址使用，如 https://sub.example.com；留空用站点地址"},
	{Key: "sub.ua_allow", Group: GroupSub, Label: "允许的 UA 关键词", Type: "string", Default: "", Hint: "逗号分隔，留空表示不限制；命中任意一个即可"},
	{Key: "sub.rate_per_min", Group: GroupSub, Label: "订阅限流（次/分/token）", Type: "int", Default: "60", Min: 1, Max: 10000},
	{Key: "sub.log_retention_days", Group: GroupSub, Label: "订阅日志保留天数", Type: "int", Default: "90", Min: 1, Max: 3650},

	// 日志清理
	{Key: "log.push_retention_days", Group: GroupLogs, Label: "推送日志保留天数", Type: "int", Default: "90", Min: 1, Max: 3650},
	{Key: "log.cleanup_schedule", Group: GroupLogs, Label: "日志清理 cron", Type: "string", Default: "10 4 * * *"},
}

var defMap = func() map[string]Def {
	m := make(map[string]Def, len(Defs))
	for _, d := range Defs {
		m[d.Key] = d
	}
	return m
}()

// Center 提供带默认值与校验的设置访问。
type Center struct {
	st  *store.Store
	box *secrets.Box
}

func New(st *store.Store, box *secrets.Box) *Center {
	return &Center{st: st, box: box}
}

// EnsureDefaults 将缺失的设置项写入数据库。
func (c *Center) EnsureDefaults(ctx context.Context) error {
	for _, d := range Defs {
		cur, err := c.st.GetSetting(ctx, d.Key)
		if err != nil {
			return err
		}
		if cur == "" {
			val := d.Default
			if d.Type == "secret" && val != "" {
				enc, err := c.box.EncryptString(val)
				if err != nil {
					return err
				}
				val = enc
			}
			if err := c.st.SetSetting(ctx, d.Key, val); err != nil {
				return err
			}
		}
	}
	return nil
}

// Raw 返回原始存储值（secret 为密文）。
func (c *Center) Raw(ctx context.Context, key string) string {
	v, err := c.st.GetSetting(ctx, key)
	if err != nil {
		return ""
	}
	if v == "" {
		if d, ok := defMap[key]; ok {
			return d.Default
		}
	}
	return v
}

func (c *Center) String(ctx context.Context, key string) string {
	return c.Raw(ctx, key)
}

func (c *Center) Int(ctx context.Context, key string) int64 {
	d := defMap[key]
	v, err := strconv.ParseInt(strings.TrimSpace(c.Raw(ctx, key)), 10, 64)
	if err != nil {
		v, _ = strconv.ParseInt(d.Default, 10, 64)
	}
	return v
}

func (c *Center) Bool(ctx context.Context, key string) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(c.Raw(ctx, key)))
	if err != nil {
		d := defMap[key]
		v, _ = strconv.ParseBool(d.Default)
	}
	return v
}

func (c *Center) List(ctx context.Context, key string) []string {
	raw := strings.TrimSpace(c.Raw(ctx, key))
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Secret 解密 secret 类型设置。
func (c *Center) Secret(ctx context.Context, key string) (string, error) {
	raw := c.Raw(ctx, key)
	if raw == "" {
		return "", nil
	}
	return c.box.DecryptString(raw)
}

// Item 是 API 返回的设置项。
type Item struct {
	Key        string   `json:"key"`
	Group      string   `json:"group"`
	GroupLabel string   `json:"group_label"`
	Label      string   `json:"label"`
	Type       string   `json:"type"`
	Value      string   `json:"value"`
	Default    string   `json:"default"`
	Options    []string `json:"options,omitempty"`
	Hint       string   `json:"hint,omitempty"`
	Secret     bool     `json:"secret"`
}

// All 返回全部设置项；secret 值统一脱敏。
func (c *Center) All(ctx context.Context, maskSecrets bool) ([]Item, error) {
	stored, err := c.st.ListSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(Defs))
	for _, d := range Defs {
		val := stored[d.Key]
		if val == "" {
			val = d.Default
		}
		if d.Type == "secret" {
			if maskSecrets && val != "" {
				val = "******"
			} else if val != "" {
				plain, err := c.box.DecryptString(val)
				if err != nil {
					return nil, err
				}
				val = plain
			}
		}
		out = append(out, Item{
			Key: d.Key, Group: d.Group, GroupLabel: GroupLabels[d.Group], Label: d.Label, Type: d.Type,
			Value: val, Default: d.Default, Options: d.Options, Hint: d.Hint, Secret: d.Type == "secret",
		})
	}
	return out, nil
}

// Update 部分更新设置；返回更新后的设置项。
func (c *Center) Update(ctx context.Context, values map[string]string) error {
	for key, val := range values {
		d, ok := defMap[key]
		if !ok {
			return fmt.Errorf("未知设置项: %s", key)
		}
		val = strings.TrimSpace(val)
		if d.Type == "secret" {
			if val == "" || val == "******" {
				continue
			}
			enc, err := c.box.EncryptString(val)
			if err != nil {
				return err
			}
			if err := c.st.SetSetting(ctx, key, enc); err != nil {
				return err
			}
			continue
		}
		if err := validate(d, val); err != nil {
			return fmt.Errorf("%s: %w", d.Label, err)
		}
		if err := c.st.SetSetting(ctx, key, val); err != nil {
			return err
		}
	}
	return nil
}

func validate(d Def, val string) error {
	switch d.Type {
	case "bool":
		if _, err := strconv.ParseBool(val); err != nil {
			return fmt.Errorf("必须为 true 或 false")
		}
	case "int":
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil {
			return fmt.Errorf("必须为整数")
		}
		if n < d.Min || n > d.Max {
			return fmt.Errorf("必须在 %d-%d 之间", d.Min, d.Max)
		}
	case "string":
		if len(d.Options) > 0 {
			ok := false
			for _, o := range d.Options {
				if o == val {
					ok = true
					break
				}
			}
			if !ok {
				return fmt.Errorf("取值必须为 %s", strings.Join(d.Options, " / "))
			}
		}
	}
	switch d.Key {
	case "site.timezone":
		if _, err := time.LoadLocation(val); err != nil {
			return fmt.Errorf("无效时区")
		}
	case "backup.schedule", "log.cleanup_schedule":
		if err := cronx.Validate(val); err != nil {
			return err
		}
	case "node.push_retry_backoff":
		parts := strings.Split(val, ",")
		for _, p := range parts {
			if n, err := strconv.Atoi(strings.TrimSpace(p)); err != nil || n < 0 {
				return fmt.Errorf("退避秒数必须为逗号分隔的非负整数")
			}
		}
	}
	return nil
}

// Backoff 解析重试退避列表。
func (c *Center) Backoff(ctx context.Context) []int {
	parts := strings.Split(c.Raw(ctx, "node.push_retry_backoff"), ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && n >= 0 {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		out = []int{30}
	}
	return out
}

// Location 返回站点时区。
func (c *Center) Location(ctx context.Context) *time.Location {
	name := c.Raw(ctx, "site.timezone")
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.Local
}
