package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"xnode/internal/panel/store"
)

var tagPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

func normalizeParams(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", fmt.Errorf("params 必须是 JSON 对象")
	}
	b, _ := json.Marshal(obj)
	return string(b), nil
}

func (a *App) handleListInbounds(w http.ResponseWriter, r *http.Request) {
	items, err := a.Store.ListInbounds(r.Context(), store.InboundFilter{
		Q: r.URL.Query().Get("q"), ServerID: queryInt64(r, "server_id", 0),
		CategoryID: queryInt64(r, "category_id", 0), Enabled: queryBool(r, "enabled"),
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleCreateInbound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		ServerID       int64           `json:"server_id"`
		TemplateID     int64           `json:"template_id"`
		NodeCategoryID int64           `json:"node_category_id"`
		Name           string          `json:"name"`
		Tag            string          `json:"tag"`
		Listen         string          `json:"listen"`
		ListenPort     int             `json:"listen_port"`
		TLSMode        string          `json:"tls_mode"`
		Params         json.RawMessage `json:"params"`
		Enabled        *bool           `json:"enabled"`
		Remark         string          `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Tag = strings.TrimSpace(req.Tag)
	req.Listen = strings.TrimSpace(req.Listen)
	if req.Listen == "" {
		req.Listen = "::"
	}
	if req.TLSMode == "" {
		req.TLSMode = "none"
	}
	if req.Name == "" || !tagPattern.MatchString(req.Tag) {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "节点名称不能为空，tag 需为 1-32 位小写字母/数字/短横线")
		return
	}
	if req.ListenPort < 1 || req.ListenPort > 65535 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "端口必须在 1-65535 之间")
		return
	}
	if req.TLSMode != "none" && req.TLSMode != "tls" && req.TLSMode != "reality" {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "tls_mode 不合法")
		return
	}
	srv, err := a.Store.GetServer(ctx, req.ServerID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	tpl, err := a.Store.GetTemplate(ctx, req.TemplateID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if !tpl.Enabled {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "模板已停用，不能新建节点")
		return
	}
	if req.NodeCategoryID == 0 {
		req.NodeCategoryID, _ = a.Store.DefaultNodeCategoryID(ctx)
	}
	if _, err := a.Store.GetNodeCategory(ctx, req.NodeCategoryID); err != nil {
		writeStoreError(w, r, err)
		return
	}
	params, err := normalizeParams(req.Params)
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.Store.InboundConflict(ctx, srv.ID, req.Tag, req.Listen, req.ListenPort, 0); err != nil {
		writeStoreError(w, r, err)
		return
	}
	in := &store.Inbound{
		ServerID: srv.ID, TemplateID: tpl.ID, NodeCategoryID: req.NodeCategoryID,
		Name: req.Name, Tag: req.Tag, Protocol: tpl.Protocol, Listen: req.Listen, ListenPort: req.ListenPort,
		TLSMode: req.TLSMode, Params: params, Enabled: true, Remark: req.Remark,
	}
	if req.Enabled != nil {
		in.Enabled = *req.Enabled
	}
	if err := a.Store.CreateInbound(ctx, in); err != nil {
		writeStoreError(w, r, err)
		return
	}
	a.Push.MarkDirty(srv.ID)
	writeJSON(w, r, http.StatusOK, in)
}

func (a *App) handleGetInbound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := a.Store.GetInbound(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	tpl, _ := a.Store.GetTemplate(ctx, in.TemplateID)
	endpoints, _ := a.Store.ListEndpoints(ctx, id)
	clients, _ := a.Store.ListClientsByInbound(ctx, id, false)
	logs, _, _ := a.Store.ListPushLogs(ctx, store.PushLogFilter{InboundID: id, Page: 1, PageSize: 10})
	writeJSON(w, r, http.StatusOK, map[string]any{
		"inbound": in, "template": tpl, "endpoints": endpoints, "clients": clients, "push_logs": logs,
	})
}

func (a *App) handleUpdateInbound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := a.Store.GetInbound(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		TemplateID     *int64          `json:"template_id"`
		NodeCategoryID *int64          `json:"node_category_id"`
		Name           *string         `json:"name"`
		Tag            *string         `json:"tag"`
		Listen         *string         `json:"listen"`
		ListenPort     *int            `json:"listen_port"`
		TLSMode        *string         `json:"tls_mode"`
		Params         json.RawMessage `json:"params"`
		Enabled        *bool           `json:"enabled"`
		Remark         *string         `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.TemplateID != nil {
		tpl, err := a.Store.GetTemplate(ctx, *req.TemplateID)
		if err != nil {
			writeStoreError(w, r, err)
			return
		}
		in.TemplateID = tpl.ID
		in.Protocol = tpl.Protocol
	}
	if req.NodeCategoryID != nil {
		if _, err := a.Store.GetNodeCategory(ctx, *req.NodeCategoryID); err != nil {
			writeStoreError(w, r, err)
			return
		}
		in.NodeCategoryID = *req.NodeCategoryID
	}
	if req.Name != nil {
		in.Name = strings.TrimSpace(*req.Name)
	}
	if req.Tag != nil {
		in.Tag = strings.TrimSpace(*req.Tag)
	}
	if req.Listen != nil {
		in.Listen = strings.TrimSpace(*req.Listen)
	}
	if req.ListenPort != nil {
		in.ListenPort = *req.ListenPort
	}
	if req.TLSMode != nil {
		in.TLSMode = *req.TLSMode
	}
	if len(req.Params) > 0 {
		params, err := normalizeParams(req.Params)
		if err != nil {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
			return
		}
		in.Params = params
	}
	if req.Enabled != nil {
		in.Enabled = *req.Enabled
	}
	if req.Remark != nil {
		in.Remark = *req.Remark
	}
	if !tagPattern.MatchString(in.Tag) || in.ListenPort < 1 || in.ListenPort > 65535 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "tag 或端口不合法")
		return
	}
	if err := a.Store.InboundConflict(ctx, in.ServerID, in.Tag, in.Listen, in.ListenPort, in.ID); err != nil {
		writeStoreError(w, r, err)
		return
	}
	if err := a.Store.UpdateInbound(ctx, in); err != nil {
		writeStoreError(w, r, err)
		return
	}
	a.Push.MarkDirty(in.ServerID)
	writeJSON(w, r, http.StatusOK, in)
}

