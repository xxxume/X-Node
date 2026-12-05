package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// TrafficTotal 是按 email 汇总的累计流量。
type TrafficTotal struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// ConnCounter 记录 clash_api 单个连接上次看到的计数。
type ConnCounter struct {
	Email string `json:"email"`
	Up    int64  `json:"up"`
	Down  int64  `json:"down"`
}

// State 是 Agent 持久化状态：已应用配置 hash 与 clash 累计统计。
type State struct {
	AppliedHash  string                   `json:"applied_hash"`
	ClashTotals  map[string]*TrafficTotal `json:"clash_totals"`
	ClashConns   map[string]*ConnCounter  `json:"clash_connections"`
	LastReportAt int64                    `json:"last_report_at"`
}

func newState() *State {
	return &State{ClashTotals: map[string]*TrafficTotal{}, ClashConns: map[string]*ConnCounter{}}
}

// loadState 读取状态文件；文件不存在时返回空状态。
func loadState(path string) (*State, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return newState(), nil
		}
		return nil, err
	}
	st := newState()
	if err := json.Unmarshal(raw, st); err != nil {
		return newState(), nil
	}
	if st.ClashTotals == nil {
		st.ClashTotals = map[string]*TrafficTotal{}
	}
	if st.ClashConns == nil {
		st.ClashConns = map[string]*ConnCounter{}
	}
	return st, nil
}

// saveState 原子写入状态文件。
func saveState(path string, st *State) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	body, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("写入 Agent 状态失败: %w", err)
	}
	return nil
}
