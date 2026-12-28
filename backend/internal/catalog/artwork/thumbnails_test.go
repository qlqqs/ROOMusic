package artwork

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"golang.org/x/image/draw"

	"github.com/qlqq/roomusic/backend/internal/platform/imagefit"
)

func TestThumbnailSizeRoundsUpToTheNearestBucket(t *testing.T) {
	for size, want := range map[int]int{1: 64, 64: 64, 65: 128, 128: 128, 129: 256, 256: 256, 257: 512, 512: 512, 513: 1024, 1024: 1024, 1025: 1024, 9999: 1024} {
		if got := ThumbnailSize(size); got != want {
			t.Errorf("ThumbnailSize(%d) = %d，期望 %d", size, got, want)
		}
	}
}

func TestNewStoreSharesOneInstancePerDirectory(t *testing.T) {
	directory := t.TempDir()
	if NewStore(directory) != NewStore(directory+"/") {
		t.Error("同一数据目录得到了不同的实例")
	}
	if NewStore(directory) == NewStore(t.TempDir()) {
		t.Error("不同数据目录得到了同一个实例")
	}
}

// referenceThumbnail 是缩略图移到本包之前的步骤：原图不大于档位时原样返回，否则整张解码、CatmullRom 缩放，
// 带透明的 PNG 输出 PNG，其余输出质量 85 的 JPEG。Subsonic 客户端看到的字节不能变。
func referenceThumbnail(t *testing.T, mime string, data []byte, size int) (string, []byte) {
	t.Helper()
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	width, height := src.Bounds().Dx(), src.Bounds().Dy()
	longest := max(width, height)
	if longest <= size {
		return mime, data
	}
	scaled := image.NewNRGBA(image.Rect(0, 0, max(1, width*size/longest), max(1, height*size/longest)))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, src.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	if opaque := src.(interface{ Opaque() bool }).Opaque(); mime == "image/png" && !opaque {
		if err := png.Encode(&buf, scaled); err != nil {
			t.Fatal(err)
		}
		return "image/png", buf.Bytes()
	}
	if err := jpeg.Encode(&buf, scaled, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return "image/jpeg", buf.Bytes()
}

func TestThumbnailMatchesThePreviousStepsByteForByte(t *testing.T) {
	for _, tc := range []struct {
		name, key, mime string
		data            []byte
		ext             string
	}{
		{"透明 PNG", "ab01.png", "image/png", encodePNG(t, gradient(1100, 160, true)), ".png"},
		{"不透明 PNG", "cd02.png", "image/png", encodePNG(t, gradient(1100, 160, false)), ".jpg"},
		{"JPEG", "ef03.jpeg", "image/jpeg", encodeJPEG(t, gradient(160, 1100, false)), ".jpg"},
		{"GIF", "0a04.gif", "image/gif", encodeGIF(t, gradient(1100, 160, false)), ".jpg"},
		{"小于最大档的 PNG", "0b05.png", "image/png", encodePNG(t, gradient(300, 200, true)), ".png"},
	} {
		store := newTestStore(t)
		resource := store.putOriginal(t, tc.key, tc.mime, tc.data)
		for _, size := range thumbnailSizes {
			t.Run(fmt.Sprintf("%s/%d", tc.name, size), func(t *testing.T) {
				wantMIME, want := referenceThumbnail(t, tc.mime, tc.data, size)
				mime, got, err := store.Thumbnail(t.Context(), resource, size)
				if err != nil || mime != wantMIME || !bytes.Equal(got, want) {
					t.Fatalf("得到 %s %d 字节（%v），期望 %s %d 字节", mime, len(got), err, wantMIME, len(want))
				}
				path := filepath.Join(filepath.Dir(store.directory), "cache", "subsonic-art", tc.key[:2], fmt.Sprintf("%s-%d%s", tc.key, size, tc.ext))
				if bytes.Equal(want, tc.data) {
					if fileExists(t, path) {
						t.Fatal("返回原图时不应写缓存")
					}
					return
				}
				if cached, err := os.ReadFile(path); err != nil || !bytes.Equal(cached, want) {
					t.Fatalf("分片缓存文件 %s 与返回的图不一致：%v", path, err)
				}
				mime, got, err = store.Thumbnail(t.Context(), resource, size)
				if err != nil || mime != wantMIME || !bytes.Equal(got, want) {
					t.Fatalf("缓存命中得到 %s %d 字节（%v）", mime, len(got), err)
				}
			})
		}
		if leftovers, _ := filepath.Glob(filepath.Join(store.thumbnails, "*", thumbnailTempPrefix+"*")); len(leftovers) != 0 {
			t.Errorf("%s：留下了临时文件 %v", tc.name, leftovers)
		}
	}
}

// 超出解码像素预算的封面返回 ErrUndecodable（Subsonic 客户端收到通用错误），不写缩放缓存。
func TestThumbnailRejectsImagesAboveThePixelBudget(t *testing.T) {
	store := newTestStore(t)
	resource := store.putOriginal(t, "cover.png", "image/png", oversizedPNG(t, 4097, 4096))
	if _, _, err := store.Thumbnail(t.Context(), resource, 256); !errors.Is(err, imagefit.ErrUndecodable) {
		t.Fatalf("超出预算得到 %v，期望 ErrUndecodable", err)
	}
	if fileExists(t, store.thumbnails) {
		t.Fatal("失败的缩放写入了缓存")
	}
}

// holdDecoder 占满解码总额，让之后的生成都停在等待名额上；返回释放函数。
func holdDecoder(t *testing.T) func() {
	t.Helper()
	data := encodePNG(t, image.NewGray(image.Rect(0, 0, 8, 8)))
	release, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- imagefit.Decode(context.Background(), bytes.NewReader(data), image.Config{Width: 4096, Height: 4096}, func(image.Image) error {
			<-release
			return nil
		})
	}()
	synctest.Wait()
	return func() {
		close(release)
		if err := <-done; err != nil {
			t.Errorf("占用解码名额：%v", err)
		}
	}
}

