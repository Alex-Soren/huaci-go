package app

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"huaci/internal/capture"
	"huaci/internal/config"
	"huaci/internal/ocr"
	"huaci/internal/translate"
	"huaci/internal/usage"
	"huaci/internal/win32"
)

var (
	pSendMessageW = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW")
)

// 这一组会真的把框选层弹到屏幕上并联网翻译，只在本机、确定不影响别人的时候跑：
//
//	HUACI_UI_TEST=1 go test ./internal/app -run Live -v
func uiTest(t *testing.T) {
	if os.Getenv("HUACI_UI_TEST") == "" {
		t.Skip("会真的弹出框选层并联网翻译；设 HUACI_UI_TEST=1 再跑")
	}
	runtime.LockOSThread() // DPI 感知和真跑一样设，面板按真实的缩放渲染
	win32.SetDPIAware()
}

// mouse 往窗口里投一条鼠标消息（客户区坐标）。鼠标消息是普通窗口消息，不用真的动鼠标。
func mouse(hwnd win32.HWND, msg uint32, wParam uintptr, x, y int) {
	pSendMessageW.Call(uintptr(hwnd), uintptr(msg), wParam, uintptr(uint32(uint16(x))|uint32(uint16(y))<<16))
}

type liveApp struct {
	*App
	results chan translate.Result
	quit    chan struct{}
	once    sync.Once
	runDone chan struct{}
}

func startLiveApp(t *testing.T, cfg config.Config) *liveApp {
	t.Helper()
	config.SetDir(t.TempDir()) // 不碰真的 config.json / usage.json
	usage.SetDir(t.TempDir())
	la := &liveApp{results: make(chan translate.Result, 8), quit: make(chan struct{}), runDone: make(chan struct{})}
	la.App = New(cfg, Options{
		OnResult: func(r translate.Result) { la.results <- r },
		OnQuit:   func() { la.once.Do(func() { close(la.quit) }) },
	})
	go func() {
		la.App.Run()
		close(la.runDone)
	}()
	t.Cleanup(func() {
		la.App.Quit()
		select {
		case <-la.runDone:
		case <-time.After(5 * time.Second):
			t.Error("程序没有退出")
		}
	})
	return la
}

// waitSelector 等 Ctrl+Alt+S 之后的框选层出现。
func (la *liveApp) waitSelector(t *testing.T) *capture.Selector {
	t.Helper()
	la.push(evHotkey{"ocr"})
	deadline := time.Now().Add(8 * time.Second)
	for la.Capturing() == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	sel := la.Capturing()
	if sel == nil {
		t.Fatal("框选层没出来")
	}
	time.Sleep(150 * time.Millisecond) // 等窗口上屏、第一帧画完
	return sel
}

func (la *liveApp) waitSelectorGone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for la.Capturing() != nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if la.Capturing() != nil {
		t.Fatal("框选层没收掉")
	}
	if la.ov.Hit().Capturing {
		t.Error("框选层收掉后 Capturing 标记应清掉")
	}
}

func (la *liveApp) expectNoResult(t *testing.T, why string) {
	t.Helper()
	select {
	case r := <-la.results:
		t.Errorf("%s：不该有翻译结果，却来了 %+v", why, r)
	case <-time.After(400 * time.Millisecond):
	}
}

