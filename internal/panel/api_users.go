package panel

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"xnode/internal/panel/auth"
	"xnode/internal/panel/period"
	"xnode/internal/panel/secrets"
	"xnode/internal/panel/store"
	"xnode/internal/panel/sub"
)

func (a *App) handleListUsers(w http.ResponseWriter, r *http.Request) {
	page, size := queryInt(r, "page", 1), queryInt(r, "page_size", 20)
	items, total, err := a.Store.ListUsers(r.Context(), store.UserFilter{
		Q: r.URL.Query().Get("q"), Role: r.URL.Query().Get("role"), Status: r.URL.Query().Get("status"),
		HasPlan: queryBool(r, "has_plan"), Page: page, PageSize: size,
	})
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	type row struct {
		*store.User
		Plan *store.UserPlan `json:"plan,omitempty"`
	}
	out := make([]row, 0, len(items))
	for _, u := range items {
		plan, _ := a.Store.GetActiveUserPlan(r.Context(), u.ID)
		out = append(out, row{User: u, Plan: plan})
	}
	writeJSON(w, r, http.StatusOK, pageData(out, total, page, size))
}

func validRoleStatus(role, status string) bool {
	if role != "admin" && role != "user" {
		return false
	}
	return status == "active" || status == "disabled"
}

func (a *App) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
		Status   string `json:"status"`
		Email    string `json:"email"`
		Remark   string `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Role == "" {
		req.Role = "user"
	}
	if req.Status == "" {
		req.Status = "active"
	}
	if !validRoleStatus(req.Role, req.Status) {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "角色或状态不合法")
		return
	}
	if err := store.ValidateUsername(req.Username); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	generated := false
	if req.Password == "" {
		var err error
		req.Password, err = secrets.RandomToken(12)
		if err != nil {
			writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
			return
		}
		generated = true
	}
	if len(req.Password) < int(a.Settings.Int(ctx, "auth.password_min_length")) {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "密码长度不足")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	u := &store.User{Username: req.Username, PasswordHash: hash, Role: req.Role, Status: req.Status, Email: req.Email, Remark: req.Remark}
	if err := a.Store.CreateUser(ctx, u); err != nil {
		writeStoreError(w, r, err)
		return
	}
	out := map[string]any{"user": u}
	if generated {
		out["password"] = req.Password
		out["notice"] = "密码只显示一次"
	}
	writeJSON(w, r, http.StatusOK, out)
}

func (a *App) handleGetUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := a.Store.GetUserByID(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	plan, _ := a.Store.GetActiveUserPlan(ctx, id)
	history, _ := a.Store.ListUserPlans(ctx, id, false)
	categories, _ := a.Store.GetUserCategories(ctx, id)
	clients, _ := a.Store.ListClientsByUser(ctx, id)
	writeJSON(w, r, http.StatusOK, map[string]any{
		"user": u, "plan": plan, "plan_history": history, "categories": categories,
		"clients": clients, "has_subscription": u.SubTokenHash != "",
	})
}

func (a *App) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := a.Store.GetUserByID(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		Role   *string `json:"role"`
		Status *string `json:"status"`
		Email  *string `json:"email"`
		Remark *string `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	newRole, newStatus := u.Role, u.Status
	if req.Role != nil {
		newRole = *req.Role
	}
	if req.Status != nil {
		newStatus = *req.Status
	}
	if !validRoleStatus(newRole, newStatus) {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "角色或状态不合法")
		return
	}
	if (u.Role == "admin" && newRole != "admin") || (u.Status == "active" && newStatus != "active") {
		admins, _ := a.Store.CountAdmins(ctx)
		if u.Role == "admin" && admins <= 1 {
			writeError(w, r, errCodeForbidden, http.StatusForbidden, "不能停用或降级最后一个管理员")
			return
		}
	}
	email, remark := u.Email, u.Remark
	if req.Email != nil {
		email = *req.Email
	}
	if req.Remark != nil {
		remark = *req.Remark
	}
	if err := a.Store.UpdateUser(ctx, id, newRole, newStatus, email, remark); err != nil {
		writeStoreError(w, r, err)
		return
	}
	if newRole != u.Role || newStatus != u.Status {
		_ = a.Store.BumpTokenVersion(ctx, id)
	}
	if newStatus == "disabled" {
		_ = a.Store.DisableClientsOfUser(ctx, id)
		if servers, err := a.Store.ServerIDsByUser(ctx, id); err == nil {
			a.Push.MarkDirtyMany(servers)
		}
	}
	u.Role, u.Status, u.Email, u.Remark = newRole, newStatus, email, remark
	writeJSON(w, r, http.StatusOK, u)
}

