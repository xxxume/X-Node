package auth

import (
	"sync"
	"time"
)

// RateLimiter 是进程内令牌桶限流器，按 key（IP / token）计数。
// 面板单副本部署，进程内限流足够；重启后清零可接受。
type RateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	lastGC  time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{buckets: map[string]*bucket{}, lastGC: time.Now()}
}

// Allow 判断 key 在每分钟 perMin 次的限制下是否放行。
func (l *RateLimiter) Allow(key string, perMin int) bool {
	if perMin <= 0 {
		return true
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.gcLocked(now)
	b, ok := l.buckets[key]
	rate := float64(perMin) / 60.0
	if !ok {
		l.buckets[key] = &bucket{tokens: float64(perMin) - 1, last: now}
		return true
	}
	elapsed := now.Sub(b.last).Seconds()
	b.tokens += elapsed * rate
	if b.tokens > float64(perMin) {
		b.tokens = float64(perMin)
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (l *RateLimiter) gcLocked(now time.Time) {
	if now.Sub(l.lastGC) < 10*time.Minute {
		return
	}
	l.lastGC = now
	for k, b := range l.buckets {
		if now.Sub(b.last) > 10*time.Minute {
			delete(l.buckets, k)
		}
	}
}

// Lockout 按用户名统计登录失败次数并在达到阈值后锁定。
type Lockout struct {
	mu    sync.Mutex
	items map[string]*lockItem
}

type lockItem struct {
	failures    int
	lockedUntil time.Time
	last        time.Time
}

func NewLockout() *Lockout {
	return &Lockout{items: map[string]*lockItem{}}
}

// Check 返回锁定状态与剩余时间。
func (l *Lockout) Check(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	it, ok := l.items[key]
	if !ok {
		return false, 0
	}
	if time.Now().Before(it.lockedUntil) {
		return true, time.Until(it.lockedUntil)
	}
	return false, 0
}

// Failed 记录一次失败；达到阈值时返回锁定状态。
func (l *Lockout) Failed(key string, maxFailures int, lockFor time.Duration) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	it, ok := l.items[key]
	if !ok {
		it = &lockItem{}
		l.items[key] = it
	}
	it.failures++
	it.last = now
	if maxFailures > 0 && it.failures >= maxFailures {
		it.lockedUntil = now.Add(lockFor)
		it.failures = 0
		return true, lockFor
	}
	return false, 0
}

// Reset 在登录成功后清除失败记录。
func (l *Lockout) Reset(key string) {
	l.mu.Lock()
	delete(l.items, key)
	l.mu.Unlock()
}

// Cleanup 清理长时间未活动的记录。
func (l *Lockout) Cleanup(olderThan time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k, it := range l.items {
		if now.Sub(it.last) > olderThan && now.After(it.lockedUntil) {
			delete(l.items, k)
		}
	}
}
