package plugins

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

const MaxPackage = 32 << 20

type bundle struct {
	manifest  Manifest
	raw, wasm []byte
	hash      string
}

func checksum(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func limited(r io.Reader, n int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, n+1))
	if int64(len(b)) > n {
		return nil, i18n.NewError(i18n.T("插件文件超过大小限制。", "A plugin file exceeds the size limit."))
	}
	return b, e
}

func readFile(path string, limit int64) ([]byte, error) {
	s, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !s.Mode().IsRegular() {
		return nil, errors.New("插件文件类型无效")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return limited(f, limit)
}

func unpack(data []byte) (bundle, error) {
	var b bundle
	if len(data) > MaxPackage {
		return b, i18n.NewError(i18n.T("插件包大小超过 32 MiB 上限。", "The plugin package exceeds the 32 MiB size limit."))
	}
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) != 2 {
		return b, i18n.NewError(i18n.T("ZIP 压缩包须包含 manifest.json 和 plugin.wasm。", "The ZIP archive must contain manifest.json and plugin.wasm."))
	}
	for _, f := range z.File {
		var dst *[]byte
		var limit int64 = MaxPackage
		switch f.Name {
		case "manifest.json":
			dst = &b.raw
			limit = 64 << 10
		case "plugin.wasm":
			dst = &b.wasm
		default:
			return b, i18n.NewError(i18n.T("ZIP 压缩包包含不支持的文件。", "The ZIP archive contains an unsupported file."))
		}
		if !f.Mode().IsRegular() || *dst != nil || f.UncompressedSize64 > uint64(limit) {
			return b, i18n.NewError(i18n.T("ZIP 压缩包中的文件重复、超过大小限制或类型无效。", "A file in the ZIP archive is duplicated, exceeds the size limit, or has an invalid type."))
		}
		r, e := f.Open()
		if e != nil {
			return b, e
		}
		*dst, e = limited(r, limit)
		r.Close()
		if e != nil {
			return b, e
		}
	}
	if len(b.raw)+len(b.wasm) > MaxPackage || len(b.wasm) == 0 {
		return b, i18n.NewError(i18n.T("解压后的插件文件为空或超过大小限制。", "The extracted plugin files are empty or exceed the size limit."))
	}
	b.hash = checksum(data)
	b.manifest, e = parseManifest(b.raw)
	return b, e
}