func (a *App) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	me := a.currentUser(r)
	if me.ID == id {
		writeError(w, r, errCodeForbidden, http.StatusForbidden, "不能删除自己")
		return
	}
	u, err := a.Store.GetUserByID(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if r.URL.Query().Get("confirm") != u.Username {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "请输入用户名确认删除")
		return
	}
	if u.Role == "admin" {
		admins, _ := a.Store.CountAdmins(ctx)
		if admins <= 1 {
			writeError(w, r, errCodeForbidden, http.StatusForbidden, "不能删除最后一个管理员")
			return
		}
	}
	servers, err := a.Store.DeleteUserCascade(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	a.Push.MarkDirtyMany(servers)
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true})
}

func (a *App) handleResetUserPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	_ = decodeJSON(w, r, &req)
	generated := false
	if req.Password == "" {
		req.Password, err = secrets.RandomToken(12)
		if err != nil {
			writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
			return
		}
		generated = true
	}
	if len(req.Password) < int(a.Settings.Int(ctx, "auth.password_min_length")) {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "密码长度不足")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.Store.SetUserPassword(ctx, id, hash); err != nil {
		writeStoreError(w, r, err)
		return
	}
	out := map[string]any{"ok": true}
	if generated {
		out["password"] = req.Password
		out["notice"] = "密码只显示一次"
	}
	writeJSON(w, r, http.StatusOK, out)
}

// ---- 套餐分配 ----

func (a *App) planCycle(ctx context.Context, startedAt time.Time) (int64, int64) {
	loc := a.Settings.Location(ctx)
	mode := a.Settings.String(ctx, "plan.traffic_reset_mode")
	days := int(a.Settings.Int(ctx, "plan.traffic_reset_days"))
	start, end := period.Next(time.Now(), mode, days, startedAt, loc)
	return start.Unix(), end.Unix()
}

func (a *App) buildClientsForPlan(ctx context.Context, u *store.User, plan *store.Plan, inboundIDs []int64) ([]*store.Client, []int64, error) {
	seen := map[int64]bool{}
	var clients []*store.Client
	var servers []int64
	serverSeen := map[int64]bool{}
	for _, iid := range inboundIDs {
		if seen[iid] {
			continue
		}
		seen[iid] = true
		in, err := a.Store.GetInbound(ctx, iid)
		if err != nil {
			return nil, nil, fmt.Errorf("节点 #%d 不存在", iid)
		}
		if !in.Enabled {
			return nil, nil, fmt.Errorf("节点 %s 已停用", in.Name)
		}
		if !serverSeen[in.ServerID] {
			serverSeen[in.ServerID] = true
			servers = append(servers, in.ServerID)
		}
		if existing, err := a.Store.GetClientByInboundUser(ctx, in.ID, u.ID); err == nil {
			clients = append(clients, existing)
			continue
		}
		uuid, pwd, err := credentialsFor(in, "", "")
		if err != nil {
			return nil, nil, err
		}
		clients = append(clients, &store.Client{
			InboundID: in.ID, UserID: u.ID, EmailTag: fmt.Sprintf("u%d_i%d", u.ID, in.ID),
			UUID: uuid, Password: pwd, Enabled: true,
		})
	}
	if plan.DeviceLimit > 0 && len(clients) > plan.DeviceLimit {
		return nil, nil, fmt.Errorf("套餐设备上限为 %d，当前选择 %d 个节点", plan.DeviceLimit, len(clients))
	}
	return clients, servers, nil
}

