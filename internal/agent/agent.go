package agent

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"xnode/internal/sign"
	"xnode/internal/version"
)

// Agent 是节点侧进程。
type Agent struct {
	cfg     *Config
	logger  *slog.Logger
	state   *State
	stateMu sync.Mutex

	nonce   *sign.NonceCache
	limiter *ipRateLimiter
	rules   *ipRules
	client  *http.Client
	started time.Time

	verMu          sync.RWMutex
	singboxVersion string
}

func New(cfg *Config, logger *slog.Logger) (*Agent, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	st, err := loadState(cfg.StatePath)
	if err != nil {
		return nil, fmt.Errorf("读取状态文件失败: %w", err)
	}
	rules, err := parseIPRules(cfg.IPWhitelist)
	if err != nil {
		return nil, err
	}
	if len(cfg.IPWhitelist) == 0 {
		logger.Warn("未配置 ip_whitelist，将允许任意来源访问 Agent；建议在生产环境限制面板 IP")
	}
	return &Agent{
		cfg: cfg, logger: logger, state: st,
		nonce: sign.NewNonceCache(10 * time.Minute), limiter: newIPRateLimiter(), rules: rules,
		client: &http.Client{
			Timeout:   20 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: cfg.PanelInsecureSkipVerify}}, //nolint:gosec
		},
		started: time.Now(),
	}, nil
}

// Run 启动 HTTP 服务、心跳与流量上报，阻塞直到 ctx 取消。
func (a *Agent) Run(ctx context.Context) error {
	go a.detectVersions(ctx)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); a.heartbeatLoop(ctx) }()
	go func() { defer wg.Done(); a.reportLoop(ctx) }()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("POST /push-config", a.handlePushConfig)

	srv := &http.Server{
		Addr:              a.cfg.Listen,
		Handler:           a.middleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	errCh := make(chan error, 1)
	go func() {
		a.logger.Info("Agent 已启动", "listen", a.cfg.Listen, "version", version.Version, "config", a.cfg.ConfigPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		a.logger.Info("收到退出信号，关闭 Agent")
	case err := <-errCh:
		a.logger.Error("Agent HTTP 服务异常", "error", err)
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
	wg.Wait()
	return nil
}

func (a *Agent) detectVersions(ctx context.Context) {
	if strings.TrimSpace(a.cfg.VersionCommand) == "" {
		return
	}
	ctx2, cancel := context.WithTimeout(ctx, time.Duration(a.cfg.CommandTimeoutSec)*time.Second)
	defer cancel()
	done := make(chan string, 1)
	go func() {
		out, _ := a.runShell(a.cfg.VersionCommand)
		if i := strings.IndexByte(out, '\n'); i > 0 {
			out = out[:i]
		}
		done <- strings.TrimSpace(out)
	}()
	select {
	case v := <-done:
		if len(v) > 128 {
			v = v[:128]
		}
		a.verMu.Lock()
		a.singboxVersion = v
		a.verMu.Unlock()
	case <-ctx2.Done():
	}
}

func (a *Agent) versionString() string {
	a.verMu.RLock()
	defer a.verMu.RUnlock()
	return a.singboxVersion
}

func (a *Agent) appliedHash() string {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	return a.state.AppliedHash
}

// ---- HTTP 中间件 ----

func (a *Agent) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() {
			if p := recover(); p != nil {
				a.logger.Error("Agent 处理 panic", "panic", p, "path", r.URL.Path)
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "内部错误"})
			}
			a.logger.Debug("agent http", "method", r.Method, "path", r.URL.Path, "duration", time.Since(start).String())
		}()
		ip := remoteIP(r)
		if !a.rules.allowed(net.ParseIP(ip)) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "IP 不在白名单"})
			return
		}
		if !a.limiter.allow(ip, a.cfg.RateLimitPerMin) {
			writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "请求过于频繁"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func (a *Agent) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "agent_version": version.Version, "singbox_version": a.versionString(),
		"applied_hash": a.appliedHash(), "config_exists": fileExists(a.cfg.ConfigPath),
		"uptime_sec": int64(time.Since(a.started).Seconds()), "server_time": time.Now().Unix(),
	})
}

