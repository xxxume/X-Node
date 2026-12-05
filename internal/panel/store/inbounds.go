package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const inboundColumns = `id, server_id, template_id, node_category_id, name, tag, protocol, listen, listen_port,
	tls_mode, params, enabled, remark, last_render_hash, last_render_at, last_push_hash, last_push_at,
	last_push_status, last_push_error, created_at, updated_at`

func scanInbound(sc interface{ Scan(...any) error }) (*Inbound, error) {
	var in Inbound
	var remark, renderHash, pushHash, pushErr sql.NullString
	var renderAt, pushAt sql.NullInt64
	var enabled int
	if err := sc.Scan(&in.ID, &in.ServerID, &in.TemplateID, &in.NodeCategoryID, &in.Name, &in.Tag, &in.Protocol,
		&in.Listen, &in.ListenPort, &in.TLSMode, &in.Params, &enabled, &remark, &renderHash, &renderAt,
		&pushHash, &pushAt, &in.LastPushStatus, &pushErr, &in.CreatedAt, &in.UpdatedAt); err != nil {
		return nil, err
	}
	in.Enabled = enabled == 1
	in.Remark = nzStr(remark)
	in.LastRenderHash = nzStr(renderHash)
	in.LastRenderAt = nzInt(renderAt)
	in.LastPushHash = nzStr(pushHash)
	in.LastPushAt = nzInt(pushAt)
	in.LastPushError = nzStr(pushErr)
	return &in, nil
}

type InboundFilter struct {
	Q          string
	ServerID   int64
	CategoryID int64
	Enabled    *bool
}

func (s *Store) ListInbounds(ctx context.Context, f InboundFilter) ([]*Inbound, error) {
	var where []string
	var args []any
	if f.Q != "" {
		where = append(where, "(i.name LIKE ? OR i.tag LIKE ?)")
		like := "%" + f.Q + "%"
		args = append(args, like, like)
	}
	if f.ServerID > 0 {
		where = append(where, "i.server_id = ?")
		args = append(args, f.ServerID)
	}
	if f.CategoryID > 0 {
		where = append(where, "i.node_category_id = ?")
		args = append(args, f.CategoryID)
	}
	if f.Enabled != nil {
		where = append(where, "i.enabled = ?")
		args = append(args, boolInt(*f.Enabled))
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	q := `SELECT ` + prefixCols("i", inboundColumns) + `,
		t.name, srv.name, c.name,
		(SELECT COUNT(*) FROM clients cl WHERE cl.inbound_id = i.id),
		(SELECT COUNT(*) FROM inbound_endpoints e WHERE e.inbound_id = i.id)
		FROM inbounds i
		JOIN templates t ON t.id = i.template_id
		JOIN servers srv ON srv.id = i.server_id
		JOIN node_categories c ON c.id = i.node_category_id` + cond + ` ORDER BY i.id DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Inbound
	for rows.Next() {
		in, err := scanInboundWithExtra(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func scanInboundWithExtra(sc interface{ Scan(...any) error }) (*Inbound, error) {
	var in Inbound
	var remark, renderHash, pushHash, pushErr sql.NullString
	var renderAt, pushAt sql.NullInt64
	var enabled int
	if err := sc.Scan(&in.ID, &in.ServerID, &in.TemplateID, &in.NodeCategoryID, &in.Name, &in.Tag, &in.Protocol,
		&in.Listen, &in.ListenPort, &in.TLSMode, &in.Params, &enabled, &remark, &renderHash, &renderAt,
		&pushHash, &pushAt, &in.LastPushStatus, &pushErr, &in.CreatedAt, &in.UpdatedAt,
		&in.TemplateName, &in.ServerName, &in.CategoryName, &in.ClientCount, &in.EndpointCount); err != nil {
		return nil, err
	}
	in.Enabled = enabled == 1
	in.Remark = nzStr(remark)
	in.LastRenderHash = nzStr(renderHash)
	in.LastRenderAt = nzInt(renderAt)
	in.LastPushHash = nzStr(pushHash)
	in.LastPushAt = nzInt(pushAt)
	in.LastPushError = nzStr(pushErr)
	return &in, nil
}

func prefixCols(prefix, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = prefix + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

func (s *Store) GetInbound(ctx context.Context, id int64) (*Inbound, error) {
	in, err := scanInbound(s.db.QueryRowContext(ctx, `SELECT `+inboundColumns+` FROM inbounds WHERE id = ?`, id))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return in, err
}

func (s *Store) CreateInbound(ctx context.Context, in *Inbound) error {
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO inbounds
		(server_id, template_id, node_category_id, name, tag, protocol, listen, listen_port, tls_mode, params, enabled, remark, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.ServerID, in.TemplateID, in.NodeCategoryID, strings.TrimSpace(in.Name), in.Tag, in.Protocol,
		in.Listen, in.ListenPort, in.TLSMode, defaultJSON(in.Params), boolInt(in.Enabled), nullStr(in.Remark), now, now)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	in.ID, _ = res.LastInsertId()
	in.CreatedAt, in.UpdatedAt = now, now
	return nil
}

func (s *Store) UpdateInbound(ctx context.Context, in *Inbound) error {
	_, err := s.db.ExecContext(ctx, `UPDATE inbounds SET template_id = ?, node_category_id = ?, name = ?, tag = ?, protocol = ?,
		listen = ?, listen_port = ?, tls_mode = ?, params = ?, enabled = ?, remark = ?, updated_at = ? WHERE id = ?`,
		in.TemplateID, in.NodeCategoryID, strings.TrimSpace(in.Name), in.Tag, in.Protocol, in.Listen, in.ListenPort,
		in.TLSMode, defaultJSON(in.Params), boolInt(in.Enabled), nullStr(in.Remark), Now(), in.ID)
	if isUniqueErr(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) SetInboundEnabled(ctx context.Context, id int64, enabled bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE inbounds SET enabled = ?, updated_at = ? WHERE id = ?`, boolInt(enabled), Now(), id)
	return err
}