func (a *App) handleGetUserPlan(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	plan, err := a.Store.GetActiveUserPlan(r.Context(), id)
	if err != nil {
		history, _ := a.Store.ListUserPlans(r.Context(), id, false)
		writeJSON(w, r, http.StatusOK, map[string]any{"plan": nil, "history": history})
		return
	}
	history, _ := a.Store.ListUserPlans(r.Context(), id, false)
	writeJSON(w, r, http.StatusOK, map[string]any{"plan": plan, "history": history})
}

func (a *App) handleAssignPlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := a.Store.GetUserByID(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		PlanID     int64   `json:"plan_id"`
		InboundIDs []int64 `json:"inbound_ids"`
		Remark     string  `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	plan, err := a.Store.GetPlan(ctx, req.PlanID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if !plan.Enabled {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "套餐已停用")
		return
	}
	if _, err := a.Store.GetActiveUserPlan(ctx, id); err == nil {
		writeError(w, r, errCodeConflict, http.StatusConflict, "该用户已有生效套餐，请使用续费或先取消")
		return
	}
	clients, servers, err := a.buildClientsForPlan(ctx, u, plan, req.InboundIDs)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	now := time.Now()
	start, end := a.planCycle(ctx, now)
	p := &store.UserPlan{
		UserID: u.ID, PlanID: plan.ID, Status: "active", TrafficLimitBytes: plan.TrafficLimitBytes,
		PeriodStart: start, PeriodEnd: end,
		ExpiresAt: now.AddDate(0, 0, plan.DurationDays).Unix(), StartedAt: now.Unix(), Remark: req.Remark,
	}
	if err := a.Store.AssignUserPlan(ctx, p, clients); err != nil {
		writeStoreError(w, r, err)
		return
	}
	a.Push.MarkDirtyMany(servers)
	writeJSON(w, r, http.StatusOK, map[string]any{"plan": p, "clients": clients, "affected_servers": servers})
}

func (a *App) latestUserPlan(ctx context.Context, userID int64) (*store.UserPlan, error) {
	if p, err := a.Store.GetActiveUserPlan(ctx, userID); err == nil {
		return p, nil
	}
	list, err := a.Store.ListUserPlans(ctx, userID, false)
	if err != nil || len(list) == 0 {
		return nil, store.ErrNotFound
	}
	for _, p := range list {
		if p.Status != "canceled" {
			return p, nil
		}
	}
	return list[0], nil
}

func (a *App) handleUpdateUserPlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	p, err := a.latestUserPlan(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		PlanID            *int64  `json:"plan_id"`
		TrafficLimitBytes *int64  `json:"traffic_limit_bytes"`
		ExpiresAt         *int64  `json:"expires_at"`
		Remark            *string `json:"remark"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if req.PlanID != nil && *req.PlanID != p.PlanID {
		plan, err := a.Store.GetPlan(ctx, *req.PlanID)
		if err != nil {
			writeStoreError(w, r, err)
			return
		}
		p.PlanID = plan.ID
		if req.TrafficLimitBytes == nil {
			p.TrafficLimitBytes = plan.TrafficLimitBytes
		}
	}
	if req.TrafficLimitBytes != nil {
		p.TrafficLimitBytes = *req.TrafficLimitBytes
	}
	if req.ExpiresAt != nil {
		p.ExpiresAt = *req.ExpiresAt
	}
	if req.Remark != nil {
		p.Remark = *req.Remark
	}
	reactivate := false
	if p.Status == "depleted" && (p.TrafficLimitBytes == 0 || p.TrafficUsedBytes < p.TrafficLimitBytes) {
		p.Status = "active"
		p.EndedAt = 0
		reactivate = true
	}
	if err := a.Store.UpdateUserPlan(ctx, p); err != nil {
		writeStoreError(w, r, err)
		return
	}
	if reactivate {
		_ = a.Store.EnableClientsByPlan(ctx, p.ID)
		if servers, err := a.Store.ServerIDsByPlan(ctx, p.ID); err == nil {
			a.Push.MarkDirtyMany(servers)
		}
	}
	writeJSON(w, r, http.StatusOK, p)
}

