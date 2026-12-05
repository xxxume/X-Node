package panel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"xnode/internal/panel/render"
	"xnode/internal/panel/store"
)

var validProtocols = map[string]bool{
	"vless": true, "vmess": true, "trojan": true, "hysteria2": true,
	"tuic": true, "anytls": true, "shadowsocks": true, "mixed": true,
}

var templateVariables = []string{
	".Server.ID", ".Server.Name", ".Server.PublicIP", ".Server.Region",
	".Inbound.ID", ".Inbound.Name", ".Inbound.Tag", ".Inbound.Protocol", ".Inbound.Listen", ".Inbound.ListenPort", ".Inbound.TLSMode",
	".Clients（.ID/.UserID/.Email/.UUID/.Password/.Flow）", ".Client",
	".Endpoint.ID", ".Endpoint.Host", ".Endpoint.Port", ".Endpoint.Remark",
	".Params.xxx（节点参数 JSON）", ".Stats.Listen", ".GeneratedAt", ".PanelVersion",
	"分享链接便捷变量：.Address .Port .Name .UUID .Password .PublicKey .ShortID .SNI",
}

func validateContent(content, shareLink string) error {
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("服务端配置模板不能为空")
	}
	if err := render.ValidateTemplate(content); err != nil {
		return err
	}
	if strings.TrimSpace(shareLink) != "" {
		if err := render.ValidateTemplate(shareLink); err != nil {
			return fmt.Errorf("分享链接模板错误: %w", err)
		}
	}
	return nil
}

func (a *App) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	items, err := a.Store.ListTemplates(r.Context(), store.TemplateFilter{
		Q: r.URL.Query().Get("q"), Protocol: r.URL.Query().Get("protocol"), Enabled: queryBool(r, "enabled"),
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	type row struct {
		*store.Template
		InboundCount int `json:"inbound_count"`
	}
	out := make([]row, 0, len(items))
	for _, t := range items {
		n, _ := a.Store.CountInboundsByTemplate(r.Context(), t.ID)
		out = append(out, row{Template: t, InboundCount: n})
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": out})
}

func (a *App) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string `json:"name"`
		Protocol      string `json:"protocol"`
		Content       string `json:"content"`
		ShareLink     string `json:"share_link"`
		ClientContent string `json:"client_content"`
		Description   string `json:"description"`
		Enabled       *bool  `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || !validProtocols[req.Protocol] {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "名称不能为空且协议必须合法")
		return
	}
	if err := validateContent(req.Content, req.ShareLink); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	t := &store.Template{
		Name: req.Name, Protocol: req.Protocol, Content: req.Content, ShareLink: req.ShareLink,
		ClientContent: req.ClientContent, Description: req.Description, Enabled: true,
	}
	if req.Enabled != nil {
		t.Enabled = *req.Enabled
	}
	if err := a.Store.CreateTemplate(r.Context(), t); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, t)
}

func (a *App) handleGetTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	t, err := a.Store.GetTemplate(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"template": t, "variables": templateVariables})
}

func (a *App) handleUpdateTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	t, err := a.Store.GetTemplate(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Name          *string `json:"name"`
		Protocol      *string `json:"protocol"`
		Content       *string `json:"content"`
		ShareLink     *string `json:"share_link"`
		ClientContent *string `json:"client_content"`
		Description   *string `json:"description"`
		Enabled       *bool   `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.Name != nil {
		t.Name = strings.TrimSpace(*req.Name)
	}
	if req.Protocol != nil {
		if !validProtocols[*req.Protocol] {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "协议不合法")
			return
		}
		t.Protocol = *req.Protocol
	}
	if req.Content != nil {
		t.Content = *req.Content
	}
	if req.ShareLink != nil {
		t.ShareLink = *req.ShareLink
	}
	if req.ClientContent != nil {
		t.ClientContent = *req.ClientContent
	}
	if req.Description != nil {
		t.Description = *req.Description
	}
	if req.Enabled != nil {
		t.Enabled = *req.Enabled
	}
	if err := validateContent(t.Content, t.ShareLink); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.Store.UpdateTemplate(r.Context(), t); err != nil {
		writeStoreError(w, r, err)
		return
	}
	refs, _ := a.Store.CountInboundsByTemplate(r.Context(), id)
	writeJSON(w, r, http.StatusOK, map[string]any{"template": t, "inbound_count": refs,
		"notice": "模板修改不会自动推送，下次推送节点配置时生效"})
}

func (a *App) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	t, err := a.Store.GetTemplate(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if t.IsBuiltin {
		writeError(w, r, errCodeForbidden, http.StatusForbidden, "内置模板不可删除，可复制后修改")
		return
	}
	if err := a.Store.DeleteTemplate(r.Context(), id); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}

func (a *App) handleCloneTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	src, err := a.Store.GetTemplate(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = src.Name + "-copy"
	}
	clone := &store.Template{
		Name: req.Name, Protocol: src.Protocol, Content: src.Content, ShareLink: src.ShareLink,
		ClientContent: src.ClientContent, Description: src.Description, Enabled: true,
	}
	if err := a.Store.CreateTemplate(r.Context(), clone); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, clone)
}

func (a *App) handlePreviewTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	tpl, err := a.Store.GetTemplate(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		ServerID          int64  `json:"server_id"`
		InboundID         int64  `json:"inbound_id"`
		Port              int    `json:"port"`
		SampleClientCount int    `json:"sample_client_count"`
		Params            string `json:"params"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	srv, err := a.Store.GetServer(ctx, req.ServerID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	inbound := &store.Inbound{
		ServerID: srv.ID, TemplateID: tpl.ID, Name: "preview", Tag: "preview",
		Protocol: tpl.Protocol, Listen: "::", ListenPort: 443, TLSMode: "tls", Params: "{}", Enabled: true,
	}
	if req.Port > 0 {
		inbound.ListenPort = req.Port
	}
	if req.Params != "" {
		inbound.Params = req.Params
	}
	if req.InboundID > 0 {
		if in, err := a.Store.GetInbound(ctx, req.InboundID); err == nil {
			inbound = in
		}
	}
	n := req.SampleClientCount
	if n <= 0 {
		n = 2
	}
	var clients []*store.Client
	for i := 0; i < n; i++ {
		c := &store.Client{UserID: int64(i + 1), EmailTag: fmt.Sprintf("sample%d", i+1), UUID: randomUUID(), Password: randomPassword(12)}
		if tpl.Protocol == "tuic" {
			c.Password = randomPassword(12)
		}
		clients = append(clients, c)
	}
	rendered, err := render.RenderServer(srv, []render.InboundInput{{Inbound: inbound, Template: tpl, Clients: clients}}, a.Settings.String(ctx, "node.stats_listen"))
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	var pretty bytes.Buffer
	_ = json.Indent(&pretty, rendered.JSON, "", "  ")
	writeJSON(w, r, http.StatusOK, map[string]any{"config": pretty.String(), "hash": rendered.Hash, "warnings": rendered.Warnings})
}
