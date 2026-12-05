package store

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strings"
)

const endpointColumns = `id, inbound_id, host, port, remark, enabled, is_primary, created_at, updated_at`

func scanEndpoint(sc interface{ Scan(...any) error }) (*Endpoint, error) {
	var e Endpoint
	var remark sql.NullString
	var enabled, primary int
	if err := sc.Scan(&e.ID, &e.InboundID, &e.Host, &e.Port, &remark, &enabled, &primary, &e.CreatedAt, &e.UpdatedAt); err != nil {
		return nil, err
	}
	e.Remark = nzStr(remark)
	e.Enabled = enabled == 1
	e.IsPrimary = primary == 1
	return &e, nil
}

func (s *Store) ListEndpoints(ctx context.Context, inboundID int64) ([]*Endpoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+endpointColumns+` FROM inbound_endpoints WHERE inbound_id = ? ORDER BY is_primary DESC, id`, inboundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Endpoint
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) GetEndpoint(ctx context.Context, id int64) (*Endpoint, error) {
	e, err := scanEndpoint(s.db.QueryRowContext(ctx, `SELECT `+endpointColumns+` FROM inbound_endpoints WHERE id = ?`, id))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return e, err
}

// checkEndpointConflict 校验同一 host:port 是否已被其他启用入口占用。
// 面板不参与转发，但入口地址冲突仍视为配置错误。
func (s *Store) checkEndpointConflict(ctx context.Context, host string, port int, excludeID int64, enabled bool) error {
	if !enabled {
		return nil
	}
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM inbound_endpoints WHERE enabled = 1 AND host = ? AND port = ? AND id <> ? LIMIT 1`,
		host, port, excludeID).Scan(&id)
	if err == nil {
		return fmt.Errorf("%w: 入口 %s:%d 已被节点入口 #%d 使用", ErrConflict, host, port, id)
	}
	if noRows(err) {
		return nil
	}
	return err
}

func (s *Store) CreateEndpoint(ctx context.Context, e *Endpoint) error {
	if err := ValidateHostPort(e.Host, e.Port); err != nil {
		return err
	}
	if err := s.checkEndpointConflict(ctx, e.Host, e.Port, 0, e.Enabled); err != nil {
		return err
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var cnt int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbound_endpoints WHERE inbound_id = ? AND enabled = 1`, e.InboundID).Scan(&cnt); err != nil {
			return err
		}
		if cnt == 0 {
			e.IsPrimary = true
		}
		if e.IsPrimary {
			if _, err := tx.ExecContext(ctx, `UPDATE inbound_endpoints SET is_primary = 0 WHERE inbound_id = ?`, e.InboundID); err != nil {
				return err
			}
		}
		now := Now()
		res, err := tx.ExecContext(ctx, `INSERT INTO inbound_endpoints(inbound_id, host, port, remark, enabled, is_primary, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?)`, e.InboundID, e.Host, e.Port, nullStr(e.Remark), boolInt(e.Enabled), boolInt(e.IsPrimary), now, now)
		if err != nil {
			if isUniqueErr(err) {
				return ErrConflict
			}
			return err
		}
		e.ID, _ = res.LastInsertId()
		e.CreatedAt, e.UpdatedAt = now, now
		return nil
	})
}

func (s *Store) UpdateEndpoint(ctx context.Context, e *Endpoint) error {
	if err := ValidateHostPort(e.Host, e.Port); err != nil {
		return err
	}
	if err := s.checkEndpointConflict(ctx, e.Host, e.Port, e.ID, e.Enabled); err != nil {
		return err
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if e.IsPrimary && e.Enabled {
			if _, err := tx.ExecContext(ctx, `UPDATE inbound_endpoints SET is_primary = 0 WHERE inbound_id = ? AND id <> ?`, e.InboundID, e.ID); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE inbound_endpoints SET host = ?, port = ?, remark = ?, enabled = ?, is_primary = ?, updated_at = ? WHERE id = ?`,
			e.Host, e.Port, nullStr(e.Remark), boolInt(e.Enabled), boolInt(e.IsPrimary), Now(), e.ID)
		if err != nil {
			if isUniqueErr(err) {
				return ErrConflict
			}
			return err
		}
		// 禁用主入口后若仍有其他启用入口，自动提升最早的一条，保证始终有主入口。
		if !e.IsPrimary || !e.Enabled {
			var nextID int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM inbound_endpoints WHERE inbound_id = ? AND enabled = 1 AND is_primary = 1 LIMIT 1`, e.InboundID).Scan(&nextID)
			if noRows(err) {
				if err := tx.QueryRowContext(ctx, `SELECT id FROM inbound_endpoints WHERE inbound_id = ? AND enabled = 1 ORDER BY id LIMIT 1`, e.InboundID).Scan(&nextID); err == nil {
					_, err = tx.ExecContext(ctx, `UPDATE inbound_endpoints SET is_primary = 1 WHERE id = ?`, nextID)
					return err
				} else if noRows(err) {
					return nil
				} else {
					return err
				}
			}
			return err
		}
		return nil
	})
}

func (s *Store) DeleteEndpoint(ctx context.Context, id int64) error {
	e, err := s.GetEndpoint(ctx, id)
	if err != nil {
		return err
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM inbound_endpoints WHERE id = ?`, id); err != nil {
			return err
		}
		if e.IsPrimary {
			var nextID int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM inbound_endpoints WHERE inbound_id = ? AND enabled = 1 ORDER BY id LIMIT 1`, e.InboundID).Scan(&nextID)
			if err == nil {
				if _, err := tx.ExecContext(ctx, `UPDATE inbound_endpoints SET is_primary = 1 WHERE id = ?`, nextID); err != nil {
					return err
				}
			} else if !noRows(err) {
				return err
			}
		}
		return nil
	})
}

// ListEnabledEndpointsByInbound 返回入口列表（分享链接渲染用）。
func (s *Store) ListEnabledEndpointsByInbound(ctx context.Context, inboundID int64) ([]*Endpoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+endpointColumns+` FROM inbound_endpoints
		WHERE inbound_id = ? AND enabled = 1 ORDER BY is_primary DESC, id`, inboundID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Endpoint
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) CountEndpoints(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbound_endpoints`).Scan(&n)
	return n, err
}

// ValidateHostPort 校验入口地址与端口合法性。
func ValidateHostPort(host string, port int) error {
	host = strings.TrimSpace(host)
	if host == "" || len(host) > 253 {
		return fmt.Errorf("入口地址不能为空且长度不超过 253")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("端口必须在 1-65535 之间")
	}
	if strings.ContainsAny(host, " /\\?#@") {
		return fmt.Errorf("入口地址不能包含空格或 URL 特殊字符")
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	if host == "localhost" {
		return nil
	}
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if len(l) == 0 || len(l) > 63 {
			return fmt.Errorf("入口地址格式不合法")
		}
		if strings.HasPrefix(l, "-") || strings.HasSuffix(l, "-") {
			return fmt.Errorf("入口地址格式不合法")
		}
		for _, r := range l {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
				continue
			}
			return fmt.Errorf("入口地址仅允许字母、数字、点和短横线（IPv6 请直接填写地址）")
		}
	}
	return nil
}