func (a *App) handleCancelPlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	p, err := a.latestUserPlan(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if p.Status != "active" {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "当前没有生效套餐")
		return
	}
	servers, err := a.Store.ClosePlan(ctx, p.ID, "canceled", store.Now())
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	a.Push.MarkDirtyMany(servers)
	writeJSON(w, r, http.StatusOK, map[string]any{"canceled": true})
}

func (a *App) handleRenewPlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	p, err := a.latestUserPlan(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		PlanID       int64  `json:"plan_id"`
		Days         int    `json:"days"`
		Mode         string `json:"mode"` // extend / reset
		ResetTraffic *bool  `json:"reset_traffic"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	plan, err := a.Store.GetPlan(ctx, p.PlanID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if req.PlanID > 0 && req.PlanID != p.PlanID {
		if plan, err = a.Store.GetPlan(ctx, req.PlanID); err != nil {
			writeStoreError(w, r, err)
			return
		}
		p.PlanID = plan.ID
		p.TrafficLimitBytes = plan.TrafficLimitBytes
	}
	days := req.Days
	if days <= 0 {
		days = plan.DurationDays
	}
	if req.Mode == "" {
		req.Mode = "extend"
	}
	now := time.Now()
	wasActive := p.Status == "active"
	var expires time.Time
	if req.Mode == "reset" {
		expires = now.AddDate(0, 0, days)
	} else {
		base := now
		if p.ExpiresAt > now.Unix() {
			base = time.Unix(p.ExpiresAt, 0)
		}
		expires = base.AddDate(0, 0, days)
	}
	resetTraffic := req.Mode == "reset"
	if req.ResetTraffic != nil {
		resetTraffic = *req.ResetTraffic
	}
	if resetTraffic || !wasActive {
		start, end := a.planCycle(ctx, time.Unix(p.StartedAt, 0))
		if err := a.Store.ResetPlanCycle(ctx, p, start, end, expires.Unix(), store.Now()); err != nil {
			writeStoreError(w, r, err)
			return
		}
		_ = a.Store.EnableClientsByPlan(ctx, p.ID)
	} else {
		p.ExpiresAt = expires.Unix()
		if err := a.Store.UpdateUserPlan(ctx, p); err != nil {
			writeStoreError(w, r, err)
			return
		}
	}
	if !wasActive {
		if servers, err := a.Store.ServerIDsByPlan(ctx, p.ID); err == nil {
			a.Push.MarkDirtyMany(servers)
		}
	}
	fresh, _ := a.Store.GetUserPlan(ctx, p.ID)
	writeJSON(w, r, http.StatusOK, fresh)
}

func (a *App) handleResetTraffic(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	p, err := a.latestUserPlan(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	start, end := a.planCycle(ctx, time.Unix(p.StartedAt, 0))
	if err := a.Store.ResetPlanCycle(ctx, p, start, end, p.ExpiresAt, store.Now()); err != nil {
		writeStoreError(w, r, err)
		return
	}
	_ = a.Store.EnableClientsByPlan(ctx, p.ID)
	if servers, err := a.Store.ServerIDsByPlan(ctx, p.ID); err == nil {
		a.Push.MarkDirtyMany(servers)
	}
	fresh, _ := a.Store.GetUserPlan(ctx, p.ID)
	writeJSON(w, r, http.StatusOK, fresh)
}

func (a *App) handleProvision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := a.Store.GetUserByID(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	p, err := a.Store.GetActiveUserPlan(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	plan, err := a.Store.GetPlan(ctx, p.PlanID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	var req struct {
		InboundIDs []int64 `json:"inbound_ids"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.InboundIDs) == 0 {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "请选择要补发的节点")
		return
	}
	clients, servers, err := a.buildClientsForPlan(ctx, u, plan, req.InboundIDs)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	count, _ := a.Store.CountClientsByPlan(ctx, p.ID)
	if plan.DeviceLimit > 0 && count+len(clients) > plan.DeviceLimit {
		writeError(w, r, errCodeConflict, http.StatusConflict, "补发后设备数将超过套餐上限")
		return
	}
	created := 0
	for _, c := range clients {
		if c.ID > 0 {
			if err := a.Store.AttachClientToPlan(ctx, c.ID, p.ID); err != nil {
				writeStoreError(w, r, err)
				return
			}
			continue
		}
		c.UserPlanID = p.ID
		if err := a.Store.CreateClient(ctx, c); err != nil {
			if err == store.ErrConflict {
				continue
			}
			writeStoreError(w, r, err)
			return
		}
		created++
	}
	a.Push.MarkDirtyMany(servers)
	writeJSON(w, r, http.StatusOK, map[string]any{"created": created, "total": len(clients)})
}

