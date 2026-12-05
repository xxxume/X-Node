package backup

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// RemoteEntry 是远端备份文件信息。
type RemoteEntry struct {
	Name     string `json:"name"`
	Size     int64  `json:"size_bytes"`
	Modified string `json:"modified"`
}

// WebDAV 是最小 WebDAV 客户端，只覆盖备份需要的 PUT/DELETE/PROPFIND/MKCOL/MOVE。
type WebDAV struct {
	base         *url.URL
	username     string
	password     string
	remoteDir    string
	allowPrivate bool
	client       *http.Client
}

// NewWebDAV 构造客户端并校验 URL：仅允许 http/https，默认拒绝内网地址。
func NewWebDAV(rawURL, username, password, remoteDir string, allowPrivate bool, timeout time.Duration) (*WebDAV, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("WebDAV 地址不合法")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("WebDAV 仅支持 http/https")
	}
	if !allowPrivate {
		if err := checkPublicHost(u.Hostname()); err != nil {
			return nil, err
		}
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &WebDAV{
		base: u, username: username, password: password,
		remoteDir: strings.Trim(remoteDir, "/"), allowPrivate: allowPrivate,
		client: &http.Client{Timeout: timeout},
	}, nil
}

func checkPublicHost(host string) error {
	ips, err := net.LookupIP(host)
	if err != nil {
		return fmt.Errorf("解析 WebDAV 域名失败: %w", err)
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
			return fmt.Errorf("WebDAV 地址指向内网 %s；如确需使用请在设置中开启“允许 WebDAV 访问内网”", ip)
		}
	}
	return nil
}

func (w *WebDAV) fileURL(name string) string {
	u := *w.base
	p := strings.TrimRight(u.Path, "/")
	if w.remoteDir != "" {
		for _, seg := range strings.Split(w.remoteDir, "/") {
			if seg != "" {
				p += "/" + url.PathEscape(seg)
			}
		}
	}
	if name != "" {
		p += "/" + url.PathEscape(name)
	}
	if p == "" {
		p = "/"
	}
	u.Path = p
	return u.String()
}

func (w *WebDAV) dirURL() string { return w.fileURL("") }

func (w *WebDAV) do(method, target string, body []byte, headers map[string]string) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, target, rdr)
	if err != nil {
		return nil, err
	}
	if w.username != "" || w.password != "" {
		req.SetBasicAuth(w.username, w.password)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return w.client.Do(req)
}

// EnsureDir 逐级创建远端目录，忽略已存在错误。
func (w *WebDAV) EnsureDir() error {
	if w.remoteDir == "" {
		return nil
	}
	u := *w.base
	p := strings.TrimRight(u.Path, "/")
	for _, seg := range strings.Split(w.remoteDir, "/") {
		if seg == "" {
			continue
		}
		p += "/" + url.PathEscape(seg)
		u.Path = p
		resp, err := w.do("MKCOL", u.String(), nil, nil)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode >= 400 && resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusConflict {
			return fmt.Errorf("创建 WebDAV 目录失败: HTTP %d", resp.StatusCode)
		}
	}
	return nil
}

// Put 上传文件：先写 .part，再尝试 MOVE 为最终文件名；服务端不支持 MOVE 时直接写最终名。
func (w *WebDAV) Put(name string, data []byte) error {
	if err := w.EnsureDir(); err != nil {
		return err
	}
	part := name + ".part"
	resp, err := w.do(http.MethodPut, w.fileURL(part), data, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("WebDAV 上传失败: HTTP %d", resp.StatusCode)
	}
	moveResp, err := w.do("MOVE", w.fileURL(part), nil, map[string]string{
		"Destination": w.fileURL(name),
		"Overwrite":   "T",
	})
	if err == nil {
		moveResp.Body.Close()
		if moveResp.StatusCode < 300 {
			return nil
		}
	}
	// 回退：直接 PUT 最终文件并清理 .part。
	if resp2, err2 := w.do(http.MethodPut, w.fileURL(name), data, map[string]string{"Content-Type": "application/octet-stream"}); err2 == nil {
		resp2.Body.Close()
		if resp2.StatusCode < 300 {
			_, _ = w.do(http.MethodDelete, w.fileURL(part), nil, nil)
			return nil
		}
	}
	return fmt.Errorf("WebDAV 上传失败（MOVE 与直接 PUT 均未成功）")
}

// Delete 删除远端文件。
func (w *WebDAV) Delete(name string) error {
	resp, err := w.do(http.MethodDelete, w.fileURL(name), nil, nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("WebDAV 删除失败: HTTP %d", resp.StatusCode)
	}
	return nil
}

// Get 下载远端文件。
func (w *WebDAV) Get(name string) ([]byte, error) {
	resp, err := w.do(http.MethodGet, w.fileURL(name), nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("WebDAV 下载失败: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 512<<20))
}

type davMultiStatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href     string        `xml:"href"`
	Propstat []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Prop davProp `xml:"prop"`
}

type davProp struct {
	ContentLength string `xml:"getcontentlength"`
	LastModified  string `xml:"getlastmodified"`
	ResourceType  struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"resourcetype"`
}

// List 列出远端目录下的文件。
func (w *WebDAV) List() ([]RemoteEntry, error) {
	if err := w.EnsureDir(); err != nil {
		return nil, err
	}
	body := []byte(`<?xml version="1.0" encoding="utf-8"?><propfind xmlns="DAV:"><prop><getcontentlength/><getlastmodified/><resourcetype/></prop></propfind>`)
	resp, err := w.do("PROPFIND", w.dirURL(), body, map[string]string{"Depth": "1", "Content-Type": "application/xml"})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusMultiStatus {
		return nil, fmt.Errorf("WebDAV 列目录失败: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var ms davMultiStatus
	if err := xml.Unmarshal(raw, &ms); err != nil {
		return nil, fmt.Errorf("解析 WebDAV 响应失败: %w", err)
	}
	basePath := strings.TrimRight(w.base.Path, "/")
	if w.remoteDir != "" {
		basePath += "/" + w.remoteDir
	}
	var out []RemoteEntry
	for _, r := range ms.Responses {
		if r.Propstat == nil {
			continue
		}
		href := r.Href
		if u, err := url.Parse(href); err == nil {
			href = u.Path
		}
		href = strings.TrimSuffix(href, "/")
		if href == "" || strings.HasSuffix(href, strings.TrimSuffix(basePath, "/")) {
			continue
		}
		prop := r.Propstat[0].Prop
		if prop.ResourceType.Collection != nil {
			continue
		}
		name := path.Base(href)
		var size int64
		fmt.Sscanf(prop.ContentLength, "%d", &size)
		out = append(out, RemoteEntry{Name: name, Size: size, Modified: prop.LastModified})
	}
	return out, nil
}

// Probe 上传并删除探针文件，验证连通性与凭据。
func (w *WebDAV) Probe() (time.Duration, error) {
	name := fmt.Sprintf(".xnode-probe-%d", time.Now().UnixNano())
	start := time.Now()
	if err := w.Put(name, []byte("xnode")); err != nil {
		return 0, err
	}
	if err := w.Delete(name); err != nil {
		return time.Since(start), err
	}
	return time.Since(start), nil
}
