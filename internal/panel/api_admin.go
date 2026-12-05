package panel

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"xnode/internal/panel/backup"
	"xnode/internal/panel/cronx"
	"xnode/internal/panel/secrets"
	"xnode/internal/panel/settings"
	"xnode/internal/panel/store"
)

func (a *App) handleDashboardSummary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, _ := a.Store.CountUsers(ctx)
	activePlans, _ := a.Store.CountActivePlans(ctx)
	expiring, _ := a.Store.CountExpiringPlans(ctx, store.Now(), store.Now()+7*86400)
	templates, _ := a.Store.CountTemplates(ctx)
	inbounds, _ := a.Store.CountInbounds(ctx)
	clients, _ := a.Store.CountClients(ctx)
	serverCounts, _ := a.Store.ServerCounts(ctx)
	failures, _ := a.Store.CountPushFailuresSince(ctx, store.Now()-86400)
	today := time.Now().In(a.Settings.Location(ctx)).Format("2006-01-02")
	traffic, _ := a.Store.TrafficDailyTotal(ctx, today)
	writeJSON(w, r, http.StatusOK, map[string]any{
		"users": users, "active_plans": activePlans, "expiring_7d": expiring,
		"templates": templates, "inbounds": inbounds, "clients": clients,
		"servers_total":     serverCounts["status:online"] + serverCounts["status:offline"] + serverCounts["status:unknown"],
		"servers_online":    serverCounts["status:online"],
		"servers_offline":   serverCounts["status:offline"],
		"pending_sync":      serverCounts["sync:pending"],
		"failed_sync":       serverCounts["sync:failed"],
		"push_failures_24h": failures,
		"today_traffic":     traffic,
	})
}

func (a *App) handleDashboardTraffic(w http.ResponseWriter, r *http.Request) {
	days := queryInt(r, "days", 7)
	if days < 1 || days > 90 {
		days = 7
	}
	now := time.Now()
	points, err := a.Store.TrafficDaily(r.Context(), 0,
		now.AddDate(0, 0, -days+1).Format("2006-01-02"), now.Format("2006-01-02"))
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": points})
}

func (a *App) handleDashboardExpiring(w http.ResponseWriter, r *http.Request) {
	days := queryInt(r, "days", 7)
	items, err := a.Store.ListExpiringPlans(r.Context(), store.Now(), store.Now()+int64(days)*86400)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleDashboardSync(w http.ResponseWriter, r *http.Request) {
	servers, err := a.Store.ListServersBySyncState(r.Context(), "pending", "failed")
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"servers": servers, "queue": a.Push.QueueStatus(r.Context())})
}

func (a *App) handleListPushLogs(w http.ResponseWriter, r *http.Request) {
	page, size := queryInt(r, "page", 1), queryInt(r, "page_size", 20)
	items, total, err := a.Store.ListPushLogs(r.Context(), store.PushLogFilter{
		ServerID: queryInt64(r, "server_id", 0), InboundID: queryInt64(r, "inbound_id", 0),
		Result: r.URL.Query().Get("result"), From: queryInt64(r, "from", 0), To: queryInt64(r, "to", 0),
		Page: page, PageSize: size,
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, pageData(items, total, page, size))
}

func (a *App) handleGetPushLog(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	log, err := a.Store.GetPushLog(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, log)
}

func (a *App) handleRetryPushLog(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	log, err := a.Store.GetPushLog(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if log.ServerID <= 0 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "日志未关联机器")
		return
	}
	operator := fmt.Sprintf("admin:%d", a.currentUser(r).ID)
	res, err := a.Push.PushNow(r.Context(), log.ServerID, "sync_server", operator, log.InboundID)
	if err != nil {
		writeError(w, r, errCodeAgent, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, res)
}

func (a *App) handleSyncQueue(w http.ResponseWriter, r *http.Request) {
	servers, err := a.Store.ListServersBySyncState(r.Context(), "pending", "failed")
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"servers": servers, "queue": a.Push.QueueStatus(r.Context())})
}

// ---- WebDAV ----

func (a *App) handleGetWebDAV(w http.ResponseWriter, r *http.Request) {
	cfg, err := a.Store.GetWebDAV(r.Context())
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"url": cfg.URL, "username": cfg.Username, "remote_dir": cfg.RemoteDir,
		"enabled": cfg.Enabled, "retention_count": cfg.RetentionCount, "schedule": cfg.Schedule,
		"timeout_sec": cfg.TimeoutSec, "has_password": cfg.PasswordEnc != "",
		"last_backup_at": cfg.LastBackupAt, "last_result": cfg.LastResult, "last_error": cfg.LastError,
	})
}

