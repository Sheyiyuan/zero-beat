package tray

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	"image/png"
	"math"
	"sync"
)

//go:embed icon.png
var defaultIconPNG []byte

var (
	defaultIconSizes = []int{22, 32, 48}

	defaultIconOnce    sync.Once
	defaultIconPixmaps []IconPixmap
)

// DefaultIconPixmaps 返回内置 Zero 图标的多尺寸 RGBA 像素数据（22x22、32x32、48x48）。
// 图像仅在首次调用时解码与缩放一次，返回值为独立副本，修改不会影响全局缓存。
func DefaultIconPixmaps() []IconPixmap {
	defaultIconOnce.Do(func() {
		defaultIconPixmaps = decodeDefaultIconPixmaps(defaultIconPNG, defaultIconSizes)
	})
	return cloneIconPixmaps(defaultIconPixmaps)
}

func decodeDefaultIconPixmaps(raw []byte, sizes []int) []IconPixmap {
	if len(raw) == 0 {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	src := toNRGBA(img)
	if src == nil || src.Bounds().Dx() <= 0 || src.Bounds().Dy() <= 0 {
		return nil
	}
	out := make([]IconPixmap, 0, len(sizes))
	for _, size := range sizes {
		if size <= 0 {
			continue
		}
		rgba := resizeNRGBAArea(src, size, size)
		out = append(out, IconPixmap{
			Width:  size,
			Height: size,
			RGBA:   rgba,
		})
	}
	return out
}

func toNRGBA(src image.Image) *image.NRGBA {
	if nrgba, ok := src.(*image.NRGBA); ok && nrgba.Rect.Min == (image.Point{}) {
		return nrgba
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// resizeNRGBAArea 使用预乘 Alpha 的面积加权盒式滤波将图像缩放到目标尺寸，
// 避免透明边缘发黑并保持小尺寸托盘图标清晰锐利。
func resizeNRGBAArea(src *image.NRGBA, dstW, dstH int) []byte {
	if src == nil || dstW <= 0 || dstH <= 0 {
		return nil
	}
	srcW := src.Bounds().Dx()
	srcH := src.Bounds().Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil
	}
	out := make([]byte, dstW*dstH*4)

	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)

	for dy := 0; dy < dstH; dy++ {
		sy0 := float64(dy) * scaleY
		sy1 := float64(dy+1) * scaleY
		yStart := int(math.Floor(sy0))
		yEnd := int(math.Ceil(sy1)) - 1
		if yStart < 0 {
			yStart = 0
		}
		if yEnd >= srcH {
			yEnd = srcH - 1
		}

		for dx := 0; dx < dstW; dx++ {
			sx0 := float64(dx) * scaleX
			sx1 := float64(dx+1) * scaleX
			xStart := int(math.Floor(sx0))
			xEnd := int(math.Ceil(sx1)) - 1
			if xStart < 0 {
				xStart = 0
			}
			if xEnd >= srcW {
				xEnd = srcW - 1
			}

			var totalW, sumA, sumRA, sumGA, sumBA float64
			for sy := yStart; sy <= yEnd; sy++ {
				wy := math.Min(float64(sy+1), sy1) - math.Max(float64(sy), sy0)
				if wy <= 0 {
					continue
				}
				rowOff := sy * src.Stride
				for sx := xStart; sx <= xEnd; sx++ {
					wx := math.Min(float64(sx+1), sx1) - math.Max(float64(sx), sx0)
					if wx <= 0 {
						continue
					}
					w := wx * wy
					off := rowOff + sx*4
					r := float64(src.Pix[off])
					g := float64(src.Pix[off+1])
					b := float64(src.Pix[off+2])
					a := float64(src.Pix[off+3]) / 255.0

					totalW += w
					wa := w * a
					sumA += wa
					sumRA += wa * r
					sumGA += wa * g
					sumBA += wa * b
				}
			}

			dstOff := (dy*dstW + dx) * 4
			if totalW <= 0 || sumA <= 1e-9 {
				continue
			}
			out[dstOff] = clampUint8(math.Round(sumRA / sumA))
			out[dstOff+1] = clampUint8(math.Round(sumGA / sumA))
			out[dstOff+2] = clampUint8(math.Round(sumBA / sumA))
			out[dstOff+3] = clampUint8(math.Round((sumA / totalW) * 255.0))
		}
	}
	return out
}

func clampUint8(v float64) byte {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return byte(v)
}

func cloneIconPixmaps(src []IconPixmap) []IconPixmap {
	if len(src) == 0 {
		return nil
	}
	dst := make([]IconPixmap, len(src))
	for i, p := range src {
		var buf []byte
		if len(p.RGBA) > 0 {
			buf = append([]byte(nil), p.RGBA...)
		}
		dst[i] = IconPixmap{
			Width:  p.Width,
			Height: p.Height,
			RGBA:   buf,
		}
	}
	return dst
}
