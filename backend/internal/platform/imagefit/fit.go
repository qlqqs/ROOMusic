// Package imagefit 在像素预算内解码图片，并按最长边缩放封面。
package imagefit

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Decode 在完整解码前检查像素预算。调用方提供已从同一输入读取的配置。
func Decode(r io.Reader, cfg image.Config) (image.Image, error) {
	if cfg.Height < 1 || cfg.Width < 1 || cfg.Width > (64<<20)/cfg.Height {
		return nil, errors.New("cover dimensions exceed decoder budget")
	}
	src, _, err := image.Decode(r)
	return src, err
}

// Encode 将图片缩至指定长边以内，保留透明度时输出 PNG，否则输出 JPEG。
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
