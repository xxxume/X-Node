package push

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"xnode/internal/panel/render"
	"xnode/internal/panel/secrets"
	"xnode/internal/panel/settings"
	"xnode/internal/panel/store"
	"xnode/internal/sign"
)

// Result 是一次推送的结果摘要。
type Result struct {
	RequestID string `json:"request_id"`
	ServerID  int64  `json:"server_id"`
	Hash      string `json:"config_hash"`
	Skipped   bool   `json:"skipped"`
	OK        bool   `json:"ok"`
	Message   string `json:"message"`
	Error     string `json:"error,omitempty"`
}

// QueueItem 是同步队列的一条状态。
type QueueItem struct {
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	SyncState  string `json:"sync_state"`
	Attempts   int    `json:"attempts"`
	NextRetry  int64  `json:"next_retry_at"`
	LastError  string `json:"last_error"`
}

type retryState struct {
	attempts int
	nextAt   time.Time
}

// Manager 负责整机配置渲染、推送、失败重试与合并窗口。
type Manager struct {
	st       *store.Store
	settings *settings.Center
	box      *secrets.Box
	logger   *slog.Logger

	mu        sync.Mutex
	perServer map[int64]*sync.Mutex
	dirty     map[int64]time.Time
	retries   map[int64]*retryState

	stop chan struct{}
	wg   sync.WaitGroup
}

func New(st *store.Store, set *settings.Center, box *secrets.Box, logger *slog.Logger) *Manager {
	return &Manager{
		st: st, settings: set, box: box, logger: logger,
		perServer: map[int64]*sync.Mutex{},
		dirty:     map[int64]time.Time{},
		retries:   map[int64]*retryState{},
		stop:      make(chan struct{}),
	}
}

// Start 启动后台推送循环，并恢复重启前未完成的同步任务。
func (m *Manager) Start(ctx context.Context) {
	m.wg.Add(1)
	go m.loop(ctx)
}

func (m *Manager) Stop() {
	close(m.stop)
	m.wg.Wait()
}

// Recover 把重启前处于 pending/failed 的机器重新排入队列。
func (m *Manager) Recover(ctx context.Context) {
	servers, err := m.st.ListServersBySyncState(ctx, "pending", "failed")
	if err != nil {
		m.logger.Warn("恢复推送队列失败", "error", err)
		return
	}
	for _, s := range servers {
		m.MarkDirty(s.ID)
	}
}

func (m *Manager) serverLock(id int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.perServer[id]
	if !ok {
		l = &sync.Mutex{}
		m.perServer[id] = l
	}
	return l
}

// MarkDirty 标记机器配置待同步；实际推送在合并窗口后执行。
func (m *Manager) MarkDirty(serverID int64) {
	if serverID <= 0 {
		return
	}
	ctx := context.Background()
	if err := m.st.SetServerSyncState(ctx, serverID, "pending", ""); err != nil {
		m.logger.Warn("标记待同步失败", "server_id", serverID, "error", err)
		return
	}
	m.mu.Lock()
	m.dirty[serverID] = time.Now()
	if _, ok := m.retries[serverID]; !ok {
		m.retries[serverID] = &retryState{}
	}
	m.mu.Unlock()
}

// MarkDirtyMany 批量标记。
func (m *Manager) MarkDirtyMany(ids []int64) {
	seen := map[int64]bool{}
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			m.MarkDirty(id)
		}
	}
}

// Render 渲染整机配置。
func (m *Manager) Render(ctx context.Context, serverID int64) (*render.RenderedConfig, *store.Server, error) {
	ctx2 := ctx
	srv, err := m.st.GetServer(ctx2, serverID)
	if err != nil {
		return nil, nil, err
	}
	inbounds, err := m.st.ListInboundsByServer(ctx2, serverID, true)
	if err != nil {
		return nil, nil, err
	}
	inputs := make([]render.InboundInput, 0, len(inbounds))
	for _, in := range inbounds {
		tpl, err := m.st.GetTemplate(ctx2, in.TemplateID)
		if err != nil {
			return nil, nil, fmt.Errorf("节点 %s 的模板不存在: %w", in.Name, err)
		}
		clients, err := m.st.ListEnabledClientsByInbound(ctx2, in.ID)
		if err != nil {
			return nil, nil, err
		}
		inputs = append(inputs, render.InboundInput{Inbound: in, Template: tpl, Clients: clients})
	}
	statsListen := m.settings.String(ctx2, "node.stats_listen")
	if statsListen == "" {
		statsListen = "127.0.0.1:10085"
	}
	rendered, err := render.RenderServer(srv, inputs, statsListen)
	return rendered, srv, err
}