func (a *App) handleDeleteInbound(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := a.Store.GetInbound(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if err := a.Store.DeleteInbound(r.Context(), id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	a.Push.MarkDirty(in.ServerID)
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}

func (a *App) handleToggleInbound(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	in, err := a.Store.GetInbound(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if err := a.Store.SetInboundEnabled(r.Context(), id, req.Enabled); err != nil {
		writeStoreError(w, r, err)
		return
	}
	a.Push.MarkDirty(in.ServerID)
	writeJSON(w, r, http.StatusOK, map[string]any{"enabled": req.Enabled})
}

func (a *App) handleRenderInbound(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := a.Store.GetInbound(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	rendered, _, err := a.Push.Render(r.Context(), in.ServerID)
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	var pretty bytes.Buffer
	if r.URL.Query().Get("pretty") != "" {
		_ = json.Indent(&pretty, rendered.JSON, "", "  ")
	} else {
		pretty.Write(rendered.JSON)
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"config": pretty.String(), "hash": rendered.Hash, "warnings": rendered.Warnings, "inbound_ids": rendered.InboundIDs})
}

func (a *App) handlePushInbound(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := a.Store.GetInbound(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		DryRun bool `json:"dry_run"`
	}
	_ = decodeJSON(w, r, &req)
	if req.DryRun {
		rendered, _, err := a.Push.Render(ctx, in.ServerID)
		if err != nil {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"dry_run": true, "config_hash": rendered.Hash, "warnings": rendered.Warnings})
		return
	}
	operator := fmt.Sprintf("admin:%d", a.currentUser(r).ID)
	res, err := a.Push.PushNow(ctx, in.ServerID, "push", operator, id)
	if err != nil {
		writeError(w, r, errCodeAgent, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, res)
}

func (a *App) handleInboundConfig(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := a.Store.GetInbound(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	rendered, _, err := a.Push.Render(r.Context(), in.ServerID)
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-config.json"`, in.Tag))
	_, _ = w.Write(rendered.JSON)
}

// ---- 入口 ----

func (a *App) handleListEndpoints(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	items, err := a.Store.ListEndpoints(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleCreateEndpoint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	if _, err := a.Store.GetInbound(ctx, id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Host      string `json:"host"`
		Port      int    `json:"port"`
		Remark    string `json:"remark"`
		Enabled   *bool  `json:"enabled"`
		IsPrimary bool   `json:"is_primary"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	ep := &store.Endpoint{
		InboundID: id, Host: strings.TrimSpace(req.Host), Port: req.Port, Remark: strings.TrimSpace(req.Remark),
		Enabled: true, IsPrimary: req.IsPrimary,
	}
	if req.Enabled != nil {
		ep.Enabled = *req.Enabled
	}
	if err := a.Store.CreateEndpoint(ctx, ep); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, ep)
}

func (a *App) handleUpdateEndpoint(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	ep, err := a.Store.GetEndpoint(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Host      *string `json:"host"`
		Port      *int    `json:"port"`
		Remark    *string `json:"remark"`
		Enabled   *bool   `json:"enabled"`
		IsPrimary *bool   `json:"is_primary"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.Host != nil {
		ep.Host = strings.TrimSpace(*req.Host)
	}
	if req.Port != nil {
		ep.Port = *req.Port
	}
	if req.Remark != nil {
		ep.Remark = strings.TrimSpace(*req.Remark)
	}
	if req.Enabled != nil {
		ep.Enabled = *req.Enabled
	}
	if req.IsPrimary != nil {
		ep.IsPrimary = *req.IsPrimary
	}
	if err := a.Store.UpdateEndpoint(ctx, ep); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, ep)
}

func (a *App) handleDeleteEndpoint(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	if err := a.Store.DeleteEndpoint(r.Context(), id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}

// ---- 凭据 ----

func maskTail(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 4 {
		return "****"
	}
	return "****" + s[len(s)-4:]
}

func (a *App) handleListClients(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	items, err := a.Store.ListClientsByInbound(r.Context(), id, false)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	type row struct {
		*store.Client
		UUIDMasked     string `json:"uuid_masked"`
		PasswordMasked string `json:"password_masked"`
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	out := make([]row, 0, len(items))
	for _, c := range items {
		if q != "" && !strings.Contains(strings.ToLower(c.EmailTag), q) && !strings.Contains(strings.ToLower(c.Username), q) {
			continue
		}
		out = append(out, row{Client: c, UUIDMasked: maskTail(c.UUID), PasswordMasked: maskTail(c.Password)})
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": out})
}

func credentialsFor(in *store.Inbound, uuid, password string) (string, string, error) {
	if uuid == "" {
		uuid = randomUUID()
	}
	if password == "" {
		if in.Protocol == "shadowsocks" {
			password = randomSSPassword()
		} else {
			password = randomPassword(16)
		}
	}
	switch in.Protocol {
	case "vless", "vmess":
		return uuid, "", nil
	case "trojan", "hysteria2", "anytls", "shadowsocks":
		return "", password, nil
	case "tuic":
		return uuid, password, nil
	case "mixed":
		return uuid, password, nil
	}
	return uuid, password, nil
}

func (a *App) createClientFor(ctx context.Context, in *store.Inbound, userID int64, flow, uuid, password string) (*store.Client, error) {
	user, err := a.Store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if existing, err := a.Store.GetClientByInboundUser(ctx, in.ID, userID); err == nil {
		_ = existing
		return nil, fmt.Errorf("%w: 该用户在此节点下已有凭据", store.ErrConflict)
	}
	plan, planErr := a.Store.GetActiveUserPlan(ctx, userID)
	if planErr == nil {
		if def, err := a.Store.GetPlan(ctx, plan.PlanID); err == nil && def.DeviceLimit > 0 {
			count, _ := a.Store.CountClientsByPlan(ctx, plan.ID)
			if count >= def.DeviceLimit {
				return nil, fmt.Errorf("%w: 套餐设备数已达上限 %d", store.ErrConflict, def.DeviceLimit)
			}
		}
	}
	u, p, err := credentialsFor(in, uuid, password)
	if err != nil {
		return nil, err
	}
	c := &store.Client{
		InboundID: in.ID, UserID: userID, EmailTag: fmt.Sprintf("u%d_i%d", user.ID, in.ID),
		UUID: u, Password: p, Flow: flow, Enabled: true,
	}
	if planErr == nil {
		c.UserPlanID = plan.ID
	}
	if err := a.Store.CreateClient(ctx, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (a *App) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := a.Store.GetInbound(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		UserID   int64  `json:"user_id"`
		UUID     string `json:"uuid"`
		Password string `json:"password"`
		Flow     string `json:"flow"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.UserID <= 0 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "user_id 不能为空")
		return
	}
	c, err := a.createClientFor(ctx, in, req.UserID, req.Flow, req.UUID, req.Password)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if req.Enabled != nil && !*req.Enabled {
		_ = a.Store.SetClientEnabled(ctx, c.ID, false)
		c.Enabled = false
	}
	a.Push.MarkDirty(in.ServerID)
	writeJSON(w, r, http.StatusOK, c)
}

func (a *App) handleBatchCreateClients(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	in, err := a.Store.GetInbound(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		UserIDs []int64 `json:"user_ids"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	created := 0
	var skipped []map[string]any
	for _, uid := range req.UserIDs {
		_, err := a.createClientFor(ctx, in, uid, "", "", "")
		if err != nil {
			skipped = append(skipped, map[string]any{"user_id": uid, "reason": err.Error()})
			continue
		}
		created++
	}
	if created > 0 {
		a.Push.MarkDirty(in.ServerID)
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"created": created, "skipped": skipped})
}

func (a *App) handleUpdateClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	c, err := a.Store.GetClient(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Enabled *bool   `json:"enabled"`
		Flow    *string `json:"flow"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.Enabled != nil {
		c.Enabled = *req.Enabled
	}
	if req.Flow != nil {
		c.Flow = *req.Flow
	}
	if err := a.Store.UpdateClient(ctx, c); err != nil {
		writeStoreError(w, r, err)
		return
	}
	if in, err := a.Store.GetInbound(ctx, c.InboundID); err == nil {
		a.Push.MarkDirty(in.ServerID)
	}
	writeJSON(w, r, http.StatusOK, c)
}

func (a *App) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	c, err := a.Store.GetClient(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if err := a.Store.DeleteClient(ctx, id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	if in, err := a.Store.GetInbound(ctx, c.InboundID); err == nil {
		a.Push.MarkDirty(in.ServerID)
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}

func (a *App) handleResetClientCredential(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	c, err := a.Store.GetClient(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	in, err := a.Store.GetInbound(ctx, c.InboundID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	uuid, pwd, err := credentialsFor(in, "", "")
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.Store.SetClientCredential(ctx, id, uuid, pwd); err != nil {
		writeStoreError(w, r, err)
		return
	}
	c.UUID, c.Password = uuid, pwd
	a.Push.MarkDirty(in.ServerID)
	writeJSON(w, r, http.StatusOK, c)
}
