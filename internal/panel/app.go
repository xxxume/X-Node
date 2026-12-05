package panel

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"xnode/internal/panel/auth"
	"xnode/internal/panel/backup"
	"xnode/internal/panel/config"
	"xnode/internal/panel/push"
	"xnode/internal/panel/render"
	"xnode/internal/panel/scheduler"
	"xnode/internal/panel/secrets"
	"xnode/internal/panel/settings"
	"xnode/internal/panel/store"
	"xnode/internal/panel/sub"
	"xnode/internal/sign"
	"xnode/internal/version"
)

//go:embed web
var webFS embed.FS

// App 汇总面板全部依赖。
type App struct {
	Cfg        *config.Config
	Store      *store.Store
	Box        *secrets.Box
	Settings   *settings.Center
	JWT        *auth.Manager
	Limiter    *auth.RateLimiter
	Lockout    *auth.Lockout
	SubLimiter *auth.RateLimiter
	Push       *push.Manager
	Backup     *backup.Service
	Sub        *sub.Service
	Scheduler  *scheduler.Scheduler
	Logger     *slog.Logger
	Nonce      *sign.NonceCache
	started    time.Time
	mux        http.Handler
}

// New 打开数据库、执行迁移、写入种子数据并装配路由。
func New(cfg *config.Config, logger *slog.Logger) (*App, error) {
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	box, err := secrets.New(cfg.MasterKey)
	if err != nil {
		st.Close()
		return nil, err
	}
	set := settings.New(st, box)
	ctx := context.Background()
	if err := set.EnsureDefaults(ctx); err != nil {
		st.Close()
		return nil, fmt.Errorf("初始化设置失败: %w", err)
	}
	if err := st.EnsureDefaultCategory(ctx); err != nil {
		st.Close()
		return nil, fmt.Errorf("初始化节点分类失败: %w", err)
	}
	if _, err := st.MarkStaleBackupsFailed(ctx, "服务重启，任务中断"); err != nil {
		logger.Warn("标记中断备份失败", "error", err)
	}

	app := &App{
		Cfg: cfg, Store: st, Box: box, Settings: set,
		JWT: auth.NewManager(cfg.JWTSecret), Limiter: auth.NewRateLimiter(), Lockout: auth.NewLockout(),
		SubLimiter: auth.NewRateLimiter(), Logger: logger,
		Nonce: sign.NewNonceCache(10 * time.Minute), started: time.Now(),
	}
	app.Push = push.New(st, set, box, logger)
	app.Backup = backup.NewService(st, set, box, cfg, logger)
	app.Sub = sub.New(st, set, logger)
	app.Scheduler = scheduler.New(st, set, app.Push, app.Backup, logger)

	if err := app.seed(ctx); err != nil {
		st.Close()
		return nil, err
	}
	app.mux = app.routes()
	return app, nil
}

// Start 启动后台任务。
func (a *App) Start(ctx context.Context) {
	a.Push.Recover(ctx)
	a.Push.Start(ctx)
	a.Scheduler.Start(ctx)
}

// Close 停止后台任务并关闭数据库。
func (a *App) Close() {
	a.Scheduler.Stop()
	a.Push.Stop()
	_ = a.Store.Close()
}

func (a *App) Handler() http.Handler { return a.mux }

