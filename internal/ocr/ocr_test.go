package ocr

import (
	"encoding/json"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"os"
	"runtime"
	"strings"
	"testing"

	"huaci/internal/win32"
)

// testdata/tidy_py.json 是 Python 版 ocr.tidy 对同一批输入的输出。
func TestParityTidy(t *testing.T) {
	raw, err := os.ReadFile("testdata/tidy_py.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][2]string
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := Tidy(c[0]); got != c[1] {
			t.Errorf("Tidy(%q) = %q，Python 版是 %q", c[0], got, c[1])
		}
	}
}

func TestUpscale(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 100, 50))
	draw.Draw(src, src.Bounds(), image.White, image.Point{}, draw.Src)
	big := Upscale(src, 3)
	if big.Bounds().Dx() != 300 || big.Bounds().Dy() != 150 {
		t.Errorf("3 倍放大应为 300×150，实际 %v", big.Bounds())
	}
	if Upscale(src, 1) != src {
		t.Error("1 倍不应产生新图")
	}
}

func TestScaleFor(t *testing.T) {
	cases := []struct {
		w, h, n, want int
	}{
		{600, 340, 2, 2},   // 锁屏时钟那么大的框：2 倍
		{1999, 1000, 2, 2}, // 宽屏截图也放大（Python 版是 1400 以内才放）
		{2001, 1000, 2, 1}, // 放大了单边超 4000
		{1800, 1800, 2, 1}, // 放大了像素超 1200 万
		{600, 340, 3, 3},   // 兜底的 3 倍
		{1500, 900, 3, 1},  // 3 倍放不下
		{600, 340, 1, 1},   // 不放大
		{99999, 1, 2, 1},   // 乘法也不该溢出
	}
	for _, c := range cases {
		if got := scaleFor(c.w, c.h, c.n); got != c.want {
			t.Errorf("scaleFor(%d, %d, %d) = %d，应为 %d", c.w, c.h, c.n, got, c.want)
		}
	}
}

func TestTextChars(t *testing.T) {
	if got := textChars(" 9 ： 17\n12 月 "); got != 7 {
		t.Errorf("textChars = %d，应为 7", got)
	}
	if textChars("") != 0 {
		t.Error("空文本应是 0")
	}
}

// TestRecognizeSmallTextLive 自己画几行小字再识别：放大策略退步（比如又不放大了）时会在这里露出来。
func TestRecognizeSmallTextLive(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过需要桌面的测试")
	}
	runtime.LockOSThread()
	const px = 14
	lines := []string{
		"划词翻译是一个小工具，选中文字后会自动弹出气泡。",
		"The quick brown fox jumps over the lazy dog. 0123456789",
	}
	w, lh := 1000, px*2
	d := win32.NewDIB(w, lh*len(lines)+px)
	defer d.Free()
	win32.FillRectGDI(d.DC(), 0, 0, w, lh*len(lines)+px, win32.RGB(255, 255, 255))
	f := win32.GetFont(px, false)
	for i, s := range lines {
		win32.TextOut(d.DC(), s, f, win32.RGB(20, 20, 20), 12, px/2+i*lh)
	}
	img := image.NewRGBA(image.Rect(0, 0, d.W, d.H))
	for i, p := 0, 0; i < len(d.Bits()); i, p = i+1, p+4 {
		v := d.Bits()[i]
		img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = byte(v>>16), byte(v>>8), byte(v), 255
	}
	var text string
	err := win32.RunOnWinRTThread(func() error {
		var e error
		text, e = Recognize(img)
		return e
	})
	if err != nil {
		if runtime.GOOS == "windows" && strings.Contains(err.Error(), "语言包") {
			t.Skipf("这台机器没有 OCR 语言包：%v", err)
		}
		t.Fatalf("%v", err)
	}
	t.Logf("识别结果：%q", text)
	for _, want := range []string{"划词翻译是一个小工具", "lazy dog", "0123456789"} {
		if !strings.Contains(text, want) {
			t.Errorf("14px 的字放大后应能认出 %q", want)
		}
	}
}

// TestRecognizeLive 真的调一次 Windows OCR（不出声、不联网）。testdata 里那张日语截图当样本。
func TestRecognizeLive(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过需要 Windows OCR 的测试")
	}
	const sample = "testdata/sample_ja.png"
	f, err := os.Open(sample)
	if err != nil {
		t.Skipf("没有样本图 %v", err)
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)

	var text string
	err = win32.RunOnWinRTThread(func() error {
		var e error
		text, e = Recognize(img)
		return e
	})
	if err != nil {
		if errors.Is(err, ErrNoLanguage) {
			t.Skipf("这台机器没有 OCR 语言包：%v", err)
		}
		t.Fatalf("%v", err)
	}
	t.Logf("识别结果：%q", text)
	// Python 版（经 PowerShell）对同一张图的输出里有这两段
	if !strings.Contains(text, "Haru Aoi") || !strings.Contains(text, "97") {
		t.Errorf("识别结果和预期不一致：%q", text)
	}
	// 可用语言要能列出来
	var langs []string
	_ = win32.RunOnWinRTThread(func() error { langs = AvailableLanguages(); return nil })
	t.Logf("可用 OCR 语言：%v", langs)
	if len(langs) == 0 {
		t.Error("应能列出至少一个 OCR 语言")
	}
}
