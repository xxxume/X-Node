package store

import (
	"context"
	"database/sql"
	"strings"
)

const templateColumns = `id, name, protocol, content, share_link, client_content, description, version, enabled, is_builtin, created_at, updated_at`

func scanTemplate(sc interface{ Scan(...any) error }) (*Template, error) {
	var t Template
	var share, clientContent, desc sql.NullString
	var enabled, builtin int
	if err := sc.Scan(&t.ID, &t.Name, &t.Protocol, &t.Content, &share, &clientContent, &desc,
		&t.Version, &enabled, &builtin, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, err
	}
	t.ShareLink = nzStr(share)
	t.ClientContent = nzStr(clientContent)
	t.Description = nzStr(desc)
	t.Enabled = enabled == 1
	t.IsBuiltin = builtin == 1
	return &t, nil
}

type TemplateFilter struct {
	Q        string
	Protocol string
	Enabled  *bool
}

func (s *Store) ListTemplates(ctx context.Context, f TemplateFilter) ([]*Template, error) {
	var where []string
	var args []any
	if f.Q != "" {
		where = append(where, "name LIKE ?")
		args = append(args, "%"+f.Q+"%")
	}
	if f.Protocol != "" {
		where = append(where, "protocol = ?")
		args = append(args, f.Protocol)
	}
	if f.Enabled != nil {
		where = append(where, "enabled = ?")
		args = append(args, boolInt(*f.Enabled))
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+templateColumns+` FROM templates`+cond+` ORDER BY is_builtin DESC, id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Template
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetTemplate(ctx context.Context, id int64) (*Template, error) {
	t, err := scanTemplate(s.db.QueryRowContext(ctx, `SELECT `+templateColumns+` FROM templates WHERE id = ?`, id))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return t, err
}

func (s *Store) CreateTemplate(ctx context.Context, t *Template) error {
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO templates
		(name, protocol, content, share_link, client_content, description, version, enabled, is_builtin, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		strings.TrimSpace(t.Name), t.Protocol, t.Content, t.ShareLink, nullStr(t.ClientContent),
		nullStr(t.Description), 1, boolInt(t.Enabled), boolInt(t.IsBuiltin), now, now)
	if err != nil {
		if isUniqueErr(err) {
			return ErrConflict
		}
		return err
	}
	t.ID, _ = res.LastInsertId()
	t.Version = 1
	t.CreatedAt, t.UpdatedAt = now, now
	return nil
}

// UpdateTemplate 更新模板并递增版本号。
func (s *Store) UpdateTemplate(ctx context.Context, t *Template) error {
	_, err := s.db.ExecContext(ctx, `UPDATE templates SET name = ?, protocol = ?, content = ?, share_link = ?, client_content = ?,
		description = ?, enabled = ?, version = version + 1, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(t.Name), t.Protocol, t.Content, t.ShareLink, nullStr(t.ClientContent),
		nullStr(t.Description), boolInt(t.Enabled), Now(), t.ID)
	if isUniqueErr(err) {
		return ErrConflict
	}
	return err
}

func (s *Store) DeleteTemplate(ctx context.Context, id int64) error {
	n, err := s.CountInboundsByTemplate(ctx, id)
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM templates WHERE id = ?`, id)
	if err != nil && strings.Contains(err.Error(), "FOREIGN KEY") {
		return ErrInUse
	}
	return err
}

func (s *Store) CountInboundsByTemplate(ctx context.Context, id int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM inbounds WHERE template_id = ?`, id).Scan(&n)
	return n, err
}

// UpsertBuiltinTemplate 仅在缺失时写入内置模板，不覆盖管理员对内置模板的修改。
func (s *Store) UpsertBuiltinTemplate(ctx context.Context, t *Template) error {
	now := Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO templates
		(name, protocol, content, share_link, client_content, description, version, enabled, is_builtin, created_at, updated_at)
		VALUES (?,?,?,?,?,?,1,1,1,?,?)
		ON CONFLICT(name) DO NOTHING`,
		t.Name, t.Protocol, t.Content, t.ShareLink, nullStr(t.ClientContent), nullStr(t.Description), now, now)
	return err
}

func (s *Store) CountTemplates(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM templates`).Scan(&n)
	return n, err
}
