package panel

import (
	"net/http"
	"strings"

	"xnode/internal/panel/store"
)

func (a *App) handleListCategories(w http.ResponseWriter, r *http.Request) {
	items, err := a.Store.ListNodeCategories(r.Context(), r.URL.Query().Get("include_disabled") == "1")
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleCreateCategory(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name      string `json:"name"`
		SortOrder int    `json:"sort_order"`
		Remark    string `json:"remark"`
		Enabled   *bool  `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "分类名称不能为空")
		return
	}
	c := &store.NodeCategory{Name: req.Name, SortOrder: req.SortOrder, Remark: req.Remark, Enabled: true}
	if req.Enabled != nil {
		c.Enabled = *req.Enabled
	}
	if err := a.Store.CreateNodeCategory(r.Context(), c); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, c)
}

func (a *App) handleUpdateCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	c, err := a.Store.GetNodeCategory(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Name      *string `json:"name"`
		SortOrder *int    `json:"sort_order"`
		Remark    *string `json:"remark"`
		Enabled   *bool   `json:"enabled"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.Name != nil {
		c.Name = strings.TrimSpace(*req.Name)
	}
	if req.SortOrder != nil {
		c.SortOrder = *req.SortOrder
	}
	if req.Remark != nil {
		c.Remark = *req.Remark
	}
	if req.Enabled != nil {
		c.Enabled = *req.Enabled
	}
	if c.Name == "" {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "分类名称不能为空")
		return
	}
	if err := a.Store.UpdateNodeCategory(r.Context(), c); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, c)
}

func (a *App) handleDeleteCategory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	if err := a.Store.DeleteNodeCategory(r.Context(), id); err != nil {
		if err == store.ErrInUse {
			writeError(w, r, errCodeForbidden, http.StatusForbidden, "默认分类不可删除")
			return
		}
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true, "fallback": "共享"})
}

// ---- 套餐 ----

func (a *App) handleListPlans(w http.ResponseWriter, r *http.Request) {
	items, err := a.Store.ListPlans(r.Context(), r.URL.Query().Get("include_disabled") == "1")
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	type row struct {
		*store.Plan
		ActiveUsers int `json:"active_users"`
	}
	out := make([]row, 0, len(items))
	for _, p := range items {
		n, _ := a.Store.CountPlanAssignments(r.Context(), p.ID)
		out = append(out, row{Plan: p, ActiveUsers: n})
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": out})
}

func (a *App) handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name              string `json:"name"`
		Description       string `json:"description"`
		TrafficLimitBytes int64  `json:"traffic_limit_bytes"`
		DurationDays      int    `json:"duration_days"`
		DeviceLimit       int    `json:"device_limit"`
		RateLimitMbps     int    `json:"rate_limit_mbps"`
		PriceCents        int64  `json:"price_cents"`
		Enabled           *bool  `json:"enabled"`
		SortOrder         int    `json:"sort_order"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || req.DurationDays <= 0 || req.TrafficLimitBytes < 0 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "名称、时长、流量额度不合法")
		return
	}
	p := &store.Plan{
		Name: req.Name, Description: req.Description, TrafficLimitBytes: req.TrafficLimitBytes,
		DurationDays: req.DurationDays, DeviceLimit: req.DeviceLimit, RateLimitMbps: req.RateLimitMbps,
		PriceCents: req.PriceCents, Enabled: true, SortOrder: req.SortOrder,
	}
	if req.Enabled != nil {
		p.Enabled = *req.Enabled
	}
	if err := a.Store.CreatePlan(r.Context(), p); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, p)
}

func (a *App) handleGetPlan(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	p, err := a.Store.GetPlan(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, p)
}

func (a *App) handleUpdatePlan(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	p, err := a.Store.GetPlan(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Name              *string `json:"name"`
		Description       *string `json:"description"`
		TrafficLimitBytes *int64  `json:"traffic_limit_bytes"`
		DurationDays      *int    `json:"duration_days"`
		DeviceLimit       *int    `json:"device_limit"`
		RateLimitMbps     *int    `json:"rate_limit_mbps"`
		PriceCents        *int64  `json:"price_cents"`
		Enabled           *bool   `json:"enabled"`
		SortOrder         *int    `json:"sort_order"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.Name != nil {
		p.Name = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		p.Description = *req.Description
	}
	if req.TrafficLimitBytes != nil {
		p.TrafficLimitBytes = *req.TrafficLimitBytes
	}
	if req.DurationDays != nil {
		p.DurationDays = *req.DurationDays
	}
	if req.DeviceLimit != nil {
		p.DeviceLimit = *req.DeviceLimit
	}
	if req.RateLimitMbps != nil {
		p.RateLimitMbps = *req.RateLimitMbps
	}
	if req.PriceCents != nil {
		p.PriceCents = *req.PriceCents
	}
	if req.Enabled != nil {
		p.Enabled = *req.Enabled
	}
	if req.SortOrder != nil {
		p.SortOrder = *req.SortOrder
	}
	if p.Name == "" || p.DurationDays <= 0 || p.TrafficLimitBytes < 0 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "名称、时长、流量额度不合法")
		return
	}
	if err := a.Store.UpdatePlan(r.Context(), p); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, p)
}

func (a *App) handleDeletePlan(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	if err := a.Store.DeletePlan(r.Context(), id); err != nil {
		if err == store.ErrInUse {
			writeError(w, r, errCodeConflict, http.StatusConflict, "套餐存在分配记录，建议停用而不是删除")
			return
		}
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}