func (a *App) seed(ctx context.Context) error {
	builtins, err := render.AllBuiltins()
	if err != nil {
		return err
	}
	for _, tpl := range builtins {
		if err := a.Store.UpsertBuiltinTemplate(ctx, tpl); err != nil {
			return fmt.Errorf("写入内置模板 %s 失败: %w", tpl.Name, err)
		}
	}
	n, err := a.Store.CountUsers(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	username := a.Cfg.AdminUsername
	if username == "" {
		username = "admin"
	}
	password := a.Cfg.AdminPassword
	generated := false
	if password == "" {
		password, err = secrets.RandomToken(12)
		if err != nil {
			return err
		}
		generated = true
	}
	if err := store.ValidateUsername(username); err != nil {
		return fmt.Errorf("管理员用户名不合法: %w", err)
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	admin := &store.User{Username: username, PasswordHash: hash, Role: "admin", Status: "active"}
	if err := a.Store.CreateUser(ctx, admin); err != nil {
		return fmt.Errorf("创建种子管理员失败: %w", err)
	}
	if generated {
		a.Logger.Warn("已创建种子管理员，请立即登录并修改密码", "username", username, "password", password)
	} else {
		a.Logger.Info("已使用环境变量创建种子管理员", "username", username)
	}
	return nil
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()

	// 运维
	mux.HandleFunc("GET /healthz", a.handleHealth)
	mux.HandleFunc("GET /readyz", a.handleReady)

	// 公开与认证
	mux.HandleFunc("GET /api/v1/meta", a.handleMeta)
	mux.HandleFunc("POST /api/v1/setup/init", a.handleSetupInit)
	mux.HandleFunc("POST /api/v1/auth/login", a.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/register", a.handleRegister)
	mux.HandleFunc("GET /api/v1/auth/me", a.withUser(a.handleAuthMe))
	mux.HandleFunc("POST /api/v1/auth/refresh", a.withUser(a.handleRefresh))
	mux.HandleFunc("POST /api/v1/auth/logout", a.withUser(a.handleLogout))
	mux.HandleFunc("PUT /api/v1/auth/password", a.withUser(a.handleChangePassword))

	// 订阅
	mux.HandleFunc("GET /sub/{token}", a.handleSubscription)
	mux.HandleFunc("HEAD /sub/{token}", a.handleSubscriptionHead)

	// Agent 回调
	mux.HandleFunc("POST /agent/v1/heartbeat", a.handleAgentHeartbeat)
	mux.HandleFunc("POST /agent/v1/report/traffic", a.handleAgentTraffic)
	mux.HandleFunc("POST /agent/v1/report/event", a.handleAgentEvent)

	// 用户端
	mux.HandleFunc("GET /api/v1/me/profile", a.withUser(a.handleMeProfile))
	mux.HandleFunc("GET /api/v1/me/plan", a.withUser(a.handleMePlan))
	mux.HandleFunc("GET /api/v1/me/traffic", a.withUser(a.handleMeTraffic))
	mux.HandleFunc("GET /api/v1/me/nodes", a.withUser(a.handleMeNodes))
	mux.HandleFunc("GET /api/v1/me/nodes/{id}/config", a.withUser(a.handleMeNodeConfig))
	mux.HandleFunc("GET /api/v1/me/subscription", a.withUser(a.handleMeSubscription))
	mux.HandleFunc("GET /api/v1/me/subscription-logs", a.withUser(a.handleMeSubscriptionLogs))

	// 管理端：仪表盘
	mux.HandleFunc("GET /api/v1/admin/dashboard/summary", a.withAdmin(a.handleDashboardSummary))
	mux.HandleFunc("GET /api/v1/admin/dashboard/traffic", a.withAdmin(a.handleDashboardTraffic))
	mux.HandleFunc("GET /api/v1/admin/dashboard/expiring", a.withAdmin(a.handleDashboardExpiring))
	mux.HandleFunc("GET /api/v1/admin/dashboard/sync", a.withAdmin(a.handleDashboardSync))

	// 管理端：服务器
	mux.HandleFunc("GET /api/v1/admin/servers", a.withAdmin(a.handleListServers))
	mux.HandleFunc("POST /api/v1/admin/servers", a.withAdmin(a.handleCreateServer))
	mux.HandleFunc("GET /api/v1/admin/servers/{id}", a.withAdmin(a.handleGetServer))
	mux.HandleFunc("PUT /api/v1/admin/servers/{id}", a.withAdmin(a.handleUpdateServer))
	mux.HandleFunc("DELETE /api/v1/admin/servers/{id}", a.withAdmin(a.handleDeleteServer))
	mux.HandleFunc("POST /api/v1/admin/servers/{id}/test", a.withAdmin(a.handleTestServer))
	mux.HandleFunc("POST /api/v1/admin/servers/{id}/sync", a.withAdmin(a.handleSyncServer))
	mux.HandleFunc("POST /api/v1/admin/servers/{id}/rotate-key", a.withAdmin(a.handleRotateServerKey))
	mux.HandleFunc("GET /api/v1/admin/servers/{id}/push-status", a.withAdmin(a.handleServerPushStatus))

	// 管理端：模板
	mux.HandleFunc("GET /api/v1/admin/templates", a.withAdmin(a.handleListTemplates))
	mux.HandleFunc("POST /api/v1/admin/templates", a.withAdmin(a.handleCreateTemplate))
	mux.HandleFunc("GET /api/v1/admin/templates/{id}", a.withAdmin(a.handleGetTemplate))
	mux.HandleFunc("PUT /api/v1/admin/templates/{id}", a.withAdmin(a.handleUpdateTemplate))
	mux.HandleFunc("DELETE /api/v1/admin/templates/{id}", a.withAdmin(a.handleDeleteTemplate))
	mux.HandleFunc("POST /api/v1/admin/templates/{id}/clone", a.withAdmin(a.handleCloneTemplate))
	mux.HandleFunc("POST /api/v1/admin/templates/{id}/preview", a.withAdmin(a.handlePreviewTemplate))

	// 管理端：节点
	mux.HandleFunc("GET /api/v1/admin/inbounds", a.withAdmin(a.handleListInbounds))
	mux.HandleFunc("POST /api/v1/admin/inbounds", a.withAdmin(a.handleCreateInbound))
	mux.HandleFunc("GET /api/v1/admin/inbounds/{id}", a.withAdmin(a.handleGetInbound))
	mux.HandleFunc("PUT /api/v1/admin/inbounds/{id}", a.withAdmin(a.handleUpdateInbound))
	mux.HandleFunc("DELETE /api/v1/admin/inbounds/{id}", a.withAdmin(a.handleDeleteInbound))
	mux.HandleFunc("POST /api/v1/admin/inbounds/{id}/toggle", a.withAdmin(a.handleToggleInbound))
	mux.HandleFunc("GET /api/v1/admin/inbounds/{id}/render", a.withAdmin(a.handleRenderInbound))
	mux.HandleFunc("POST /api/v1/admin/inbounds/{id}/push", a.withAdmin(a.handlePushInbound))
	mux.HandleFunc("GET /api/v1/admin/inbounds/{id}/config", a.withAdmin(a.handleInboundConfig))

	// 管理端：入口
	mux.HandleFunc("GET /api/v1/admin/inbounds/{id}/endpoints", a.withAdmin(a.handleListEndpoints))
	mux.HandleFunc("POST /api/v1/admin/inbounds/{id}/endpoints", a.withAdmin(a.handleCreateEndpoint))
	mux.HandleFunc("PUT /api/v1/admin/endpoints/{id}", a.withAdmin(a.handleUpdateEndpoint))
	mux.HandleFunc("DELETE /api/v1/admin/endpoints/{id}", a.withAdmin(a.handleDeleteEndpoint))

	// 管理端：凭据
	mux.HandleFunc("GET /api/v1/admin/inbounds/{id}/clients", a.withAdmin(a.handleListClients))
	mux.HandleFunc("POST /api/v1/admin/inbounds/{id}/clients", a.withAdmin(a.handleCreateClient))
	mux.HandleFunc("POST /api/v1/admin/inbounds/{id}/clients/batch", a.withAdmin(a.handleBatchCreateClients))
	mux.HandleFunc("PUT /api/v1/admin/clients/{id}", a.withAdmin(a.handleUpdateClient))
	mux.HandleFunc("DELETE /api/v1/admin/clients/{id}", a.withAdmin(a.handleDeleteClient))
	mux.HandleFunc("POST /api/v1/admin/clients/{id}/reset-credential", a.withAdmin(a.handleResetClientCredential))

	// 管理端：节点分类
	mux.HandleFunc("GET /api/v1/admin/node-categories", a.withAdmin(a.handleListCategories))
	mux.HandleFunc("POST /api/v1/admin/node-categories", a.withAdmin(a.handleCreateCategory))
	mux.HandleFunc("PUT /api/v1/admin/node-categories/{id}", a.withAdmin(a.handleUpdateCategory))
	mux.HandleFunc("DELETE /api/v1/admin/node-categories/{id}", a.withAdmin(a.handleDeleteCategory))

	// 管理端：套餐
	mux.HandleFunc("GET /api/v1/admin/plans", a.withAdmin(a.handleListPlans))
	mux.HandleFunc("POST /api/v1/admin/plans", a.withAdmin(a.handleCreatePlan))
	mux.HandleFunc("GET /api/v1/admin/plans/{id}", a.withAdmin(a.handleGetPlan))
	mux.HandleFunc("PUT /api/v1/admin/plans/{id}", a.withAdmin(a.handleUpdatePlan))
	mux.HandleFunc("DELETE /api/v1/admin/plans/{id}", a.withAdmin(a.handleDeletePlan))

	// 管理端：用户
	mux.HandleFunc("GET /api/v1/admin/users", a.withAdmin(a.handleListUsers))
	mux.HandleFunc("POST /api/v1/admin/users", a.withAdmin(a.handleCreateUser))
	mux.HandleFunc("GET /api/v1/admin/users/{id}", a.withAdmin(a.handleGetUser))
	mux.HandleFunc("PUT /api/v1/admin/users/{id}", a.withAdmin(a.handleUpdateUser))
	mux.HandleFunc("DELETE /api/v1/admin/users/{id}", a.withAdmin(a.handleDeleteUser))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/password/reset", a.withAdmin(a.handleResetUserPassword))
	mux.HandleFunc("GET /api/v1/admin/users/{id}/plan", a.withAdmin(a.handleGetUserPlan))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/plan", a.withAdmin(a.handleAssignPlan))
	mux.HandleFunc("PUT /api/v1/admin/users/{id}/plan", a.withAdmin(a.handleUpdateUserPlan))
	mux.HandleFunc("DELETE /api/v1/admin/users/{id}/plan", a.withAdmin(a.handleCancelPlan))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/plan/renew", a.withAdmin(a.handleRenewPlan))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/plan/reset-traffic", a.withAdmin(a.handleResetTraffic))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/provision", a.withAdmin(a.handleProvision))
	mux.HandleFunc("GET /api/v1/admin/users/{id}/categories", a.withAdmin(a.handleGetUserCategories))
	mux.HandleFunc("PUT /api/v1/admin/users/{id}/categories", a.withAdmin(a.handleSetUserCategories))
	mux.HandleFunc("GET /api/v1/admin/users/{id}/clients", a.withAdmin(a.handleListUserClients))
	mux.HandleFunc("GET /api/v1/admin/users/{id}/traffic", a.withAdmin(a.handleUserTraffic))
	mux.HandleFunc("GET /api/v1/admin/users/{id}/subscription", a.withAdmin(a.handleAdminUserSubscription))
	mux.HandleFunc("POST /api/v1/admin/users/{id}/subscription/reset", a.withAdmin(a.handleResetUserSubscription))

	// 管理端：推送日志
	mux.HandleFunc("GET /api/v1/admin/push-logs", a.withAdmin(a.handleListPushLogs))
	mux.HandleFunc("GET /api/v1/admin/push-logs/{id}", a.withAdmin(a.handleGetPushLog))
	mux.HandleFunc("POST /api/v1/admin/push-logs/{id}/retry", a.withAdmin(a.handleRetryPushLog))
	mux.HandleFunc("GET /api/v1/admin/sync-queue", a.withAdmin(a.handleSyncQueue))

	// 管理端：备份与 WebDAV
	mux.HandleFunc("GET /api/v1/admin/webdav", a.withAdmin(a.handleGetWebDAV))
	mux.HandleFunc("PUT /api/v1/admin/webdav", a.withAdmin(a.handleSaveWebDAV))
	mux.HandleFunc("POST /api/v1/admin/webdav/test", a.withAdmin(a.handleTestWebDAV))
	mux.HandleFunc("GET /api/v1/admin/backups", a.withAdmin(a.handleListBackups))
	mux.HandleFunc("POST /api/v1/admin/backups", a.withAdmin(a.handleCreateBackup))
	mux.HandleFunc("GET /api/v1/admin/backups/remote", a.withAdmin(a.handleListRemoteBackups))
	mux.HandleFunc("DELETE /api/v1/admin/backups/remote", a.withAdmin(a.handleDeleteRemoteBackup))
	mux.HandleFunc("GET /api/v1/admin/backups/{id}", a.withAdmin(a.handleGetBackup))
	mux.HandleFunc("DELETE /api/v1/admin/backups/{id}", a.withAdmin(a.handleDeleteBackup))
	mux.HandleFunc("POST /api/v1/admin/backups/{id}/restore", a.withAdmin(a.handleRestoreBackup))

	// 管理端：订阅日志、设置、邀请码
	mux.HandleFunc("GET /api/v1/admin/subscription-logs", a.withAdmin(a.handleListSubscriptionLogs))
	mux.HandleFunc("GET /api/v1/admin/settings", a.withAdmin(a.handleGetSettings))
	mux.HandleFunc("PUT /api/v1/admin/settings", a.withAdmin(a.handleUpdateSettings))
	mux.HandleFunc("GET /api/v1/admin/invite-codes", a.withAdmin(a.handleListInviteCodes))
	mux.HandleFunc("POST /api/v1/admin/invite-codes", a.withAdmin(a.handleCreateInviteCode))
	mux.HandleFunc("DELETE /api/v1/admin/invite-codes/{id}", a.withAdmin(a.handleDeleteInviteCode))

	// 内嵌前端：/assets 为构建产物，/admin 与 /portal 为两个独立 SPA 入口
	webSub, _ := fs.Sub(webFS, "web")
	fileServer := http.FileServer(http.FS(webSub))
	mux.Handle("GET /assets/", fileServer)
	mux.HandleFunc("GET /admin/", a.serveApp("admin.html"))
	mux.HandleFunc("GET /portal/", a.serveApp("portal.html"))
	mux.HandleFunc("GET /{$}", a.serveIndex)

	return a.middleware(mux)
}

func (a *App) serveApp(file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := fs.ReadFile(webFS, "web/"+file)
		if err != nil {
			body, err = fs.ReadFile(webFS, "web/index.html")
		}
		if err != nil {
			http.Error(w, "前端未内置", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(body)
	}
}

func (a *App) serveIndex(w http.ResponseWriter, r *http.Request) {
	body, err := fs.ReadFile(webFS, "web/index.html")
	if err != nil {
		http.Error(w, "前端未内置", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(body)
}

// ---- 请求上下文与中间件 ----

type ctxKey string

const (
	ctxUser  ctxKey = "user"
	ctxReqID ctxKey = "req_id"
)

func (a *App) currentUser(r *http.Request) *store.User {
	u, _ := r.Context().Value(ctxUser).(*store.User)
	return u
}

func (a *App) withUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := a.authenticate(r)
		if err != nil {
			writeError(w, r, errCodeUnauthorized, http.StatusUnauthorized, err.Error())
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxUser, u)))
	}
}

func (a *App) withAdmin(next http.HandlerFunc) http.HandlerFunc {
	return a.withUser(func(w http.ResponseWriter, r *http.Request) {
		u := a.currentUser(r)
		if u == nil || u.Role != "admin" {
			writeError(w, r, errCodeForbidden, http.StatusForbidden, "需要管理员权限")
			return
		}
		next(w, r)
	})
}

func (a *App) authenticate(r *http.Request) (*store.User, error) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return nil, errors.New("未登录")
	}
	claims, err := a.JWT.Verify(strings.TrimSpace(strings.TrimPrefix(h, "Bearer ")))
	if err != nil {
		return nil, errors.New("登录状态无效或已过期")
	}
	u, err := a.Store.GetUserByID(r.Context(), claims.Subject)
	if err != nil {
		return nil, errors.New("用户不存在")
	}
	if u.Status != "active" {
		return nil, errors.New("账号已被停用")
	}
	if u.TokenVersion != claims.TokenVersion {
		return nil, errors.New("登录状态已失效，请重新登录")
	}
	return u, nil
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (a *App) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID, _ := secrets.RandomHex(8)
		ctx := context.WithValue(r.Context(), ctxReqID, reqID)
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		rec.Header().Set("X-Request-Id", reqID)
		rec.Header().Set("X-Content-Type-Options", "nosniff")
		rec.Header().Set("X-Frame-Options", "DENY")
		rec.Header().Set("Referrer-Policy", "no-referrer")
		defer func() {
			if p := recover(); p != nil {
				a.Logger.Error("请求处理 panic", "panic", p, "path", r.URL.Path)
				if rec.status == 200 {
					writeError(rec, r, errCodeInternal, http.StatusInternalServerError, "服务器内部错误")
				}
			}
			a.Logger.Debug("http", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start).String())
		}()
		next.ServeHTTP(rec, r.WithContext(ctx))
	})
}