type pushPayload struct {
	RequestID  string          `json:"request_id"`
	ServerID   int64           `json:"server_id"`
	Config     json.RawMessage `json:"config"`
	ConfigHash string          `json:"config_hash"`
	Reload     bool            `json:"reload"`
	Reason     string          `json:"reason"`
}

func (a *Agent) handlePushConfig(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, a.cfg.MaxBodyBytes))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ApplyResult{Stage: "read", Error: "读取请求体失败"})
		return
	}
	secrets := [][]byte{[]byte(a.cfg.Token)}
	if a.cfg.TokenPrevious != "" {
		secrets = append(secrets, []byte(a.cfg.TokenPrevious))
	}
	if err := sign.Verify(r, body, secrets, a.nonce, a.cfg.signatureWindow(), time.Now()); err != nil {
		a.logger.Warn("拒绝推送：验签失败", "error", err, "ip", remoteIP(r))
		writeJSON(w, http.StatusUnauthorized, ApplyResult{Stage: "verify", Error: err.Error()})
		return
	}
	var payload pushPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, ApplyResult{Stage: "decode", Error: "请求体格式不正确"})
		return
	}
	if payload.ServerID != 0 && payload.ServerID != a.cfg.ServerID {
		writeJSON(w, http.StatusForbidden, ApplyResult{Stage: "decode", Error: "server_id 与 Agent 配置不一致"})
		return
	}
	if !json.Valid(payload.Config) {
		writeJSON(w, http.StatusBadRequest, ApplyResult{Stage: "decode", Error: "config 不是合法 JSON"})
		return
	}
	res := a.ApplyConfig(payload.Config, payload.ConfigHash, payload.Reload)
	if res.OK {
		a.logger.Info("配置推送成功", "request_id", payload.RequestID, "hash", res.AppliedHash, "duration_ms", res.DurationMS)
	} else {
		a.logger.Error("配置推送失败", "request_id", payload.RequestID, "stage", res.Stage, "error", res.Error, "rolled_back", res.RolledBack)
		_ = a.sendEvent(context.Background(), "error", "apply_failed", res.Stage+": "+res.Error)
	}
	writeJSON(w, http.StatusOK, res)
}

// ---- 面板回调 ----

func (a *Agent) panelDo(ctx context.Context, path string, payload any) ([]byte, int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.PanelURL+path, strings.NewReader(string(body)))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	sign.SetHeaders(req, []byte(a.cfg.Token), 1, body, time.Now())
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return respBody, resp.StatusCode, fmt.Errorf("面板返回 HTTP %d: %s", resp.StatusCode, truncate(string(respBody), 300))
	}
	return respBody, resp.StatusCode, nil
}

func (a *Agent) sendEvent(ctx context.Context, level, event, message string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, _, err := a.panelDo(ctx, "/agent/v1/report/event", map[string]any{
		"server_id": a.cfg.ServerID, "level": level, "event": event, "message": message,
	})
	return err
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Duration(a.cfg.HeartbeatIntervalSec) * time.Second)
	defer ticker.Stop()
	a.sendHeartbeat(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.sendHeartbeat(ctx)
		}
	}
}

func (a *Agent) sendHeartbeat(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	body, _, err := a.panelDo(ctx, "/agent/v1/heartbeat", map[string]any{
		"server_id": a.cfg.ServerID, "agent_version": version.Version,
		"singbox_version": a.versionString(), "applied_hash": a.appliedHash(),
		"config_ok": fileExists(a.cfg.ConfigPath), "uptime_sec": int64(time.Since(a.started).Seconds()),
	})
	if err != nil {
		a.logger.Warn("心跳上报失败", "error", err)
		return
	}
	var resp struct {
		NeedSync bool `json:"need_sync"`
	}
	_ = json.Unmarshal(body, &resp)
	if resp.NeedSync {
		a.logger.Warn("面板认为配置未同步，等待面板重新推送")
	}
}