// PushNow 同步渲染并推送一台机器。action 为 push / sync_server。
func (m *Manager) PushNow(ctx context.Context, serverID int64, action, operator string, inboundID int64) (*Result, error) {
	lock := m.serverLock(serverID)
	lock.Lock()
	defer lock.Unlock()

	rendered, srv, err := m.Render(ctx, serverID)
	if err != nil {
		m.fail(ctx, serverID, srv, action, operator, inboundID, "", err, 0)
		return nil, err
	}
	requestID, _ := secrets.RandomHex(16)
	res := &Result{RequestID: requestID, ServerID: serverID, Hash: rendered.Hash}

	if err := m.st.SetServerDesiredHash(ctx, serverID, rendered.Hash); err != nil {
		return nil, err
	}
	_ = m.st.SetInboundRenderInfo(ctx, rendered.InboundIDs, rendered.Hash)

	if srv.AppliedHash == rendered.Hash && srv.SyncState == "in_sync" {
		res.Skipped = true
		res.OK = true
		res.Message = "配置未变化，跳过推送"
		_ = m.st.InsertPushLog(ctx, &store.PushLog{
			RequestID: requestID, ServerID: serverID, ServerName: srv.Name, InboundID: inboundID,
			Action: action, ConfigHash: rendered.Hash, Result: "skipped", Operator: operator,
			Message: res.Message, CreatedAt: store.Now(),
		})
		return res, nil
	}

	secretPlain, err := m.box.DecryptString(srv.AgentSecretEnc)
	if err != nil {
		m.fail(ctx, serverID, srv, action, operator, inboundID, rendered.Hash, fmt.Errorf("解密 Agent 密钥失败: %w", err), 0)
		return nil, err
	}

	payload := map[string]any{
		"request_id":  requestID,
		"server_id":   serverID,
		"config":      json.RawMessage(rendered.JSON),
		"config_hash": rendered.Hash,
		"reload":      true,
		"reason":      action,
	}
	body, _ := json.Marshal(payload)
	timeout := time.Duration(m.settings.Int(ctx, "node.push_timeout_sec")) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	url := srv.Address + "/push-config"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	sign.SetHeaders(req, []byte(secretPlain), srv.KeyVersion, body, time.Now())

	start := time.Now()
	client := m.httpClient(ctx)
	resp, err := client.Do(req)
	duration := time.Since(start).Milliseconds()
	if err != nil {
		m.fail(ctx, serverID, srv, action, operator, inboundID, rendered.Hash, fmt.Errorf("请求 Agent 失败: %w", err), duration)
		return nil, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var agentResp struct {
		OK          bool   `json:"ok"`
		AppliedHash string `json:"applied_hash"`
		Stage       string `json:"stage"`
		Error       string `json:"error"`
		Message     string `json:"message"`
		DurationMS  int64  `json:"duration_ms"`
	}
	_ = json.Unmarshal(respBody, &agentResp)

	if resp.StatusCode != http.StatusOK || !agentResp.OK {
		errMsg := agentResp.Error
		if errMsg == "" {
			errMsg = truncate(string(respBody), 1024)
		}
		if agentResp.Stage != "" {
			errMsg = "[" + agentResp.Stage + "] " + errMsg
		}
		pl := &store.PushLog{
			RequestID: requestID, ServerID: serverID, ServerName: srv.Name, InboundID: inboundID,
			Action: action, ConfigHash: rendered.Hash, Result: "failed", HTTPStatus: resp.StatusCode,
			DurationMS: duration, Message: agentResp.Message, ErrorDetail: errMsg, Operator: operator, CreatedAt: store.Now(),
		}
		_ = m.st.InsertPushLog(ctx, pl)
		m.recordFailure(ctx, serverID, errMsg)
		_ = m.st.SetInboundPushResult(ctx, inboundID, rendered.Hash, "failed", errMsg)
		res.Error = errMsg
		return res, fmt.Errorf("推送失败: %s", errMsg)
	}

	applied := agentResp.AppliedHash
	if applied == "" {
		applied = rendered.Hash
	}
	_ = m.st.InsertPushLog(ctx, &store.PushLog{
		RequestID: requestID, ServerID: serverID, ServerName: srv.Name, InboundID: inboundID,
		Action: action, ConfigHash: rendered.Hash, Result: "success", HTTPStatus: resp.StatusCode,
		DurationMS: duration, Message: agentResp.Message, Operator: operator, CreatedAt: store.Now(),
	})
	if err := m.st.SetServerPushSuccess(ctx, serverID, applied); err != nil {
		return nil, err
	}
	for _, iid := range rendered.InboundIDs {
		_ = m.st.SetInboundPushResult(ctx, iid, rendered.Hash, "success", "")
	}
	if inboundID > 0 {
		_ = m.st.SetInboundPushResult(ctx, inboundID, rendered.Hash, "success", "")
	}
	m.clearRetry(serverID)
	res.OK = true
	res.Message = agentResp.Message
	return res, nil
}

func (m *Manager) httpClient(ctx context.Context) *http.Client {
	skip := m.settings.Bool(ctx, "node.push_tls_skip_verify")
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: skip}, //nolint:gosec // 由设置项显式开启
		Proxy:           http.ProxyFromEnvironment,
	}
	return &http.Client{Transport: tr, Timeout: 0}
}

