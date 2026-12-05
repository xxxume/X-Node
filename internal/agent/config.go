package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config 是节点 Agent 的配置文件（JSON）。
type Config struct {
	// 基础
	Listen        string `json:"listen"`
	PanelURL      string `json:"panel_url"`
	ServerID      int64  `json:"server_id"`
	PublicIP      string `json:"public_ip"`
	Token         string `json:"token"`
	TokenPrevious string `json:"token_previous,omitempty"`

	// sing-box
	ConfigPath        string `json:"config_path"`
	CheckCommand      string `json:"check_command"`
	ReloadCommand     string `json:"reload_command"`
	VersionCommand    string `json:"version_command"`
	CommandTimeoutSec int    `json:"command_timeout_sec"`

	// 上报
	ReportIntervalSec    int `json:"report_interval_sec"`
	HeartbeatIntervalSec int `json:"heartbeat_interval_sec"`

	// 统计源
	StatsMode   string `json:"stats_mode"` // auto / v2ray / clash
	V2RayAPI    string `json:"v2ray_api"`
	ClashAPI    string `json:"clash_api"`
	ClashSecret string `json:"clash_secret"`

	// 安全
	IPWhitelist        []string `json:"ip_whitelist"`
	SignatureWindowSec int      `json:"signature_window_sec"`
	MaxBodyBytes       int64    `json:"max_body_bytes"`
	RateLimitPerMin    int      `json:"rate_limit_per_min"`

	// 状态文件
	StatePath string `json:"state_path"`

	// 面板 HTTPS 自签证书
	PanelInsecureSkipVerify bool `json:"panel_insecure_skip_verify"`
}

// Default 返回默认配置。
func Default() *Config {
	return &Config{
		Listen:               ":10086",
		ConfigPath:           "/etc/sing-box/config.json",
		CheckCommand:         "sing-box check -c {file}",
		ReloadCommand:        "systemctl reload-or-restart sing-box",
		VersionCommand:       "sing-box version",
		CommandTimeoutSec:    60,
		ReportIntervalSec:    60,
		HeartbeatIntervalSec: 30,
		StatsMode:            "auto",
		V2RayAPI:             "127.0.0.1:10085",
		ClashAPI:             "127.0.0.1:9090",
		SignatureWindowSec:   300,
		MaxBodyBytes:         8 << 20,
		RateLimitPerMin:      120,
	}
}

// Load 读取 JSON 配置并与默认值合并。
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 Agent 配置失败: %w", err)
	}
	c := Default()
	if err := json.Unmarshal(raw, c); err != nil {
		return nil, fmt.Errorf("解析 Agent 配置失败: %w", err)
	}
	if c.StatePath == "" {
		c.StatePath = filepath.Join(filepath.Dir(path), "agent-state.json")
	}
	return c, nil
}

// Validate 校验必填项。
func (c *Config) Validate() error {
	if strings.TrimSpace(c.PanelURL) == "" {
		return fmt.Errorf("panel_url 不能为空")
	}
	if c.ServerID <= 0 {
		return fmt.Errorf("server_id 不能为空")
	}
	if strings.TrimSpace(c.Token) == "" {
		return fmt.Errorf("token 不能为空")
	}
	if strings.TrimSpace(c.ConfigPath) == "" {
		return fmt.Errorf("config_path 不能为空")
	}
	if c.ReportIntervalSec <= 0 {
		c.ReportIntervalSec = 60
	}
	if c.HeartbeatIntervalSec <= 0 {
		c.HeartbeatIntervalSec = 30
	}
	if c.SignatureWindowSec <= 0 {
		c.SignatureWindowSec = 300
	}
	if c.MaxBodyBytes <= 0 {
		c.MaxBodyBytes = 8 << 20
	}
	if c.RateLimitPerMin <= 0 {
		c.RateLimitPerMin = 120
	}
	if c.CommandTimeoutSec <= 0 {
		c.CommandTimeoutSec = 60
	}
	c.PanelURL = strings.TrimRight(c.PanelURL, "/")
	if c.StatsMode == "" {
		c.StatsMode = "auto"
	}
	return nil
}

func (c *Config) signatureWindow() time.Duration {
	return time.Duration(c.SignatureWindowSec) * time.Second
}
