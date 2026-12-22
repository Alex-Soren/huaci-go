package win32

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// 画布的每个图元都画一遍：一方面确认不会崩（参数签名对不对），一方面能导出来看效果。
func TestCanvasPrimitives(t *testing.T) {
	if err := StartGDIPlus(); err != nil {
		t.Fatal(err)
	}
	c := NewCanvas(360, 200)
	if c == nil {
		t.Fatal("建不了画布")
	}
	defer c.Free()
	c.Clear(MustHex("#1C1C1E"))
	c.FillRect(10, 10, 60, 30, MustHex("#2C2C2E"))
	c.StrokeRect(80, 10, 60, 30, MustHex("#3A3A3C"))
	c.FillRoundRect(150, 10, 80, 30, 15, MustHex("#48484A"))
	c.RoundRect(240, 10, 100, 30, 15, 1, MustHex("#0A84FF"), MustHex("#2C2C2E"))
	c.GradientRoundRect(10, 50, 120, 40, 12, MustHex("#262629"), MustHex("#121214"))
	c.FillRoundRect(10, 100, 330, 36, 18, RGBA(255, 255, 255, 12))
	c.FillRoundRect(12, 102, 106, 32, 16, RGBA(10, 132, 255, 46))
	f := GetFont(17, false)
	c.Text("The quick brown fox 你好，世界", f, MustHex("#F2F2F7"), 10, 145)
	c.TextRight("今日 1,234", GetFont(16, false), MustHex("#8E8E93"), 150, 150, 190, 30)
	c.TextCenter("居中", GetFont(18, true), MustHex("#AEAEB2"), 300, 50, 50, 30)
	c.Text("日本語のテキスト", GetFamilyFont("Yu Gothic UI", 22, false, fontQualityClearType), MustHex("#F2F2F7"), 150, 50)
	c.Text("한국어 텍스트", GetFamilyFont("Malgun Gothic", 22, false, fontQualityClearType), MustHex("#F2F2F7"), 150, 80)
	if f.Width("译") <= 0 || f.LineH() <= 0 {
		t.Errorf("字体度量不对：width=%d lineH=%d", f.Width("译"), f.LineH())
	}
	// 放大看形状：圆角接近半个高度就成了胶囊，小圆角是圆角矩形
	c.FillRoundRect(10, 150, 60, 60, 30, MustHex("#0A84FF"))
	c.FillRoundRect(80, 150, 60, 60, 8, MustHex("#FF453A"))
	c.RoundRect(150, 150, 90, 50, 25, 2, MustHex("#0A84FF"), MustHex("#2C2C2E"))
	c.GradientRoundRect(250, 150, 100, 50, 12, MustHex("#F4F4F7"), MustHex("#FFFFFF"))
	if dir := os.Getenv("HUACI_DUMP_DIR"); dir != "" {
		px := c.Pixels()
		img := image.NewNRGBA(image.Rect(0, 0, 360, 200))
		for i, p := range px {
			img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = uint8(p>>16), uint8(p>>8), uint8(p), 255
		}
		f, err := os.Create(filepath.Join(dir, "canvas.png"))
		if err == nil {
			png.Encode(f, img)
			f.Close()
		}
	}
}
