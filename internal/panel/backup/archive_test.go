package backup

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"xnode/internal/panel/store"
)

func TestPackSealOpenUnpack(t *testing.T) {
	dir := t.TempDir()
	snapshotPath := filepath.Join(dir, "snapshot.db")
	snapshotData := []byte("SQLite format 3\x00-fake-snapshot-data")
	if err := os.WriteFile(snapshotPath, snapshotData, 0o600); err != nil {
		t.Fatalf("写入快照失败: %v", err)
	}
	templates := []*store.Template{
		{Name: "vless reality", Protocol: "vless", Content: `{"inbounds":[]}`, ShareLink: "vless://{{ .UUID }}"},
		{Name: "trojan/tls", Protocol: "trojan", Content: `{}`},
	}
	createdAt := time.Unix(1700000000, 0)
	zipData, manifest, err := Pack(snapshotPath, templates, 1, map[string]int64{"users": 3, "servers": 1}, createdAt)
	if err != nil {
		t.Fatalf("打包失败: %v", err)
	}
	if manifest.Format != "xnode-backup" || manifest.SchemaVersion != 1 {
		t.Fatalf("manifest 元数据不正确: %+v", manifest)
	}
	if manifest.SnapshotSHA256 == "" || manifest.FileCount != len(templates) {
		t.Fatalf("manifest 校验和或文件数不正确: %+v", manifest)
	}

	sealed, err := Seal(zipData, "backup-password")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if !bytes.HasPrefix(sealed, containerMagic[:]) {
		t.Fatal("容器缺少 magic 头")
	}

	opened, err := Open(sealed, "backup-password")
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if !bytes.Equal(opened, zipData) {
		t.Fatal("解密结果与原始 zip 不一致")
	}

	snapshot, gotManifest, err := Unpack(opened)
	if err != nil {
		t.Fatalf("解包失败: %v", err)
	}
	if !bytes.Equal(snapshot, snapshotData) {
		t.Fatal("解包后的快照内容不一致")
	}
	if gotManifest.SnapshotSHA256 != manifest.SnapshotSHA256 {
		t.Fatal("manifest 快照校验和不一致")
	}

	// Verify 应能完成从解密到解包的完整校验。
	verified, err := Verify(sealed, "backup-password", true)
	if err != nil {
		t.Fatalf("完整校验失败: %v", err)
	}
	if verified.CreatedAt != createdAt.Unix() {
		t.Fatalf("校验返回的创建时间不正确: %d", verified.CreatedAt)
	}
}

func TestOpenWrongPassword(t *testing.T) {
	zipData := []byte("fake-zip-bytes")
	sealed, err := Seal(zipData, "right-password")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if _, err := Open(sealed, "wrong-password"); err == nil {
		t.Fatal("错误密码应解密失败")
	}
}

func TestOpenTampered(t *testing.T) {
	sealed, err := Seal([]byte("fake-zip-bytes"), "password")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}

	// 篡改密文中的一个字节应被 HMAC 检出。
	tampered := append([]byte(nil), sealed...)
	tampered[40] ^= 0xff
	if _, err := Open(tampered, "password"); err == nil {
		t.Fatal("篡改后的备份应校验失败")
	}

	// 篡改末尾签名本身也应失败。
	tampered = append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := Open(tampered, "password"); err == nil {
		t.Fatal("篡改签名应校验失败")
	}

	// 截断文件应被拒绝。
	if _, err := Open(sealed[:20], "password"); err == nil {
		t.Fatal("截断的备份应被拒绝")
	}
}

func TestSealEmptyPassword(t *testing.T) {
	if _, err := Seal([]byte("x"), ""); err == nil {
		t.Fatal("空备份密码应返回错误")
	}
}

// TestUnpackRejectsBadArchives 校验 manifest 缺失、校验和不匹配与非法 zip 都会被拒绝。
func TestUnpackRejectsBadArchives(t *testing.T) {
	build := func(files map[string][]byte) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, body := range files {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatalf("创建 zip 条目失败: %v", err)
			}
			if _, err := w.Write(body); err != nil {
				t.Fatalf("写入 zip 条目失败: %v", err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("关闭 zip 失败: %v", err)
		}
		return buf.Bytes()
	}

	// 缺少 manifest.json。
	if _, _, err := Unpack(build(map[string][]byte{"snapshot.db": []byte("x")})); err == nil {
		t.Fatal("缺少 manifest 应被拒绝")
	}

	// manifest 中的快照校验和不匹配。
	mb, err := json.Marshal(Manifest{Format: "xnode-backup", Version: 1, SnapshotSHA256: "deadbeef"})
	if err != nil {
		t.Fatalf("序列化 manifest 失败: %v", err)
	}
	if _, _, err := Unpack(build(map[string][]byte{"snapshot.db": []byte("x"), "manifest.json": mb})); err == nil {
		t.Fatal("快照校验和不匹配应被拒绝")
	}

	// 根本不是 zip。
	if _, _, err := Unpack([]byte("not-a-zip")); err == nil {
		t.Fatal("非法 zip 应被拒绝")
	}
}