func (m *Manager) fail(ctx context.Context, serverID int64, srv *store.Server, action, operator string, inboundID int64, hash string, err error, duration int64) {
	name := ""
	if srv != nil {
		name = srv.Name
	}
	requestID, _ := secrets.RandomHex(16)
	_ = m.st.InsertPushLog(ctx, &store.PushLog{
		RequestID: requestID, ServerID: serverID, ServerName: name, InboundID: inboundID, Action: action,
		ConfigHash: hash, Result: "failed", DurationMS: duration, ErrorDetail: err.Error(),
		Operator: operator, CreatedAt: store.Now(),
	})
	m.recordFailure(ctx, serverID, err.Error())
	if inboundID > 0 {
		_ = m.st.SetInboundPushResult(ctx, inboundID, hash, "failed", err.Error())
	}
	m.logger.Warn("推送失败", "server_id", serverID, "error", err)
}

// recordFailure 更新重试状态：未超过上限置 pending，超过则 failed。
func (m *Manager) recordFailure(ctx context.Context, serverID int64, errMsg string) {
	m.mu.Lock()
	rs, ok := m.retries[serverID]
	if !ok {
		rs = &retryState{}
		m.retries[serverID] = rs
	}
	rs.attempts++
	backoff := m.settings.Backoff(ctx)
	idx := rs.attempts - 1
	if idx >= len(backoff) {
		idx = len(backoff) - 1
	}
	rs.nextAt = time.Now().Add(time.Duration(backoff[idx]) * time.Second)
	maxRetry := int(m.settings.Int(ctx, "node.push_max_retry"))
	attempts := rs.attempts
	m.mu.Unlock()

	state := "pending"
	if attempts > maxRetry {
		state = "failed"
	}
	_ = m.st.SetServerSyncState(ctx, serverID, state, errMsg)
}

func (m *Manager) clearRetry(serverID int64) {
	m.mu.Lock()
	delete(m.retries, serverID)
	delete(m.dirty, serverID)
	m.mu.Unlock()
}

// QueueStatus 返回当前待同步与重试信息。
func (m *Manager) QueueStatus(ctx context.Context) []QueueItem {
	m.mu.Lock()
	ids := make([]int64, 0, len(m.retries))
	states := map[int64]retryState{}
	for id, rs := range m.retries {
		ids = append(ids, id)
		states[id] = *rs
	}
	m.mu.Unlock()
	var out []QueueItem
	for _, id := range ids {
		srv, err := m.st.GetServer(ctx, id)
		if err != nil {
			continue
		}
		st := states[id]
		out = append(out, QueueItem{
			ServerID: id, ServerName: srv.Name, SyncState: srv.SyncState, Attempts: st.attempts,
			NextRetry: st.nextAt.Unix(), LastError: srv.LastError,
		})
	}
	return out
}

func (m *Manager) loop(ctx context.Context) {
	defer m.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			m.tick(ctx, now)
		}
	}
}

func (m *Manager) tick(ctx context.Context, now time.Time) {
	debounce := time.Duration(m.settings.Int(ctx, "node.push_debounce_sec")) * time.Second
	m.mu.Lock()
	var due []int64
	for id, at := range m.dirty {
		if now.Sub(at) >= debounce {
			due = append(due, id)
			delete(m.dirty, id)
		}
	}
	for id, rs := range m.retries {
		if rs.attempts > 0 && !rs.nextAt.IsZero() && !now.Before(rs.nextAt) {
			if !containsID(due, id) {
				due = append(due, id)
			}
			rs.nextAt = time.Time{}
		}
	}
	m.mu.Unlock()
	for _, id := range due {
		if _, err := m.PushNow(ctx, id, "push", "system", 0); err != nil {
			m.logger.Debug("自动推送失败，等待重试", "server_id", id, "error", err)
		}
	}
}

func containsID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
