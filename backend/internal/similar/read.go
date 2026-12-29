package similar

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"

	"golang.org/x/sync/errgroup"

	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

// section 选择读取向量还是标签，两者在文件里分段存放，选曲时不必读标签。
type section int

const (
	vectorSection section = iota
	tagSection
)

func (s section) width() int {
	if s == tagSection {
		return sonic.TagCount
	}
	return sonic.EmbeddingDim
}

func (r *record) section(s section) []byte {
	if s == tagSection {
		return r.tags[:]
	}
	return r.vector[:]
}

const (
	blockRecords = 1024
	// 相距不超过这么多条记录时连同中间的一起读，少发一次读取。
	blockGap = 16
)

var blocks = sync.Pool{New: func() any {
	block := make([]byte, blockRecords*sonic.EmbeddingDim)
	return &block
}}

// load 按 members 的次序给出每首曲目的数据，相邻的文件记录合并读取。data 只在 visit 内有效。
func (idx *Index) load(ctx context.Context, s section, members []int32, visit func(i int, data []byte)) error {
	block := blocks.Get().(*[]byte)
	defer blocks.Put(block)
	width := s.width()
	for i := 0; i < len(members); {
		first := idx.loc[members[i]]
		if first&inMemory != 0 {
			visit(i, idx.delta[first&^inMemory].section(s))
			i++
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		last, end := first, i+1
		for ; end < len(members); end++ {
			next := idx.loc[members[end]]
			if next&inMemory != 0 {
				continue
			}
			if next <= last || next-last > blockGap || next-first >= blockRecords {
				break
			}
			last = next
		}
		data := (*block)[:int(last-first+1)*width]
		if err := idx.base.read(s, first, data); err != nil {
			return err
		}
		for ; i < end; i++ {
			loc := idx.loc[members[i]]
			if loc&inMemory != 0 {
				visit(i, idx.delta[loc&^inMemory].section(s))
				continue
			}
			offset := int(loc-first) * width
			visit(i, data[offset:offset+width])
		}
	}
	return nil
}

// scan 分块并行读取 want 选中的全部曲目，返回前结束所有协程。
// 每个协程各用一个 visitor 给出的函数，汇总量可以各记各的。
func (idx *Index) scan(ctx context.Context, s section, want func(int32) bool, visitor func() func(at int32, data []byte)) error {
	var cursor atomic.Int64
	group, ctx := errgroup.WithContext(ctx)
	for range min(runtime.GOMAXPROCS(0), (idx.Len()+blockRecords-1)/blockRecords) {
		visit := visitor()
		group.Go(func() error {
			members := make([]int32, 0, blockRecords)
			for {
				end := int(cursor.Add(blockRecords))
				if end-blockRecords >= idx.Len() {
					return nil
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				members = members[:0]
				for at := end - blockRecords; at < min(end, idx.Len()); at++ {
					if want(int32(at)) {
						members = append(members, int32(at))
					}
				}
				if err := idx.load(ctx, s, members, func(i int, data []byte) { visit(members[i], data) }); err != nil {
					return err
				}
			}
		})
	}
	return group.Wait()
}
