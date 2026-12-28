// Package similar 按曲目的声音向量发现相似曲目。
package similar

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"
	"golang.org/x/text/width"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

type vector struct {
	values  [sonic.EmbeddingDim]int8
	invNorm float64
}

func quantize(raw *sonic.Embedding) vector {
	var peak float64
	for _, x := range raw {
		peak = max(peak, math.Abs(float64(x)))
	}
	var v vector
	if peak == 0 {
		return v
	}
	// L2 归一化的因子在随后除以本向量峰值时约掉；保存量化向量的逆范数用于余弦与加权平均。
	var squares int32
	for i, x := range raw {
		q := int8(math.Round(float64(x) * 127 / peak))
		v.values[i] = q
		squares += int32(q) * int32(q)
	}
	if squares > 0 {
		v.invNorm = 1 / math.Sqrt(float64(squares))
	}
	return v
}

// trackID 是曲目 UUID 的 16 字节，字节序与小写文本、数据库的排序一致。
type trackID [16]byte

// parseID 只认小写的规范写法，与数据库给出的文本一致。
func parseID(text string) (trackID, bool) {
	var id trackID
	digits := strings.ReplaceAll(text, "-", "")
	if len(digits) != hex.EncodedLen(len(id)) {
		return id, false
	}
	_, err := hex.Decode(id[:], []byte(digits))
	return id, err == nil && id.String() == text
}

func parseMemberID(text string) (trackID, error) {
	id, ok := parseID(text)
	if !ok {
		return id, fmt.Errorf("invalid track id %q", text)
	}
	return id, nil
}

func (id trackID) String() string {
	var text [36]byte
	hex.Encode(text[:8], id[:4])
	hex.Encode(text[9:13], id[4:6])
	hex.Encode(text[14:18], id[6:8])
	hex.Encode(text[19:23], id[8:10])
	hex.Encode(text[24:], id[10:])
	text[8], text[13], text[18], text[23] = '-', '-', '-', '-'
	return string(text[:])
}

func (id trackID) compare(other trackID) int { return bytes.Compare(id[:], other[:]) }

// version 识别一条分析结果：同一时间重写的行由行版本区分。
type version struct {
	analyzedAt int64
	row        uint32
}

func versionOf(analyzedAt time.Time, row uint32) version {
	return version{analyzedAt.UnixMicro(), row}
}

// names 把重复出现的专辑组与主艺人键换成编号。
type names struct {
	keys  []string
	codes map[string]int32
}

func (n *names) code(key string) int32 {
	code, ok := n.codes[key]
	if !ok {
		code = int32(len(n.keys))
		n.codes[key] = code
		n.keys = append(n.keys, key)
	}
	return code
}

// find 对未收录的键返回 -1，不与任何曲目的编号相等。
func (n *names) find(key string) int32 {
	if code, ok := n.codes[key]; ok {
		return code
	}
	return -1
}

func (n *names) clone() names {
	return names{keys: slices.Clone(n.keys), codes: maps.Clone(n.codes)}
}

// record 是留在进程内的一首曲目的量化向量与标签。
type record struct {
	vector [sonic.EmbeddingDim]byte
	tags   [sonic.TagCount]byte
}

// inMemory 标记 loc 的低位是 delta 的下标；否则是 base 的记录号。
const inMemory = 1 << 31

// Index 是一次发布的只读索引。各数组以曲目 ID 升序的同一下标对应一首曲目，
// 向量与标签在 base 文件或进程内的 delta 中。
type Index struct {
	ids             []trackID
	versions        []version
	albums, artists []int32
	titles          []string
	invNorms        []float64
	tagged          []bool
	loc             []uint32

	albumKeys, artistKeys names
	base                  *vectorFile
	delta                 []*record

	countsMu sync.Mutex
	counts   map[int][sonic.TagCount]int
}

func newIndex(capacity int) *Index {
	return &Index{
		ids: make([]trackID, 0, capacity), versions: make([]version, 0, capacity),
		albums: make([]int32, 0, capacity), artists: make([]int32, 0, capacity), titles: make([]string, 0, capacity),
		invNorms: make([]float64, 0, capacity), tagged: make([]bool, 0, capacity), loc: make([]uint32, 0, capacity),
		albumKeys: names{codes: map[string]int32{}}, artistKeys: names{codes: map[string]int32{}},
	}
}

