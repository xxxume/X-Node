package backup

import (
	"archive/zip"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/crypto/pbkdf2"

	"xnode/internal/panel/store"
	"xnode/internal/version"
)

var containerMagic = [5]byte{'X', 'N', 'B', 'K', '1'}

const (
	containerVersion = 1
	pbkdfIterations  = 210000
)

// Manifest 是备份包内的元数据。
type Manifest struct {
	Format         string           `json:"format"`
	Version        int              `json:"version"`
	SchemaVersion  int              `json:"schema_version"`
	PanelVersion   string           `json:"panel_version"`
	CreatedAt      int64            `json:"created_at"`
	Tables         map[string]int64 `json:"tables"`
	SnapshotSHA256 string           `json:"snapshot_sha256"`
	FileCount      int              `json:"file_count"`
}

// Pack 将数据库快照、模板导出与 manifest 打包为 zip。
func Pack(snapshotPath string, templates []*store.Template, schemaVersion int, tables map[string]int64, createdAt time.Time) ([]byte, Manifest, error) {
	snapshot, err := os.ReadFile(snapshotPath)
	if err != nil {
		return nil, Manifest{}, fmt.Errorf("读取快照失败: %w", err)
	}
	sum := sha256.Sum256(snapshot)
	manifest := Manifest{
		Format: "xnode-backup", Version: 1, SchemaVersion: schemaVersion,
		PanelVersion: version.Version, CreatedAt: createdAt.Unix(),
		Tables: tables, SnapshotSHA256: hex.EncodeToString(sum[:]),
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("snapshot.db")
	if err != nil {
		return nil, Manifest{}, err
	}
	if _, err := f.Write(snapshot); err != nil {
		return nil, Manifest{}, err
	}
	count := 0
	for _, tpl := range templates {
		name := "templates/" + sanitizeFilename(tpl.Name) + ".json"
		w, err := zw.Create(name)
		if err != nil {
			return nil, Manifest{}, err
		}
		body, err := json.MarshalIndent(tpl, "", "  ")
		if err != nil {
			return nil, Manifest{}, err
		}
		if _, err := w.Write(body); err != nil {
			return nil, Manifest{}, err
		}
		count++
	}
	manifest.FileCount = count
	mb, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, Manifest{}, err
	}
	w, err := zw.Create("manifest.json")
	if err != nil {
		return nil, Manifest{}, err
	}
	if _, err := w.Write(mb); err != nil {
		return nil, Manifest{}, err
	}
	if err := zw.Close(); err != nil {
		return nil, Manifest{}, err
	}
	return buf.Bytes(), manifest, nil
}

// Seal 使用备份密码派生密钥，对 zip 做 AES-256-GCM 加密并附加 HMAC 签名。
// 容器格式：magic(5) | version(1) | salt(16) | nonce(12) | ciphertext | hmac(32)
func Seal(zipData []byte, password string) ([]byte, error) {
	if password == "" {
		return nil, fmt.Errorf("备份密码为空，无法加密")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	keyMaterial := pbkdf2.Key([]byte(password), salt, pbkdfIterations, 64, sha256.New)
	encKey, macKey := keyMaterial[:32], keyMaterial[32:]
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, zipData, nil)

	var out bytes.Buffer
	out.Write(containerMagic[:])
	out.WriteByte(containerVersion)
	out.Write(salt)
	out.Write(nonce)
	out.Write(ciphertext)
	headerAndCT := out.Bytes()
	mac := hmac.New(sha256.New, macKey)
	mac.Write(headerAndCT)
	out.Write(mac.Sum(nil))
	return out.Bytes(), nil
}

// Open 校验签名并解密备份容器，返回 zip 原始字节。
func Open(data []byte, password string) ([]byte, error) {
	const headerLen = 5 + 1 + 16 + 12
	if len(data) < headerLen+16+32 {
		return nil, fmt.Errorf("备份文件不完整")
	}
	if !bytes.Equal(data[:5], containerMagic[:]) {
		return nil, fmt.Errorf("不是 X-Node 备份文件")
	}
	if data[5] != containerVersion {
		return nil, fmt.Errorf("不支持的备份格式版本: %d", data[5])
	}
	salt := data[6:22]
	nonce := data[22:34]
	ciphertext := data[34 : len(data)-32]
	sig := data[len(data)-32:]
	keyMaterial := pbkdf2.Key([]byte(password), salt, pbkdfIterations, 64, sha256.New)
	encKey, macKey := keyMaterial[:32], keyMaterial[32:]

	mac := hmac.New(sha256.New, macKey)
	mac.Write(data[:len(data)-32])
	if !hmac.Equal(mac.Sum(nil), sig) {
		return nil, fmt.Errorf("备份签名校验失败：密码错误或文件被篡改")
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, fmt.Errorf("备份解密失败：密码错误或文件被篡改")
	}
	return plain, nil
}

// Unpack 解包 zip，校验 manifest 与快照校验和。
func Unpack(zipData []byte) ([]byte, Manifest, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		return nil, Manifest{}, fmt.Errorf("备份 zip 损坏: %w", err)
	}
	var manifest Manifest
	var snapshot []byte
	for _, f := range zr.File {
		switch f.Name {
		case "manifest.json":
			rc, err := f.Open()
			if err != nil {
				return nil, Manifest{}, err
			}
			body, err := io.ReadAll(io.LimitReader(rc, 4<<20))
			rc.Close()
			if err != nil {
				return nil, Manifest{}, err
			}
			if err := json.Unmarshal(body, &manifest); err != nil {
				return nil, Manifest{}, fmt.Errorf("manifest 解析失败: %w", err)
			}
		case "snapshot.db":
			rc, err := f.Open()
			if err != nil {
				return nil, Manifest{}, err
			}
			snapshot, err = io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, Manifest{}, err
			}
		}
	}
	if manifest.Format != "xnode-backup" {
		return nil, Manifest{}, fmt.Errorf("manifest 格式不正确")
	}
	if len(snapshot) == 0 {
		return nil, Manifest{}, fmt.Errorf("备份缺少 snapshot.db")
	}
	sum := sha256.Sum256(snapshot)
	if !hmac.Equal([]byte(hex.EncodeToString(sum[:])), []byte(manifest.SnapshotSHA256)) {
		return nil, Manifest{}, fmt.Errorf("数据库快照校验和不匹配")
	}
	return snapshot, manifest, nil
}

// Verify 完整校验一个备份容器（可选解密）。
func Verify(data []byte, password string, encrypted bool) (Manifest, error) {
	zipData := data
	if encrypted {
		var err error
		zipData, err = Open(data, password)
		if err != nil {
			return Manifest{}, err
		}
	}
	_, m, err := Unpack(zipData)
	return m, err
}

func sanitizeFilename(name string) string {
	out := make([]rune, 0, len(name))
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			out = append(out, r)
		} else {
			out = append(out, '_')
		}
	}
	if len(out) == 0 {
		return "template"
	}
	return string(out)
}
