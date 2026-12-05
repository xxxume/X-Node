package store

import (
	"context"
)

const clientColumns = `id, inbound_id, user_id, COALESCE(user_plan_id,0), email_tag,
	COALESCE(uuid,''), COALESCE(password,''), COALESCE(flow,''), enabled, COALESCE(last_traffic_at,0), created_at, updated_at`

// clientColumnsPrefixed 是带表别名的列清单。
// 因为 COALESCE(..., ...) 内部含逗号，不能直接复用 prefixCols 的简单拆分逻辑。
const clientColumnsPrefixed = `c.id, c.inbound_id, c.user_id, COALESCE(c.user_plan_id,0), c.email_tag,
	COALESCE(c.uuid,''), COALESCE(c.password,''), COALESCE(c.flow,''), c.enabled, COALESCE(c.last_traffic_at,0), c.created_at, c.updated_at`

func scanClient(sc interface{ Scan(...any) error }) (*Client, error) {
	var c Client
	var enabled int
	if err := sc.Scan(&c.ID, &c.InboundID, &c.UserID, &c.UserPlanID, &c.EmailTag, &c.UUID, &c.Password,
		&c.Flow, &enabled, &c.LastTrafficAt, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	c.Enabled = enabled == 1
	return &c, nil
}

func (s *Store) CreateClient(ctx context.Context, c *Client) error {
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO clients(inbound_id, user_id, user_plan_id, email_tag, uuid, password, flow, enabled, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`,
		c.InboundID, c.UserID, nullInt(c.UserPlanID), c.EmailTag, nullStr(c.UUID), nullStr(c.Password),
		nullStr(c.Flow), boolInt(c.Enabled), now, now)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	c.ID, _ = res.LastInsertId()
	c.CreatedAt, c.UpdatedAt = now, now
	return nil
}

func (s *Store) GetClient(ctx context.Context, id int64) (*Client, error) {
	c, err := scanClient(s.db.QueryRowContext(ctx, `SELECT `+clientColumns+` FROM clients WHERE id = ?`, id))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Store) GetClientForUser(ctx context.Context, id, userID int64) (*Client, error) {
	c, err := scanClient(s.db.QueryRowContext(ctx, `SELECT `+clientColumns+` FROM clients WHERE id = ? AND user_id = ?`, id, userID))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Store) ListClientsByInbound(ctx context.Context, inboundID int64, onlyEnabled bool) ([]*Client, error) {
	q := `SELECT ` + clientColumnsPrefixed + `, u.username
		FROM clients c JOIN users u ON u.id = c.user_id WHERE c.inbound_id = ?`
	if onlyEnabled {
		q += ` AND c.enabled = 1`
	}
	q += ` ORDER BY c.id`
	rows, err := s.db.QueryContext(ctx, q, inboundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Client
	for rows.Next() {
		var c Client
		var enabled int
		if err := rows.Scan(&c.ID, &c.InboundID, &c.UserID, &c.UserPlanID, &c.EmailTag, &c.UUID, &c.Password,
			&c.Flow, &enabled, &c.LastTrafficAt, &c.CreatedAt, &c.UpdatedAt, &c.Username); err != nil {
			return nil, err
		}
		c.Enabled = enabled == 1
		out = append(out, &c)
	}
	return out, rows.Err()
}

func (s *Store) ListClientsByUser(ctx context.Context, userID int64) ([]*Client, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+clientColumnsPrefixed+`, u.username, i.name, srv.name
		FROM clients c JOIN users u ON u.id = c.user_id
		JOIN inbounds i ON i.id = c.inbound_id JOIN servers srv ON srv.id = i.server_id
		WHERE c.user_id = ? ORDER BY c.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Client
	for rows.Next() {
		var c Client
		var enabled int
		if err := rows.Scan(&c.ID, &c.InboundID, &c.UserID, &c.UserPlanID, &c.EmailTag, &c.UUID, &c.Password,
			&c.Flow, &enabled, &c.LastTrafficAt, &c.CreatedAt, &c.UpdatedAt, &c.Username, &c.InboundName, &c.ServerName); err != nil {
			return nil, err
		}
		c.Enabled = enabled == 1
		out = append(out, &c)
	}
	return out, rows.Err()
}

// ListVisibleClients 返回用户可见的凭据：分类授权 ∩ 节点启用 ∩ 分类启用 ∩ 入口启用。
// isAdmin 为 true 时跳过分类限制。
func (s *Store) ListVisibleClients(ctx context.Context, userID int64, isAdmin bool) ([]*Client, error) {
	admin := 0
	if isAdmin {
		admin = 1
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+clientColumnsPrefixed+`
		FROM clients c
		JOIN inbounds i ON i.id = c.inbound_id
		JOIN node_categories nc ON nc.id = i.node_category_id
		WHERE c.user_id = ? AND c.enabled = 1 AND i.enabled = 1
		  AND (? = 1 OR (i.node_category_id IN (SELECT category_id FROM user_categories WHERE user_id = ?) AND nc.enabled = 1))
		  AND EXISTS(SELECT 1 FROM inbound_endpoints e WHERE e.inbound_id = i.id AND e.enabled = 1)
		ORDER BY i.id`, userID, admin, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Client
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListEnabledClientsByInbound(ctx context.Context, inboundID int64) ([]*Client, error) {
	return s.ListClientsByInbound(ctx, inboundID, true)
}

func (s *Store) ListClientsByPlan(ctx context.Context, userPlanID int64) ([]*Client, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+clientColumns+` FROM clients WHERE user_plan_id = ? ORDER BY id`, userPlanID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Client
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListClientsByPlanForRollover(ctx context.Context, userPlanID int64) ([]*Client, error) {
	return s.ListClientsByPlan(ctx, userPlanID)
}

func (s *Store) UpdateClient(ctx context.Context, c *Client) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clients SET enabled = ?, flow = ?, updated_at = ? WHERE id = ?`,
		boolInt(c.Enabled), nullStr(c.Flow), Now(), c.ID)
	return err
}

func (s *Store) SetClientCredential(ctx context.Context, id int64, uuid, password string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clients SET uuid = ?, password = ?, updated_at = ? WHERE id = ?`,
		nullStr(uuid), nullStr(password), Now(), id)
	return err
}

func (s *Store) SetClientEnabled(ctx context.Context, id int64, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clients SET enabled = ?, updated_at = ? WHERE id = ?`, boolInt(enabled), Now(), id)
	return err
}

func (s *Store) DeleteClient(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM clients WHERE id = ?`, id)
	return err
}

func (s *Store) DisableClientsByPlan(ctx context.Context, planID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clients SET enabled = 0, updated_at = ? WHERE user_plan_id = ?`, Now(), planID)
	return err
}

func (s *Store) EnableClientsByPlan(ctx context.Context, planID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clients SET enabled = 1, updated_at = ? WHERE user_plan_id = ?`, Now(), planID)
	return err
}

func (s *Store) CountClientsByPlan(ctx context.Context, planID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM clients WHERE user_plan_id = ? AND enabled = 1`, planID).Scan(&n)
	return n, err
}

func (s *Store) CountClients(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM clients`).Scan(&n)
	return n, err
}

