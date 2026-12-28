// Package artwork 管理 ROOMusic 数据目录下的受管封面：内容寻址的文件以及本地和外部封面的关联。
// 它只写数据目录，从不触碰音乐库；封面的发现（音乐根内的文件夹图片）属于扫描边界，不在这里。
package artwork

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sync/singleflight"
)

// Queryer 是读取封面关联所需的最小数据库能力。
type Queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Store 是数据目录下 artwork 子目录的受管封面存储，连同由它派生的缩略图缓存。
type Store struct {
	directory  string
	thumbnails string
	flights    singleflight.Group
	known      knownResources
}

// stores 让同一数据目录在进程内只有一个 Store：扫描、整理与各接口各自调用 NewStore，
// 但缩略图只生成一次，删除封面时大家的“已知存在”记录也一起失效。
var stores sync.Map

// NewStore 返回以 dataDirectory/artwork 为根的封面存储，同一目录得到同一个实例。
func NewStore(dataDirectory string) *Store {
	directory := filepath.Join(dataDirectory, "artwork")
	store, _ := stores.LoadOrStore(directory, &Store{directory: directory, thumbnails: filepath.Join(dataDirectory, "cache", "subsonic-art")})
	return store.(*Store)
}

// Resource 是已确认存在的受管封面。ID 就是 storage_key：内容哈希加扩展名，同一个 ID 的字节永远不变，
// 所以它本身就能充当 HTTP 的强校验值。
type Resource struct {
	ID       string
	MIMEType string
}

// Lookup 按资源标识查封面关联，只读数据库、不读文件：调用方可以在确认资源存在后，
// 凭客户端已有的校验值直接答复“未修改”，省掉读文件。找不到关联或存储键不安全时返回错误。
func (s *Store) Lookup(ctx context.Context, database Queryer, resourceID string) (Resource, error) {
	epoch := s.known.current()
	var key, mime string
	if err := database.QueryRowContext(ctx, `SELECT storage_key,mime_type FROM release_artworks WHERE storage_key=$1
 UNION ALL SELECT storage_key,mime_type FROM release_external_artworks WHERE storage_key=$1
 UNION ALL SELECT storage_key,mime FROM artist_external_artworks WHERE storage_key=$1
 UNION ALL SELECT storage_key,mime FROM artist_manual_artworks WHERE storage_key=$1
 UNION ALL SELECT storage_key,mime_type FROM manual_artwork_resources WHERE storage_key=$1 AND (
 EXISTS(SELECT FROM release_corrections WHERE field='artwork' AND value->>'ref'=$1)
 OR EXISTS(SELECT FROM track_corrections WHERE field='artwork' AND value->>'ref'=$1))
 UNION ALL SELECT storage_key,'image/' || split_part(storage_key,'.',-1) FROM artwork_retained WHERE storage_key=$1 LIMIT 1`, resourceID).Scan(&key, &mime); err != nil {
		return Resource{}, err
	}
	if !safeStorageKey(key) {
		return Resource{}, errors.New("unsafe artwork storage key")
	}
	resource := Resource{ID: key, MIMEType: mime}
	s.known.add(epoch, resource)
	return resource, nil
}

// Known 返回最近由 Lookup 确认存在、之后没有被 Discard 删除的资源，不查数据库。
func (s *Store) Known(resourceID string) (Resource, bool) { return s.known.get(resourceID) }

// Read 读取封面文件的字节。文件不存在或不可读时返回错误。
func (s *Store) Read(resource Resource) ([]byte, error) {
	if !safeStorageKey(resource.ID) {
		return nil, errors.New("unsafe artwork storage key")
	}
	return os.ReadFile(filepath.Join(s.directory, resource.ID))
}

// safeStorageKey 只接受内容寻址存储键的形状：非空、不超过 255 字节，只含字母、数字、点、下划线与连字符，
// 且不是 "." 或 ".."。这样键既不会逃出数据目录，也不会破坏作为 ETag 写进响应头的引号语法。
func safeStorageKey(key string) bool {
	if key == "" || len(key) > 255 || key == "." || key == ".." {
		return false
	}
	for index := 0; index < len(key); index++ {
		character := key[index]
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '.' || character == '_' || character == '-') {
			return false
		}
	}
	return true
}

