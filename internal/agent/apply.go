package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ApplyResult 是配置应用结果，字段与面板解析保持一致。
type ApplyResult struct {
	OK          bool   `json:"ok"`
	AppliedHash string `json:"applied_hash,omitempty"`
	Stage       string `json:"stage,omitempty"`
	Error       string `json:"error,omitempty"`
	Message     string `json:"message,omitempty"`
	DurationMS  int64  `json:"duration_ms"`
	RolledBack  bool   `json:"rolled_back,omitempty"`
}

// ApplyConfig 执行「写入临时文件 → 校验 → 备份 → 原子覆盖 → 重载」。
func (a *Agent) ApplyConfig(body []byte, expectedHash string, reload bool) ApplyResult {
	start := time.Now()
	finish := func(r ApplyResult) ApplyResult {
		r.DurationMS = time.Since(start).Milliseconds()
		return r
	}
	if len(body) == 0 {
		return finish(ApplyResult{Stage: "decode", Error: "配置为空"})
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	if expectedHash != "" && expectedHash != hash {
		return finish(ApplyResult{Stage: "verify", Error: "配置 hash 与请求声明不一致", AppliedHash: hash})
	}

	a.stateMu.Lock()
	unchanged := a.state.AppliedHash == hash && fileExists(a.cfg.ConfigPath)
	a.stateMu.Unlock()
	if unchanged {
		return finish(ApplyResult{OK: true, AppliedHash: hash, Message: "配置未变化，跳过写入与重载"})
	}

	dir := filepath.Dir(a.cfg.ConfigPath)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return finish(ApplyResult{Stage: "write", Error: "创建配置目录失败: " + err.Error()})
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(a.cfg.ConfigPath); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".%s.tmp-%d", filepath.Base(a.cfg.ConfigPath), time.Now().UnixNano()))
	if err := writeSync(tmp, body, mode); err != nil {
		return finish(ApplyResult{Stage: "write", Error: "写入临时配置失败: " + err.Error()})
	}
	defer os.Remove(tmp)

	if out, err := a.runCommand(a.cfg.CheckCommand, tmp); err != nil {
		return finish(ApplyResult{Stage: "check", Error: fmt.Sprintf("配置校验失败: %v\n%s", err, out)})
	}

	backup := ""
	if fileExists(a.cfg.ConfigPath) {
		backup = fmt.Sprintf("%s.bak-%s", a.cfg.ConfigPath, time.Now().Format("20060102-150405"))
		if err := copyFile(a.cfg.ConfigPath, backup); err != nil {
			return finish(ApplyResult{Stage: "backup", Error: "备份旧配置失败: " + err.Error()})
		}
	}
	if err := os.Rename(tmp, a.cfg.ConfigPath); err != nil {
		return finish(ApplyResult{Stage: "rename", Error: "原子替换配置失败: " + err.Error()})
	}
	syncDir(dir)

	if reload {
		if out, err := a.runCommand(a.cfg.ReloadCommand, a.cfg.ConfigPath); err != nil {
			errMsg := fmt.Sprintf("重载 sing-box 失败: %v\n%s", err, out)
			rolled := false
			if backup != "" {
				if rerr := os.Rename(backup, a.cfg.ConfigPath); rerr == nil {
					rolled = true
					_, _ = a.runCommand(a.cfg.ReloadCommand, a.cfg.ConfigPath)
				}
			}
			return finish(ApplyResult{Stage: "reload", Error: errMsg, RolledBack: rolled, AppliedHash: hash})
		}
	}

	a.stateMu.Lock()
	a.state.AppliedHash = hash
	err := saveState(a.cfg.StatePath, a.state)
	a.stateMu.Unlock()
	if err != nil {
		a.logger.Warn("保存 Agent 状态失败", "error", err)
	}
	a.cleanupBackups()
	return finish(ApplyResult{OK: true, AppliedHash: hash, Message: "配置已应用并重载"})
}

func (a *Agent) runCommand(cmdline, file string) (string, error) {
	if strings.TrimSpace(cmdline) == "" {
		return "", nil
	}
	if strings.Contains(cmdline, "{file}") {
		cmdline = strings.ReplaceAll(cmdline, "{file}", quoteArg(file))
	} else {
		cmdline = cmdline + " " + quoteArg(file)
	}
	return a.runShell(cmdline)
}

func (a *Agent) runShell(cmdline string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(a.cfg.CommandTimeoutSec)*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", cmdline)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", cmdline)
	}
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > 4096 {
		text = text[len(text)-4096:]
	}
	return text, err
}

func quoteArg(p string) string {
	if runtime.GOOS == "windows" {
		return strconv.Quote(p)
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

func writeSync(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func copyFile(src, dst string) error {
	body, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return writeSync(dst, body, 0o600)
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		d.Close()
	}
}

// cleanupBackups 仅保留最近 5 份配置备份。
func (a *Agent) cleanupBackups() {
	matches, err := filepath.Glob(a.cfg.ConfigPath + ".bak-*")
	if err != nil || len(matches) <= 5 {
		return
	}
	sort.Strings(matches)
	for _, f := range matches[:len(matches)-5] {
		_ = os.Remove(f)
	}
}
