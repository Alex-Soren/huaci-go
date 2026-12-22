package app

import (
	"errors"
	"image"
	"runtime/debug"
	"strings"
	"time"

	"huaci/internal/capture"
	"huaci/internal/config"
	"huaci/internal/logging"
	"huaci/internal/ocr"
	"huaci/internal/translate"
	"huaci/internal/win32"
)

const (
	msgNoTextOCR  = "没识别到文字\n框紧一点，或者等画面清晰了再截"
	msgVisionOnly = "（视觉模型直接识图翻译，无原文）"
)

// startCapture 截屏翻译的入口（Ctrl+Alt+S）：先冻结整屏让用户框一块，再识别、翻译。只在 UI 线程上调用。
func (a *App) startCapture() {
	if a.sel.Load() != nil || a.busy.Load() != 0 {
		return
	}
	if a.ov.BubbleVisible() || a.ov.PanelVisible() {
		a.ov.HideBubble()
		a.hidePanel()
		// 等一帧：窗口刚隐藏，合成器还没刷新的话会被一起拍进冻结帧
		time.Sleep(40 * time.Millisecond)
	}
	sel, err := capture.NewSelector(a.onRegion, a.onCaptureCancelled)
	if err != nil {
		x, y := win32.CursorPos()
		a.ov.ShowError(x, y, err.Error())
		return
	}
	a.sel.Store(sel)
	a.ov.SetCapturing(true) // 先立标记再上屏：钩子线程要靠它忽略框选期间的划词
	sel.Show()
}

// onRegion 框选完成：在松开的位置弹"正在识别"，活交给后台。
func (a *App) onRegion(img *image.RGBA) {
	a.sel.Store(nil)
	a.ov.SetCapturing(false)
	x, y := win32.CursorPos()
	a.bumpGen()
	gen := a.uiGen
	a.ov.ShowLoading(x, y, "", a.cfg.Load().Target)
	a.busyWith(gen)
	go a.ocrWork(img, x, y, gen)
}

// onCaptureCancelled 用户取消了框选（Esc、右键、或者框太小）。
func (a *App) onCaptureCancelled() {
	a.sel.Store(nil)
	a.ov.SetCapturing(false)
	a.trimMemory() // 整屏的位图刚放掉，把占用的内存收一收
}

// trimMemory 大块内存用完之后：先让 Go 把堆还回去，再把暂时不用的内存页交给系统。
// 抓屏时 Windows 会在进程里开一块和屏幕一样大的中转区（双 4K 上有一百多 MB），不收的话内存占用会一直停在高位。
func (a *App) trimMemory() {
	debug.FreeOSMemory()
	win32.TrimWorkingSet()
}

// Capturing 正在框选的截屏层；nil 表示没在框选。
func (a *App) Capturing() *capture.Selector { return a.sel.Load() }

// ocrWork 识别截图并翻译。
func (a *App) ocrWork(img *image.RGBA, x, y, gen int) {
	defer a.unbusy(gen)
	defer a.trimMemory() // 截图和识别用过的大块内存，用完就还给系统
	cfg := *a.cfg.Load()
	logging.Log("截屏 OCR：%d×%d", img.Bounds().Dx(), img.Bounds().Dy())

	// 视觉模型：识别 + 翻译一步到位，本地不跑 OCR
	if strings.EqualFold(strings.TrimSpace(cfg.OcrMode), "vision") && translate.VisionReady(cfg) {
		if a.visionWork(img, cfg, x, y, gen) {
			return
		}
	}

	var text string
	err := win32.RunOnWinRTThread(func() error {
		var e error
		text, e = ocr.Recognize(img)
		return e
	})
	if err != nil {
		msg := "出错：" + err.Error()
		if errors.Is(err, ocr.OcrError) || errors.Is(err, ocr.ErrNoLanguage) {
			msg = err.Error() // "系统没装 OCR 语言包"这类问题，原话告诉用户怎么办
		}
		a.push(evError{x: x, y: y, gen: gen, msg: msg})
		return
	}
	if strings.TrimSpace(text) == "" {
		a.push(evError{x: x, y: y, gen: gen, msg: msgNoTextOCR})
		return
	}
	logging.Debug("翻译 %d 字 script=%s target=%s", len([]rune(text)), translate.ScriptOf(text), cfg.Target)
	t0 := time.Now()
	res := translate.Translate(text, cfg, true)
	res.Elapsed = time.Since(t0).Seconds()
	a.countUsage(res)
	a.push(evResult{x: x, y: y, gen: gen, res: res, orig: text, fromOCR: true})
}

// visionWork 视觉模型直翻。返回 false 表示没成（连不上、返回空），调用方回退到本地 OCR。
func (a *App) visionWork(img *image.RGBA, cfg config.Config, x, y, gen int) bool {
	path, err := ocr.SaveTemp(img)
	var out string
	var use *translate.Usage
	t0 := time.Now()
	if err == nil {
		out, use, err = translate.VisionTranslate(path, cfg, cfg.Target)
		if err == nil && strings.TrimSpace(out) == "" {
			err = errors.New("什么都没返回")
		}
	}
	if err != nil {
		logging.Log("vision 失败，回退 OCR：%v", err)
		return false
	}
	a.countUsage(translate.Result{Usage: use})
	a.push(evResult{x: x, y: y, gen: gen, orig: msgVisionOnly, res: translate.Result{
		OK: true, Text: out, Provider: translate.Vision, Src: translate.ScriptOf(out),
		Target: cfg.Target, Usage: use, Elapsed: time.Since(t0).Seconds(),
	}})
	return true
}
