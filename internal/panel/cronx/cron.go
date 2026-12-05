package cronx

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule 是一个最小实现的 5 段 cron 表达式（分 时 日 月 周）。
// 支持 *、数字、逗号列表、a-b 范围、*/n 步长与 a-b/n。
type Schedule struct {
	minute, hour, dom, month, dow map[int]bool
	domStar, dowStar              bool
}

// Parse 解析 cron 表达式。
func Parse(expr string) (*Schedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron 表达式必须为 5 段（分 时 日 月 周）")
	}
	s := &Schedule{}
	var err error
	if s.minute, err = parseField(fields[0], 0, 59); err != nil {
		return nil, fmt.Errorf("分钟字段: %w", err)
	}
	if s.hour, err = parseField(fields[1], 0, 23); err != nil {
		return nil, fmt.Errorf("小时字段: %w", err)
	}
	if s.dom, err = parseField(fields[2], 1, 31); err != nil {
		return nil, fmt.Errorf("日期字段: %w", err)
	}
	if s.month, err = parseField(fields[3], 1, 12); err != nil {
		return nil, fmt.Errorf("月份字段: %w", err)
	}
	if s.dow, err = parseField(fields[4], 0, 6); err != nil {
		return nil, fmt.Errorf("星期字段: %w", err)
	}
	s.domStar = fields[2] == "*"
	s.dowStar = fields[4] == "*"
	return s, nil
}

func parseField(field string, min, max int) (map[int]bool, error) {
	out := map[int]bool{}
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("空字段")
		}
		step := 1
		if idx := strings.Index(part, "/"); idx >= 0 {
			v, err := strconv.Atoi(part[idx+1:])
			if err != nil || v <= 0 {
				return nil, fmt.Errorf("步长不合法: %s", part)
			}
			step = v
			part = part[:idx]
		}
		start, end := min, max
		if part != "*" {
			if idx := strings.Index(part, "-"); idx >= 0 {
				a, err1 := strconv.Atoi(part[:idx])
				b, err2 := strconv.Atoi(part[idx+1:])
				if err1 != nil || err2 != nil || a > b {
					return nil, fmt.Errorf("范围不合法: %s", part)
				}
				start, end = a, b
			} else {
				v, err := strconv.Atoi(part)
				if err != nil {
					return nil, fmt.Errorf("数值不合法: %s", part)
				}
				start, end = v, v
			}
		}
		if start < min || end > max {
			return nil, fmt.Errorf("取值超出范围 %d-%d: %s", min, max, part)
		}
		for v := start; v <= end; v += step {
			out[v] = true
		}
	}
	return out, nil
}

// Match 判断给定时间是否命中该表达式（精确到分钟）。
func (s *Schedule) Match(t time.Time) bool {
	if !s.minute[t.Minute()] || !s.hour[t.Hour()] || !s.month[int(t.Month())] {
		return false
	}
	domOK := s.dom[t.Day()]
	dowOK := s.dow[int(t.Weekday())]
	// 标准 cron：日与周字段有一个为 * 时按另一个匹配，否则两者都需满足。
	if s.domStar && s.dowStar {
		return true
	}
	if s.domStar {
		return dowOK
	}
	if s.dowStar {
		return domOK
	}
	return domOK && dowOK
}

// Next 返回 t 之后（含下一分钟）最近一次命中时间。
func (s *Schedule) Next(t time.Time) time.Time {
	t = t.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 366*24*60; i++ {
		if s.Match(t) {
			return t
		}
		t = t.Add(time.Minute)
	}
	return time.Time{}
}

// Validate 只校验表达式语法。
func Validate(expr string) error {
	_, err := Parse(expr)
	return err
}
