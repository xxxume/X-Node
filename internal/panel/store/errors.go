package store

import (
	"database/sql"
	"errors"
	"strings"
)

var (
	// ErrNotFound 表示记录不存在。
	ErrNotFound = errors.New("记录不存在")
	// ErrConflict 表示唯一约束或业务冲突。
	ErrConflict = errors.New("记录冲突")
	// ErrInUse 表示资源仍被引用，不能删除。
	ErrInUse = errors.New("资源仍被引用")
)

func isUniqueErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func noRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
