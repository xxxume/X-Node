package store

import (
	"context"
	"database/sql"
	"strings"
)

const planColumns = `id, name, description, traffic_limit_bytes, duration_days, device_limit, rate_limit_mbps, price_cents, enabled, sort_order, created_at, updated_at`

func scanPlan(sc interface{ Scan(...any) error }) (*Plan, error) {
	var p Plan
	var desc sql.NullString
	var rateLimit sql.NullInt64
	var enabled int
	if err := sc.Scan(&p.ID, &p.Name, &desc, &p.TrafficLimitBytes, &p.DurationDays, &p.DeviceLimit,
		&rateLimit, &p.PriceCents, &enabled, &p.SortOrder, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, err
	}
	p.Description = nzStr(desc)
	p.RateLimitMbps = int(nzInt(rateLimit))
	p.Enabled = enabled == 1
	return &p, nil
}

func (s *Store) ListPlans(ctx context.Context, includeDisabled bool) ([]*Plan, error) {
	q := `SELECT ` + planColumns + ` FROM plans`
	if !includeDisabled {
		q += ` WHERE enabled = 1`
	}
	q += ` ORDER BY sort_order, id`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Plan
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetPlan(ctx context.Context, id int64) (*Plan, error) {
	p, err := scanPlan(s.db.QueryRowContext(ctx, `SELECT `+planColumns+` FROM plans WHERE id = ?`, id))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return p, err
}

func (s *Store) CreatePlan(ctx context.Context, p *Plan) error {
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO plans
		(name, description, traffic_limit_bytes, duration_days, device_limit, rate_limit_mbps, price_cents, enabled, sort_order, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		strings.TrimSpace(p.Name), nullStr(p.Description), p.TrafficLimitBytes, p.DurationDays, p.DeviceLimit,
		nullInt(int64(p.RateLimitMbps)), p.PriceCents, boolInt(p.Enabled), p.SortOrder, now, now)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	p.ID, _ = res.LastInsertId()
	p.CreatedAt, p.UpdatedAt = now, now
	return nil
}

func (s *Store) UpdatePlan(ctx context.Context, p *Plan) error {
	_, err := s.db.ExecContext(ctx, `UPDATE plans SET name = ?, description = ?, traffic_limit_bytes = ?, duration_days = ?,
		device_limit = ?, rate_limit_mbps = ?, price_cents = ?, enabled = ?, sort_order = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(p.Name), nullStr(p.Description), p.TrafficLimitBytes, p.DurationDays, p.DeviceLimit,
		nullInt(int64(p.RateLimitMbps)), p.PriceCents, boolInt(p.Enabled), p.SortOrder, Now(), p.ID)
	if isUniqueErr(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) DeletePlan(ctx context.Context, id int64) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_plans WHERE plan_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM plans WHERE id = ?`, id)
	return err
}

func (s *Store) CountPlanAssignments(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_plans WHERE plan_id = ? AND status = 'active'`, id).Scan(&n)
	return n, err
}

const userPlanColumns = `id, user_id, plan_id, status, traffic_limit_bytes, traffic_used_bytes, period_start, period_end,
	expires_at, started_at, ended_at, remark, created_at, updated_at`

func scanUserPlan(sc interface{ Scan(...any) error }) (*UserPlan, error) {
	var p UserPlan
	var ended sql.NullInt64
	var remark sql.NullString
	if err := sc.Scan(&p.ID, &p.UserID, &p.PlanID, &p.Status, &p.TrafficLimitBytes, &p.TrafficUsedBytes,
		&p.PeriodStart, &p.PeriodEnd, &p.ExpiresAt, &p.StartedAt, &ended, &remark, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, err
	}
	p.EndedAt = nzInt(ended)
	p.Remark = nzStr(remark)
	return &p, nil
}

func (s *Store) GetActiveUserPlan(ctx context.Context, userID int64) (*UserPlan, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+prefixCols("p", userPlanColumns)+`, pl.name, pl.enabled, u.username
		FROM user_plans p JOIN plans pl ON pl.id = p.plan_id JOIN users u ON u.id = p.user_id
		WHERE p.user_id = ? AND p.status = 'active' LIMIT 1`, userID)
	var p UserPlan
	var ended sql.NullInt64
	var remark sql.NullString
	var planEnabled int
	if err := row.Scan(&p.ID, &p.UserID, &p.PlanID, &p.Status, &p.TrafficLimitBytes, &p.TrafficUsedBytes,
		&p.PeriodStart, &p.PeriodEnd, &p.ExpiresAt, &p.StartedAt, &ended, &remark, &p.CreatedAt, &p.UpdatedAt,
		&p.PlanName, &planEnabled, &p.Username); err != nil {
		if noRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.EndedAt = nzInt(ended)
	p.Remark = nzStr(remark)
	p.PlanEnabled = planEnabled == 1
	return &p, nil
}

func (s *Store) GetUserPlan(ctx context.Context, id int64) (*UserPlan, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+prefixCols("p", userPlanColumns)+`, pl.name, pl.enabled, u.username
		FROM user_plans p JOIN plans pl ON pl.id = p.plan_id JOIN users u ON u.id = p.user_id WHERE p.id = ?`, id)
	var p UserPlan
	var ended sql.NullInt64
	var remark sql.NullString
	var planEnabled int
	if err := row.Scan(&p.ID, &p.UserID, &p.PlanID, &p.Status, &p.TrafficLimitBytes, &p.TrafficUsedBytes,
		&p.PeriodStart, &p.PeriodEnd, &p.ExpiresAt, &p.StartedAt, &ended, &remark, &p.CreatedAt, &p.UpdatedAt,
		&p.PlanName, &planEnabled, &p.Username); err != nil {
		if noRows(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	p.EndedAt = nzInt(ended)
	p.Remark = nzStr(remark)
	p.PlanEnabled = planEnabled == 1
	return &p, nil
}

func (s *Store) ListUserPlans(ctx context.Context, userID int64, onlyActive bool) ([]*UserPlan, error) {
	q := `SELECT ` + prefixCols("p", userPlanColumns) + `, pl.name, pl.enabled, u.username
		FROM user_plans p JOIN plans pl ON pl.id = p.plan_id JOIN users u ON u.id = p.user_id WHERE p.user_id = ?`
	if onlyActive {
		q += ` AND p.status = 'active'`
	}
	q += ` ORDER BY p.id DESC`
	rows, err := s.db.QueryContext(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UserPlan
	for rows.Next() {
		var p UserPlan
		var ended sql.NullInt64
		var remark sql.NullString
		var planEnabled int
		if err := rows.Scan(&p.ID, &p.UserID, &p.PlanID, &p.Status, &p.TrafficLimitBytes, &p.TrafficUsedBytes,
			&p.PeriodStart, &p.PeriodEnd, &p.ExpiresAt, &p.StartedAt, &ended, &remark, &p.CreatedAt, &p.UpdatedAt,
			&p.PlanName, &planEnabled, &p.Username); err != nil {
			return nil, err
		}
		p.EndedAt = nzInt(ended)
		p.Remark = nzStr(remark)
		p.PlanEnabled = planEnabled == 1
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (s *Store) CreateUserPlan(ctx context.Context, p *UserPlan) error {
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO user_plans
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
	p.CreatedAt, p.UpdatedAt = now, now
	return nil
}

func (s *Store) UpdateUserPlan(ctx context.Context, p *UserPlan) error {
	_, err := s.db.ExecContext(ctx, `UPDATE user_plans SET plan_id = ?, status = ?, traffic_limit_bytes = ?, traffic_used_bytes = ?,
		period_start = ?, period_end = ?, expires_at = ?, ended_at = ?, remark = ?, updated_at = ? WHERE id = ?`,
		p.PlanID, p.Status, p.TrafficLimitBytes, p.TrafficUsedBytes, p.PeriodStart, p.PeriodEnd, p.ExpiresAt,
		nullInt(p.EndedAt), nullStr(p.Remark), Now(), p.ID)
	return err
}

// ListExpiredActivePlans 查询已到期的生效分配。
func (s *Store) ListExpiredActivePlans(ctx context.Context, now int64) ([]*UserPlan, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userPlanColumns+` FROM user_plans WHERE status = 'active' AND expires_at <= ?`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UserPlan
	for rows.Next() {
		p, err := scanUserPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListPeriodEndedPlans 查询流量周期已结束的生效分配。
func (s *Store) ListPeriodEndedPlans(ctx context.Context, now int64) ([]*UserPlan, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userPlanColumns+` FROM user_plans WHERE status = 'active' AND period_end <= ?`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UserPlan
	for rows.Next() {
		p, err := scanUserPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CountActivePlans(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_plans WHERE status = 'active'`).Scan(&n)
	return n, err
}

