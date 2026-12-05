package panel

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"xnode/internal/panel/store"
	"xnode/internal/sign"
)

type agentEnvelope struct {
	ServerID int64 `json:"server_id"`
}

// readAgentBody 读取请求体并验签，返回机器与解密后的密钥。
func (a *App) readAgentBody(w http.ResponseWriter, r *http.Request) (*store.Server, []byte, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "读取请求体失败")
		return nil, nil, false
	}
	var env agentEnvelope
	if err := json.Unmarshal(body, &env); err != nil || env.ServerID <= 0 {
		writeError(w, r, errCodeAgent, http.StatusUnauthorized, "请求体缺少 server_id")
		return nil, nil, false
	}
	srv, err := a.Store.GetServer(r.Context(), env.ServerID)
	if err != nil {
		writeError(w, r, errCodeAgent, http.StatusUnauthorized, "机器不存在或未注册")
		return nil, nil, false
	}
	secret, err := a.Box.DecryptString(srv.AgentSecretEnc)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, "服务端密钥解密失败")
		return nil, nil, false
	}
	window := time.Duration(a.Settings.Int(r.Context(), "node.agent_signature_window_sec")) * time.Second
	if err := sign.Verify(r, body, [][]byte{[]byte(secret)}, a.Nonce, window, time.Now()); err != nil {
		a.Logger.Warn("Agent 请求验签失败", "server_id", env.ServerID, "error", err, "path", r.URL.Path)
		writeError(w, r, errCodeAgent, http.StatusUnauthorized, "签名校验失败: "+err.Error())
		return nil, nil, false
	}
	return srv, body, true
}

func (a *App) handleAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	srv, body, ok := a.readAgentBody(w, r)
	if !ok {
		return
	}
	var req struct {
		AgentVersion   string `json:"agent_version"`
		SingboxVersion string `json:"singbox_version"`
		AppliedHash    string `json:"applied_hash"`
		ConfigOK       bool   `json:"config_ok"`
		UptimeSec      int64  `json:"uptime_sec"`
	}
	_ = json.Unmarshal(body, &req)
	matches := srv.DesiredHash == "" || srv.DesiredHash == req.AppliedHash
	if err := a.Store.UpdateServerHeartbeat(r.Context(), srv.ID, req.AppliedHash, req.AgentVersion, req.SingboxVersion, matches); err != nil {
		writeStoreError(w, r, err)
		return
	}
	if !matches {
		a.Push.MarkDirty(srv.ID)
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"ok": true, "server_time": store.Now(), "desired_hash": srv.DesiredHash,
		"need_sync": !matches, "config_ok": req.ConfigOK,
	})
}

func (a *App) handleAgentTraffic(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	srv, body, ok := a.readAgentBody(w, r)
	if !ok {
		return
	}
	var req struct {
		Counters    []store.TrafficCounter `json:"counters"`
		CollectedAt int64                  `json:"collected_at"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "流量上报格式不正确")
		return
	}
	grace := a.Settings.Int(ctx, "plan.traffic_grace_bytes")
	block := a.Settings.String(ctx, "plan.over_quota_policy") != "warn"
	res, err := a.Store.ApplyTraffic(ctx, srv.ID, req.Counters, store.Now(), grace, block)
	if err != nil {
		a.Logger.Error("流量扣减失败", "server_id", srv.ID, "error", err)
		writeStoreError(w, r, err)
		return
	}
	if len(res.AffectedServers) > 0 {
		a.Push.MarkDirtyMany(res.AffectedServers)
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"ok": true, "accepted": res.Accepted, "unknown": res.Unknown,
		"quota_hits": res.QuotaHits, "total_delta": res.TotalDelta,
	})
}

func (a *App) handleAgentEvent(w http.ResponseWriter, r *http.Request) {
	srv, body, ok := a.readAgentBody(w, r)
	if !ok {
		return
	}
	var req struct {
		Level   string `json:"level"`
		Event   string `json:"event"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &req)
	a.Logger.Info("Agent 事件", "server_id", srv.ID, "server", srv.Name, "level", req.Level, "event", req.Event, "message", req.Message)
	if req.Level == "error" && req.Message != "" {
		_ = a.Store.SetServerSyncState(r.Context(), srv.ID, "failed", fmt.Sprintf("%s: %s", req.Event, req.Message))
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true})
}
