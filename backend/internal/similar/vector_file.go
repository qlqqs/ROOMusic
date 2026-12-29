package similar

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

const fileFormat = 1

// errVectorFile 表示索引文件不可再用，须丢弃并从数据库重建。
var errVectorFile = errors.New("similar vector file unusable")

// fileHeader 之后依次是全部键、全部向量、全部标签，各段都是定长记录，记录按曲目 ID 升序。
type fileHeader struct {
	Magic                          [8]byte
	Format, Dim, Tags, TagsVersion uint32
	Model                          [64]byte
	Count                          uint64
	KeysChecksum, HeaderChecksum   uint32
}

// fileKey 使启动和刷新只读键就能认出仍然有效的记录。
type fileKey struct {
	ID         trackID
	AnalyzedAt int64
	Row        uint32
	Tagged     uint32
	InvNorm    float64
}

var (
	headerSize = int64(binary.Size(fileHeader{}))
	keySize    = int64(binary.Size(fileKey{}))
)

func newHeader(count int, keysChecksum uint32) fileHeader {
	h := fileHeader{
		Magic: [8]byte([]byte("RMSOUND\n")), Format: fileFormat, Dim: sonic.EmbeddingDim, Tags: sonic.TagCount,
		TagsVersion: sonic.TagsVersion, Count: uint64(count), KeysChecksum: keysChecksum,
	}
	copy(h.Model[:], sonic.Model)
	h.HeaderChecksum = h.checksum()
	return h
}

func (h fileHeader) checksum() uint32 {
	h.HeaderChecksum = 0
	sum := crc32.NewIEEE()
	_ = binary.Write(sum, binary.LittleEndian, h)
	return sum.Sum32()
}

// vectorFile 发布后只读。文件被替换后仍可由在途查询读取，没有索引再引用它时由运行时回收并关闭句柄。
type vectorFile struct {
	file   *os.File
	header fileHeader
	broken atomic.Bool
}

func (f *vectorFile) count() int {
	if f == nil {
		return 0
	}
	return int(f.header.Count)
}

func sectionOffset(s section, count int) int64 {
	offset := headerSize + int64(count)*keySize
	if s == tagSection {
		offset += int64(count) * sonic.EmbeddingDim
	}
	return offset
}

func (f *vectorFile) read(s section, first uint32, data []byte) error {
	if _, err := f.file.ReadAt(data, sectionOffset(s, f.count())+int64(first)*int64(s.width())); err != nil {
		return f.fail(err)
	}
	return nil
}

func (f *vectorFile) fail(err error) error {
	f.broken.Store(true)
	return fmt.Errorf("%w: %w", errVectorFile, err)
}

// keyReader 按记录次序读键，与同样按曲目 ID 升序的成员归并。
type keyReader struct {
	file   *vectorFile
	source *bufio.Reader
	sum    uint32
	next   int
	key    fileKey
	loaded bool
}

func (f *vectorFile) keys() *keyReader {
	r := &keyReader{file: f}
	if f != nil {
		r.source = bufio.NewReaderSize(io.NewSectionReader(f.file, headerSize, int64(f.count())*keySize), 1<<18)
	}
	return r
}

func (r *keyReader) advance() (bool, error) {
	if r.next == r.file.count() {
		r.loaded = false
		return false, nil
	}
	var raw [64]byte
	data := raw[:keySize]
	if _, err := io.ReadFull(r.source, data); err != nil {
		return false, r.file.fail(err)
	}
	r.sum = crc32.Update(r.sum, crc32.IEEETable, data)
	copy(r.key.ID[:], data)
	r.key.AnalyzedAt = int64(binary.LittleEndian.Uint64(data[16:]))
	r.key.Row = binary.LittleEndian.Uint32(data[24:])
	r.key.Tagged = binary.LittleEndian.Uint32(data[28:])
	r.key.InvNorm = math.Float64frombits(binary.LittleEndian.Uint64(data[32:]))
	r.next++
	r.loaded = true
	return true, nil
}

// seek 前进到 id，返回版本相同的记录号。
func (r *keyReader) seek(id trackID, v version) (record uint32, ok bool, err error) {
	for !r.loaded || r.key.ID.compare(id) < 0 {
		if more, err := r.advance(); !more {
			return 0, false, err
		}
	}
	return uint32(r.next - 1), r.key.ID == id && version{r.key.AnalyzedAt, r.key.Row} == v, nil
}

// finish 读完剩余的键并核对校验和。
func (r *keyReader) finish() error {
	for {
		more, err := r.advance()
		if err != nil {
			return err
		}
		if !more {
			break
		}
	}
	if r.file != nil && r.sum != r.file.header.KeysChecksum {
		return r.file.fail(errors.New("key checksum mismatch"))
	}
	return nil
}

// fileCache 管理数据目录里的索引文件。文件只是派生缓存，任何时候都可以删除；
// 目录写不进去后不再尝试，向量留在进程内。
type fileCache struct {
	directory string
	logger    *slog.Logger
	opened    bool
	readOnly  bool
	file      *vectorFile
	// rewriteMinimum 是重写文件前允许留在进程内的最少曲目数。
	rewriteMinimum int
}

// 文件名带全部格式要素，格式变化时换名，旧文件在打开时清理。
func (c *fileCache) path() string {
	return filepath.Join(c.directory, fmt.Sprintf("v%d-%s-%d-t%d.idx", fileFormat, sonic.Model, sonic.EmbeddingDim, sonic.TagsVersion))
}

func (c *fileCache) disable(err error) {
	c.readOnly = true
	c.logger.Warn("声音相似索引无法写入数据目录，向量改为留在内存", "event", "similar.index.cache_unwritable", "module", "similar", "error", err)
}

