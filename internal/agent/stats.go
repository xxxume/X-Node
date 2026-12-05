package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/http2"
)

// collectStats 根据配置选择统计源。
func (a *Agent) collectStats(ctx context.Context) (map[string]*TrafficTotal, error) {
	switch a.cfg.StatsMode {
	case "v2ray":
		return a.collectV2Ray(ctx)
	case "clash":
		return a.collectClash(ctx)
	default:
		stats, err := a.collectV2Ray(ctx)
		if err == nil {
			return stats, nil
		}
		a.logger.Warn("v2ray_api 读取失败，尝试 clash_api", "error", err)
		return a.collectClash(ctx)
	}
}

// ---- v2ray_api（gRPC over h2c） ----

type v2Stat struct {
	Name  string
	Value int64
}

func (a *Agent) collectV2Ray(ctx context.Context) (map[string]*TrafficTotal, error) {
	addr := a.cfg.V2RayAPI
	if addr == "" {
		return nil, fmt.Errorf("未配置 v2ray_api 地址")
	}
	addr = strings.TrimPrefix(strings.TrimPrefix(addr, "http://"), "https://")
	tr := &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, network, address string, cfg *tls.Config) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, address)
		},
	}
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	// gRPC 帧：1 字节压缩标志 + 4 字节长度 + protobuf（空请求表示查询全部）
	frame := []byte{0, 0, 0, 0, 0}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost,
		"http://"+addr+"/v2ray.core.app.stats.command.StatsService/QueryStats", bytes.NewReader(frame))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/grpc")
	req.Header.Set("TE", "trailers")
	req.Header.Set("grpc-timeout", "8S")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("v2ray_api 返回 HTTP %d", resp.StatusCode)
	}
	if v := resp.Trailer.Get("Grpc-Status"); v != "" && v != "0" {
		return nil, fmt.Errorf("v2ray_api grpc-status=%s", v)
	}
	if len(body) < 5 {
		return nil, fmt.Errorf("v2ray_api 响应为空")
	}
	size := int(binary.BigEndian.Uint32(body[1:5]))
	if len(body) < 5+size {
		return nil, fmt.Errorf("v2ray_api 响应不完整")
	}
	stats, err := decodeStatsResponse(body[5 : 5+size])
	if err != nil {
		return nil, err
	}
	return aggregateV2Ray(stats), nil
}

func decodeStatsResponse(b []byte) ([]v2Stat, error) {
	var out []v2Stat
	i := 0
	for i < len(b) {
		key, err := readVarint(b, &i)
		if err != nil {
			return nil, err
		}
		field, wire := int(key>>3), int(key&7)
		if wire == 2 {
			l, err := readVarint(b, &i)
			if err != nil {
				return nil, err
			}
			end := i + int(l)
			if end > len(b) {
				return nil, fmt.Errorf("protobuf 长度越界")
			}
			if field == 1 {
				st, err := decodeStat(b[i:end])
				if err != nil {
					return nil, err
				}
				out = append(out, st)
			}
			i = end
		} else if wire == 0 {
			if _, err := readVarint(b, &i); err != nil {
				return nil, err
			}
		} else {
			return nil, fmt.Errorf("不支持的 protobuf wire type %d", wire)
		}
	}
	return out, nil
}

func decodeStat(b []byte) (v2Stat, error) {
	var st v2Stat
	i := 0
	for i < len(b) {
		key, err := readVarint(b, &i)
		if err != nil {
			return st, err
		}
		field, wire := int(key>>3), int(key&7)
		switch {
		case field == 1 && wire == 2:
			l, err := readVarint(b, &i)
			if err != nil {
				return st, err
			}
			end := i + int(l)
			if end > len(b) {
				return st, fmt.Errorf("protobuf 长度越界")
			}
			st.Name = string(b[i:end])
			i = end
		case field == 2 && wire == 0:
			v, err := readVarint(b, &i)
			if err != nil {
				return st, err
			}
			st.Value = int64(v)
		case wire == 2:
			l, err := readVarint(b, &i)
			if err != nil {
				return st, err
			}
			i += int(l)
		case wire == 0:
			if _, err := readVarint(b, &i); err != nil {
				return st, err
			}
		default:
			return st, fmt.Errorf("不支持的 protobuf wire type %d", wire)
		}
	}
	return st, nil
}

func readVarint(b []byte, i *int) (uint64, error) {
	var v uint64
	var shift uint
	for *i < len(b) {
		c := b[*i]
		*i = *i + 1
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v, nil
		}
		shift += 7
		if shift >= 64 {
			break
		}
	}
	return 0, fmt.Errorf("varint 解析失败")
}

// aggregateV2Ray 把 user>>>email>>>traffic>>>uplink/downlink 汇总为累计值。
func aggregateV2Ray(stats []v2Stat) map[string]*TrafficTotal {
	out := map[string]*TrafficTotal{}
	for _, st := range stats {
		parts := strings.Split(st.Name, ">>>")
		if len(parts) < 5 || parts[0] != "user" || parts[2] != "traffic" {
			continue
		}
		email := parts[1]
		t, ok := out[email]
		if !ok {
			t = &TrafficTotal{}
			out[email] = t
		}
		switch parts[3] {
		case "uplink":
			t.Up = st.Value
		case "downlink":
			t.Down = st.Value
		}
	}
	return out
}

// ---- clash_api ----

type clashConnections struct {
	Connections []struct {
		ID       string `json:"id"`
		Metadata struct {
			User        string `json:"user"`
			InboundUser string `json:"inboundUser"`
		} `json:"metadata"`
		Upload   int64 `json:"upload"`
		Download int64 `json:"download"`
	} `json:"connections"`
}

func (a *Agent) collectClash(ctx context.Context) (map[string]*TrafficTotal, error) {
	addr := a.cfg.ClashAPI
	if addr == "" {
		return nil, fmt.Errorf("未配置 clash_api 地址")
	}
	addr = strings.TrimPrefix(strings.TrimPrefix(addr, "http://"), "https://")
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/connections", nil)
	if err != nil {
		return nil, err
	}
	if a.cfg.ClashSecret != "" {
		req.Header.Set("Authorization", "Bearer "+a.cfg.ClashSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("clash_api 返回 HTTP %d", resp.StatusCode)
	}
	var data clashConnections
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&data); err != nil {
		return nil, err
	}

	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	newConns := map[string]*ConnCounter{}
	for _, c := range data.Connections {
		email := c.Metadata.User
		if email == "" {
			email = c.Metadata.InboundUser
		}
		if email == "" {
			continue
		}
		var dUp, dDown int64
		if prev, ok := a.state.ClashConns[c.ID]; ok && prev.Email == email {
			dUp = c.Upload - prev.Up
			if dUp < 0 {
				dUp = c.Upload
			}
			dDown = c.Download - prev.Down
			if dDown < 0 {
				dDown = c.Download
			}
		} else {
			dUp, dDown = c.Upload, c.Download
		}
		t, ok := a.state.ClashTotals[email]
		if !ok {
			t = &TrafficTotal{}
			a.state.ClashTotals[email] = t
		}
		t.Up += dUp
		t.Down += dDown
		newConns[c.ID] = &ConnCounter{Email: email, Up: c.Upload, Down: c.Download}
	}
	a.state.ClashConns = newConns
	if err := saveState(a.cfg.StatePath, a.state); err != nil {
		a.logger.Warn("保存 clash 统计状态失败", "error", err)
	}
	out := make(map[string]*TrafficTotal, len(a.state.ClashTotals))
	for k, v := range a.state.ClashTotals {
		copy := *v
		out[k] = &copy
	}
	return out, nil
}