func requestID(r *http.Request) string {
	v, _ := r.Context().Value(ctxReqID).(string)
	return v
}

// ---- 响应包络 ----

const (
	errCodeBadRequest   = 1001
	errCodeUnauthorized = 1002
	errCodeForbidden    = 1003
	errCodeNotFound     = 1004
	errCodeConflict     = 1005
	errCodeRateLimited  = 1006
	errCodeAgent        = 2001
	errCodeInternal     = 5000
)

type envelope struct {
	Code      int    `json:"code"`
	Message   string `json:"message"`
	Data      any    `json:"data,omitempty"`
	RequestID string `json:"request_id,omitempty"`
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{Code: 0, Message: "ok", Data: data, RequestID: requestID(r)})
}

func writeError(w http.ResponseWriter, r *http.Request, code, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{Code: code, Message: message, RequestID: requestID(r)})
}

func writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, errCodeNotFound, http.StatusNotFound, "资源不存在")
	case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrInUse):
		writeError(w, r, errCodeConflict, http.StatusConflict, err.Error())
	default:
		writeError(w, r, errCodeInternal, http.StatusInternalServerError, err.Error())
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("请求体不是合法 JSON: %w", err)
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	return strconv.ParseInt(r.PathValue(name), 10, 64)
}

func queryInt(r *http.Request, key string, def int) int {
	v, err := strconv.Atoi(r.URL.Query().Get(key))
	if err != nil {
		return def
	}
	return v
}