type Stored struct {
	Key, Hash, MIMEType string
	Width, Height       int
	file                *os.File
	size                int64
}

// ValidateImage 校验封面源的大小、文件头与尺寸，不访问文件系统或数据库。
func ValidateImage(data []byte) (string, error) {
	if len(data) > 16<<20 {
		return "", fmt.Errorf("artwork too large")
	}
	mimeType := SniffMIME(data)
	if mimeType == "" {
		return "", fmt.Errorf("unsupported artwork")
	}
	width, height := dimensions(data, mimeType)
	if width <= 0 || height <= 0 {
		return "", fmt.Errorf("invalid artwork")
	}
	return mimeType, nil
}

// Describe 只校验字节并确定内容寻址资源，不接触文件或数据库。
func (s *Store) Describe(data []byte) (Stored, error) {
	mimeType, err := ValidateImage(data)
	if err != nil {
		return Stored{}, err
	}
	width, height := dimensions(data, mimeType)
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	key := hash + "." + strings.TrimPrefix(strings.TrimPrefix(mimeType, "image/"), "x-")
	return Stored{Key: key, Hash: hash, MIMEType: mimeType, Width: width, Height: height}, nil
}

func lockStorageKey(ctx context.Context, tx *sql.Tx, key string) error {
	// ARTW 是内容寻址文件的锁类别，同一键的绑定、缺失修复与清理互斥。
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1::integer, hashtext($2))`, 0x41525457, key)
	return err
}

func (s *Store) Exists(key string) bool {
	if !safeStorageKey(key) {
		return false
	}
	info, err := os.Lstat(filepath.Join(s.directory, key))
	return err == nil && info.Mode().IsRegular()
}

// BindManualRef 在键锁内核对文件存在并保留尺寸，使人工层独立于扫描或外部关联。
func (s *Store) BindManualRef(ctx context.Context, tx *sql.Tx, key string) (bool, error) {
	if !safeStorageKey(key) {
		return false, nil
	}
	if err := lockStorageKey(ctx, tx, key); err != nil {
		return false, err
	}
	if !s.Exists(key) {
		return false, nil
	}
	var known bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM manual_artwork_resources WHERE storage_key=$1)`, key).Scan(&known); err != nil || known {
		return known, err
	}
	data, err := s.Read(Resource{ID: key})
	if err != nil {
		return false, err
	}
	stored, err := s.Describe(data)
	if err != nil {
		return false, nil
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO manual_artwork_resources(storage_key,mime_type,width,height) VALUES($1,$2,$3,$4)`, key, stored.MIMEType, stored.Width, stored.Height)
	return err == nil, err
}

// Prepare 在扫描事务外校验并发布内容文件。打开的文件描述符保留该内容，
// 即使另一个清理事务在绑定前删除了目录项，也能按相同字节恢复它。
func (s *Store) Prepare(data []byte) (Stored, error) {
	stored, err := s.Describe(data)
	if err != nil {
		return Stored{}, err
	}
	stored.file, _, err = s.prepareFile(stored.Key, data)
	stored.size = int64(len(data))
	return stored, err
}

func (s *Store) WriteIfChanged(ctx context.Context, tx *sql.Tx, data []byte, stored Stored) (bool, error) {
	if !safeStorageKey(stored.Key) {
		return false, errors.New("unsafe artwork storage key")
	}
	if err := lockStorageKey(ctx, tx, stored.Key); err != nil {
		return false, err
	}
	file, wrote, err := s.prepareFile(stored.Key, data)
	if err != nil {
		return wrote, err
	}
	return wrote, file.Close()
}

func (s *Store) prepareFile(key string, data []byte) (*os.File, bool, error) {
	path := filepath.Join(s.directory, key)
	info, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	if err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		file, err := os.Open(path)
		if err == nil {
			existing, readErr := io.ReadAll(io.LimitReader(file, int64(len(data))+1))
			if readErr == nil && bytes.Equal(existing, data) {
				return file, false, nil
			}
			file.Close()
			if readErr != nil {
				return nil, false, readErr
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, false, err
		}
	}
	if err := os.MkdirAll(s.directory, 0o750); err != nil {
		return nil, false, err
	}
	file, err := s.publishFile(key, bytes.NewReader(data))
	return file, err == nil, err
}

func (s *Store) publishFile(key string, source io.Reader) (*os.File, error) {
	file, err := os.CreateTemp(s.directory, ".artwork-*")
	if err != nil {
		return nil, err
	}
	if err = file.Chmod(0o640); err == nil {
		_, err = io.Copy(file, source)
	}
	if err == nil {
		err = os.Rename(file.Name(), filepath.Join(s.directory, key))
	}
	if err != nil {
		file.Close()
		os.Remove(file.Name())
		return nil, err
	}
	return file, nil
}

// Discard 在没有任何引用时删除封面文件和它的全部缩略图；仍有引用时什么都不做。
func (s *Store) Discard(ctx context.Context, db TxBeginner, key string) error {
	if !safeStorageKey(key) {
		return errors.New("unsafe artwork storage key")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockStorageKey(ctx, tx, key); err != nil {
		return err
	}
	var references int64
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM release_artworks WHERE storage_key=$1)
 + (SELECT count(*) FROM release_external_artworks WHERE storage_key=$1)
 + (SELECT count(*) FROM artist_external_artworks WHERE storage_key=$1)
 + (SELECT count(*) FROM artist_manual_artworks WHERE storage_key=$1)
 + (SELECT count(*) FROM release_corrections WHERE field='artwork' AND value->>'ref'=$1)
 + (SELECT count(*) FROM track_corrections WHERE field='artwork' AND value->>'ref'=$1)
 + (SELECT count(*) FROM artwork_retained WHERE storage_key=$1)`, key).Scan(&references); err != nil {
		return err
	}
	if references == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM manual_artwork_resources WHERE storage_key=$1`, key); err != nil {
			return err
		}
		s.known.forget(key)
		if err := os.Remove(filepath.Join(s.directory, key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := s.removeThumbnails(key); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// dimensions 从图片头部读取宽高；格式不受支持或数据被截断时返回 0, 0。
func dimensions(data []byte, mimeType string) (int, int) {
	switch mimeType {
	case "image/png":
		if len(data) >= 24 {
			return int(binary.BigEndian.Uint32(data[16:20])), int(binary.BigEndian.Uint32(data[20:24]))
		}
	case "image/gif":
		if len(data) >= 10 {
			return int(binary.LittleEndian.Uint16(data[6:8])), int(binary.LittleEndian.Uint16(data[8:10]))
		}
	case "image/jpeg":
		for offset := 2; offset+9 < len(data); {
			if data[offset] != 0xff {
				offset++
				continue
			}
			marker := data[offset+1]
			offset += 2
			if marker == 0xd8 || marker == 0xd9 || marker == 0x01 || marker >= 0xd0 && marker <= 0xd7 {
				continue
			}
			if offset+2 > len(data) {
				break
			}
			length := int(binary.BigEndian.Uint16(data[offset : offset+2]))
			if length < 2 || offset+length > len(data) {
				break
			}
			if (marker >= 0xc0 && marker <= 0xc3 || marker >= 0xc5 && marker <= 0xc7 || marker >= 0xc9 && marker <= 0xcb || marker >= 0xcd && marker <= 0xcf) && length >= 7 {
				return int(binary.BigEndian.Uint16(data[offset+5 : offset+7])), int(binary.BigEndian.Uint16(data[offset+3 : offset+5]))
			}
			offset += length
		}
	case "image/webp":
		if len(data) < 30 {
			break
		}
		switch string(data[12:16]) {
		case "VP8X":
			width := 1 + int(data[24]) + int(data[25])<<8 + int(data[26])<<16
			height := 1 + int(data[27]) + int(data[28])<<8 + int(data[29])<<16
			return width, height
		case "VP8 ":
			if data[23] == 0x9d && data[24] == 0x01 && data[25] == 0x2a {
				return int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff), int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff)
			}
		case "VP8L":
			if data[20] == 0x2f {
				width := 1 + int(data[21]) + int(data[22]&0x3f)<<8
				height := 1 + int(data[22]>>6) + int(data[23])<<2 + int(data[24]&0x0f)<<10
				return width, height
			}
		}
	}
	return 0, 0
}

// SniffMIME 按文件头识别受支持的封面格式（jpeg、png、gif、webp），无法识别时返回空串。
func SniffMIME(data []byte) string {
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg"
	}
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png"
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "image/gif"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	return ""
}
