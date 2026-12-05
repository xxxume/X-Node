package panel

import (
	"fmt"
	"net/http"
	"strings"

	"xnode/internal/panel/store"
	"xnode/internal/panel/sub"
)

func (a *App) handleSubscription(w http.ResponseWriter, r *http.Request) {
	a.serveSubscription(w, r, false)
}

func (a *App) handleSubscriptionHead(w http.ResponseWriter, r *http.Request) {
	a.serveSubscription(w, r, true)
}

func (a *App) serveSubscription(w http.ResponseWriter, r *http.Request, head bool) {
	ctx := r.Context()
	token := strings.TrimSpace(r.PathValue("token"))
	hash := sub.TokenHash(token)
	logHash := sub.LogTokenHash(hash)
	ua := r.UserAgent()

	if token == "" || !a.SubLimiter.Allow("sub:"+logHash, int(a.Settings.Int(ctx, "sub.rate_per_min"))) {
		_ = a.Store.InsertSubscriptionLog(ctx, &store.SubscriptionLog{
			TokenHash: logHash, IP: clientIP(r), UserAgent: ua, Format: "base64",
			Result: "rate_limited", CreatedAt: store.Now(),
		})
		http.Error(w, "请求过于频繁", http.StatusTooManyRequests)
		return
	}

	res, err := a.Sub.Build(ctx, token, ua)
	if err != nil {
		a.Logger.Error("生成订阅失败", "error", err)
		http.Error(w, "生成订阅失败", http.StatusInternalServerError)
		return
	}
	status := http.StatusOK
	message := ""
	switch res.Result {
	case sub.ResultOK:
	case sub.ResultInvalid:
		status, message = http.StatusNotFound, "订阅不存在"
	case sub.ResultDisabled:
		status, message = http.StatusForbidden, "账号已停用"
	case sub.ResultExpired:
		status, message = http.StatusForbidden, "套餐已过期"
	case sub.ResultDepleted:
		status, message = http.StatusForbidden, "流量已用尽"
	case sub.ResultUABlocked:
		status, message = http.StatusForbidden, "客户端 UA 不受支持"
	default:
		status, message = http.StatusForbidden, "订阅不可用"
	}
	_ = a.Store.InsertSubscriptionLog(ctx, &store.SubscriptionLog{
		UserID: res.UserID, UserPlanID: res.UserPlanID, TokenHash: logHash, IP: clientIP(r), UserAgent: ua,
		Format: "base64", Result: res.Result, BytesSent: int64(len(res.Body)), CreatedAt: store.Now(),
	})
	if status != http.StatusOK {
		http.Error(w, message, status)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="xnode-sub.txt"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Profile-Update-Interval", "12")
	if res.TrafficLimit > 0 {
		w.Header().Set("Subscription-Userinfo", fmt.Sprintf("upload=0; download=%d; total=%d; expire=%d",
			res.TrafficUsed, res.TrafficLimit, res.ExpiresAt))
	}
	if head {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(res.Body)
}