// ClosePlan 把分配置为过期/取消/超额，停用其全部凭据，并返回受影响的机器。
func (s *Store) ClosePlan(ctx context.Context, planID int64, status string, now int64) ([]int64, error) {
	var servers []int64
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE user_plans SET status = ?, ended_at = ?, updated_at = ? WHERE id = ? AND status = 'active'`,
			status, now, now, planID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE clients SET enabled = 0, updated_at = ? WHERE user_plan_id = ?`, now, planID); err != nil {
			return err
		}
		servers, err = serverIDsOfPlanTx(ctx, tx, planID)
		return err
	})
	return servers, err
}

func (s *Store) CountExpiringPlans(ctx context.Context, from, to int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_plans WHERE status = 'active' AND expires_at BETWEEN ? AND ?`, from, to).Scan(&n)
	return n, err
}

// ListExpiringPlans 返回即将到期的分配（带用户名与套餐名）。
func (s *Store) ListExpiringPlans(ctx context.Context, from, to int64) ([]*UserPlan, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+prefixCols("p", userPlanColumns)+`, pl.name, pl.enabled, u.username
		FROM user_plans p JOIN plans pl ON pl.id = p.plan_id JOIN users u ON u.id = p.user_id
		WHERE p.status = 'active' AND p.expires_at BETWEEN ? AND ? ORDER BY p.expires_at`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*UserPlan
	for rows.Next() {
		var p UserPlan
		var ended sql.NullInt64
		var remark sql.NullString
		var planEnabled int
		if err := rows.Scan(&p.ID, &p.UserID, &p.PlanID, &p.Status, &p.TrafficLimitBytes, &p.TrafficUsedBytes,
			&p.PeriodStart, &p.PeriodEnd, &p.ExpiresAt, &p.StartedAt, &ended, &remark, &p.CreatedAt, &p.UpdatedAt,
			&p.PlanName, &planEnabled, &p.Username); err != nil {
			return nil, err
		}
		p.EndedAt = nzInt(ended)
		p.Remark = nzStr(remark)
		p.PlanEnabled = planEnabled == 1
		out = append(out, &p)
	}
	return out, rows.Err()
}