type thumbnailResult struct {
	data []byte
	err  error
}

func requestThumbnail(ctx context.Context, store *Store, resource Resource, size int) <-chan thumbnailResult {
	result := make(chan thumbnailResult, 1)
	go func() {
		_, data, err := store.Thumbnail(ctx, resource, size)
		result <- thumbnailResult{data, err}
	}()
	return result
}

// requireOneGeneration 确认各请求拿到的是同一次生成的同一份内存；各自生成或各自读缓存时底层数组不同。
func requireOneGeneration(t *testing.T, want []byte, waiting []<-chan thumbnailResult) {
	t.Helper()
	var first []byte
	for i, result := range waiting {
		got := <-result
		if got.err != nil || !bytes.Equal(got.data, want) {
			t.Fatalf("第 %d 个请求得到 %d 字节，错误 %v", i+1, len(got.data), got.err)
		}
		if first == nil {
			first = got.data
		}
		if &got.data[0] != &first[0] {
			t.Errorf("第 %d 个请求另外生成了一次", i+1)
		}
	}
}

func TestThumbnailGeneratesOnceForConcurrentRequests(t *testing.T) {
	data := encodePNG(t, gradient(300, 200, true))
	_, want := referenceThumbnail(t, "image/png", data, 128)
	_, other := referenceThumbnail(t, "image/png", data, 64)
	synctest.Test(t, func(t *testing.T) {
		store := newTestStore(t)
		resource := store.putOriginal(t, "ab01.png", "image/png", data)
		release := holdDecoder(t)
		var waiting []<-chan thumbnailResult
		for range 8 {
			waiting = append(waiting, requestThumbnail(t.Context(), store, resource, 128))
		}
		small := requestThumbnail(t.Context(), store, resource, 64)
		synctest.Wait()
		release()
		requireOneGeneration(t, want, waiting)
		// 另一档不与它合并。
		requireOneGeneration(t, other, []<-chan thumbnailResult{small})
	})
}

func TestThumbnailWaitersSurviveACanceledInitiator(t *testing.T) {
	data := encodePNG(t, gradient(300, 200, true))
	_, want := referenceThumbnail(t, "image/png", data, 128)
	synctest.Test(t, func(t *testing.T) {
		store := newTestStore(t)
		resource := store.putOriginal(t, "ab01.png", "image/png", data)
		release := holdDecoder(t)
		ctx, cancel := context.WithCancel(t.Context())
		initiator := requestThumbnail(ctx, store, resource, 128)
		synctest.Wait()
		var waiting []<-chan thumbnailResult
		for range 4 {
			waiting = append(waiting, requestThumbnail(t.Context(), store, resource, 128))
		}
		synctest.Wait()
		cancel()
		if got := <-initiator; !errors.Is(got.err, context.Canceled) {
			t.Errorf("取消的发起者得到 %v", got.err)
		}
		synctest.Wait()
		for i, result := range waiting {
			select {
			case got := <-result:
				t.Fatalf("发起者取消后，第 %d 个等待者提前返回：%v", i+1, got.err)
			default:
			}
		}
		release()
		requireOneGeneration(t, want, waiting)
	})
}
