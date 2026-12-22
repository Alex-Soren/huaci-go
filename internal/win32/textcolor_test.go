package win32

import (
	"image"
	"image/color"
	"testing"
)

// GDI 的文字颜色是 COLORREF（0x00BBGGRR）：把 0xRRGGBB 直接交给它，红色会变蓝。
func TestColorRef(t *testing.T) {
	if got := colorRef(MustHex("#FF453A")); got != 0x003A45FF {
		t.Errorf("colorRef(#FF453A) = 0x%08X，应为 0x003A45FF", got)
	}
	if got := colorRef(MustHex("#0A84FF")); got != 0x00FF840A {
		t.Errorf("colorRef(#0A84FF) = 0x%08X，应为 0x00FF840A", got)
	}
}

// 文本里夹着 NUL（接口返回了垃圾）不能让量宽和画字崩：那是在窗口过程里，一崩整个程序就没了。
func TestTextWithNUL(t *testing.T) {
	if got := utf16("a\x00b"); len(got) != 3 || got[0] != 'a' || got[1] != 'b' || got[2] != 0 {
		t.Errorf("utf16 应该去掉 NUL，实际 %v", got)
	}
	f := GetFont(14, false)
	if w := f.Width("a\x00b"); w <= 0 {
		t.Errorf("带 NUL 的文本应该能量出宽度，实际 %d", w)
	}
	if w := f.Width(""); w != 0 {
		t.Errorf("空文本的宽度应为 0，实际 %d", w)
	}

	// 画到内存位图上：不崩，而且确实画出了东西
	d := NewDIB(64, 32)
	if d == nil {
		t.Skip("建不了位图")
	}
	defer d.Free()
	for i := range d.Bits() {
		d.Bits()[i] = 0xFF000000
	}
	TextOut(d.DC(), "a\x00b", f, RGB(255, 45, 58), 2, 2) // 不该 panic
	lit := 0
	for _, v := range d.Bits() {
		if v&0xFFFFFF != 0 {
			lit++
		}
	}
	if lit == 0 {
		t.Error("带 NUL 的文本应该照常画出来")
	}
}

// 画出来的字确实是指定的颜色：在黑色底上找最亮的像素，红色就是红。
func TestTextOutColor(t *testing.T) {
	d := NewDIB(80, 32)
	if d == nil {
		t.Skip("建不了位图")
	}
	defer d.Free()
	for i := range d.Bits() {
		d.Bits()[i] = 0xFF000000
	}
	TextOut(d.DC(), "错误错误错误", GetFont(14, true), MustHex("#FF453A"), 2, 2)
	var best uint32
	for _, v := range d.Bits() {
		if r, g, b := v>>16&0xFF, v>>8&0xFF, v&0xFF; r+g+b > best>>16&0xFF+best>>8&0xFF+best&0xFF {
			best = v
		}
	}
	r, g, b := best>>16&0xFF, best>>8&0xFF, best&0xFF
	if r < 0xC0 || b > 0x60 || r <= b {
		t.Errorf("最亮的像素是 #%02X%02X%02X，应该是偏红的", r, g, b)
	}
}

// 用通用图像建位图时颜色不能反。
func TestBitmapFromImageKeepsColors(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	src.SetNRGBA(0, 0, color.NRGBA{R: 0x0A, G: 0x84, B: 0xFF, A: 255})
	bm := NewBitmapFromImage(src)
	if bm == nil {
		t.Skip("GDI+ 不可用")
	}
	defer bm.Dispose()
	img := bm.ToImage()
	got := img.NRGBAAt(0, 0)
	if got.R != 0x0A || got.G != 0x84 || got.B != 0xFF {
		t.Errorf("来回一趟颜色变了：%+v", got)
	}
}
