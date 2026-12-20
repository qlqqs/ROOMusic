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
)

// 像素预算与进程级解码名额一起限定内存峰值。单张最坏的是渐进式 CMYK JPEG：
// 系数块每通道每像素 4 字节、成图 4 字节，约每像素 20 字节；16 位隔行 PNG 约 16 字节。
// 4096×4096 时解码约 320 MiB，按 1024 长边缩放的临时缓冲（目标宽 × 源高 × 32 字节）约 128 MiB，
// 合计约 448 MiB。名额只有 1 个，全进程同一时刻只有一张大图在内存里。
const pixelBudget = 16 << 20

var slots = make(chan struct{}, 1)

// ErrUndecodable 表示图片超出像素预算或无法解码。
var ErrUndecodable = errors.New("image exceeds decoder budget or cannot be decoded")

// Decode 在完整解码前检查像素预算，取得进程级解码名额后解码，再把图片交给 use；
// 名额在 use 返回后释放，缩放与编码都放在 use 里。调用方提供已从同一输入读取的配置。
// 等待名额时 ctx 结束则直接返回 ctx 的错误。
func Decode(ctx context.Context, r io.Reader, cfg image.Config, use func(image.Image) error) error {
	if cfg.Height < 1 || cfg.Width < 1 || cfg.Width > pixelBudget/cfg.Height {
		return ErrUndecodable
	}
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-slots }()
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
	var dst image.Image = src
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
