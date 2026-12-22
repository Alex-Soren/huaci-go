// Package ocr 图片文字识别：用 Windows 自带的 Windows.Media.Ocr，离线、免安装。
//
// 直接在进程里调 WinRT（见 win32.WinRTObject），不再像 Python 版那样起 PowerShell 子进程：
// 同一张图 Python 版约 0.95 秒，这里约 0.2 秒。
package ocr

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unsafe"

	"huaci/internal/appdir"
	"huaci/internal/win32"
)

// OcrError 识别失败。
var OcrError = errors.New("OCR 失败")

// 各接口的 IID 取自 microsoft/win32metadata 的 IDL 头文件；
// 槽位 = 该接口自己声明的方法顺序（IInspectable 占 0-5）。
var (
	iidOcrEngineStatics      = win32.ParseGUID("5bffa85a-3384-3540-9940-699120d428a8")
	iidStorageFileStatics    = win32.ParseGUID("5984c710-daf2-43c8-8bb4-a4d3eacfd03f")
	iidBitmapDecoderStatics  = win32.ParseGUID("438ccb26-bcef-4e95-bad6-23a822e58d01")
	iidBitmapFrameWithBitmap = win32.ParseGUID("fe287c9a-420c-4963-87ad-691436e08383")
	iidLanguageFactory       = win32.ParseGUID("9b0252ac-0c27-44f8-b792-9793fb66c63e")
)

// ErrNoLanguage 系统没有安装任何 OCR 语言包。
var ErrNoLanguage = errors.New("系统没有安装 OCR 语言包")

const winrtTimeout = 15 * time.Second

// ErrNoLanguageDetail 带说明的"没有 OCR 语言"错误。
var ErrNoLanguageDetail = fmt.Errorf("%w：在「设置 → 时间和语言 → 语言和区域」里给要识别的语言装上「光学字符识别」", ErrNoLanguage)

