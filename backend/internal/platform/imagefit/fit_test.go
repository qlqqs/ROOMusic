package imagefit

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func smallPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// touchedReader 记录解码是否已经开始读取输入。
type touchedReader struct {
	io.Reader
	touched atomic.Bool
}

func newTouchedReader(data []byte) *touchedReader {
	return &touchedReader{Reader: bytes.NewReader(data)}
}

func (r *touchedReader) Read(p []byte) (int, error) {
	r.touched.Store(true)
	return r.Reader.Read(p)
}

// slot 是一次停在 use 里占着名额的解码，像素数按 side×side 计；数据用小图，只有配置里的尺寸参与名额计算。
type slot struct {
	input   *touchedReader
	release chan struct{}
	done    chan error
}

// decodeSquare 开始一次解码，拿到名额后停在 use 里，直到 release 关闭。在 synctest 气泡里调用，
// synctest.Wait 之后 input.touched 就是“有没有拿到名额”。
func decodeSquare(ctx context.Context, data []byte, side int) *slot {
	s := &slot{input: newTouchedReader(data), release: make(chan struct{}), done: make(chan error, 1)}
	go func() {
		s.done <- Decode(ctx, s.input, image.Config{Width: side, Height: side}, func(image.Image) error {
			<-s.release
			return nil
		})
	}()
	return s
}

func (s *slot) finish(t *testing.T) {
	t.Helper()
	close(s.release)
	if err := <-s.done; err != nil {
		t.Errorf("占用名额的解码：%v", err)
	}
}

// requireBudgetReturned 确认名额已经全部归还：占满总额的图可以立刻开始。
func requireBudgetReturned(t *testing.T, data []byte) {
	t.Helper()
	whole := decodeSquare(t.Context(), data, 4096)
	synctest.Wait()
	if !whole.input.touched.Load() {
		t.Error("名额没有全部归还，占满总额的图仍在等待")
	}
	whole.finish(t)
}

func TestDecodeRunsSevenCommonCoversAndQueuesTheEighth(t *testing.T) {
	data := smallPNG(t)
	synctest.Test(t, func(t *testing.T) {
		var covers []*slot
		for range 7 {
			covers = append(covers, decodeSquare(t.Context(), data, 1500))
		}
		synctest.Wait()
		for i, cover := range covers {
			if !cover.input.touched.Load() {
				t.Errorf("第 %d 张 1500×1500 没有并行解码", i+1)
			}
		}
		eighth := decodeSquare(t.Context(), data, 1500)
		synctest.Wait()
		if eighth.input.touched.Load() {
			t.Error("名额不够时第 8 张已开始解码")
		}
		// 剩余名额够放下这张小图，但前面有更大的在排队，先到先得。
		small := decodeSquare(t.Context(), data, 8)
		synctest.Wait()
		if small.input.touched.Load() {
			t.Error("小图插到了排队的大图前面")
		}
		covers[0].finish(t)
		synctest.Wait()
		if !eighth.input.touched.Load() || !small.input.touched.Load() {
			t.Error("名额归还后排队的图仍在等待")
		}
		for _, running := range append(covers[1:], eighth, small) {
			running.finish(t)
		}
		requireBudgetReturned(t, data)
	})
}

func TestDecodeRunsTheLargestImageAlone(t *testing.T) {
	data := smallPNG(t)
	synctest.Test(t, func(t *testing.T) {
		first := decodeSquare(t.Context(), data, 8)
		synctest.Wait()
		largest := decodeSquare(t.Context(), data, 4096)
		synctest.Wait()
		if largest.input.touched.Load() {
			t.Error("还有图在解码时，占满总额的图已开始解码")
		}
		first.finish(t)
		synctest.Wait()
		if !largest.input.touched.Load() {
			t.Fatal("名额全部空出后，占满总额的图仍在等待")
		}
		second := decodeSquare(t.Context(), data, 8)
		synctest.Wait()
		if second.input.touched.Load() {
			t.Error("总额被占满时另一张图已开始解码")
		}
		largest.finish(t)
		second.finish(t)
	})
}

