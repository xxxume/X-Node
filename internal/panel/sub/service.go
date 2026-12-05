package sub

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"

	"xnode/internal/panel/render"
	"xnode/internal/panel/settings"
	"xnode/internal/panel/store"
)

// 订阅结果枚举，与 subscription_logs.result 一致。
const (
	ResultOK        = "ok"
	ResultExpired   = "expired"
	ResultDepleted  = "depleted"
	ResultDisabled  = "disabled"
	ResultInvalid   = "invalid_token"
	ResultUABlocked = "ua_blocked"
)

// Result 是一次订阅构建结果。
type Result struct {
	Result     string
	UserID     int64
	UserPlanID int64
	TokenHash  string // 完整 sha256，用于日志截断
	Links      []string
	Body       []byte
	// 供订阅响应头使用
	TrafficUsed  int64
	TrafficLimit int64
	ExpiresAt    int64
}

// Service 负责订阅边界校验与分享链接渲染。
type Service struct {
	st     *store.Store
	set    *settings.Center
	logger *slog.Logger
}

func New(st *store.Store, set *settings.Center, logger *slog.Logger) *Service {
	return &Service{st: st, set: set, logger: logger}
}

// TokenHash 返回 token 的 sha256（hex）。
func TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// LogTokenHash 返回用于日志的短哈希（前 16 字节）。
func LogTokenHash(hash string) string {
	if len(hash) > 32 {
		return hash[:32]
	}
	return hash
}

// Build 校验订阅边界并生成 base64 分享链接列表。
// 预期内的拒绝（过期/超量/停用/UA 限制）通过 Result.Result 表达，error 仅用于系统错误。
func (s *Service) Build(ctx context.Context, token, userAgent string) (*Result, error) {
	hash := TokenHash(token)
	res := &Result{TokenHash: hash, Result: ResultInvalid}
	if !s.set.Bool(ctx, "sub.enabled") {
		return res, nil
	}
	user, err := s.st.GetUserBySubTokenHash(ctx, hash)
	if err != nil {
		return res, nil
	}
	res.UserID = user.ID
	if user.Status != "active" {
		res.Result = ResultDisabled
		return res, nil
	}

	plan, err := s.st.GetActiveUserPlan(ctx, user.ID)
	if err != nil {
		res.Result = ResultExpired
		return res, nil
	}
	res.UserPlanID = plan.ID
	res.TrafficUsed = plan.TrafficUsedBytes
	res.TrafficLimit = plan.TrafficLimitBytes
	res.ExpiresAt = plan.ExpiresAt
	now := store.Now()
	if plan.Status != "active" || plan.ExpiresAt <= now {
		res.Result = ResultExpired
		return res, nil
	}

	allowUA := s.set.List(ctx, "sub.ua_allow")
	if len(allowUA) > 0 {
		ua := strings.ToLower(userAgent)
		ok := false
		for _, kw := range allowUA {
			if strings.Contains(ua, strings.ToLower(kw)) {
				ok = true
				break
			}
		}
		if !ok {
			res.Result = ResultUABlocked
			return res, nil
		}
	}

	grace := s.set.Int(ctx, "plan.traffic_grace_bytes")
	if plan.TrafficLimitBytes > 0 && plan.TrafficUsedBytes >= plan.TrafficLimitBytes+grace {
		if s.set.String(ctx, "plan.over_quota_policy") != "warn" {
			res.Result = ResultDepleted
			return res, nil
		}
	}

	clients, err := s.st.ListVisibleClients(ctx, user.ID, false)
	if err != nil {
		return nil, err
	}
	links := make([]string, 0, len(clients))
	var firstErr error
	for _, c := range clients {
		in, err := s.st.GetInbound(ctx, c.InboundID)
		if err != nil {
			continue
		}
		tpl, err := s.st.GetTemplate(ctx, in.TemplateID)
		if err != nil {
			continue
		}
		srv, err := s.st.GetServer(ctx, in.ServerID)
		if err != nil {
			continue
		}
		endpoints, err := s.st.ListEnabledEndpointsByInbound(ctx, in.ID)
		if err != nil {
			continue
		}
		for _, ep := range endpoints {
			ctxData := render.BuildShareContext(srv, in, ep, c)
			link, err := render.RenderShareLink(tpl, ctxData)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				s.logger.Warn("渲染分享链接失败", "client_id", c.ID, "endpoint_id", ep.ID, "error", err)
				continue
			}
			if strings.TrimSpace(link) != "" {
				links = append(links, link)
			}
		}
	}
	if len(links) == 0 && firstErr != nil {
		return nil, fmt.Errorf("生成订阅失败: %w", firstErr)
	}
	res.Result = ResultOK
	res.Links = links
	res.Body = []byte(base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n"))))
	return res, nil
}