func (a *Agent) reportLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Duration(a.cfg.ReportIntervalSec) * time.Second)
	defer ticker.Stop()
	a.reportTraffic(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.reportTraffic(ctx)
		}
	}
}

type trafficCounter struct {
	Tag      string `json:"tag"`
	Email    string `json:"email"`
	Uplink   int64  `json:"uplink"`
	Downlink int64  `json:"downlink"`
}

func (a *Agent) reportTraffic(ctx context.Context) {
	stats, err := a.collectStats(ctx)
	if err != nil {
		a.logger.Warn("采集流量失败", "mode", a.cfg.StatsMode, "error", err)
		return
	}
	if len(stats) == 0 {
		a.logger.Debug("暂无可上报流量")
		return
	}
	emails := make([]string, 0, len(stats))
	for email := range stats {
		emails = append(emails, email)
	}
	sort.Strings(emails)
	counters := make([]trafficCounter, 0, len(emails))
	for _, email := range emails {
		t := stats[email]
		counters = append(counters, trafficCounter{Email: email, Uplink: t.Up, Downlink: t.Down})
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, _, err := a.panelDo(ctx, "/agent/v1/report/traffic", map[string]any{
		"server_id": a.cfg.ServerID, "counters": counters, "collected_at": time.Now().Unix(),
	})
	if err != nil {
		a.logger.Warn("流量上报失败", "error", err)
		return
	}
	var resp struct {
		Accepted   int      `json:"accepted"`
		Unknown    []string `json:"unknown"`
		QuotaHits  []string `json:"quota_hits"`
		TotalDelta int64    `json:"total_delta"`
	}
	_ = json.Unmarshal(body, &resp)
	if len(resp.QuotaHits) > 0 {
		a.logger.Warn("有用户流量超限", "users", resp.QuotaHits)
	}
	if len(resp.Unknown) > 0 {
		a.logger.Debug("存在面板未知的 email", "emails", resp.Unknown)
	}
	a.stateMu.Lock()
	a.state.LastReportAt = time.Now().Unix()
	_ = saveState(a.cfg.StatePath, a.state)
	a.stateMu.Unlock()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ---- 白名单与限流 ----

type ipRules struct {
	allowAll bool
	nets     []*net.IPNet
}

func parseIPRules(list []string) (*ipRules, error) {
	r := &ipRules{allowAll: len(list) == 0}
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			ip := net.ParseIP(item)
			if ip == nil {
				return nil, fmt.Errorf("IP 白名单项不合法: %s", item)
			}
			if ip.To4() != nil {
				item += "/32"
			} else {
				item += "/128"
			}
		}
		_, n, err := net.ParseCIDR(item)
		if err != nil {
			return nil, fmt.Errorf("IP 白名单项不合法: %s", item)
		}
		r.nets = append(r.nets, n)
	}
	return r, nil
}

func (r *ipRules) allowed(ip net.IP) bool {
	if r.allowAll {
		return true
	}
	if ip == nil {
		return false
	}
	for _, n := range r.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

type ipBucket struct {
	tokens float64
	last   time.Time
}

type ipRateLimiter struct {
	mu sync.Mutex
	m  map[string]*ipBucket
}

func newIPRateLimiter() *ipRateLimiter {
	return &ipRateLimiter{m: map[string]*ipBucket{}}
}

func (l *ipRateLimiter) allow(ip string, perMin int) bool {
	if perMin <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b, ok := l.m[ip]
	if !ok {
		l.m[ip] = &ipBucket{tokens: float64(perMin) - 1, last: now}
		return true
	}
	b.tokens += now.Sub(b.last).Seconds() * float64(perMin) / 60.0
	if b.tokens > float64(perMin) {
		b.tokens = float64(perMin)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
