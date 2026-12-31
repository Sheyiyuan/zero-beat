package tray

import (
	"image"
	"testing"
)

func TestDefaultIconPixmaps(t *testing.T) {
	pixmaps := DefaultIconPixmaps()
	if len(pixmaps) != len(defaultIconSizes) {
		t.Fatalf("DefaultIconPixmaps() 返回 %d 张图标，期望 %d", len(pixmaps), len(defaultIconSizes))
	}

	for i, wantSize := range defaultIconSizes {
		p := pixmaps[i]
		if p.Width != wantSize || p.Height != wantSize {
			t.Fatalf("pixmap[%d] 尺寸 = %dx%d，期望 %dx%d", i, p.Width, p.Height, wantSize, wantSize)
		}
		wantLen := wantSize * wantSize * 4
		if len(p.RGBA) != wantLen {
			t.Fatalf("pixmap[%d] RGBA 字节数 = %d，期望 %d", i, len(p.RGBA), wantLen)
		}
		nonTransparent := 0
		for off := 3; off < len(p.RGBA); off += 4 {
			if p.RGBA[off] > 0 {
				nonTransparent++
			}
		}
		if nonTransparent == 0 {
			t.Fatalf("pixmap[%d] (%dx%d) 全透明，未正确解码内置图标", i, p.Width, p.Height)
		}
	}

	// 修改返回切片不应污染全局缓存。
	orig := pixmaps[0].RGBA[0]
	pixmaps[0].RGBA[0] = ^orig
	again := DefaultIconPixmaps()
	if again[0].RGBA[0] != orig {
		t.Fatalf("修改 DefaultIconPixmaps 返回值污染了缓存：got=%d want=%d", again[0].RGBA[0], orig)
	}
}

func TestResizeNRGBAAreaInvalidInputs(t *testing.T) {
	if got := resizeNRGBAArea(nil, 16, 16); got != nil {
		t.Fatalf("nil src = %v, want nil", got)
	}
	empty := image.NewNRGBA(image.Rect(0, 0, 0, 0))
	if got := resizeNRGBAArea(empty, 16, 16); got != nil {
		t.Fatalf("empty src = %v, want nil", got)
	}
	valid := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for _, dims := range [][2]int{{0, 16}, {16, 0}, {-1, 16}, {16, -4}, {-2, -2}} {
		if got := resizeNRGBAArea(valid, dims[0], dims[1]); got != nil {
			t.Fatalf("dims=%v got=%v, want nil", dims, got)
		}
	}
}
