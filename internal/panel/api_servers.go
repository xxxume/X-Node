package panel

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"xnode/internal/panel/secrets"
	"xnode/internal/panel/store"
	"xnode/internal/sign"
)

func (a *App) handleListServers(w http.ResponseWriter, r *http.Request) {
	page, size := queryInt(r, "page", 1), queryInt(r, "page_size", 20)
	items, total, err := a.Store.ListServers(r.Context(), store.ServerFilter{
		Q: r.URL.Query().Get("q"), Status: r.URL.Query().Get("status"),
		SyncState: r.URL.Query().Get("sync_state"), Page: page, PageSize: size,
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	type row struct {
		*store.Server
		InboundCount int `json:"inbound_count"`
	}
	out := make([]row, 0, len(items))
	for _, s := range items {
		n, _ := a.Store.CountInboundsByServer(r.Context(), s.ID)
		out = append(out, row{Server: s, InboundCount: n})
	}
	writeJSON(w, r, http.StatusOK, pageData(out, total, page, size))
}

func validateServerAddress(addr string) error {
	u, err := url.Parse(strings.TrimSpace(addr))
	if err != nil || u.Host == "" {
		return fmt.Errorf("Agent 地址不合法，需要包含 http(s):// 与端口")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("Agent 地址仅支持 http/https")
	}
	return nil
}

func (a *App) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Address  string `json:"address"`
		PublicIP string `json:"public_ip"`
		Region   string `json:"region"`
		Remark   string `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Address = strings.TrimRight(strings.TrimSpace(req.Address), "/")
	if req.Name == "" {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "机器名称不能为空")
		return
	}
	if err := validateServerAddress(req.Address); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.PublicIP) == "" {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "对外地址不能为空")
		return
	}
	secretPlain, err := secrets.RandomToken(32)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	enc, err := a.Box.EncryptString(secretPlain)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	srv := &store.Server{
		Name: req.Name, Address: req.Address, PublicIP: strings.TrimSpace(req.PublicIP),
		Region: req.Region, Remark: req.Remark, AgentSecretEnc: enc, KeyVersion: 1,
	}
	if err := a.Store.CreateServer(r.Context(), srv); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"server": srv, "agent_secret": secretPlain,
		"notice": "密钥只显示一次，请写入节点 Agent 配置"})
}

func (a *App) handleGetServer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := a.Store.GetServer(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	inbounds, _ := a.Store.ListInboundsByServer(r.Context(), id, false)
	logs, _, _ := a.Store.ListPushLogs(r.Context(), store.PushLogFilter{ServerID: id, Page: 1, PageSize: 10})
	writeJSON(w, r, http.StatusOK, map[string]any{"server": srv, "inbounds": inbounds, "push_logs": logs})
}

func (a *App) handleUpdateServer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := a.Store.GetServer(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Name     *string `json:"name"`
		Address  *string `json:"address"`
		PublicIP *string `json:"public_ip"`
		Region   *string `json:"region"`
		Remark   *string `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.Name != nil {
		srv.Name = strings.TrimSpace(*req.Name)
	}
	if req.Address != nil {
		addr := strings.TrimRight(strings.TrimSpace(*req.Address), "/")
		if err := validateServerAddress(addr); err != nil {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
			return
		}
		srv.Address = addr
	}
	if req.PublicIP != nil {
		srv.PublicIP = strings.TrimSpace(*req.PublicIP)
	}
	if req.Region != nil {
		srv.Region = *req.Region
	}
	if req.Remark != nil {
		srv.Remark = *req.Remark
	}
	if err := a.Store.UpdateServer(r.Context(), srv); err != nil {
		writeStoreError(w, r, err)
		return
	}
	if req.Address != nil || req.PublicIP != nil {
		a.Push.MarkDirty(id)
	}
	writeJSON(w, r, http.StatusOK, srv)
}

func (a *App) handleDeleteServer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := a.Store.GetServer(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if r.URL.Query().Get("confirm") != srv.Name {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "请输入机器名称确认删除")
		return
	}
	inbounds, _ := a.Store.ListInboundsByServer(r.Context(), id, false)
	if err := a.Store.DeleteServer(r.Context(), id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted_inbounds": len(inbounds)})
}

func (a *App) agentClient(ctx context.Context) *http.Client {
	skip := a.Settings.Bool(ctx, "node.push_tls_skip_verify")
	return &http.Client{
		Timeout:   time.Duration(a.Settings.Int(ctx, "node.push_timeout_sec")) * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: skip}}, //nolint:gosec
	}
}

func (a *App) handleTestServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := a.Store.GetServer(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	secretPlain, err := a.Box.DecryptString(srv.AgentSecretEnc)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.Address+"/healthz", nil)
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	sign.SetHeaders(req, []byte(secretPlain), srv.KeyVersion, nil, time.Now())
	start := time.Now()
	resp, err := a.agentClient(ctx).Do(req)
	if err != nil {
		_ = a.Store.SetServerSyncState(ctx, id, srv.SyncState, "Agent 不可达: "+err.Error())
		writeError(w, r, errCodeAgent, http.StatusBadGateway, "Agent 不可达: "+err.Error())
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		writeError(w, r, errCodeAgent, http.StatusBadGateway, fmt.Sprintf("Agent 返回 HTTP %d: %s", resp.StatusCode, string(body)))
		return
	}
	var info map[string]any
	_ = json.Unmarshal(body, &info)
	_ = a.Store.UpdateServerHeartbeat(ctx, id, "", "", "", false)
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "latency_ms": time.Since(start).Milliseconds(), "agent": info})
}

func (a *App) handleSyncServer(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	operator := fmt.Sprintf("admin:%d", a.currentUser(r).ID)
	res, err := a.Push.PushNow(r.Context(), id, "sync_server", operator, 0)
	if err != nil {
		writeError(w, r, errCodeAgent, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, res)
}

func (a *App) handleRotateServerKey(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := a.Store.GetServer(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	plain, err := secrets.RandomToken(32)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	enc, err := a.Box.EncryptString(plain)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.Store.RotateServerKey(ctx, id, enc, srv.KeyVersion+1); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"agent_secret": plain, "key_version": srv.KeyVersion + 1,
		"notice": "请立即更新节点 Agent 密钥，旧密钥已失效"})
}

func (a *App) handleServerPushStatus(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	srv, err := a.Store.GetServer(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	log, _ := a.Store.LatestPushLog(r.Context(), id)
	writeJSON(w, r, http.StatusOK, map[string]any{"sync_state": srv.SyncState, "last_error": srv.LastError, "latest_push_log": log})
}
