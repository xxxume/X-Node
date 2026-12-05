package panel

import (
	"net/http"
	"strings"
	"time"

	"xnode/internal/panel/auth"
	"xnode/internal/panel/store"
	"xnode/internal/version"
)

func (a *App) handleMeta(w http.ResponseWriter, r *http.Request) {
	n, _ := a.Store.CountUsers(r.Context())
	writeJSON(w, r, http.StatusOK, map[string]any{
		"version":              version.Version,
		"initialized":          n > 0,
		"allow_register":       a.Settings.Bool(r.Context(), "auth.allow_register"),
		"invite_required":      a.Settings.Bool(r.Context(), "auth.invite_required"),
		"subscription_enabled": a.Settings.Bool(r.Context(), "sub.enabled"),
		"site_name":            a.Settings.String(r.Context(), "site.name"),
	})
}

func (a *App) handleSetupInit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	n, err := a.Store.CountUsers(ctx)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	if n > 0 {
		writeError(w, r, errCodeConflict, http.StatusConflict, "系统已初始化")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if err := store.ValidateUsername(req.Username); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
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
	u := &store.User{Username: req.Username, PasswordHash: hash, Role: "admin", Status: "active"}
	if err := a.Store.CreateUser(ctx, u); err != nil {
		writeStoreError(w, r, err)
		return
	}
	token, expires, err := a.issueToken(ctx, u)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	a.Logger.Info("完成初始化", "username", u.Username)
	writeJSON(w, r, http.StatusOK, map[string]any{"access_token": token, "expires_in": expires - store.Now(), "user": u})
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	ip := clientIP(r)
	if !a.Limiter.Allow("login:"+ip, int(a.Settings.Int(ctx, "auth.login_rate_per_min"))) {
		writeError(w, r, errCodeRateLimited, http.StatusTooManyRequests, "登录过于频繁，请稍后再试")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	lockKey := strings.ToLower(req.Username)
	if locked, left := a.Lockout.Check(lockKey); locked {
		writeError(w, r, errCodeForbidden, http.StatusForbidden, "账号已锁定，请 "+left.Round(time.Second).String()+" 后重试")
		return
	}
	u, err := a.Store.GetUserByUsername(ctx, req.Username)
	if err != nil || !auth.VerifyPassword(u.PasswordHash, req.Password) {
		maxFail := int(a.Settings.Int(ctx, "auth.login_max_failures"))
		lockFor := time.Duration(a.Settings.Int(ctx, "auth.login_lock_minutes")) * time.Minute
		if locked, _ := a.Lockout.Failed(lockKey, maxFail, lockFor); locked {
			writeError(w, r, errCodeForbidden, http.StatusForbidden, "登录失败次数过多，账号已锁定")
			return
		}
		writeError(w, r, errCodeUnauthorized, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	if u.Status != "active" {
		writeError(w, r, errCodeForbidden, http.StatusForbidden, "账号已被停用")
		return
	}
	a.Lockout.Reset(lockKey)
	_ = a.Store.MarkLogin(ctx, u.ID, ip)
	token, expires, err := a.issueToken(ctx, u)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"access_token": token, "expires_in": expires - store.Now(),
		"user": map[string]any{"id": u.ID, "username": u.Username, "role": u.Role},
	})
}

func (a *App) handleRegister(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !a.Settings.Bool(ctx, "auth.allow_register") {
		writeError(w, r, errCodeForbidden, http.StatusForbidden, "当前未开放注册")
		return
	}
	ip := clientIP(r)
	if !a.Limiter.Allow("register:"+ip, int(a.Settings.Int(ctx, "auth.register_rate_per_min"))) {
		writeError(w, r, errCodeRateLimited, http.StatusTooManyRequests, "注册过于频繁，请稍后再试")
		return
	}
	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		Email      string `json:"email"`
		InviteCode string `json:"invite_code"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if err := store.ValidateUsername(req.Username); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Password) < int(a.Settings.Int(ctx, "auth.password_min_length")) {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "密码长度不足")
		return
	}
	if a.Settings.Bool(ctx, "auth.invite_required") {
		if strings.TrimSpace(req.InviteCode) == "" {
			writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "需要邀请码")
			return
		}
		if err := a.Store.ConsumeInviteCode(ctx, strings.TrimSpace(req.InviteCode), store.Now()); err != nil {
			writeError(w, r, errCodeForbidden, http.StatusForbidden, "邀请码无效或已用完")
			return
		}
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	u := &store.User{Username: req.Username, PasswordHash: hash, Role: "user", Status: "active", Email: req.Email}
	if err := a.Store.CreateUser(ctx, u); err != nil {
		writeStoreError(w, r, err)
		return
	}
	token, expires, err := a.issueToken(ctx, u)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"access_token": token, "expires_in": expires - store.Now(),
		"user": map[string]any{"id": u.ID, "username": u.Username, "role": u.Role},
	})
}

func (a *App) handleAuthMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, r, http.StatusOK, a.currentUser(r))
}

func (a *App) handleRefresh(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	token, expires, err := a.issueToken(r.Context(), u)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"access_token": token, "expires_in": expires - store.Now()})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := a.currentUser(r)
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, err.Error())
		return
	}
	if !auth.VerifyPassword(u.PasswordHash, req.OldPassword) {
		writeError(w, r, errCodeForbidden, http.StatusForbidden, "原密码不正确")
		return
	}
	if len(req.NewPassword) < int(a.Settings.Int(ctx, "auth.password_min_length")) {
		writeError(w, r, errCodeBadRequest, http.StatusBadRequest, "新密码长度不足")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	if err := a.Store.SetUserPassword(ctx, u.ID, hash); err != nil {
		writeStoreError(w, r, err)
		return
	}
	fresh, err := a.Store.GetUserByID(ctx, u.ID)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	token, expires, err := a.issueToken(ctx, fresh)
	if err != nil {
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"access_token": token, "expires_in": expires - store.Now()})
}
