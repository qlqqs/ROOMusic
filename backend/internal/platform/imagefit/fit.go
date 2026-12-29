// Package imagefit 在像素预算内解码图片，并按最长边缩放封面。
package imagefit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/sync/semaphore"
)

// 像素预算既是单张图的上限，也是全进程同时解码的像素总额：每张按自己的像素数占用，最大的图占满总额、独自解码，
// 1500×1500 的常见封面可以 7 张并行。
// 占满总额时的内存：解码最坏是渐进式 CMYK JPEG，系数块每通道每像素 4 字节、成图 4 字节，约每像素 20 字节，合计约 320 MiB
// （16 位隔行 PNG 约 16 字节，常见的基线 JPEG 只有 1.5–3 字节）；缩放另有临时缓冲（目标宽 × 源高 × 32 字节），
// 单张 4096×4096 缩到 1024 约 128 MiB，七张 1500×1500 缩到 512 约 160 MiB、缩到 1024 约 330 MiB。
// 缓冲不超过每像素 32 字节，两项都取最坏时的上限约 830 MiB。
const pixelBudget = 16 << 20

var pixels = semaphore.NewWeighted(pixelBudget)

// ErrUndecodable 表示图片超出像素预算或无法解码。
var ErrUndecodable = errors.New("image exceeds decoder budget or cannot be decoded")

// Decode 在完整解码前检查像素预算，按像素数取得进程级解码名额后解码，再把图片交给 use；
// 名额在 use 返回后归还，缩放与编码都放在 use 里。调用方提供已从同一输入读取的配置。
// 名额先到先得，大图排队时后来的小图不插队。等待时 ctx 结束则直接返回 ctx 的错误。
func Decode(ctx context.Context, r io.Reader, cfg image.Config, use func(image.Image) error) error {
	if cfg.Height < 1 || cfg.Width < 1 || cfg.Width > pixelBudget/cfg.Height {
		return ErrUndecodable
	}
	weight := int64(cfg.Width) * int64(cfg.Height)
	if err := pixels.Acquire(ctx, weight); err != nil {
		return err
	}
	defer pixels.Release(weight)
	src, _, err := image.Decode(r)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUndecodable, err)
	}
	return use(src)
}

// Encode 将图片缩至指定长边以内，保留透明度时输出 PNG，否则输出 JPEG。只在 Decode 的 use 里调用。
func Encode(src image.Image, limit int, preserveAlpha bool) (string, []byte, error) {
	bounds := src.Bounds()
	longest := max(bounds.Dx(), bounds.Dy())
	dst := src
	if longest > limit {
		scaled := image.NewNRGBA(image.Rect(0, 0, max(1, bounds.Dx()*limit/longest), max(1, bounds.Dy()*limit/longest)))
		draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, bounds, draw.Src, nil)
		dst = scaled
	}
	var buf bytes.Buffer
	opaque, ok := src.(interface{ Opaque() bool })
	if preserveAlpha && (!ok || !opaque.Opaque()) {
		err := png.Encode(&buf, dst)
		return "image/png", buf.Bytes(), err
	}
	err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85})
	return "image/jpeg", buf.Bytes(), err
}
