package store

import (
	"context"
	"database/sql"
	"strings"
)

const serverColumns = `id, name, address, public_ip, region, agent_secret_enc, key_version, status, sync_state,
	last_seen_at, last_push_at, desired_hash, applied_hash, last_error, agent_version, singbox_version, remark, created_at, updated_at`

func scanServer(sc interface{ Scan(...any) error }) (*Server, error) {
	var s Server
	var region, lastError, agentVer, sbVer, remark, desired, applied sql.NullString
	var lastSeen, lastPush sql.NullInt64
	if err := sc.Scan(&s.ID, &s.Name, &s.Address, &s.PublicIP, &region, &s.AgentSecretEnc, &s.KeyVersion,
		&s.Status, &s.SyncState, &lastSeen, &lastPush, &desired, &applied, &lastError,
		&agentVer, &sbVer, &remark, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	s.Region = nzStr(region)
	s.LastSeenAt = nzInt(lastSeen)
	s.LastPushAt = nzInt(lastPush)
	s.DesiredHash = nzStr(desired)
	s.AppliedHash = nzStr(applied)
	s.LastError = nzStr(lastError)
	s.AgentVersion = nzStr(agentVer)
	s.SingboxVersion = nzStr(sbVer)
	s.Remark = nzStr(remark)
	return &s, nil
}

type ServerFilter struct {
	Q         string
	Status    string
	SyncState string
	Page      int
	PageSize  int
}

func (s *Store) ListServers(ctx context.Context, f ServerFilter) ([]*Server, int, error) {
	var where []string
	var args []any
	if f.Q != "" {
		where = append(where, "(name LIKE ? OR public_ip LIKE ? OR address LIKE ?)")
		like := "%" + f.Q + "%"
		args = append(args, like, like, like)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if f.SyncState != "" {
		where = append(where, "sync_state = ?")
		args = append(args, f.SyncState)
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM servers`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, size := normalizePage(f.Page, f.PageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT `+serverColumns+` FROM servers`+cond+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*Server
	for rows.Next() {
		srv, err := scanServer(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, srv)
	}
	return out, total, rows.Err()
}

// ListAllServers 返回全部机器（用于推送队列恢复与统计）。
func (s *Store) ListAllServers(ctx context.Context) ([]*Server, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+serverColumns+` FROM servers ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Server
	for rows.Next() {
		srv, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, srv)
	}
	return out, rows.Err()
}

func (s *Store) GetServer(ctx context.Context, id int64) (*Server, error) {
	srv, err := scanServer(s.db.QueryRowContext(ctx, `SELECT `+serverColumns+` FROM servers WHERE id = ?`, id))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return srv, err
}

func (s *Store) CreateServer(ctx context.Context, srv *Server) error {
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO servers
		(name, address, public_ip, region, agent_secret_enc, key_version, status, sync_state, remark, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		strings.TrimSpace(srv.Name), strings.TrimRight(srv.Address, "/"), srv.PublicIP, nullStr(srv.Region),
		srv.AgentSecretEnc, srv.KeyVersion, "unknown", "pending", nullStr(srv.Remark), now, now)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	srv.ID, _ = res.LastInsertId()
	srv.CreatedAt, srv.UpdatedAt = now, now
	return nil
}

func (s *Store) UpdateServer(ctx context.Context, srv *Server) error {
	_, err := s.db.ExecContext(ctx, `UPDATE servers SET name = ?, address = ?, public_ip = ?, region = ?, remark = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(srv.Name), strings.TrimRight(srv.Address, "/"), srv.PublicIP, nullStr(srv.Region), nullStr(srv.Remark), Now(), srv.ID)
	if isUniqueErr(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) DeleteServer(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM servers WHERE id = ?`, id)
	return err
}

func (s *Store) ListServersBySyncState(ctx context.Context, states ...string) ([]*Server, error) {
	if len(states) == 0 {
		return nil, nil
	}
	ph := make([]string, len(states))
	args := make([]any, len(states))
	for i, st := range states {
		ph[i] = "?"
		args[i] = st
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+serverColumns+` FROM servers WHERE sync_state IN (`+strings.Join(ph, ",")+`) ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Server
	for rows.Next() {
		srv, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, srv)
	}
	return out, rows.Err()
}

func (s *Store) SetServerSyncState(ctx context.Context, id int64, state, lastError string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE servers SET sync_state = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		state, nullStr(truncate(lastError, 512)), Now(), id)
	return err
}

func (s *Store) SetServerDesiredHash(ctx context.Context, id int64, hash string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE servers SET desired_hash = ?, updated_at = ? WHERE id = ?`, nullStr(hash), Now(), id)
	return err
}

func (s *Store) SetServerPushSuccess(ctx context.Context, id int64, appliedHash string) error {
	now := Now()
	_, err := s.db.ExecContext(ctx, `UPDATE servers SET applied_hash = ?, desired_hash = ?, sync_state = 'in_sync', last_error = NULL,
		last_push_at = ?, last_seen_at = ?, status = 'online', updated_at = ? WHERE id = ?`,
		nullStr(appliedHash), nullStr(appliedHash), now, now, now, id)
	return err
}

func (s *Store) UpdateServerHeartbeat(ctx context.Context, id int64, appliedHash, agentVersion, singboxVersion string, configMatches bool) error {
	now := Now()
	state := "pending"
	if configMatches {
		state = "in_sync"
	}
	_, err := s.db.ExecContext(ctx, `UPDATE servers SET status = 'online', last_seen_at = ?, applied_hash = ?,
		agent_version = ?, singbox_version = ?, updated_at = ?,
		sync_state = CASE WHEN sync_state = 'in_sync' THEN 'in_sync' ELSE ? END
		WHERE id = ?`,
		now, nullStr(appliedHash), nullStr(agentVersion), nullStr(singboxVersion), now, state, id)
	return err
}

func (s *Store) RotateServerKey(ctx context.Context, id int64, encrypted string, keyVersion int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE servers SET agent_secret_enc = ?, key_version = ?, updated_at = ? WHERE id = ?`,
		encrypted, keyVersion, Now(), id)
	return err
}

func (s *Store) MarkServersOffline(ctx context.Context, threshold int64) (int64, error) {
	now := Now()
	res, err := s.db.ExecContext(ctx, `UPDATE servers SET status = 'offline', updated_at = ?
		WHERE status = 'online' AND (last_seen_at IS NULL OR last_seen_at < ?)`, now, now-threshold)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// CountInboundsByServer 返回机器下节点数。
func (s *Store) CountInboundsByServer(ctx context.Context, serverID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbounds WHERE server_id = ?`, serverID).Scan(&n)
	return n, err
}

// serverExists 供内部校验使用。
func (s *Store) serverExists(ctx context.Context, id int64) bool {
	var one int
	return s.db.QueryRowContext(ctx, `SELECT 1 FROM servers WHERE id = ?`, id).Scan(&one) == nil
}