// add 按曲目 ID 升序追加一首曲目，向量位置随后由 inFile 或 keep 给出。
func (idx *Index) add(id trackID, album, artist int32, title string, v version) int32 {
	idx.ids = append(idx.ids, id)
	idx.versions = append(idx.versions, v)
	idx.albums = append(idx.albums, album)
	idx.artists = append(idx.artists, artist)
	idx.titles = append(idx.titles, title)
	idx.invNorms = append(idx.invNorms, 0)
	idx.tagged = append(idx.tagged, false)
	idx.loc = append(idx.loc, 0)
	return int32(len(idx.ids) - 1)
}

func (idx *Index) addMember(m catalog.SimilarTrack) (int32, error) {
	id, err := parseMemberID(m.ID)
	if err != nil {
		return 0, err
	}
	return idx.add(id, idx.albumKeys.code(m.Album), idx.artistKeys.code(m.Artist), TitleKey(m.Title), versionOf(m.AnalyzedAt, m.RowVersion)), nil
}

// carry 原样沿用上一版索引的一首曲目。两版须共用同一个文件和同一套专辑、艺人编号。
func (idx *Index) carry(from *Index, at int32) {
	added := idx.add(from.ids[at], from.albums[at], from.artists[at], from.titles[at], from.versions[at])
	if loc := from.loc[at]; loc&inMemory == 0 {
		idx.inFile(added, loc, from.invNorms[at], from.tagged[at])
	} else {
		idx.keep(added, from.delta[loc&^inMemory], from.invNorms[at], from.tagged[at])
	}
}

// keepFrom 沿用上一版索引里仍在进程内、版本相同的向量。
func (idx *Index) keepFrom(at int32, from *Index) bool {
	if from == nil {
		return false
	}
	old, ok := from.find(idx.ids[at])
	if !ok || from.versions[old] != idx.versions[at] || from.loc[old]&inMemory == 0 {
		return false
	}
	idx.keep(at, from.delta[from.loc[old]&^inMemory], from.invNorms[old], from.tagged[old])
	return true
}

func (idx *Index) inFile(at int32, record uint32, invNorm float64, tagged bool) {
	idx.loc[at], idx.invNorms[at], idx.tagged[at] = record, invNorm, tagged
}

func (idx *Index) keep(at int32, r *record, invNorm float64, tagged bool) {
	idx.loc[at], idx.invNorms[at], idx.tagged[at] = inMemory|uint32(len(idx.delta)), invNorm, tagged
	idx.delta = append(idx.delta, r)
}

// usable 表示索引已发布且它的文件仍能读取。
func (idx *Index) usable() bool {
	return idx != nil && (idx.base == nil || !idx.base.broken.Load())
}

// Len 返回曲目数，下标取 0 到 Len-1。
func (idx *Index) Len() int { return len(idx.ids) }

// Find 返回曲目的下标。
func (idx *Index) Find(id string) (int32, bool) {
	key, ok := parseID(id)
	if !ok {
		return 0, false
	}
	return idx.find(key)
}

func (idx *Index) find(id trackID) (int32, bool) {
	at, ok := slices.BinarySearchFunc(idx.ids, id, trackID.compare)
	return int32(at), ok
}

// TitleKey 规范化标题。全半角折叠后再组合片假名的浊音。
func TitleKey(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(norm.NFC.String(width.Fold.String(title))), " "))
}

type WeightedTrack struct {
	ID     string
	Weight float64
}

type Start struct {
	Kind, ID  string
	Tracks    []WeightedTrack
	Exclude   []string
	OmitStart bool
	// Allow 为 nil 时使用全部候选；空集合表示没有允许的候选。
	Allow map[string]bool
}

// 同一候选只抽一次。有负余弦时按最低分平移权重，剩余权重全为零时等概率补足。
func sample(pool []Ranked, n int, random func() float64) []int {
	n = min(n, len(pool))
	result := make([]int, n)
	if n == len(pool) {
		for i := range result {
			result[i] = i
		}
		return result
	}
	available := make([]int, len(pool))
	for i := range available {
		available[i] = i
	}
	offset := min(0, pool[len(pool)-1].Score)
	for k := range result {
		var total float64
		for _, i := range available {
			total += pool[i].Score - offset
		}
		r := random()
		at := int(r * float64(len(available)))
		if total > 0 {
			target := r * total
			for j, i := range available {
				target -= pool[i].Score - offset
				if target < 0 {
					at = j
					break
				}
			}
		}
		result[k] = available[at]
		available[at] = available[len(available)-1]
		available = available[:len(available)-1]
	}
	sort.Ints(result)
	return result
}