func (s *Store) DeleteInbound(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM inbounds WHERE id = ?`, id)
	return err
}

func (s *Store) ListInboundsByServer(ctx context.Context, serverID int64, onlyEnabled bool) ([]*Inbound, error) {
	q := `SELECT ` + inboundColumns + ` FROM inbounds WHERE server_id = ?`
	if onlyEnabled {
		q += ` AND enabled = 1`
	}
	q += ` ORDER BY id`
	rows, err := s.db.QueryContext(ctx, q, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Inbound
	for rows.Next() {
		in, err := scanInbound(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) SetInboundPushResult(ctx context.Context, id int64, hash, status, errMsg string) error {
	now := Now()
	_, err := s.db.ExecContext(ctx, `UPDATE inbounds SET last_push_hash = ?, last_push_at = ?, last_push_status = ?, last_push_error = ?, updated_at = ? WHERE id = ?`,
		nullStr(hash), now, status, nullStr(truncate(errMsg, 2048)), now, id)
	return err
}

func (s *Store) SetInboundRenderInfo(ctx context.Context, ids []int64, hash string) error {
	now := Now()
	for _, id := range ids {
		if _, err := s.db.ExecContext(ctx, `UPDATE inbounds SET last_render_hash = ?, last_render_at = ?, updated_at = ? WHERE id = ?`,
			hash, now, now, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) CountInbounds(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbounds`).Scan(&n)
	return n, err
}

// InboundConflict 在写入前检查同一机器内 tag 与监听地址端口冲突。
func (s *Store) InboundConflict(ctx context.Context, serverID int64, tag, listen string, port int, excludeID int64) error {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM inbounds WHERE server_id = ? AND tag = ? AND id <> ? LIMIT 1`,
		serverID, tag, excludeID).Scan(&id)
	if err == nil {
		return fmt.Errorf("%w: 同一机器内 inbound tag 已存在", ErrConflict)
	}
	if !noRows(err) {
		return err
	}
	err = s.db.QueryRowContext(ctx, `SELECT id FROM inbounds WHERE server_id = ? AND listen = ? AND listen_port = ? AND id <> ? LIMIT 1`,
		serverID, listen, port, excludeID).Scan(&id)
	if err == nil {
		return fmt.Errorf("%w: 同一机器内监听地址 %s:%d 已被占用", ErrConflict, listen, port)
	}
	if noRows(err) {
		return nil
	}
	return err
}

// ServerInboundIDs 返回机器下全部节点 ID。
func (s *Store) ServerInboundIDs(ctx context.Context, serverID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM inbounds WHERE server_id = ?`, serverID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func defaultJSON(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "{}"
	}
	return s
}