// ---------------------------------------------------------------- 引擎
// engine 建一个 OCR 引擎：先跟系统配置的语言，不行再试中文、英文。
func engine() (win32.WinRTObject, string, error) {
	f, err := win32.ActivationFactory("Windows.Media.Ocr.OcrEngine", iidOcrEngineStatics)
	if err != nil {
		return 0, "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer f.Release()
	var eng win32.WinRTObject
	f.Call(10, win32.Ref(unsafe.Pointer(&eng))) // TryCreateFromUserProfileLanguages
	if !eng.IsNil() {
		return eng, "", nil
	}
	for _, tag := range []string{"zh-Hans-CN", "en-US"} {
		lf, err := win32.ActivationFactory("Windows.Globalization.Language", iidLanguageFactory)
		if err != nil {
			continue
		}
		hs, _ := win32.NewHString(tag)
		var lang win32.WinRTObject
		lf.Call(6, uintptr(hs), win32.Ref(unsafe.Pointer(&lang))) // ILanguageFactory.CreateLanguage
		hs.Delete()
		lf.Release()
		if lang.IsNil() {
			continue
		}
		f.Call(9, uintptr(lang), win32.Ref(unsafe.Pointer(&eng))) // TryCreateFromLanguage
		lang.Release()
		if !eng.IsNil() {
			return eng, tag, nil
		}
	}
	return 0, "", ErrNoLanguageDetail
}

// AvailableLanguages 系统里装了哪些 OCR 语言（如 zh-Hans-CN）。在 WinRT 线程上调用。
func AvailableLanguages() []string {
	f, err := win32.ActivationFactory("Windows.Media.Ocr.OcrEngine", iidOcrEngineStatics)
	if err != nil {
		return nil
	}
	defer f.Release()
	var view win32.WinRTObject
	if hr := f.Call(7, win32.Ref(unsafe.Pointer(&view))); !f.OK(hr) || view.IsNil() { // get_AvailableRecognizerLanguages
		return nil
	}
	defer view.Release()
	return stringVector(view)
}

// stringVector 把 IVectorView<Language> 里的语言标签读出来。
// IVectorView<T>：GetAt=6，get_Size=7，IndexOf=8，GetMany=9。
func stringVector(view win32.WinRTObject) []string {
	var n uint32
	view.Call(7, win32.Ref(unsafe.Pointer(&n)))
	var out []string
	for i := uint32(0); i < n && i < 64; i++ {
		var item win32.WinRTObject
		if hr := view.Call(6, uintptr(i), win32.Ref(unsafe.Pointer(&item))); !view.OK(hr) || item.IsNil() {
			continue
		}
		if s, ok := item.StringFromHStringSlot(6); ok { // ILanguage.get_LanguageTag
			out = append(out, s)
		}
		item.Release()
	}
	return out
}

// recognizeFile 识别一张 PNG。在 WinRT 线程上调用。
func recognizeFile(path string) (string, error) {
	eng, tag, err := engine()
	if err != nil {
		return "", err
	}
	defer eng.Release()
	_ = tag

	sf, err := win32.ActivationFactory("Windows.Storage.StorageFile", iidStorageFileStatics)
	if err != nil {
		return "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer sf.Release()
	hs, err := win32.NewHString(path)
	if err != nil {
		return "", err
	}
	var op win32.AsyncOp
	hr := sf.Call(6, uintptr(hs), win32.Ref(unsafe.Pointer(&op))) // GetFileFromPathAsync
	hs.Delete()
	if !sf.OK(hr) {
		return "", fmt.Errorf("%w：GetFileFromPathAsync 0x%x", OcrError, uint32(hr))
	}
	file, err := op.Await(winrtTimeout)
	if err != nil {
		return "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer file.Release()

	hr = file.Call(8, 0, win32.Ref(unsafe.Pointer(&op))) // OpenAsync(FileAccessMode_Read)
	if !file.OK(hr) {
		return "", fmt.Errorf("%w：OpenAsync 0x%x", OcrError, uint32(hr))
	}
	stream, err := op.Await(winrtTimeout)
	if err != nil {
		return "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer stream.Release()

	bd, err := win32.ActivationFactory("Windows.Graphics.Imaging.BitmapDecoder", iidBitmapDecoderStatics)
	if err != nil {
		return "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer bd.Release()
	hr = bd.Call(14, uintptr(stream), win32.Ref(unsafe.Pointer(&op))) // CreateAsync(stream)
	if !bd.OK(hr) {
		return "", fmt.Errorf("%w：BitmapDecoder.CreateAsync 0x%x", OcrError, uint32(hr))
	}
	decoder, err := op.Await(winrtTimeout)
	if err != nil {
		return "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer decoder.Release()

	// GetSoftwareBitmapAsync 在另一个接口上，虚表也从它自己的方法开始数（槽位 6）
	frame, err := decoder.QueryInterface(iidBitmapFrameWithBitmap)
	if err != nil {
		return "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer frame.Release()
	hr = frame.Call(6, win32.Ref(unsafe.Pointer(&op))) // GetSoftwareBitmapAsync()
	if !frame.OK(hr) {
		return "", fmt.Errorf("%w：GetSoftwareBitmapAsync 0x%x", OcrError, uint32(hr))
	}
	bitmap, err := op.Await(winrtTimeout)
	if err != nil {
		return "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer bitmap.Release()

	hr = eng.Call(6, uintptr(bitmap), win32.Ref(unsafe.Pointer(&op))) // RecognizeAsync
	if !eng.OK(hr) {
		return "", fmt.Errorf("%w：RecognizeAsync 0x%x", OcrError, uint32(hr))
	}
	result, err := op.Await(winrtTimeout)
	if err != nil {
		return "", fmt.Errorf("%w：%v", OcrError, err)
	}
	defer result.Release()

	var lines win32.WinRTObject
	if hr := result.Call(6, win32.Ref(unsafe.Pointer(&lines))); !result.OK(hr) || lines.IsNil() { // IOcrResult.get_Lines
		return "", nil
	}
	defer lines.Release()
	var n uint32
	lines.Call(7, win32.Ref(unsafe.Pointer(&n))) // IVectorView.get_Size
	var out []string
	for i := uint32(0); i < n; i++ {
		var line win32.WinRTObject
		if hr := lines.Call(6, uintptr(i), win32.Ref(unsafe.Pointer(&line))); !lines.OK(hr) || line.IsNil() {
			continue
		}
		if s, ok := line.StringFromHStringSlot(7); ok { // IOcrLine.get_Text
			out = append(out, s)
		}
		line.Release()
	}
	return strings.Join(out, "\n"), nil
}

// ---------------------------------------------------------------- 对外
// TempPath 最近一次识别用的图片（给视觉模型用）。
func TempPath() string { return filepath.Join(os.TempDir(), "huaci_ocr.png") }

// SaveTemp 把截图存成临时 PNG，返回路径。
func SaveTemp(img image.Image) (string, error) {
	path := TempPath()
	if err := writePNG(path, img); err != nil {
		return "", err
	}
	// 程序目录留一份调试副本（同 Python 版）
	_ = writePNG(appdir.Join("huaci_last_ocr.png"), img)
	return path, nil
}

func writePNG(path string, img image.Image) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// 放大倍数的上限：放大后单边不超过 maxSide、像素不超过 maxPixels，超了就不放大（编码和识别都会明显变慢）。
const (
	maxSide   = 4000
	maxPixels = 4000 * 3000
)

// mainScale 主力的放大倍数。
//
// 实测（微软雅黑，中英日韩混排，命中字符数）：12px 的字 1 倍 93、2 倍 111、3 倍 116、4 倍 108；
// 14px 是 103、120、122、118；16px 以上 2 倍就和 3 倍一样。2 倍是主要收益，
// 3 倍只多对一个标点，4 倍反而开始丢字。所以主力用 2 倍。
const mainScale = 2

// scaleFor 按 n 倍放大的话实际放几倍：放不下就是 1（不放大）。
func scaleFor(w, h, n int) int {
	if n > 1 && w*n <= maxSide && h*n <= maxSide && w*n*h*n <= maxPixels {
		return n
	}
	return 1
}

// Recognize 识别一张截图里的文字。在 WinRT 线程上调用。
//
// 先放大 mainScale 倍识别；基本什么都没认出来时再换倍数试：3 倍救极小的字，不放大救本来就很大的字
// （Python 版的"3 倍重试"是在 2 倍图上再乘 3，实际是 6 倍，这里按原图算）。哪次认出的字多就用哪次。
func Recognize(img *image.RGBA) (string, error) {
	best, err := recognizeAt(img, mainScale)
	if err != nil {
		return "", err
	}
	if textChars(best) >= 2 {
		return best, nil
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	tried := map[int]bool{scaleFor(w, h, mainScale): true}
	for _, n := range []int{mainScale + 1, 1} {
		if tried[scaleFor(w, h, n)] {
			continue
		}
		tried[scaleFor(w, h, n)] = true
		other, e := recognizeAt(img, n)
		if e == nil && textChars(other) > textChars(best) {
			best = other
		}
	}
	return best, nil
}

// recognizeAt 放大 n 倍（放不下就不放）后识别一张图。
func recognizeAt(img *image.RGBA, n int) (string, error) {
	k := scaleFor(img.Bounds().Dx(), img.Bounds().Dy(), n)
	path, err := SaveTemp(Upscale(img, k))
	if err != nil {
		return "", err
	}
	text, err := recognizeFile(path)
	if err != nil {
		return "", err
	}
	return Tidy(text), nil
}

// textChars 文本里非空白的字符数。
func textChars(s string) int {
	n := 0
	for _, r := range s {
		if !unicode.IsSpace(r) {
			n++
		}
	}
	return n
}