func TestDecodeReturnsWhenContextEndsWhileWaiting(t *testing.T) {
	data := smallPNG(t)
	synctest.Test(t, func(t *testing.T) {
		whole := decodeSquare(t.Context(), data, 4096)
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		waiting := decodeSquare(ctx, data, 1500)
		synctest.Wait()
		select {
		case err := <-waiting.done:
			t.Fatalf("总额被占满时没有等待，得到 %v", err)
		default:
		}
		cancel()
		synctest.Wait()
		select {
		case err := <-waiting.done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("等待名额时取消得到 %v", err)
			}
		default:
			t.Error("取消后仍在等待名额")
		}
		if waiting.input.touched.Load() {
			t.Error("取消的请求读取了输入")
		}
		whole.finish(t)
		requireBudgetReturned(t, data)
	})
}

func TestDecodeReturnsTheSlotWhenDecodingOrUseFails(t *testing.T) {
	data := smallPNG(t)
	synctest.Test(t, func(t *testing.T) {
		largest := image.Config{Width: 4096, Height: 4096}
		if err := Decode(t.Context(), bytes.NewReader([]byte("not an image")), largest, nil); !errors.Is(err, ErrUndecodable) {
			t.Errorf("解码失败得到 %v，期望 ErrUndecodable", err)
		}
		failure := errors.New("synthetic use failure")
		if err := Decode(t.Context(), bytes.NewReader(data), largest, func(image.Image) error { return failure }); !errors.Is(err, failure) {
			t.Errorf("use 失败得到 %v，期望原样返回", err)
		}
		requireBudgetReturned(t, data)
	})
}

func TestDecodeKeepsPixelsInUseWithinTheBudget(t *testing.T) {
	data := smallPNG(t)
	var inUse, peak, active, parallel atomic.Int64
	raise := func(peak *atomic.Int64, value int64) {
		for {
			old := peak.Load()
			if value <= old || peak.CompareAndSwap(old, value) {
				return
			}
		}
	}
	var group sync.WaitGroup
	for i := range 40 {
		side := []int{600, 1500, 3000, 1000}[i%4]
		group.Go(func() {
			err := Decode(context.Background(), bytes.NewReader(data), image.Config{Width: side, Height: side}, func(src image.Image) error {
				raise(&peak, inUse.Add(int64(side*side)))
				raise(&parallel, active.Add(1))
				time.Sleep(2 * time.Millisecond)
				_, _, err := Encode(src, 4, false)
				active.Add(-1)
				inUse.Add(-int64(side * side))
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if peak.Load() > 16<<20 {
		t.Errorf("同时解码的像素总数最多为 %d，超过总额 %d", peak.Load(), 16<<20)
	}
	if parallel.Load() < 2 {
		t.Errorf("总额内的图没有并行解码，最多同时 %d 张", parallel.Load())
	}
}

func TestDecodeRejectsImagesAbove16MiPixelsBeforeReading(t *testing.T) {
	data := smallPNG(t)
	for _, tc := range []struct {
		name          string
		width, height int
		allowed       bool
	}{
		{"4096×4096 在预算内", 4096, 4096, true},
		{"4097×4096 超出预算", 4097, 4096, false},
		{"8192×8192 超出预算", 8192, 8192, false},
		{"零宽度", 0, 4096, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTouchedReader(data)
			err := Decode(context.Background(), r, image.Config{Width: tc.width, Height: tc.height}, func(image.Image) error { return nil })
			if tc.allowed {
				if err != nil {
					t.Fatalf("预算内的图片被拒绝：%v", err)
				}
				return
			}
			if !errors.Is(err, ErrUndecodable) {
				t.Fatalf("超出预算得到 %v，期望 ErrUndecodable", err)
			}
			if r.touched.Load() {
				t.Fatal("超出预算的图片仍被读取")
			}
		})
	}
}
