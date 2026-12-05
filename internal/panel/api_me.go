package panel

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"xnode/internal/panel/render"
	"xnode/internal/panel/store"
)

func (a *App) handleMeProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := a.currentUser(r)
	cats, _ := a.Store.GetUserCategories(ctx, u.ID)
	writeJSON(w, r, http.StatusOK, map[string]any{
		"user": u, "categories": cats, "has_subscription": u.SubTokenHash != "",
	})
}

func (a *App) handleMePlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := a.currentUser(r)
	p, err := a.Store.GetActiveUserPlan(ctx, u.ID)
	if err != nil {
		history, _ := a.Store.ListUserPlans(ctx, u.ID, false)
		writeJSON(w, r, http.StatusOK, map[string]any{"plan": nil, "history": history})
		return
	}
	now := store.Now()
	remaining := int64(-1)
	if p.TrafficLimitBytes > 0 {
		remaining = p.TrafficLimitBytes - p.TrafficUsedBytes
		if remaining < 0 {
			remaining = 0
		}
	}
	percent := 0.0
	if p.TrafficLimitBytes > 0 {
		percent = float64(p.TrafficUsedBytes) / float64(p.TrafficLimitBytes) * 100
	}
	days := int((p.ExpiresAt - now) / 86400)
	view := map[string]any{
		"plan": p, "remaining_bytes": remaining, "used_percent": percent,
		"remaining_days": days, "expired": p.ExpiresAt <= now,
		"over_quota":        p.TrafficLimitBytes > 0 && p.TrafficUsedBytes >= p.TrafficLimitBytes,
		"over_quota_policy": a.Settings.String(ctx, "plan.over_quota_policy"),
	}
	writeJSON(w, r, http.StatusOK, view)
}

func (a *App) handleMeTraffic(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	days := queryInt(r, "days", 30)
	if days < 1 || days > 365 {
		days = 30
	}
	now := time.Now()
	points, err := a.Store.TrafficDaily(r.Context(), u.ID, now.AddDate(0, 0, -days+1).Format("2006-01-02"), now.Format("2006-01-02"))
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": points})
}

type meNode struct {
	ClientID     int64             `json:"client_id"`
	Name         string            `json:"name"`
	Protocol     string            `json:"protocol"`
	Tag          string            `json:"tag"`
	ServerID     int64             `json:"server_id"`
	ServerName   string            `json:"server_name"`
	ServerRegion string            `json:"server_region"`
	Port         int               `json:"port"`
	TLSMode      string            `json:"tls_mode"`
	Endpoints    []*store.Endpoint `json:"endpoints"`
	ShareLinks   []string          `json:"share_links"`
	PrimaryLink  string            `json:"primary_link"`
}

func (a *App) buildMeNode(ctx context.Context, c *store.Client) (*meNode, error) {
	in, err := a.Store.GetInbound(ctx, c.InboundID)
	if err != nil {
		return nil, err
	}
	srv, err := a.Store.GetServer(ctx, in.ServerID)
	if err != nil {
		return nil, err
	}
	tpl, err := a.Store.GetTemplate(ctx, in.TemplateID)
	if err != nil {
		return nil, err
	}
	endpoints, err := a.Store.ListEnabledEndpointsByInbound(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	node := &meNode{
		ClientID: c.ID, Name: in.Name, Protocol: in.Protocol, Tag: in.Tag,
		ServerID: srv.ID, ServerName: srv.Name, ServerRegion: srv.Region, Port: in.ListenPort,
		TLSMode: in.TLSMode, Endpoints: endpoints,
	}
	for _, ep := range endpoints {
		link, err := render.RenderShareLink(tpl, render.BuildShareContext(srv, in, ep, c))
		if err != nil {
			continue
		}
		node.ShareLinks = append(node.ShareLinks, link)
		if ep.IsPrimary {
			node.PrimaryLink = link
		}
	}
	if node.PrimaryLink == "" && len(node.ShareLinks) > 0 {
		node.PrimaryLink = node.ShareLinks[0]
	}
	return node, nil
}

func (a *App) handleMeNodes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := a.currentUser(r)
	clients, err := a.Store.ListVisibleClients(ctx, u.ID, false)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	nodes := make([]*meNode, 0, len(clients))
	for _, c := range clients {
		if n, err := a.buildMeNode(ctx, c); err == nil {
			nodes = append(nodes, n)
		} else {
			a.Logger.Warn("构建用户节点失败", "client_id", c.ID, "error", err)
		}
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": nodes})
}

func (a *App) handleMeNodeConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := a.currentUser(r)
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	c, err := a.Store.GetClientForUser(ctx, id, u.ID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	in, err := a.Store.GetInbound(ctx, c.InboundID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	srv, err := a.Store.GetServer(ctx, in.ServerID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	tpl, _ := a.Store.GetTemplate(ctx, in.TemplateID)
	endpoints, err := a.Store.ListEnabledEndpointsByInbound(ctx, in.ID)
	if err != nil || len(endpoints) == 0 {
		writeError(w, r, errCodeNotFound, http.StatusNotFound, "该节点暂无可用入口")
		return
	}
	ep := endpoints[0]
	if wanted := queryInt64(r, "endpoint_id", 0); wanted > 0 {
		for _, e := range endpoints {
			if e.ID == wanted {
				ep = e
				break
			}
		}
	}
	ctxData := render.BuildShareContext(srv, in, ep, c)
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "uri"
	}
	if format == "uri" {
		link, err := render.RenderShareLink(tpl, ctxData)
		if err != nil {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"format": "uri", "content": link})
		return
	}
	// singbox 出站配置
	if tpl != nil && tpl.ClientContent != "" {
		out, err := render.Execute(tpl.Name+".client", tpl.ClientContent, ctxData)
		if err != nil {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"format": "singbox", "content": json.RawMessage(out)})
		return
	}
	outbound, err := render.BuildClientOutbound(srv, in, c)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"format": "singbox", "content": outbound})
}

func (a *App) handleMeSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := a.currentUser(r)
	token, err := a.ensureUserSubToken(ctx, u)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{
		"url": a.subBase(r) + "/sub/" + token, "token_tail": maskTail(token),
		"enabled": a.Settings.Bool(ctx, "sub.enabled"),
	}
	plan, err := a.Store.GetActiveUserPlan(ctx, u.ID)
	if err == nil {
		out["plan_status"] = plan.Status
		out["expires_at"] = plan.ExpiresAt
	}
	writeJSON(w, r, http.StatusOK, out)
}

func (a *App) handleMeSubscriptionLogs(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	page, size := queryInt(r, "page", 1), queryInt(r, "page_size", 20)
	items, total, err := a.Store.ListSubscriptionLogs(r.Context(), store.SubscriptionLogFilter{
		UserID: u.ID, Page: page, PageSize: size, Result: r.URL.Query().Get("result"),
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, pageData(items, total, page, size))
}
