package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	var u User
	var email, remark, lastIP, subToken, subEnc sql.NullString
	var lastLogin sql.NullInt64
	err := sc.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Status, &email,
		&u.TokenVersion, &subToken, &subEnc, &remark, &lastLogin, &lastIP, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, err
	}
	u.Email = nzStr(email)
	u.Remark = nzStr(remark)
	u.LastLoginIP = nzStr(lastIP)
	u.SubTokenHash = nzStr(subToken)
	u.SubTokenEnc = nzStr(subEnc)
	u.LastLoginAt = nzInt(lastLogin)
	return &u, nil
}

const userColumns = `id, username, password_hash, role, status, email, token_version, sub_token_hash, sub_token_enc,
	remark, last_login_at, last_login_ip, created_at, updated_at`

func (s *Store) CreateUser(ctx context.Context, u *User) error {
	now := Now()
	u.CreatedAt, u.UpdatedAt = now, now
	if u.Role == "" {
		u.Role = "user"
	}
	if u.Status == "" {
		u.Status = "active"
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO users
		(username, password_hash, role, status, email, token_version, sub_token_hash, sub_token_enc, remark, last_login_at, last_login_ip, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		u.Username, u.PasswordHash, u.Role, u.Status, nullStr(u.Email), u.TokenVersion,
		nullStr(u.SubTokenHash), nullStr(u.SubTokenEnc), nullStr(u.Remark), nullInt(u.LastLoginAt), nullStr(u.LastLoginIP), now, now)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	u.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) GetUserByID(ctx context.Context, id int64) (*User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id)
	u, err := scanUser(row)
	if noRows(err) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = ?`, username)
	u, err := scanUser(row)
	if noRows(err) {
		return nil, ErrNotFound
	}
	return u, err
}

func (s *Store) GetUserBySubTokenHash(ctx context.Context, hash string) (*User, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE sub_token_hash = ?`, hash)
	u, err := scanUser(row)
	if noRows(err) {
		return nil, ErrNotFound
	}
	return u, err
}

// UserFilter 用户列表筛选条件。
type UserFilter struct {
	Q        string
	Role     string
	Status   string
	HasPlan  *bool
	Page     int
	PageSize int
}

func (s *Store) ListUsers(ctx context.Context, f UserFilter) ([]*User, int, error) {
	var where []string
	var args []any
	if f.Q != "" {
		where = append(where, "(username LIKE ? OR email LIKE ?)")
		like := "%" + f.Q + "%"
		args = append(args, like, like)
	}
	if f.Role != "" {
		where = append(where, "role = ?")
		args = append(args, f.Role)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if f.HasPlan != nil {
		if *f.HasPlan {
			where = append(where, "EXISTS(SELECT 1 FROM user_plans p WHERE p.user_id = users.id AND p.status = 'active')")
		} else {
			where = append(where, "NOT EXISTS(SELECT 1 FROM user_plans p WHERE p.user_id = users.id AND p.status = 'active')")
		}
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, size := normalizePage(f.Page, f.PageSize)
	query := `SELECT ` + userColumns + ` FROM users` + cond + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.QueryContext(ctx, query, append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, u)
	}
	return out, total, rows.Err()
}

func (s *Store) UpdateUser(ctx context.Context, id int64, role, status, email, remark string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET role = ?, status = ?, email = ?, remark = ?, updated_at = ? WHERE id = ?`,
		role, status, nullStr(email), nullStr(remark), Now(), id)
	return err
}

func (s *Store) SetUserPassword(ctx context.Context, id int64, hash string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash = ?, token_version = token_version + 1, updated_at = ? WHERE id = ?`,
		hash, Now(), id)
	return err
}

func (s *Store) BumpTokenVersion(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET token_version = token_version + 1, updated_at = ? WHERE id = ?`, Now(), id)
	return err
}

func (s *Store) SetSubTokenHash(ctx context.Context, id int64, hash, enc string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET sub_token_hash = ?, sub_token_enc = ?, updated_at = ? WHERE id = ?`,
		nullStr(hash), nullStr(enc), Now(), id)
	return err
}

func (s *Store) MarkLogin(ctx context.Context, id int64, ip string) error {
	now := Now()
	_, err := s.db.ExecContext(ctx, `UPDATE users SET last_login_at = ?, last_login_ip = ?, updated_at = ? WHERE id = ?`, now, ip, now, id)
	return err
}

func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, id)
	if err != nil && isUniqueErr(err) {
		return ErrInUse
	}
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrInUse
	}
	return err
}

func (s *Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND status = 'active'`).Scan(&n)
	return n, err
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// GetUserCategories 返回用户被授权的节点分类。
func (s *Store) GetUserCategories(ctx context.Context, userID int64) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category_id FROM user_categories WHERE user_id = ? ORDER BY category_id`, userID)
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

// SetUserCategories 覆盖式设置用户分类授权。
func (s *Store) SetUserCategories(ctx context.Context, userID int64, categoryIDs []int64) error {
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM user_categories WHERE user_id = ?`, userID); err != nil {
			return err
		}
		for _, cid := range categoryIDs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO user_categories(user_id, category_id) VALUES (?, ?)`, userID, cid); err != nil {
				return err
			}
		}
		return nil
	})
}

func normalizePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 200 {
		size = 200
	}
	return page, size
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int64) any {
	if n == 0 {
		return nil
	}
	return n
}

// ValidateUsername 校验用户名规则（3-32 位，字母数字下划线）。
func ValidateUsername(name string) error {
	if len(name) < 3 || len(name) > 32 {
		return fmt.Errorf("用户名长度需为 3-32 个字符")
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return fmt.Errorf("用户名仅允许字母、数字、下划线和短横线")
	}
	return nil
}
