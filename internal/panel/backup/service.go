package backup

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"xnode/internal/panel/config"
	"xnode/internal/panel/secrets"
	"xnode/internal/panel/settings"
	"xnode/internal/panel/store"
)

// Service 负责备份创建、上传、清理与恢复。
type Service struct {
	st     *store.Store
	set    *settings.Center
	box    *secrets.Box
	cfg    *config.Config
	logger *slog.Logger

	mu      sync.Mutex
	running bool
}

func NewService(st *store.Store, set *settings.Center, box *secrets.Box, cfg *config.Config, logger *slog.Logger) *Service {
	return &Service{st: st, set: set, box: box, cfg: cfg, logger: logger}
}

// Start 异步创建一次备份，返回已插入的 running 记录。
func (s *Service) Start(trigger, note string) (*store.BackupRecord, error) {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil, fmt.Errorf("已有备份任务正在执行")
	}
	s.running = true
	s.mu.Unlock()

	rec, err := s.newRecord(trigger, note)
	if err != nil {
		s.release()
		return nil, err
	}
	go func() {
		defer s.release()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		if err := s.execute(ctx, rec); err != nil {
			s.logger.Error("备份失败", "id", rec.ID, "error", err)
		}
	}()
	return rec, nil
}

func (s *Service) release() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

func (s *Service) newRecord(trigger, note string) (*store.BackupRecord, error) {
	now := time.Now()
	for i := 0; i < 5; i++ {
		suffix := ""
		if i > 0 {
			r, _ := secrets.RandomHex(2)
			suffix = "-" + r
		}
		encrypted := s.set.Bool(context.Background(), "backup.encrypt")
		ext := ".zip"
		if encrypted {
			ext = ".zip.enc"
		}
		filename := "xnode-" + now.Format("20060102-150405") + suffix + ext
		rec := &store.BackupRecord{
			Filename: filename, Trigger: trigger, Status: "running", Encrypted: encrypted,
			Note: note, StartedAt: now.Unix(),
		}
		err := s.st.InsertBackupRecord(context.Background(), rec)
		if err == nil {
			return rec, nil
		}
		if err != store.ErrConflict {
			return nil, err
		}
	}
	return nil, fmt.Errorf("生成备份文件名失败")
}

func (s *Service) execute(ctx context.Context, rec *store.BackupRecord) error {
	start := time.Now()
	tmpSnapshot := filepath.Join(s.cfg.TmpDir, fmt.Sprintf("snapshot-%d.db", rec.ID))
	defer os.Remove(tmpSnapshot)

	fail := func(err error) error {
		rec.Status = "failed"
		rec.Error = err.Error()
		rec.FinishedAt = time.Now().Unix()
		rec.DurationMS = time.Since(start).Milliseconds()
		_ = s.st.FinishBackupRecord(context.Background(), rec)
		return err
	}

	if err := s.st.VacuumInto(ctx, tmpSnapshot); err != nil {
		return fail(fmt.Errorf("创建数据库快照失败: %w", err))
	}
	if err := checkSnapshot(tmpSnapshot); err != nil {
		return fail(err)
	}
	templates, err := s.st.ListTemplates(ctx, store.TemplateFilter{})
	if err != nil {
		return fail(err)
	}
	schemaVersion, err := s.st.SchemaVersion(ctx)
	if err != nil {
		return fail(err)
	}
	tables, err := s.st.TableCounts(ctx)
	if err != nil {
		return fail(err)
	}
	zipData, _, err := Pack(tmpSnapshot, templates, schemaVersion, tables, time.Now())
	if err != nil {
		return fail(err)
	}
	data := zipData
	if rec.Encrypted {
		pwd, err := s.set.Secret(ctx, "backup.password")
		if err != nil {
			return fail(err)
		}
		if pwd == "" {
			return fail(fmt.Errorf("已开启备份加密，但未配置备份密码"))
		}
		data, err = Seal(zipData, pwd)
		if err != nil {
			return fail(err)
		}
	}
	sum := sha256.Sum256(data)
	localPath := filepath.Join(s.cfg.BackupDir, rec.Filename)
	if err := os.WriteFile(localPath, data, 0o600); err != nil {
		return fail(fmt.Errorf("写入本地备份失败: %w", err))
	}
	rec.SizeBytes = int64(len(data))
	rec.SHA256 = hex.EncodeToString(sum[:])
	rec.LocalPath = localPath

	if wd, wcfg, err := s.webdav(ctx); err == nil && wd != nil {
		if err := wd.Put(rec.Filename, data); err != nil {
			_ = s.st.UpdateWebDAVResult(ctx, "failed", err.Error(), time.Now().Unix())
			s.logger.Warn("WebDAV 上传失败，本地备份已保留", "error", err)
		} else {
			rec.RemotePath = strings.Trim(wcfg.RemoteDir, "/")
			if rec.RemotePath != "" {
				rec.RemotePath += "/"
			}
			rec.RemotePath += rec.Filename
			_ = s.st.UpdateWebDAVResult(ctx, "success", "", time.Now().Unix())
		}
	}

	rec.Status = "success"
	rec.FinishedAt = time.Now().Unix()
	rec.DurationMS = time.Since(start).Milliseconds()
	if err := s.st.FinishBackupRecord(ctx, rec); err != nil {
		return err
	}
	s.cleanupLocal(ctx)
	s.cleanupRemote(ctx)
	return nil
}

