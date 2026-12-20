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
	"time"
)

func smallPNG(t *testing.T) ([]byte, image.Config) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), cfg
}

// touchedReader 记录解码是否已经开始读取输入。
type touchedReader struct {
	io.Reader
	touched chan struct{}
	once    sync.Once
}

func newTouchedReader(data []byte) *touchedReader {
	return &touchedReader{Reader: bytes.NewReader(data), touched: make(chan struct{})}
}

func (r *touchedReader) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.touched) })
	return r.Reader.Read(p)
}

// holdSlot 让一次解码停在 use 里占住名额，返回释放函数。
func holdSlot(t *testing.T) func() {
	t.Helper()
	data, cfg := smallPNG(t)
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Decode(context.Background(), bytes.NewReader(data), cfg, func(image.Image) error {
			close(entered)
			<-release
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("第一张图没有开始解码")
	}
	var once sync.Once
	stop := func() {
		once.Do(func() {
			close(release)
			if err := <-done; err != nil {
				t.Errorf("占用名额的解码：%v", err)
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

func TestDecodeStartsOnlyAfterTheSlotIsFree(t *testing.T) {
	release := holdSlot(t)
	data, cfg := smallPNG(t)
	second := newTouchedReader(data)
	done := make(chan error, 1)
	go func() { done <- Decode(context.Background(), second, cfg, func(image.Image) error { return nil }) }()
	select {
	case <-second.touched:
		t.Fatal("名额被占用时第二张图已开始解码")
	case <-time.After(100 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("名额释放后的解码：%v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("名额释放后第二张图仍在等待")
	}
}

func TestDecodeReturnsWhenContextEndsWhileWaiting(t *testing.T) {
	holdSlot(t)
	data, cfg := smallPNG(t)
	waiting := newTouchedReader(data)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Decode(ctx, waiting, cfg, func(image.Image) error { return nil }) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("等待名额时取消得到 %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("取消后仍在等待名额")
	}
	select {
	case <-waiting.touched:
		t.Fatal("取消的请求读取了输入")
	default:
	}
}

func TestDecodeRunsAtMostOneImageAtATime(t *testing.T) {
	data, cfg := smallPNG(t)
	var active, peak atomic.Int32
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			err := Decode(context.Background(), bytes.NewReader(data), cfg, func(src image.Image) error {
				n := active.Add(1)
				for {
					old := peak.Load()
					if n <= old || peak.CompareAndSwap(old, n) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				_, _, err := Encode(src, 4, false)
				active.Add(-1)
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if peak.Load() != 1 {
		t.Fatalf("同时解码与缩放的图片数最多为 %d，期望 1", peak.Load())
	}
}

func TestDecodeRejectsImagesAbove16MiPixelsBeforeReading(t *testing.T) {
	data, _ := smallPNG(t)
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
			select {
			case <-r.touched:
				t.Fatal("超出预算的图片仍被读取")
			default:
			}
		})
	}
}