func (a *App) handleGetUserCategories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	ids, err := a.Store.GetUserCategories(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	all, _ := a.Store.ListNodeCategories(ctx, true)
	writeJSON(w, r, http.StatusOK, map[string]any{"category_ids": ids, "categories": all})
}

func (a *App) handleSetUserCategories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	var req struct {
		CategoryIDs []int64 `json:"category_ids"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	for _, cid := range req.CategoryIDs {
		if _, err := a.Store.GetNodeCategory(ctx, cid); err != nil {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, fmt.Sprintf("分类 #%d 不存在", cid))
			return
		}
	}
	if err := a.Store.SetUserCategories(ctx, id, req.CategoryIDs); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"category_ids": req.CategoryIDs})
}

func (a *App) handleListUserClients(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	items, err := a.Store.ListClientsByUser(r.Context(), id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (a *App) handleUserTraffic(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	days := queryInt(r, "days", 30)
	if days < 1 || days > 365 {
		days = 30
	}
	now := time.Now()
	from := now.AddDate(0, 0, -days+1).Format("2006-01-02")
	to := now.Format("2006-01-02")
	points, err := a.Store.TrafficDaily(r.Context(), id, from, to)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"items": points})
}

// ---- 用户订阅 ----

func (a *App) userSubToken(ctx context.Context, u *store.User) (string, error) {
	if u.SubTokenEnc == "" {
		return "", nil
	}
	return a.Box.DecryptString(u.SubTokenEnc)
}

// ensureUserSubToken 返回用户的订阅 token；尚未生成时自动创建并持久化。
func (a *App) ensureUserSubToken(ctx context.Context, u *store.User) (string, error) {
	token, err := a.userSubToken(ctx, u)
	if err != nil || token != "" {
		return token, err
	}
	token, err = secrets.RandomToken(32)
	if err != nil {
		return "", err
	}
	enc, err := a.Box.EncryptString(token)
	if err != nil {
		return "", err
	}
	hash := sub.TokenHash(token)
	if err := a.Store.SetSubTokenHash(ctx, u.ID, hash, enc); err != nil {
		return "", err
	}
	u.SubTokenEnc, u.SubTokenHash = enc, hash
	return token, nil
}

func (a *App) handleAdminUserSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := a.Store.GetUserByID(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	token, err := a.ensureUserSubToken(ctx, u)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	out := map[string]any{"has_subscription": token != ""}
	if token != "" {
		out["url"] = a.subBase(r) + "/sub/" + token
		out["token_tail"] = maskTail(token)
	}
	writeJSON(w, r, http.StatusOK, out)
}

func (a *App) handleResetUserSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "无效 ID")
		return
	}
	u, err := a.Store.GetUserByID(ctx, id)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	oldHash := u.SubTokenHash
	token, err := secrets.RandomToken(32)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	hash := sub.TokenHash(token)
	enc, err := a.Box.EncryptString(token)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.Store.SetSubTokenHash(ctx, id, hash, enc); err != nil {
		writeStoreError(w, r, err)
		return
	}
	plan, _ := a.Store.GetActiveUserPlan(ctx, id)
	var planID int64
	if plan != nil {
		planID = plan.ID
	}
	_ = a.Store.InsertSubscriptionLog(ctx, &store.SubscriptionLog{
		UserID: u.ID, UserPlanID: planID, TokenHash: sub.LogTokenHash(oldHash), IP: clientIP(r),
		UserAgent: "admin reset", Format: "admin", Result: "reset", CreatedAt: store.Now(),
	})
	url := a.subBase(r) + "/sub/" + token
	writeJSON(w, r, http.StatusOK, map[string]any{"url": url, "token": token, "notice": "旧订阅链接已失效"})
}