func (a *App) handleSaveWebDAV(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, err := a.Store.GetWebDAV(ctx)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		URL            *string `json:"url"`
		Username       *string `json:"username"`
		Password       *string `json:"password"`
		RemoteDir      *string `json:"remote_dir"`
		Enabled        *bool   `json:"enabled"`
		RetentionCount *int    `json:"retention_count"`
		Schedule       *string `json:"schedule"`
		TimeoutSec     *int    `json:"timeout_sec"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.URL != nil {
		cfg.URL = strings.TrimSpace(*req.URL)
	}
	if req.Username != nil {
		cfg.Username = *req.Username
	}
	if req.RemoteDir != nil {
		cfg.RemoteDir = strings.Trim(strings.TrimSpace(*req.RemoteDir), "/")
	}
	if req.Password != nil && *req.Password != "" {
		enc, err := a.Box.EncryptString(*req.Password)
		if err != nil {
			writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
			return
		}
		cfg.PasswordEnc = enc
	}
	if req.Enabled != nil {
		cfg.Enabled = *req.Enabled
	}
	if req.RetentionCount != nil {
		cfg.RetentionCount = *req.RetentionCount
	}
	if req.Schedule != nil {
		cfg.Schedule = strings.TrimSpace(*req.Schedule)
	}
	if req.TimeoutSec != nil {
		cfg.TimeoutSec = *req.TimeoutSec
	}
	if cfg.Enabled {
		if cfg.URL == "" {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "启用 WebDAV 时必须填写地址")
			return
		}
		password := ""
		if cfg.PasswordEnc != "" {
			password, _ = a.Box.DecryptString(cfg.PasswordEnc)
		}
		if _, err := backup.NewWebDAV(cfg.URL, cfg.Username, password, cfg.RemoteDir,
			a.Settings.Bool(ctx, "backup.webdav_allow_private"), time.Duration(cfg.TimeoutSec)*time.Second); err != nil {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
			return
		}
	}
	if cfg.Schedule != "" {
		if err := cronx.Validate(cfg.Schedule); err != nil {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "备份 cron 不合法: "+err.Error())
			return
		}
	}
	if cfg.RetentionCount < 1 || cfg.RetentionCount > 90 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "远端保留份数需在 1-90 之间")
		return
	}
	if err := a.Store.SaveWebDAV(ctx, cfg); err != nil {
		writeStoreError(w, r, err)
		return
	}
	a.handleGetWebDAV(w, r)
}

func (a *App) handleTestWebDAV(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		URL       string `json:"url"`
		Username  string `json:"username"`
		Password  string `json:"password"`
		RemoteDir string `json:"remote_dir"`
	}
	_ = decodeJSON(w, r, &req)
	if req.URL == "" {
		cfg, err := a.Store.GetWebDAV(ctx)
		if err != nil {
			writeStoreError(w, r, err)
			return
		}
		req.URL, req.Username, req.RemoteDir = cfg.URL, cfg.Username, cfg.RemoteDir
	}
	if req.URL == "" {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "请填写 WebDAV 地址")
		return
	}
	latency, err := a.Backup.TestWebDAV(ctx, req.URL, req.Username, req.Password, req.RemoteDir)
	if err != nil {
		writeError(w, r, errCodeAgent, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "latency_ms": latency.Milliseconds()})
}

// ---- 备份 ----

func (a *App) handleListBackups(w http.ResponseWriter, r *http.Request) {
	page, size := queryInt(r, "page", 1), queryInt(r, "page_size", 20)
	items, total, err := a.Store.ListBackupRecords(r.Context(), store.BackupFilter{
		Status: r.URL.Query().Get("status"), Page: page, PageSize: size,
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	type row struct {
		*store.BackupRecord
		LocalExists bool `json:"local_exists"`
	}
	out := make([]row, 0, len(items))
	for _, b := range items {
		exists := false
		if b.LocalPath != "" {
			if _, err := os.Stat(b.LocalPath); err == nil {
				exists = true
			}
		}
		out = append(out, row{BackupRecord: b, LocalExists: exists})
	}
	writeJSON(w, r, http.StatusOK, pageData(out, total, page, size))
}

func (a *App) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note string `json:"note"`
	}
	_ = decodeJSON(w, r, &req)
	rec, err := a.Backup.Start("manual", req.Note)
	if err != nil {
		writeError(w, r, errCodeConflict, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, rec)
}

func (a *App) handleGetBackup(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	rec, err := a.Store.GetBackupRecord(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, rec)
}

func (a *App) handleDeleteBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	rec, err := a.Store.GetBackupRecord(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if rec.LocalPath != "" {
		_ = os.Remove(rec.LocalPath)
	}
	if r.URL.Query().Get("delete_remote") == "1" {
		if err := a.Backup.DeleteRemote(ctx, rec.Filename); err != nil {
			a.Logger.Warn("删除远端备份失败", "file", rec.Filename, "error", err)
		}
	}
	if err := a.Store.DeleteBackupRecord(ctx, id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}

func (a *App) handleListRemoteBackups(w http.ResponseWriter, r *http.Request) {
	items, err := a.Backup.ListRemote(r.Context())
	if err != nil {
		writeError(w, r, errCodeAgent, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleDeleteRemoteBackup(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if name == "" {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "缺少 name")
		return
	}
	if err := a.Backup.DeleteRemote(r.Context(), name); err != nil {
		writeError(w, r, errCodeAgent, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}

func (a *App) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	rec, err := a.Store.GetBackupRecord(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Confirm  bool   `json:"confirm"`
		Filename string `json:"filename"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if !req.Confirm || req.Filename != rec.Filename {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "请二次确认：confirm=true 且 filename 与备份文件名一致")
		return
	}
	if err := a.Backup.Restore(ctx, id); err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "restarting": true,
		"notice": "恢复完成，进程即将退出，请确保 Docker restart 或 systemd Restart=always 已启用"})
	go func() {
		time.Sleep(800 * time.Millisecond)
		a.Logger.Info("恢复后退出进程，等待守护进程重启")
		os.Exit(0)
	}()
}

