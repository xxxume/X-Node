package scheduler

import (
	"context"
	"log/slog"
	"time"

	"xnode/internal/panel/backup"
	"xnode/internal/panel/cronx"
	"xnode/internal/panel/period"
	"xnode/internal/panel/push"
	"xnode/internal/panel/settings"
	"xnode/internal/panel/store"
)

// Scheduler 驱动过期、周期滚动、离线检测、日志清理与定时备份。
type Scheduler struct {
	st     *store.Store
	set    *settings.Center
	push   *push.Manager
	backup *backup.Service
	logger *slog.Logger

	lastExpire   time.Time
	lastRollover time.Time
	lastOffline  time.Time
	lastMinute   string

	stop chan struct{}
	done chan struct{}
}

func New(st *store.Store, set *settings.Center, pm *push.Manager, bs *backup.Service, logger *slog.Logger) *Scheduler {
	return &Scheduler{st: st, set: set, push: pm, backup: bs, logger: logger, stop: make(chan struct{}), done: make(chan struct{})}
}

func (s *Scheduler) Start(ctx context.Context) {
	go func() {
		defer close(s.done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		s.tick(ctx)
		for {
			select {
			case <-s.stop:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.tick(ctx)
			}
		}
	}()
}

func (s *Scheduler) Stop() {
	close(s.stop)
	<-s.done
}

func (s *Scheduler) tick(ctx context.Context) {
	now := time.Now()
	nowUnix := now.Unix()

	expireEvery := time.Duration(s.set.Int(ctx, "plan.expire_check_interval_sec")) * time.Second
	if expireEvery <= 0 {
		expireEvery = time.Minute
	}
	if now.Sub(s.lastExpire) >= expireEvery {
		s.lastExpire = now
		s.expirePlans(ctx, nowUnix)
	}
	if now.Sub(s.lastRollover) >= time.Minute {
		s.lastRollover = now
		s.rolloverPlans(ctx, now)
	}
	if now.Sub(s.lastOffline) >= 30*time.Second {
		s.lastOffline = now
		threshold := s.set.Int(ctx, "node.offline_threshold_sec")
		if n, err := s.st.MarkServersOffline(ctx, threshold); err != nil {
			s.logger.Warn("离线检测失败", "error", err)
		} else if n > 0 {
			s.logger.Info("机器被标记离线", "count", n)
		}
	}

	minuteKey := now.Format("200601021504")
	if minuteKey != s.lastMinute {
		s.lastMinute = minuteKey
		s.runCronTasks(ctx, now)
	}
}

func (s *Scheduler) expirePlans(ctx context.Context, now int64) {
	plans, err := s.st.ListExpiredActivePlans(ctx, now)
	if err != nil {
		s.logger.Warn("查询过期套餐失败", "error", err)
		return
	}
	var affected []int64
	for _, p := range plans {
		servers, err := s.st.ClosePlan(ctx, p.ID, "expired", now)
		if err != nil {
			s.logger.Warn("停用过期套餐失败", "plan_id", p.ID, "error", err)
			continue
		}
		affected = append(affected, servers...)
		s.logger.Info("套餐已过期", "user_plan_id", p.ID, "user_id", p.UserID)
	}
	if len(affected) > 0 {
		s.push.MarkDirtyMany(affected)
	}
}

func (s *Scheduler) rolloverPlans(ctx context.Context, now time.Time) {
	plans, err := s.st.ListPeriodEndedPlans(ctx, now.Unix())
	if err != nil {
		s.logger.Warn("查询周期结束套餐失败", "error", err)
		return
	}
	loc := s.set.Location(ctx)
	mode := s.set.String(ctx, "plan.traffic_reset_mode")
	days := int(s.set.Int(ctx, "plan.traffic_reset_days"))
	for _, p := range plans {
		start, end := period.Next(now, mode, days, time.Unix(p.StartedAt, 0), loc)
		if err := s.st.RolloverPeriod(ctx, p.ID, start.Unix(), end.Unix(), now.Unix()); err != nil {
			s.logger.Warn("流量周期滚动失败", "user_plan_id", p.ID, "error", err)
		}
	}
}

func (s *Scheduler) runCronTasks(ctx context.Context, now time.Time) {
	loc := s.set.Location(ctx)
	local := now.In(loc)

	if s.matchCron(ctx, "log.cleanup_schedule", local) {
		s.cleanupLogs(ctx, now.Unix())
	}
	if s.matchCron(ctx, "backup.schedule", local) {
		if _, err := s.backup.Start("cron", "定时备份"); err != nil {
			s.logger.Warn("定时备份启动失败", "error", err)
		}
	}
}

func (s *Scheduler) matchCron(ctx context.Context, key string, t time.Time) bool {
	expr := s.set.String(ctx, key)
	sched, err := cronx.Parse(expr)
	if err != nil {
		return false
	}
	return sched.Match(t)
}

func (s *Scheduler) cleanupLogs(ctx context.Context, now int64) {
	pushDays := s.set.Int(ctx, "log.push_retention_days")
	subDays := s.set.Int(ctx, "sub.log_retention_days")
	if n, err := s.st.CleanupPushLogs(ctx, now-pushDays*86400); err != nil {
		s.logger.Warn("清理推送日志失败", "error", err)
	} else if n > 0 {
		s.logger.Info("清理推送日志", "rows", n)
	}
	if n, err := s.st.CleanupSubscriptionLogs(ctx, now-subDays*86400); err != nil {
		s.logger.Warn("清理订阅日志失败", "error", err)
	} else if n > 0 {
		s.logger.Info("清理订阅日志", "rows", n)
	}
}