func queryInt64(r *http.Request, key string, def int64) int64 {
	v, err := strconv.ParseInt(r.URL.Query().Get(key), 10, 64)
	if err != nil {
		return def
	}
	return v
}

func queryBool(r *http.Request, key string) *bool {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return nil
	}
	return &b
}

func pageData(items any, total, page, size int) map[string]any {
	return map[string]any{"items": items, "total": total, "page": page, "page_size": size}
}

func (a *App) ttl(ctx context.Context) time.Duration {
	return time.Duration(a.Settings.Int(ctx, "auth.jwt_ttl_hours")) * time.Hour
}

func (a *App) issueToken(ctx context.Context, u *store.User) (string, int64, error) {
	return a.JWT.Issue(u.ID, u.Role, u.TokenVersion, a.ttl(ctx))
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.Index(xff, ","); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	return host
}

func (a *App) publicBase(r *http.Request) string {
	if a.Cfg.PublicURL != "" {
		return a.Cfg.PublicURL
	}
	if v := a.Settings.String(r.Context(), "site.url"); v != "" {
		return strings.TrimRight(v, "/")
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (a *App) subBase(r *http.Request) string {
	if v := a.Settings.String(r.Context(), "sub.domain"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return a.publicBase(r)
}

// ---- 运维 ----

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := a.Store.DB().PingContext(r.Context()); err != nil {
		writeError(w, r, errCodeInternal, http.StatusServiceUnavailable, "数据库不可用")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "version": version.Version, "uptime_sec": int(time.Since(a.started).Seconds())})
}

func (a *App) handleReady(w http.ResponseWriter, r *http.Request) {
	v, err := a.Store.SchemaVersion(r.Context())
	if err != nil || v == 0 {
		writeError(w, r, errCodeInternal, http.StatusServiceUnavailable, "迁移未完成")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "schema_version": v})
}

func randomUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString(b)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func randomPassword(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func randomSSPassword() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}