// ---- 订阅日志 / 设置 / 邀请码 ----

func (a *App) handleListSubscriptionLogs(w http.ResponseWriter, r *http.Request) {
	page, size := queryInt(r, "page", 1), queryInt(r, "page_size", 20)
	items, total, err := a.Store.ListSubscriptionLogs(r.Context(), store.SubscriptionLogFilter{
		UserID: queryInt64(r, "user_id", 0), Result: r.URL.Query().Get("result"),
		From: queryInt64(r, "from", 0), To: queryInt64(r, "to", 0), Page: page, PageSize: size,
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, pageData(items, total, page, size))
}

func (a *App) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	items, err := a.Settings.All(r.Context(), true)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	groups := []map[string]any{}
	for _, g := range []string{settings.GroupSite, settings.GroupAuth, settings.GroupUserPlan,
		settings.GroupNodePush, settings.GroupBackup, settings.GroupSub, settings.GroupLogs} {
		var list []settings.Item
		for _, it := range items {
			if it.Group == g {
				list = append(list, it)
			}
		}
		groups = append(groups, map[string]any{"key": g, "label": settings.GroupLabels[g], "items": list})
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"groups": groups, "items": items})
}

func (a *App) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Values map[string]string `json:"values"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Values) == 0 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "values 不能为空")
		return
	}
	if err := a.Settings.Update(r.Context(), req.Values); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	a.handleGetSettings(w, r)
}

func (a *App) handleListInviteCodes(w http.ResponseWriter, r *http.Request) {
	items, err := a.Store.ListInviteCodes(r.Context())
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleCreateInviteCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code      string `json:"code"`
		MaxUses   int    `json:"max_uses"`
		ExpiresAt int64  `json:"expires_at"`
		Remark    string `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.Code == "" {
		req.Code, _ = secrets.RandomToken(12)
	}
	if req.MaxUses == 0 {
		req.MaxUses = 1
	}
	c := &store.InviteCode{Code: req.Code, MaxUses: req.MaxUses, ExpiresAt: req.ExpiresAt, Remark: req.Remark, Enabled: true}
	if err := a.Store.CreateInviteCode(r.Context(), c); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, c)
}

func (a *App) handleDeleteInviteCode(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	if err := a.Store.DeleteInviteCode(r.Context(), id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}