// current 返回可用的文件，首次调用时打开上次运行留下的文件。没有数据目录时返回空。
func (c *fileCache) current() *vectorFile {
	if c == nil {
		return nil
	}
	if !c.opened {
		c.opened = true
		if err := os.MkdirAll(c.directory, 0o750); err != nil {
			c.disable(err)
			return nil
		}
		c.removeOthers()
		file, err := openVectorFile(c.path())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			c.logger.Warn("声音相似索引文件无效，将重建", "event", "similar.index.cache_invalid", "module", "similar", "error", err)
		}
		c.file = file
	}
	if c.file != nil && c.file.broken.Load() {
		c.file = nil
	}
	return c.file
}

// 其他名称是旧格式或中断的写入。
func (c *fileCache) removeOthers() {
	entries, err := os.ReadDir(c.directory)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if path := filepath.Join(c.directory, entry.Name()); path != c.path() {
			_ = os.Remove(path)
		}
	}
}

func openVectorFile(path string) (*vectorFile, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	f := &vectorFile{file: file}
	if err := f.verify(); err != nil {
		_ = file.Close()
		return nil, err
	}
	return f, nil
}

func (f *vectorFile) verify() error {
	if err := binary.Read(io.NewSectionReader(f.file, 0, headerSize), binary.LittleEndian, &f.header); err != nil {
		return f.fail(err)
	}
	if f.header.Count >= inMemory || f.header != newHeader(int(f.header.Count), f.header.KeysChecksum) {
		return f.fail(errors.New("header mismatch"))
	}
	info, err := f.file.Stat()
	if err != nil {
		return f.fail(err)
	}
	if info.Size() != fileSize(f.count()) {
		return f.fail(errors.New("unexpected size"))
	}
	return nil
}

func fileSize(count int) int64 {
	return sectionOffset(tagSection, count) + int64(count)*sonic.TagCount
}

// errCacheWrite 区分写文件失败与读数据库失败，前者退回进程内。
var errCacheWrite = errors.New("write similar vector file")

// write 把 idx 的全部曲目写成新文件并替换旧文件。missing 按次序给出待读数据库的下标，
// fetch 读取其中一批。旧文件在替换前后都可继续读取，写入期间不影响查询。
func (c *fileCache) write(ctx context.Context, idx *Index, missing []int32, fetch fetchVectors) (*vectorFile, error) {
	file, err := os.CreateTemp(c.directory, "*.tmp")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errCacheWrite, err)
	}
	if err := writeVectors(ctx, file, idx, missing, fetch); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return nil, err
	}
	if err := publishFile(file, c.path()); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return nil, fmt.Errorf("%w: %w", errCacheWrite, err)
	}
	written := &vectorFile{file: file}
	if err := written.verify(); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("%w: %w", errCacheWrite, err)
	}
	c.file = written
	return written, nil
}

func publishFile(file *os.File, path string) error {
	if err := file.Sync(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func writeVectors(ctx context.Context, file *os.File, idx *Index, missing []int32, fetch fetchVectors) error {
	count := idx.Len()
	writeAt := func(data []byte, offset int64) error {
		if _, err := file.WriteAt(data, offset); err != nil {
			return fmt.Errorf("%w: %w", errCacheWrite, err)
		}
		return nil
	}
	pending := make([]bool, count)
	for _, at := range missing {
		pending[at] = true
	}
	sections := []section{vectorSection, tagSection}
	buffers := make([][]byte, len(sections))
	for i, s := range sections {
		buffers[i] = make([]byte, fetchBatch*s.width())
	}
	for from := 0; from < count; from += fetchBatch {
		end := min(from+fetchBatch, count)
		var members, absent []int32
		for at := from; at < end; at++ {
			if pending[at] {
				absent = append(absent, int32(at))
			} else {
				members = append(members, int32(at))
			}
		}
		for i, s := range sections {
			clear(buffers[i])
			if err := idx.load(ctx, s, members, func(j int, data []byte) {
				copy(buffers[i][(int(members[j])-from)*s.width():], data)
			}); err != nil {
				return err
			}
		}
		if err := fetch(ctx, absent, func(at int32, r *record, invNorm float64, tagged bool) {
			idx.invNorms[at], idx.tagged[at] = invNorm, tagged
			for i, s := range sections {
				copy(buffers[i][(int(at)-from)*s.width():], r.section(s))
			}
		}); err != nil {
			return err
		}
		for i, s := range sections {
			if err := writeAt(buffers[i][:(end-from)*s.width()], sectionOffset(s, count)+int64(from)*int64(s.width())); err != nil {
				return err
			}
		}
	}
	// 键含逆范数，待全部向量读完后写入。
	sum := crc32.NewIEEE()
	keys := make([]byte, 0, fetchBatch*keySize)
	for from := 0; from < count; from += fetchBatch {
		keys = keys[:0]
		for at := from; at < min(from+fetchBatch, count); at++ {
			tagged := uint32(0)
			if idx.tagged[at] {
				tagged = 1
			}
			keys = append(keys, idx.ids[at][:]...)
			keys = binary.LittleEndian.AppendUint64(keys, uint64(idx.versions[at].analyzedAt))
			keys = binary.LittleEndian.AppendUint32(keys, idx.versions[at].row)
			keys = binary.LittleEndian.AppendUint32(keys, tagged)
			keys = binary.LittleEndian.AppendUint64(keys, math.Float64bits(idx.invNorms[at]))
		}
		_, _ = sum.Write(keys)
		if err := writeAt(keys, headerSize+int64(from)*keySize); err != nil {
			return err
		}
	}
	header, err := binary.Append(nil, binary.LittleEndian, newHeader(count, sum.Sum32()))
	if err != nil {
		return err
	}
	return writeAt(header, 0)
}