// TestCaptureFlowLive 截屏翻译的全流程：弹出框选层 → 拖一块 → 识别 → 翻译 → 面板；再看几条取消的路。
func TestCaptureFlowLive(t *testing.T) {
	uiTest(t)
	cfg := config.Defaults()
	cfg.Tray = false // 这个测试不管托盘，别往任务栏上加图标
	la := startLiveApp(t, cfg)
	shot := filepath.Join(os.TempDir(), "huaci_capture_flow.png")

	// ---- 1) 完整走一遍：框住屏幕左上那一带（锁屏时是时钟）
	sel := la.waitSelector(t)
	h := sel.Handle()
	const mkLButton = 1
	mouse(h, win32.WM_LBUTTONDOWN, mkLButton, 1600, 180)
	mouse(h, win32.WM_MOUSEMOVE, mkLButton, 1900, 400)
	mouse(h, win32.WM_MOUSEMOVE, mkLButton, 2200, 520)
	mouse(h, win32.WM_LBUTTONUP, 0, 2200, 520)
	la.waitSelectorGone(t)

	var res translate.Result
	select {
	case res = <-la.results:
	case <-time.After(120 * time.Second):
		t.Fatal("等不到识别/翻译的结果")
	}
	t.Logf("结果：ok=%v provider=%s %s→%s text=%q err=%q elapsed=%.2fs",
		res.OK, res.Provider, res.Src, res.Target, firstLine(res.Text), res.Error, res.Elapsed)
	if st, err := os.Stat(ocr.TempPath()); err == nil {
		t.Logf("识别用的截图：%s（%d 字节）", ocr.TempPath(), st.Size())
	}
	deadline := time.Now().Add(3 * time.Second)
	for la.busy.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if la.busy.Load() != 0 {
		t.Error("流程走完后 busy 应复位")
	}
	if err := onUI(la, func() error { return la.ov.DumpPanel(shot) }); err != nil {
		t.Errorf("存面板截图失败：%v", err)
	} else {
		t.Logf("面板截图：%s", shot)
	}

	// ---- 2) 框选期间：划词不弹气泡，翻译/设置热键不响应，Esc 收掉框选层
	la.waitSelector(t)
	if la.onHook(win32.HookEvent{Type: "drag_end", X: 300, Y: 300}) {
		t.Error("框选期间的鼠标事件不应被吞")
	}
	if la.hotkey(win32.HookEvent{Type: "key", Ctrl: true, Shift: true, Vk: 'T'}) {
		t.Error("框选期间 Ctrl+Shift+T 不应响应")
	}
	if la.hotkey(win32.HookEvent{Type: "key", Ctrl: true, Shift: true, Vk: 'O'}) {
		t.Error("框选期间 Ctrl+Shift+O 不应响应")
	}
	if la.hotkey(win32.HookEvent{Type: "key", Ctrl: true, Alt: true, Vk: 'S'}) {
		t.Error("框选期间再按 Ctrl+Alt+S 不应重复启动")
	}
	time.Sleep(100 * time.Millisecond)
	if la.ov.BubbleVisible() {
		t.Error("框选期间的拖动不应弹出气泡")
	}
	la.push(evEsc{})
	la.waitSelectorGone(t)
	la.expectNoResult(t, "Esc 取消")

	// ---- 3) 右键取消：按下时先不收，松开才收
	sel = la.waitSelector(t)
	mouse(sel.Handle(), win32.WM_RBUTTONDOWN, 2, 500, 500)
	time.Sleep(100 * time.Millisecond)
	if la.Capturing() == nil {
		t.Error("右键刚按下时框选层不该收掉（松开那一下会漏给下面的程序）")
	}
	mouse(sel.Handle(), win32.WM_RBUTTONUP, 0, 500, 500)
	la.waitSelectorGone(t)
	la.expectNoResult(t, "右键取消")

	// ---- 4) 框太小（手滑）：取消
	sel = la.waitSelector(t)
	mouse(sel.Handle(), win32.WM_LBUTTONDOWN, mkLButton, 500, 500)
	mouse(sel.Handle(), win32.WM_MOUSEMOVE, mkLButton, 504, 503)
	mouse(sel.Handle(), win32.WM_LBUTTONUP, 0, 504, 503)
	la.waitSelectorGone(t)
	la.expectNoResult(t, "框太小")

	// ---- 5) 往左上拖也行：选框是规范化过的
	sel = la.waitSelector(t)
	mouse(sel.Handle(), win32.WM_LBUTTONDOWN, mkLButton, 1300, 560)
	mouse(sel.Handle(), win32.WM_MOUSEMOVE, mkLButton, 1700, 300)
	mouse(sel.Handle(), win32.WM_LBUTTONUP, 0, 1000, 300)
	la.waitSelectorGone(t)
	select {
	case res = <-la.results:
		t.Logf("反向框选的结果：ok=%v text=%q err=%q", res.OK, firstLine(res.Text), res.Error)
	case <-time.After(120 * time.Second):
		t.Fatal("反向框选后等不到结果")
	}

	// ---- 6) 框选卡住时 Ctrl+Shift+Q 仍能退出（会真的退出，所以放在最后）
	sel = la.waitSelector(t)
	_ = sel
	if !la.hotkey(win32.HookEvent{Type: "key", Ctrl: true, Shift: true, Vk: 'Q'}) {
		t.Error("框选期间 Ctrl+Shift+Q 应能退出")
	}
	select {
	case <-la.runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("框选期间按 Ctrl+Shift+Q 后程序没有退出")
	}
}

func firstLine(s string) string {
	for i, r := range s {
		if r == '\n' {
			return s[:i] + "…"
		}
	}
	return s
}