// GetClientByServerEmail 按机器 + email_tag 定位凭据（流量归因）。
func (s *Store) GetClientByServerEmail(ctx context.Context, serverID int64, email string) (*Client, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+clientColumnsPrefixed+`
		FROM clients c JOIN inbounds i ON i.id = c.inbound_id
		WHERE i.server_id = ? AND c.email_tag = ? LIMIT 1`, serverID, email)
	c, err := scanClient(row)
	if noRows(err) {
		return nil, ErrNotFound
	}
	return c, err
}

// TouchClientTraffic 更新最近上报时间。
func (s *Store) TouchClientTraffic(ctx context.Context, id int64, at int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clients SET last_traffic_at = ? WHERE id = ?`, at, id)
	return err
}

// DisableClientsOfUser 停用用户全部凭据。
func (s *Store) DisableClientsOfUser(ctx context.Context, userID int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE clients SET enabled = 0, updated_at = ? WHERE user_id = ?`, Now(), userID)
	return err
}

// ServerIDsByPlan 返回该分配关联的机器 ID（去重）。
func (s *Store) ServerIDsByPlan(ctx context.Context, planID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT i.server_id FROM clients c JOIN inbounds i ON i.id = c.inbound_id WHERE c.user_plan_id = ?`, planID)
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

// ServerIDsByInbounds 把节点 ID 集合转换为机器 ID 集合。
func (s *Store) ServerIDsByInbounds(ctx context.Context, inboundIDs []int64) ([]int64, error) {
	seen := map[int64]bool{}
	var out []int64
	for _, iid := range inboundIDs {
		in, err := s.GetInbound(ctx, iid)
		if err != nil {
			continue
		}
		if !seen[in.ServerID] {
			seen[in.ServerID] = true
			out = append(out, in.ServerID)
		}
	}
	return out, nil
}