func checkSnapshot(path string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return fmt.Errorf("打开快照失败: %w", err)
	}
	defer db.Close()
	var res string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&res); err != nil {
		return fmt.Errorf("快照完整性检查失败: %w", err)
	}
	if !strings.EqualFold(res, "ok") {
		return fmt.Errorf("快照完整性检查未通过: %s", res)
	}
	return nil
}

func (s *Service) webdav(ctx context.Context) (*WebDAV, *store.WebDAVConfig, error) {
	cfg, err := s.st.GetWebDAV(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !cfg.Enabled || cfg.URL == "" {
		return nil, cfg, nil
	}
	pwd, err := s.box.DecryptString(cfg.PasswordEnc)
	if err != nil {
		return nil, cfg, err
	}
	allow := s.set.Bool(ctx, "backup.webdav_allow_private")
	timeout := time.Duration(s.set.Int(ctx, "backup.webdav_timeout_sec")) * time.Second
	wd, err := NewWebDAV(cfg.URL, cfg.Username, pwd, cfg.RemoteDir, allow, timeout)
	if err != nil {
		return nil, cfg, err
	}
	return wd, cfg, nil
}

// TestWebDAV 使用给定参数测试连接；password 为空时尝试读取已保存密码。
func (s *Service) TestWebDAV(ctx context.Context, rawURL, username, password, remoteDir string) (time.Duration, error) {
	if password == "" {
		cfg, err := s.st.GetWebDAV(ctx)
		if err == nil && cfg.PasswordEnc != "" {
			password, _ = s.box.DecryptString(cfg.PasswordEnc)
		}
	}
	allow := s.set.Bool(ctx, "backup.webdav_allow_private")
	timeout := time.Duration(s.set.Int(ctx, "backup.webdav_timeout_sec")) * time.Second
	wd, err := NewWebDAV(rawURL, username, password, remoteDir, allow, timeout)
	if err != nil {
		return 0, err
	}
	return wd.Probe()
}

// RemoteBackup 是远端列表项。
type RemoteBackup struct {
	RemoteEntry
	Status   string `json:"status"` // complete / tampered / unknown
	RecordID int64  `json:"record_id,omitempty"`
}

// ListRemote 列出远端备份，并根据本地记录判断完整性。
func (s *Service) ListRemote(ctx context.Context) ([]RemoteBackup, error) {
	wd, _, err := s.webdav(ctx)
	if err != nil {
		return nil, err
	}
	if wd == nil {
		return nil, fmt.Errorf("WebDAV 未启用")
	}
	entries, err := wd.List()
	if err != nil {
		return nil, err
	}
	var out []RemoteBackup
	for _, e := range entries {
		if !isBackupName(e.Name) {
			continue
		}
		item := RemoteBackup{RemoteEntry: e, Status: "unknown"}
		if rec, err := s.st.GetBackupByFilename(ctx, e.Name); err == nil {
			item.RecordID = rec.ID
			if rec.SizeBytes > 0 && rec.SizeBytes != e.Size {
				item.Status = "tampered"
			} else {
				item.Status = "complete"
			}
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// DeleteRemote 删除远端备份文件。
func (s *Service) DeleteRemote(ctx context.Context, name string) error {
	if !isBackupName(name) {
		return fmt.Errorf("仅允许删除 xnode- 开头的备份文件")
	}
	wd, _, err := s.webdav(ctx)
	if err != nil {
		return err
	}
	if wd == nil {
		return fmt.Errorf("WebDAV 未启用")
	}
	return wd.Delete(name)
}

func isBackupName(name string) bool {
	return strings.HasPrefix(name, "xnode-") && (strings.HasSuffix(name, ".zip") || strings.HasSuffix(name, ".zip.enc"))
}

func (s *Service) cleanupLocal(ctx context.Context) {
	keep := int(s.set.Int(ctx, "backup.retention"))
	if keep <= 0 {
		return
	}
	recs, _, err := s.st.ListBackupRecords(ctx, store.BackupFilter{Status: "success", Page: 1, PageSize: 200})
	if err != nil {
		return
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].ID > recs[j].ID })
	for i, rec := range recs {
		if i < keep {
			continue
		}
		if rec.LocalPath != "" {
			_ = os.Remove(rec.LocalPath)
			_ = s.st.SetBackupLocalPath(ctx, rec.ID, "")
		}
	}
}

func (s *Service) cleanupRemote(ctx context.Context) {
	wd, cfg, err := s.webdav(ctx)
	if err != nil || wd == nil {
		return
	}
	keep := cfg.RetentionCount
	if keep <= 0 {
		return
	}
	entries, err := wd.List()
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if isBackupName(e.Name) {
			names = append(names, e.Name)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for i, name := range names {
		if i < keep {
			continue
		}
		if err := wd.Delete(name); err != nil {
			s.logger.Warn("清理远端备份失败", "file", name, "error", err)
		}
	}
}

// Restore 执行整库恢复：校验、备份当前库、替换数据库文件。
// 调用成功后进程必须重启（Docker restart 或 systemd Restart=always）。
func (s *Service) Restore(ctx context.Context, id int64) error {
	rec, err := s.st.GetBackupRecord(ctx, id)
	if err != nil {
		return err
	}
	if rec.Status != "success" {
		return fmt.Errorf("只能恢复成功的备份")
	}
	data, err := s.loadBackupData(ctx, rec)
	if err != nil {
		return err
	}
	zipData := data
	if rec.Encrypted {
		pwd, err := s.set.Secret(ctx, "backup.password")
		if err != nil {
			return err
		}
		zipData, err = Open(data, pwd)
		if err != nil {
			return err
		}
	}
	snapshot, manifest, err := Unpack(zipData)
	if err != nil {
		return err
	}
	tmpPath := filepath.Join(s.cfg.TmpDir, fmt.Sprintf("restore-%d.db", time.Now().UnixNano()))
	if err := os.WriteFile(tmpPath, snapshot, 0o600); err != nil {
		return err
	}
	defer os.Remove(tmpPath)
	if err := checkSnapshot(tmpPath); err != nil {
		return err
	}

	// 替换前先快照当前库，便于人工回滚。
	prePath := s.cfg.DBPath + ".pre-restore-" + time.Now().Format("20060102-150405")
	if err := s.st.VacuumInto(ctx, prePath); err != nil {
		return fmt.Errorf("备份当前数据库失败: %w", err)
	}
	if err := s.st.Close(); err != nil {
		return err
	}
	if err := copyFile(tmpPath, s.cfg.DBPath); err != nil {
		return fmt.Errorf("替换数据库失败: %w", err)
	}
	_ = os.Remove(s.cfg.DBPath + "-wal")
	_ = os.Remove(s.cfg.DBPath + "-shm")
	s.logger.Info("恢复完成，准备重启", "backup_id", id, "schema_version", manifest.SchemaVersion, "pre_restore", prePath)
	return nil
}

func (s *Service) loadBackupData(ctx context.Context, rec *store.BackupRecord) ([]byte, error) {
	if rec.LocalPath != "" {
		if data, err := os.ReadFile(rec.LocalPath); err == nil {
			return data, nil
		}
	}
	wd, _, err := s.webdav(ctx)
	if err != nil {
		return nil, err
	}
	if wd == nil {
		return nil, fmt.Errorf("备份文件不存在且 WebDAV 未启用")
	}
	return wd.Get(rec.Filename)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".restore.tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	out.Close()
	return os.Rename(tmp, dst)
}
