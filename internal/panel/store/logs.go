package store

import (
	"context"
	"database/sql"
	"strings"
)

func (s *Store) InsertPushLog(ctx context.Context, p *PushLog) error {
	if p.CreatedAt == 0 {
		p.CreatedAt = Now()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO push_logs
		(request_id, server_id, server_name, inbound_id, action, config_hash, result, http_status, duration_ms, message, error_detail, operator, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.RequestID, nullInt(p.ServerID), p.ServerName, nullInt(p.InboundID), p.Action, nullStr(p.ConfigHash),
		p.Result, nullInt(int64(p.HTTPStatus)), nullInt(p.DurationMS), nullStr(p.Message),
		nullStr(truncate(p.ErrorDetail, 2048)), p.Operator, p.CreatedAt)
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	return nil
}

type PushLogFilter struct {
	ServerID  int64
	InboundID int64
	Result    string
	From      int64
	To        int64
	Page      int
	PageSize  int
}

func (s *Store) ListPushLogs(ctx context.Context, f PushLogFilter) ([]*PushLog, int, error) {
	var where []string
	var args []any
	if f.ServerID > 0 {
		where = append(where, "server_id = ?")
		args = append(args, f.ServerID)
	}
	if f.InboundID > 0 {
		where = append(where, "inbound_id = ?")
		args = append(args, f.InboundID)
	}
	if f.Result != "" {
		where = append(where, "result = ?")
		args = append(args, f.Result)
	}
	if f.From > 0 {
		where = append(where, "created_at >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "created_at <= ?")
		args = append(args, f.To)
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM push_logs`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, size := normalizePage(f.Page, f.PageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT id, request_id, COALESCE(server_id,0), server_name, COALESCE(inbound_id,0),
		action, COALESCE(config_hash,''), result, COALESCE(http_status,0), COALESCE(duration_ms,0), COALESCE(message,''),
		COALESCE(error_detail,''), operator, created_at FROM push_logs`+cond+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*PushLog
	for rows.Next() {
		var p PushLog
		if err := rows.Scan(&p.ID, &p.RequestID, &p.ServerID, &p.ServerName, &p.InboundID, &p.Action, &p.ConfigHash,
			&p.Result, &p.HTTPStatus, &p.DurationMS, &p.Message, &p.ErrorDetail, &p.Operator, &p.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, &p)
	}
	return out, total, rows.Err()
}

func (s *Store) GetPushLog(ctx context.Context, id int64) (*PushLog, error) {
	var p PushLog
	err := s.db.QueryRowContext(ctx, `SELECT id, request_id, COALESCE(server_id,0), server_name, COALESCE(inbound_id,0),
		action, COALESCE(config_hash,''), result, COALESCE(http_status,0), COALESCE(duration_ms,0), COALESCE(message,''),
		COALESCE(error_detail,''), operator, created_at FROM push_logs WHERE id = ?`, id).
		Scan(&p.ID, &p.RequestID, &p.ServerID, &p.ServerName, &p.InboundID, &p.Action, &p.ConfigHash, &p.Result,
			&p.HTTPStatus, &p.DurationMS, &p.Message, &p.ErrorDetail, &p.Operator, &p.CreatedAt)
	if noRows(err) {
		return nil, ErrNotFound
	}
	return &p, err
}

func (s *Store) LatestPushLog(ctx context.Context, serverID int64) (*PushLog, error) {
	var p PushLog
	err := s.db.QueryRowContext(ctx, `SELECT id, request_id, COALESCE(server_id,0), server_name, COALESCE(inbound_id,0),
		action, COALESCE(config_hash,''), result, COALESCE(http_status,0), COALESCE(duration_ms,0), COALESCE(message,''),
		COALESCE(error_detail,''), operator, created_at FROM push_logs WHERE server_id = ? ORDER BY id DESC LIMIT 1`, serverID).
		Scan(&p.ID, &p.RequestID, &p.ServerID, &p.ServerName, &p.InboundID, &p.Action, &p.ConfigHash, &p.Result,
			&p.HTTPStatus, &p.DurationMS, &p.Message, &p.ErrorDetail, &p.Operator, &p.CreatedAt)
	if noRows(err) {
		return nil, ErrNotFound
	}
	return &p, err
}

func (s *Store) CountPushFailuresSince(ctx context.Context, since int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM push_logs WHERE result IN ('failed','timeout') AND created_at >= ?`, since).Scan(&n)
	return n, err
}

func (s *Store) CleanupPushLogs(ctx context.Context, before int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM push_logs WHERE created_at < ?`, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) InsertSubscriptionLog(ctx context.Context, p *SubscriptionLog) error {
	if p.CreatedAt == 0 {
		p.CreatedAt = Now()
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO subscription_logs
		(user_id, user_plan_id, token_hash, ip, user_agent, format, result, bytes_sent, created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		nullInt(p.UserID), nullInt(p.UserPlanID), p.TokenHash, p.IP, nullStr(truncate(p.UserAgent, 256)),
		nullStr(p.Format), p.Result, nullInt(p.BytesSent), p.CreatedAt)
	if err != nil {
		return err
	}
	p.ID, _ = res.LastInsertId()
	return nil
}

type SubscriptionLogFilter struct {
	UserID   int64
	Result   string
	From     int64
	To       int64
	Page     int
	PageSize int
}

func (s *Store) ListSubscriptionLogs(ctx context.Context, f SubscriptionLogFilter) ([]*SubscriptionLog, int, error) {
	var where []string
	var args []any
	if f.UserID > 0 {
		where = append(where, "user_id = ?")
		args = append(args, f.UserID)
	}
	if f.Result != "" {
		where = append(where, "result = ?")
		args = append(args, f.Result)
	}
	if f.From > 0 {
		where = append(where, "created_at >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "created_at <= ?")
		args = append(args, f.To)
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM subscription_logs`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, size := normalizePage(f.Page, f.PageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(user_id,0), COALESCE(user_plan_id,0), token_hash, ip,
		COALESCE(user_agent,''), COALESCE(format,''), result, COALESCE(bytes_sent,0), created_at
		FROM subscription_logs`+cond+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*SubscriptionLog
	for rows.Next() {
		var p SubscriptionLog
		if err := rows.Scan(&p.ID, &p.UserID, &p.UserPlanID, &p.TokenHash, &p.IP, &p.UserAgent, &p.Format,
			&p.Result, &p.BytesSent, &p.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, &p)
	}
	return out, total, rows.Err()
}

func (s *Store) CleanupSubscriptionLogs(ctx context.Context, before int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM subscription_logs WHERE created_at < ?`, before)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// GetSetting 读取单个设置项，不存在时返回空字符串。
func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if noRows(err) {
		return "", nil
	}
	return v, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings(key, value, updated_at) VALUES (?,?,?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, value, Now())
	return err
}

func (s *Store) ListSettings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *Store) GetWebDAV(ctx context.Context) (*WebDAVConfig, error) {
	var c WebDAVConfig
	var lastResult, lastErr sql.NullString
	var lastAt sql.NullInt64
	var enabled int
	err := s.db.QueryRowContext(ctx, `SELECT id, url, username, password_enc, remote_dir, enabled, retention_count,
		schedule, timeout_sec, last_backup_at, last_result, last_error, created_at, updated_at FROM webdav_config WHERE id = 1`).
		Scan(&c.ID, &c.URL, &c.Username, &c.PasswordEnc, &c.RemoteDir, &enabled, &c.RetentionCount, &c.Schedule,
			&c.TimeoutSec, &lastAt, &lastResult, &lastErr, &c.CreatedAt, &c.UpdatedAt)
	if noRows(err) {
		return &WebDAVConfig{ID: 1, RetentionCount: 7, Schedule: "0 3 * * *", TimeoutSec: 60, LastResult: "never"}, nil
	}
	if err != nil {
		return nil, err
	}
	c.Enabled = enabled == 1
	c.LastBackupAt = nzInt(lastAt)
	c.LastResult = nzStr(lastResult)
	c.LastError = nzStr(lastErr)
	return &c, nil
}

func (s *Store) SaveWebDAV(ctx context.Context, c *WebDAVConfig) error {
	now := Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO webdav_config
		(id, url, username, password_enc, remote_dir, enabled, retention_count, schedule, timeout_sec, created_at, updated_at)
		VALUES (1,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET url = excluded.url, username = excluded.username,
			password_enc = CASE WHEN excluded.password_enc = '' THEN webdav_config.password_enc ELSE excluded.password_enc END,
			remote_dir = excluded.remote_dir, enabled = excluded.enabled, retention_count = excluded.retention_count,
			schedule = excluded.schedule, timeout_sec = excluded.timeout_sec, updated_at = excluded.updated_at`,
		c.URL, c.Username, c.PasswordEnc, c.RemoteDir, boolInt(c.Enabled), c.RetentionCount, c.Schedule, c.TimeoutSec, now, now)
	return err
}

func (s *Store) UpdateWebDAVResult(ctx context.Context, result, errMsg string, at int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE webdav_config SET last_backup_at = ?, last_result = ?, last_error = ?, updated_at = ? WHERE id = 1`,
		at, result, nullStr(truncate(errMsg, 512)), Now())
	return err
}

func (s *Store) InsertBackupRecord(ctx context.Context, b *BackupRecord) error {
	now := Now()
	if b.StartedAt == 0 {
		b.StartedAt = now
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO backup_records
		(filename, size_bytes, sha256, trigger, status, encrypted, note, remote_path, local_path, started_at, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		b.Filename, nullInt(b.SizeBytes), nullStr(b.SHA256), b.Trigger, b.Status, boolInt(b.Encrypted),
		nullStr(b.Note), nullStr(b.RemotePath), nullStr(b.LocalPath), b.StartedAt, now)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	b.ID, _ = res.LastInsertId()
	b.CreatedAt = now
	return nil
}

func (s *Store) FinishBackupRecord(ctx context.Context, b *BackupRecord) error {
	_, err := s.db.ExecContext(ctx, `UPDATE backup_records SET status = ?, size_bytes = ?, sha256 = ?, remote_path = ?,
		local_path = ?, finished_at = ?, duration_ms = ?, error = ? WHERE id = ?`,
		b.Status, nullInt(b.SizeBytes), nullStr(b.SHA256), nullStr(b.RemotePath), nullStr(b.LocalPath),
		nullInt(b.FinishedAt), nullInt(b.DurationMS), nullStr(truncate(b.Error, 2048)), b.ID)
	return err
}

type BackupFilter struct {
	Status   string
	Page     int
	PageSize int
}

func (s *Store) ListBackupRecords(ctx context.Context, f BackupFilter) ([]*BackupRecord, int, error) {
	cond := ""
	var args []any
	if f.Status != "" {
		cond = " WHERE status = ?"
		args = append(args, f.Status)
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM backup_records`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, size := normalizePage(f.Page, f.PageSize)
	rows, err := s.db.QueryContext(ctx, `SELECT id, filename, COALESCE(size_bytes,0), COALESCE(sha256,''), trigger, status,
		encrypted, COALESCE(note,''), COALESCE(remote_path,''), COALESCE(local_path,''), started_at,
		COALESCE(finished_at,0), COALESCE(duration_ms,0), COALESCE(error,''), created_at
		FROM backup_records`+cond+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*BackupRecord
	for rows.Next() {
		var b BackupRecord
		var enc int
		if err := rows.Scan(&b.ID, &b.Filename, &b.SizeBytes, &b.SHA256, &b.Trigger, &b.Status, &enc, &b.Note,
			&b.RemotePath, &b.LocalPath, &b.StartedAt, &b.FinishedAt, &b.DurationMS, &b.Error, &b.CreatedAt); err != nil {
			return nil, 0, err
		}
		b.Encrypted = enc == 1
		out = append(out, &b)
	}
	return out, total, rows.Err()
}

func (s *Store) GetBackupRecord(ctx context.Context, id int64) (*BackupRecord, error) {
	var b BackupRecord
	var enc int
	err := s.db.QueryRowContext(ctx, `SELECT id, filename, COALESCE(size_bytes,0), COALESCE(sha256,''), trigger, status,
		encrypted, COALESCE(note,''), COALESCE(remote_path,''), COALESCE(local_path,''), started_at,
		COALESCE(finished_at,0), COALESCE(duration_ms,0), COALESCE(error,''), created_at
		FROM backup_records WHERE id = ?`, id).
		Scan(&b.ID, &b.Filename, &b.SizeBytes, &b.SHA256, &b.Trigger, &b.Status, &enc, &b.Note, &b.RemotePath,
			&b.LocalPath, &b.StartedAt, &b.FinishedAt, &b.DurationMS, &b.Error, &b.CreatedAt)
	if noRows(err) {
		return nil, ErrNotFound
	}
	b.Encrypted = enc == 1
	return &b, err
}

func (s *Store) GetBackupByFilename(ctx context.Context, filename string) (*BackupRecord, error) {
	var b BackupRecord
	var enc int
	err := s.db.QueryRowContext(ctx, `SELECT id, filename, COALESCE(size_bytes,0), COALESCE(sha256,''), trigger, status,
		encrypted, COALESCE(note,''), COALESCE(remote_path,''), COALESCE(local_path,''), started_at,
		COALESCE(finished_at,0), COALESCE(duration_ms,0), COALESCE(error,''), created_at
		FROM backup_records WHERE filename = ?`, filename).
		Scan(&b.ID, &b.Filename, &b.SizeBytes, &b.SHA256, &b.Trigger, &b.Status, &enc, &b.Note, &b.RemotePath,
			&b.LocalPath, &b.StartedAt, &b.FinishedAt, &b.DurationMS, &b.Error, &b.CreatedAt)
	if noRows(err) {
		return nil, ErrNotFound
	}
	b.Encrypted = enc == 1
	return &b, err
}

func (s *Store) DeleteBackupRecord(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM backup_records WHERE id = ?`, id)
	return err
}

func (s *Store) SetBackupLocalPath(ctx context.Context, id int64, path string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE backup_records SET local_path = ? WHERE id = ?`, nullStr(path), id)
	return err
}

// MarkStaleBackupsFailed 进程启动时把遗留 running 记录置为失败。
func (s *Store) MarkStaleBackupsFailed(ctx context.Context, msg string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE backup_records SET status = 'failed', error = ?, finished_at = ? WHERE status = 'running'`,
		msg, Now())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) ListBackupFilenames(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT filename FROM backup_records WHERE status = 'success' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) CreateInviteCode(ctx context.Context, c *InviteCode) error {
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO invite_codes(code, max_uses, used_count, enabled, expires_at, remark, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?)`, c.Code, c.MaxUses, c.UsedCount, boolInt(c.Enabled), nullInt(c.ExpiresAt), nullStr(c.Remark), now, now)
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

func (s *Store) ListInviteCodes(ctx context.Context) ([]*InviteCode, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, code, max_uses, used_count, enabled, COALESCE(expires_at,0), COALESCE(remark,''), created_at, updated_at
		FROM invite_codes ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*InviteCode
	for rows.Next() {
		var c InviteCode
		var enabled int
		if err := rows.Scan(&c.ID, &c.Code, &c.MaxUses, &c.UsedCount, &enabled, &c.ExpiresAt, &c.Remark, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Enabled = enabled == 1
		out = append(out, &c)
	}
	return out, rows.Err()
}

func (s *Store) DeleteInviteCode(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM invite_codes WHERE id = ?`, id)
	return err
}

// ConsumeInviteCode 校验并消费邀请码。
func (s *Store) ConsumeInviteCode(ctx context.Context, code string, now int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		var id int64
		var maxUses, used int
		var enabled int
		var expires sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT id, max_uses, used_count, enabled, expires_at FROM invite_codes WHERE code = ?`, code).
			Scan(&id, &maxUses, &used, &enabled, &expires)
		if noRows(err) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if enabled != 1 {
			return ErrConflict
		}
		if expires.Valid && expires.Int64 > 0 && expires.Int64 < now {
			return ErrConflict
		}
		if maxUses > 0 && used >= maxUses {
			return ErrConflict
		}
		_, err = tx.ExecContext(ctx, `UPDATE invite_codes SET used_count = used_count + 1, updated_at = ? WHERE id = ?`, now, id)
		return err
	})
}
