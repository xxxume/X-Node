package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xnode/internal/panel/secrets"
)

// Config 是面板运行配置，全部来自环境变量。
type Config struct {
	Listen        string
	DataDir       string
	DBPath        string
	TmpDir        string
	BackupDir     string
	PublicURL     string
	JWTSecret     string
	MasterKey     string
	Timezone      string
	AdminUsername string
	AdminPassword string
}

// Load 读取环境变量并补齐默认值。
// 未显式提供 XN_JWT_SECRET / XN_MASTER_KEY 时，会在数据目录生成并持久化，
// 保证容器重建后数据仍可解密。
func Load() (*Config, error) {
	c := &Config{
		Listen:        envOr("XN_LISTEN", ":8080"),
		DataDir:       envOr("XN_DATA_DIR", "./data"),
		PublicURL:     strings.TrimRight(envOr("XN_PUBLIC_URL", ""), "/"),
		Timezone:      envOr("XN_TZ", "Asia/Shanghai"),
		AdminUsername: envOr("XN_ADMIN_USERNAME", ""),
		AdminPassword: envOr("XN_ADMIN_PASSWORD", ""),
	}
	abs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return nil, err
	}
	c.DataDir = abs
	c.DBPath = filepath.Join(c.DataDir, "xnode.db")
	c.TmpDir = filepath.Join(c.DataDir, "tmp")
	c.BackupDir = filepath.Join(c.DataDir, "backups")
	for _, dir := range []string{c.DataDir, c.TmpDir, c.BackupDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, fmt.Errorf("创建目录 %s 失败: %w", dir, err)
		}
	}

	c.JWTSecret = strings.TrimSpace(os.Getenv("XN_JWT_SECRET"))
	if c.JWTSecret == "" {
		c.JWTSecret, err = loadOrCreateSecret(filepath.Join(c.DataDir, "jwt.secret"), 48)
		if err != nil {
			return nil, err
		}
	}
	if len(c.JWTSecret) < 32 {
		return nil, fmt.Errorf("XN_JWT_SECRET 至少需要 32 个字符")
	}

	c.MasterKey = strings.TrimSpace(os.Getenv("XN_MASTER_KEY"))
	if c.MasterKey == "" {
		c.MasterKey, err = loadOrCreateSecret(filepath.Join(c.DataDir, "master.key"), 32)
		if err != nil {
			return nil, err
		}
	}
	if _, err := secrets.New(c.MasterKey); err != nil {
		return nil, fmt.Errorf("XN_MASTER_KEY 不合法: %w", err)
	}

	if loc, err := time.LoadLocation(c.Timezone); err == nil {
		time.Local = loc
	}
	return c, nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func loadOrCreateSecret(path string, n int) (string, error) {
	if b, err := os.ReadFile(path); err == nil {
		v := strings.TrimSpace(string(b))
		if v != "" {
			return v, nil
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	token, err := secrets.RandomToken(n)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", err
	}
	return token, nil
}

// MasterKeyBytes 返回解码后的主密钥，便于需要原始字节的场景。
func (c *Config) MasterKeyBytes() []byte {
	if b, err := base64.StdEncoding.DecodeString(c.MasterKey); err == nil && len(b) == 32 {
		return b
	}
	return []byte(c.MasterKey)
}
