package store

import (
	"context"
	"database/sql"
	"time"
)

// TrafficCounter 是 Agent 上报的单条累计计数。
type TrafficCounter struct {
	Tag      string `json:"tag"`
	Email    string `json:"email"`
	Uplink   int64  `json:"uplink"`
	Downlink int64  `json:"downlink"`
}

// TrafficApplyResult 是处理一次流量上报的结果。
type TrafficApplyResult struct {
	Accepted        int      `json:"accepted"`
	Unknown         []string `json:"unknown"`
	QuotaHits       []string `json:"quota_hits"`
	DepletedPlans   []int64  `json:"-"`
	AffectedServers []int64  `json:"-"`
	TotalDelta      int64    `json:"-"`
}

// TrafficPoint 是按天流量汇总。
type TrafficPoint struct {
	Day      string `json:"day"`
	Uplink   int64  `json:"uplink_bytes"`
	Downlink int64  `json:"downlink_bytes"`
	Total    int64  `json:"total_bytes"`
}

// ApplyTraffic 按差值扣减流量：
//   - 首次见到某 client 在当前周期的计数只建基线，不扣费；
//   - 本次累计小于基线视为 sing-box 重启，delta 取本次累计；
//   - 重复上报 delta=0，天然幂等；
//   - blockOverQuota 为 true 时，超量会把分配置为 depleted 并停用其凭据。
func (s *Store) ApplyTraffic(ctx context.Context, serverID int64, counters []TrafficCounter, now int64, grace int64, blockOverQuota bool) (*TrafficApplyResult, error) {
	res := &TrafficApplyResult{Unknown: []string{}, QuotaHits: []string{}}
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		for _, ct := range counters {
			var clientID, userID, planRef int64
			err := tx.QueryRowContext(ctx, `SELECT c.id, c.user_id, COALESCE(c.user_plan_id, 0)
				FROM clients c JOIN inbounds i ON i.id = c.inbound_id
				WHERE i.server_id = ? AND c.email_tag = ? LIMIT 1`, serverID, ct.Email).Scan(&clientID, &userID, &planRef)
			if noRows(err) {
				res.Unknown = append(res.Unknown, ct.Email)
				continue
			}
			if err != nil {
				return err
			}
			res.Accepted++

			// 优先使用当前生效分配；若已停用仍保留历史归属，用于记录但不扣费。
			var planID, limit, used, periodStart int64
			var status string
			hasPlan := false
			active := false
			err = tx.QueryRowContext(ctx, `SELECT id, status, traffic_limit_bytes, traffic_used_bytes, period_start
				FROM user_plans WHERE user_id = ? AND status = 'active' LIMIT 1`, userID).
				Scan(&planID, &status, &limit, &used, &periodStart)
			if err == nil {
				hasPlan = true
				active = true
			} else if !noRows(err) {
				return err
			} else if planRef > 0 {
				err = tx.QueryRowContext(ctx, `SELECT id, status, traffic_limit_bytes, traffic_used_bytes, period_start
					FROM user_plans WHERE id = ?`, planRef).Scan(&planID, &status, &limit, &used, &periodStart)
				if err == nil {
					hasPlan = true
				} else if !noRows(err) {
					return err
				}
			}
			if !hasPlan {
				periodStart = startOfMonth(now)
			}

			var rawUp, rawDown int64
			var recordID int64
			var delta, dUp, dDown int64
			err = tx.QueryRowContext(ctx, `SELECT id, raw_uplink, raw_downlink FROM traffic_records
				WHERE client_id = ? AND period_start = ?`, clientID, periodStart).Scan(&recordID, &rawUp, &rawDown)
			if noRows(err) {
				// 首次上报：只建基线，避免把历史累计计入本期。
				rec := TrafficRecord{
					ClientID: clientID, UserID: userID, UserPlanID: planID, ServerID: serverID,
					PeriodStart: periodStart, RawUplink: ct.Uplink, RawDownlink: ct.Downlink,
					LastReportAt: now, CreatedAt: now, UpdatedAt: now,
				}
				if err := insertTrafficRecord(ctx, tx, &rec); err != nil {
					return err
				}
			} else if err != nil {
				return err
			} else {
				dUp = ct.Uplink - rawUp
				if dUp < 0 {
					dUp = ct.Uplink
				}
				dDown = ct.Downlink - rawDown
				if dDown < 0 {
					dDown = ct.Downlink
				}
				delta = dUp + dDown
				if delta < 0 {
					delta = 0
				}
				_, err = tx.ExecContext(ctx, `UPDATE traffic_records SET
					uplink_bytes = uplink_bytes + ?, downlink_bytes = downlink_bytes + ?, total_bytes = total_bytes + ?,
					raw_uplink = ?, raw_downlink = ?, last_report_at = ?, updated_at = ? WHERE id = ?`,
					dUp, dDown, delta, ct.Uplink, ct.Downlink, now, now, recordID)
				if err != nil {
					return err
				}
			}

			if active {
				newUsed := used + delta
				_, err = tx.ExecContext(ctx, `UPDATE user_plans SET traffic_used_bytes = ?, updated_at = ? WHERE id = ?`,
					newUsed, now, planID)
				if err != nil {
					return err
				}
				if blockOverQuota && limit > 0 && newUsed >= limit+grace {
					if _, err := tx.ExecContext(ctx, `UPDATE user_plans SET status = 'depleted', ended_at = ?, updated_at = ? WHERE id = ? AND status = 'active'`,
						now, now, planID); err != nil {
						return err
					}
					if _, err := tx.ExecContext(ctx, `UPDATE clients SET enabled = 0, updated_at = ? WHERE user_plan_id = ?`, now, planID); err != nil {
						return err
					}
					res.DepletedPlans = append(res.DepletedPlans, planID)
					res.QuotaHits = append(res.QuotaHits, ct.Email)
					sids, err := serverIDsOfPlanTx(ctx, tx, planID)
					if err != nil {
						return err
					}
					res.AffectedServers = append(res.AffectedServers, sids...)
				}
			}

			if _, err := tx.ExecContext(ctx, `UPDATE clients SET last_traffic_at = ? WHERE id = ?`, now, clientID); err != nil {
				return err
			}
			if delta > 0 {
				day := time.Unix(now, 0).UTC().Format("2006-01-02")
				if _, err := tx.ExecContext(ctx, `INSERT INTO traffic_daily(user_id, day, uplink_bytes, downlink_bytes, total_bytes, updated_at)
					VALUES (?,?,?,?,?,?)
					ON CONFLICT(user_id, day) DO UPDATE SET
						uplink_bytes = uplink_bytes + excluded.uplink_bytes,
						downlink_bytes = downlink_bytes + excluded.downlink_bytes,
						total_bytes = total_bytes + excluded.total_bytes,
						updated_at = excluded.updated_at`,
					userID, day, dUp, dDown, delta, now); err != nil {
					return err
				}
			}
			res.TotalDelta += delta
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	res.AffectedServers = uniqueInt64(res.AffectedServers)
	return res, nil
}

func insertTrafficRecord(ctx context.Context, tx *sql.Tx, r *TrafficRecord) error {
	res, err := tx.ExecContext(ctx, `INSERT INTO traffic_records
		(client_id, user_id, user_plan_id, server_id, period_start, uplink_bytes, downlink_bytes, total_bytes,
		 raw_uplink, raw_downlink, last_report_at, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ClientID, r.UserID, nullInt(r.UserPlanID), r.ServerID, r.PeriodStart, r.UplinkBytes, r.DownlinkBytes,
		r.TotalBytes, r.RawUplink, r.RawDownlink, r.LastReportAt, r.CreatedAt, r.UpdatedAt)
	if err != nil {
		return err
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

func uniqueInt64(in []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(in))
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func startOfMonth(now int64) int64 {
	t := time.Unix(now, 0).UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()
}

func serverIDsOfPlanTx(ctx context.Context, tx *sql.Tx, planID int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT i.server_id FROM clients c JOIN inbounds i ON i.id = c.inbound_id WHERE c.user_plan_id = ?`, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// EnsureBaselinesForPlan 为分配下每个凭据建立新周期基线。
// 基线取该凭据最近一条流量记录的绝对计数；没有历史则以 0 兜底。
func (s *Store) EnsureBaselinesForPlan(ctx context.Context, tx *sql.Tx, planID, newStart, now int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT c.id, c.user_id, i.server_id FROM clients c
		JOIN inbounds i ON i.id = c.inbound_id WHERE c.user_plan_id = ?`, planID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type item struct{ clientID, userID, serverID int64 }
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.clientID, &it.userID, &it.serverID); err != nil {
			return err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, it := range items {
		var rawUp, rawDown int64
		err := tx.QueryRowContext(ctx, `SELECT raw_uplink, raw_downlink FROM traffic_records
			WHERE client_id = ? ORDER BY period_start DESC LIMIT 1`, it.clientID).Scan(&rawUp, &rawDown)
		if err != nil && !noRows(err) {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO traffic_records
			(client_id, user_id, user_plan_id, server_id, period_start, raw_uplink, raw_downlink, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(client_id, period_start) DO NOTHING`,
			it.clientID, it.userID, planID, it.serverID, newStart, rawUp, rawDown, now, now); err != nil {
			return err
		}
	}
	return nil
}

// RolloverPeriod 执行一个分配的流量周期滚动（不涉及配置推送）。
func (s *Store) RolloverPeriod(ctx context.Context, planID, newStart, newEnd, now int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.EnsureBaselinesForPlan(ctx, tx, planID, newStart, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE user_plans SET period_start = ?, period_end = ?, traffic_used_bytes = 0, updated_at = ?
			WHERE id = ? AND status = 'active'`, newStart, newEnd, now, planID)
		return err
	})
}

// ResetPlanCycle 重置周期与用量（续费 reset / 改套餐时使用）。
func (s *Store) ResetPlanCycle(ctx context.Context, p *UserPlan, newStart, newEnd, expiresAt, now int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if err := s.EnsureBaselinesForPlan(ctx, tx, p.ID, newStart, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE user_plans SET status = 'active', traffic_used_bytes = 0,
			period_start = ?, period_end = ?, expires_at = ?, ended_at = NULL, updated_at = ? WHERE id = ?`,
			newStart, newEnd, expiresAt, now, p.ID)
		return err
	})
}

// TrafficDaily 返回某用户最近若干天的流量。
func (s *Store) TrafficDaily(ctx context.Context, userID int64, fromDay, toDay string) ([]TrafficPoint, error) {
	var rows *sql.Rows
	var err error
	if userID > 0 {
		rows, err = s.db.QueryContext(ctx, `SELECT day, uplink_bytes, downlink_bytes, total_bytes FROM traffic_daily
			WHERE user_id = ? AND day BETWEEN ? AND ? ORDER BY day`, userID, fromDay, toDay)
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT day, SUM(uplink_bytes), SUM(downlink_bytes), SUM(total_bytes) FROM traffic_daily
			WHERE day BETWEEN ? AND ? GROUP BY day ORDER BY day`, fromDay, toDay)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TrafficPoint
	for rows.Next() {
		var p TrafficPoint
		if err := rows.Scan(&p.Day, &p.Uplink, &p.Downlink, &p.Total); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SumPlanTraffic 返回分配所有周期的累计流量（含已用与历史）。
func (s *Store) SumPlanTraffic(ctx context.Context, planID int64) (int64, error) {
	var n sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT SUM(total_bytes) FROM traffic_records WHERE user_plan_id = ?`, planID).Scan(&n)
	return nzInt(n), err
}
