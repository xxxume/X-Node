package period

import "time"

// Next 根据设置计算一个流量周期的终点。
//   - monthly：下一个自然月 1 号 00:00；
//   - assign_day：下个月与分配日同一天（自动裁剪到月末）；
//   - fixed_days：从 from 起固定天数。
func Next(from time.Time, mode string, days int, startedAt time.Time, loc *time.Location) (time.Time, time.Time) {
	if loc == nil {
		loc = time.Local
	}
	start := from.In(loc)
	switch mode {
	case "assign_day":
		day := startedAt.In(loc).Day()
		end := nextMonthDay(start, day, loc)
		return start, end
	case "fixed_days":
		if days <= 0 {
			days = 30
		}
		return start, start.AddDate(0, 0, days)
	default: // monthly
		firstNext := time.Date(start.Year(), start.Month()+1, 1, 0, 0, 0, 0, loc)
		return start, firstNext
	}
}

func nextMonthDay(from time.Time, day int, loc *time.Location) time.Time {
	y, m := from.Year(), from.Month()+1
	if m > 12 {
		y++
		m = 1
	}
	last := time.Date(y, m+1, 0, 0, 0, 0, 0, loc).Day()
	if day > last {
		day = last
	}
	end := time.Date(y, m, day, 0, 0, 0, 0, loc)
	if !end.After(from) {
		// 理论上不会发生，但防御时钟回拨或同日分配。
		end = end.AddDate(0, 1, 0)
	}
	return end
}
