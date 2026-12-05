package store

import (
	"context"
	"database/sql"
)

// AssignUserPlan 在一个事务内创建套餐分配并写入/复用凭据。
func (s *Store) AssignUserPlan(ctx context.Context, p *UserPlan, clients []*Client) error {
	now := Now()
	p.CreatedAt, p.UpdatedAt = now, now
	if p.Status == "" {
		p.Status = "active"
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO user_plans
			(user_id, plan_id, status, traffic_limit_bytes, traffic_used_bytes, period_start, period_end, expires_at, started_at, remark, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.UserID, p.PlanID, p.Status, p.TrafficLimitBytes, p.TrafficUsedBytes, p.PeriodStart, p.PeriodEnd,
			p.ExpiresAt, p.StartedAt, nullStr(p.Remark), now, now)
		if err != nil {
			if isUniqueErr(err) {
				return ErrConflict
			}
			return err
		}
		p.ID, _ = res.LastInsertId()
		for _, c := range clients {
			_, err := tx.ExecContext(ctx, `INSERT INTO clients
				(inbound_id, user_id, user_plan_id, email_tag, uuid, password, flow, enabled, created_at, updated_at)
				VALUES (?,?,?,?,?,?,?,1,?,?)
				ON CONFLICT(inbound_id, user_id) DO UPDATE SET user_plan_id = excluded.user_plan_id, enabled = 1, updated_at = excluded.updated_at`,
				c.InboundID, c.UserID, p.ID, c.EmailTag, nullStr(c.UUID), nullStr(c.Password), nullStr(c.Flow), now, now)
			if err != nil {
				return err
			}
			c.UserPlanID = p.ID
		}
		return nil
	})
}

// GetClientByInboundUser 查询某用户在某个节点下的凭据。
func (s *Store) GetClientByInboundUser(ctx context.Context, inboundID, userID int64) (*Client, error) {
	c, err := scanClient(s.db.QueryRowContext(ctx, `SELECT `+clientColumns+` FROM clients WHERE inbound_id = ? AND user_id = ?`, inboundID, userID))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return c, err
}

// AttachClientToPlan 复用已有凭据并挂到新分配。
func (s *Store) AttachClientToPlan(ctx context.Context, clientID, planID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clients SET user_plan_id = ?, enabled = 1, updated_at = ? WHERE id = ?`, planID, Now(), clientID)
	return err
}

// ServerIDsByUser 返回用户凭据所在的机器。
func (s *Store) ServerIDsByUser(ctx context.Context, userID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT i.server_id FROM clients c JOIN inbounds i ON i.id = c.inbound_id WHERE c.user_id = ?`, userID)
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

// ServerCounts 统计机器在线状态与同步状态。
func (s *Store) ServerCounts(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	rows, err := s.db.QueryContext(ctx, `SELECT status, sync_state, COUNT(*) FROM servers GROUP BY status, sync_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status, sync string
		var n int
		if err := rows.Scan(&status, &sync, &n); err != nil {
			return nil, err
		}
		out["status:"+status] += n
		out["sync:"+sync] += n
	}
	return out, rows.Err()
}

// TrafficDailyTotal 返回指定日期全站流量。
func (s *Store) TrafficDailyTotal(ctx context.Context, day string) (TrafficPoint, error) {
	var p TrafficPoint
	p.Day = day
	var up, down, total sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT SUM(uplink_bytes), SUM(downlink_bytes), SUM(total_bytes) FROM traffic_daily WHERE day = ?`, day).
		Scan(&up, &down, &total)
	p.Uplink, p.Downlink, p.Total = nzInt(up), nzInt(down), nzInt(total)
	return p, err
}

// DeleteUserCascade 删除用户及其凭据、套餐分配，返回受影响的机器。
func (s *Store) DeleteUserCascade(ctx context.Context, userID int64) ([]int64, error) {
	var servers []int64
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT i.server_id FROM clients c JOIN inbounds i ON i.id = c.inbound_id WHERE c.user_id = ?`, userID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			servers = append(servers, id)
		}
		rows.Close()
		if _, err := tx.ExecContext(ctx, `DELETE FROM clients WHERE user_id = ?`, userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_plans WHERE user_id = ?`, userID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)
		return err
	})
	return servers, err
}
