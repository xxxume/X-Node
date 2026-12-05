package store

import (
	"context"
	"database/sql"
	"strings"
)

const categoryColumns = `id, name, sort_order, remark, enabled, is_default, created_at, updated_at`

func scanCategory(sc interface{ Scan(...any) error }) (*NodeCategory, error) {
	var c NodeCategory
	var remark sql.NullString
	var enabled, def int
	if err := sc.Scan(&c.ID, &c.Name, &c.SortOrder, &remark, &enabled, &def, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, err
	}
	c.Remark = nzStr(remark)
	c.Enabled = enabled == 1
	c.IsDefault = def == 1
	return &c, nil
}

func (s *Store) ListNodeCategories(ctx context.Context, includeDisabled bool) ([]*NodeCategory, error) {
	q := `SELECT ` + categoryColumns + ` FROM node_categories`
	if !includeDisabled {
		q += ` WHERE enabled = 1`
	}
	q += ` ORDER BY sort_order, id`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*NodeCategory
	for rows.Next() {
		c, err := scanCategory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetNodeCategory(ctx context.Context, id int64) (*NodeCategory, error) {
	c, err := scanCategory(s.db.QueryRowContext(ctx, `SELECT `+categoryColumns+` FROM node_categories WHERE id = ?`, id))
	if noRows(err) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Store) CreateNodeCategory(ctx context.Context, c *NodeCategory) error {
	now := Now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO node_categories(name, sort_order, remark, enabled, is_default, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?)`, strings.TrimSpace(c.Name), c.SortOrder, nullStr(c.Remark), boolInt(c.Enabled), boolInt(c.IsDefault), now, now)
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

func (s *Store) UpdateNodeCategory(ctx context.Context, c *NodeCategory) error {
	_, err := s.db.ExecContext(ctx, `UPDATE node_categories SET name = ?, sort_order = ?, remark = ?, enabled = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(c.Name), c.SortOrder, nullStr(c.Remark), boolInt(c.Enabled), Now(), c.ID)
	if isUniqueErr(err) {
		return ErrConflict
	}
	return err
}

// DeleteNodeCategory 删除分类：其下节点回落到默认分类（共享），默认分类不可删除。
func (s *Store) DeleteNodeCategory(ctx context.Context, id int64) error {
	c, err := s.GetNodeCategory(ctx, id)
	if err != nil {
		return err
	}
	if c.IsDefault {
		return ErrInUse
	}
	defID, err := s.DefaultNodeCategoryID(ctx)
	if err != nil {
		return err
	}
	return s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE inbounds SET node_category_id = ?, updated_at = ? WHERE node_category_id = ?`, defID, Now(), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM node_categories WHERE id = ?`, id)
		return err
	})
}

func (s *Store) DefaultNodeCategoryID(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM node_categories WHERE is_default = 1 LIMIT 1`).Scan(&id)
	if noRows(err) {
		return 0, ErrNotFound
	}
	return id, err
}

// EnsureDefaultCategory 确保内置「共享」分类存在。
func (s *Store) EnsureDefaultCategory(ctx context.Context) error {
	if _, err := s.DefaultNodeCategoryID(ctx); err == nil {
		return nil
	} else if err != ErrNotFound {
		return err
	}
	now := Now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO node_categories(name, sort_order, remark, enabled, is_default, created_at, updated_at)
		VALUES ('共享', 0, '内置默认分类，删除分类的节点会回落到此分类', 1, 1, ?, ?)`, now, now)
	if isUniqueErr(err) {
		return nil
	}
	return err
}
