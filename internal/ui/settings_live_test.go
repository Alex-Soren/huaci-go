package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"huaci/internal/config"
	"huaci/internal/theme"
	"huaci/internal/win32"
)

var (
	pSendMessageW = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageW")
	pPeekMessageW = windows.NewLazySystemDLL("user32.dll").NewProc("PeekMessageW")
	pPostMessageW = windows.NewLazySystemDLL("user32.dll").NewProc("PostMessageW")
)

// pump 处理一会儿这个线程上的窗口消息（测试线程自己就是界面线程）。
func pump(ms int) {
	deadline := time.Now().Add(time.Duration(ms) * time.Millisecond)
	var msg win32.MSG
	for time.Now().Before(deadline) {
		r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1 /* PM_REMOVE */)
		if r == 0 {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if msg.Message == 0x0012 { // WM_QUIT
			return
		}
		win32.TranslateMessage(&msg)
		win32.DispatchMessage(&msg)
	}
}

// TestSettingsLive 设置窗口真的建出来：点一下空着的输入框，它要显示在正确的位置并接得住键盘；
// 鼠标点出来的焦点不画环，键盘走出来的才画。窗口只显示、不抢前台。
//
//	HUACI_UI_TEST=1 go test ./internal/ui -run SettingsLive -v
func TestSettingsLive(t *testing.T) {
	if os.Getenv("HUACI_UI_TEST") == "" {
		t.Skip("会真的弹出设置窗口（不抢焦点）；设 HUACI_UI_TEST=1 再跑")
	}
	if win32.SessionLocked() {
		t.Skip("屏幕锁着")
	}
	runtime.LockOSThread()
	win32.SetDPIAware()
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	s := NewSettings(NewScale(), func() config.Config { return cfg }, func(config.Config) {}, nil)
	s.passive = true
	s.Show()
	defer s.Hide()
	pump(250)
	if !s.visible || s.win == nil || s.win.Handle() == 0 {
		t.Fatal("设置窗口没建出来")
	}
	T := theme.Current()
	l, top, r, b := s.win.Rect()
	t.Logf("窗口 [%d %d %d %d]，外观 %v；缩放 %.3f；内容高 %d，客户区 %d×%d", l, top, r, b,
		map[bool]string{true: "深色", false: "浅色"}[T.IsDark], s.sc.S, s.contentH, s.width, s.viewH)
	if dir := os.Getenv("HUACI_DUMP_DIR"); dir != "" {
		wl, wt, wr, wb := s.win.Rect()
		dib := win32.CaptureScreen(wl, wt, wr-wl, wb-wt)
		if dib != nil {
			img := dib.ToRGBA()
			dib.Free()
			f, _ := os.Create(filepath.Join(dir, "settings_live.png"))
			png.Encode(f, img)
			f.Close()
			t.Logf("窗口截图：%s", filepath.Join(dir, "settings_live.png"))
		}
	}

	// ---- 1) 空着的输入框：子控件藏着，点一下要显示在框里、拿到焦点，然后打得进字
	var field *item
	for i := range s.items {
		if s.items[i].kind == itEdit && s.items[i].group == "proxy" {
			field = &s.items[i]
		}
	}
	if field == nil {
		t.Fatal("找不到代理地址那个输入框")
	}
	edit := s.edits["proxy"]
	if edit == 0 {
		t.Fatal("输入框的子控件没建出来")
	}
	if win32.ControlVisible(edit) {
		t.Error("空着的输入框子控件一开始应当是藏着的（露出来的是提示语）")
	}
	x, y := (field.rect[0]+field.rect[2])/2, (field.rect[1]+field.rect[3])/2
	lparam := uintptr(uint32(uint16(x)) | uint32(uint16(y))<<16)
	pSendMessageW.Call(uintptr(s.win.Handle()), win32.WM_LBUTTONDOWN, 1, lparam)
	pSendMessageW.Call(uintptr(s.win.Handle()), win32.WM_LBUTTONUP, 0, lparam)
	pump(120)
	if !win32.ControlVisible(edit) {
		t.Fatal("点进去之后输入框的子控件还是藏着的：打不了字")
	}
	cr := win32.ControlRect(edit, s.win.Handle())
	fr := field.rect
	inside := cr[0] >= fr[0] && cr[1] >= fr[1]-1 && cr[2] <= fr[2] && cr[3] <= fr[3]+1
	if !inside || cr[2]-cr[0] < (fr[2]-fr[0])/2 {
		t.Errorf("输入框子控件的位置不对：%v，应当在框 %v 里、和框差不多宽（以前它停在左上角 10×10 的地方）", cr, fr)
	}
	if got := win32.ControlWithFocus(); got != edit {
		t.Errorf("点进去之后焦点应当在输入框上，实际在 %#x", got)
	}
	for _, ch := range "ab1" {
		pPostMessageW.Call(uintptr(edit), 0x0102 /* WM_CHAR */, uintptr(ch), 0)
	}
	pump(120)
	if text := win32.GetControlText(edit); text != "ab1" {
		t.Errorf("往输入框里打了 ab1，读到的是 %q", text)
	}
	if s.kbFocus {
		t.Error("鼠标点出来的焦点不该画焦点环")
	}
	// ---- 1b) 父窗口重绘不能把输入框里的字盖掉：设置窗口是整块双缓冲上屏的，
	// 悬停动效一来每 16 毫秒重绘一次，子控件画的字要是被盖掉就会一闪一闪
	ink := func() int {
		cr := win32.ControlRect(edit, s.win.Handle())
		ox, oy := win32.ClientOrigin(s.win.Handle())
		dib := win32.CaptureScreen(ox+cr[0], oy+cr[1], cr[2]-cr[0], cr[3]-cr[1])
		if dib == nil {
			t.Fatal("抓不到输入框")
		}
		defer dib.Free()
		img := dib.ToRGBA()
		n := 0
		bgR, bgG, bgB := int(img.Pix[0]), int(img.Pix[1]), int(img.Pix[2]) // 左上角是底色
		for i := 0; i+2 < len(img.Pix); i += 4 {
			if d := abs(int(img.Pix[i])-bgR) + abs(int(img.Pix[i+1])-bgG) + abs(int(img.Pix[i+2])-bgB); d > 90 {
				n++
			}
		}
		return n
	}
	before := ink()
	// 只让父窗口重绘、先不让子控件重绘，在这一瞬间抓图：字要是被父窗口的双缓冲盖掉了，这里就没了
	s.win.Invalidate()
	var msg win32.MSG
	if r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), uintptr(s.win.Handle()), win32.WM_PAINT, win32.WM_PAINT, 1); r == 0 {
		t.Fatal("父窗口没有收到重绘消息")
	}
	win32.TranslateMessage(&msg)
	win32.DispatchMessage(&msg)
	mid := ink()
	pump(80)
	after := ink()
	t.Logf("输入框里的字：重绘前 %d、父窗口刚重绘完 %d、子控件也重绘完 %d", before, mid, after)
	if mid < 12 || before < 12 {
		t.Errorf("父窗口重绘的那一瞬间，输入框里的字被盖掉了（%d → %d 个像素）：会一闪一闪", before, mid)
	}
	if after < 12 {
		t.Errorf("重绘之后输入框里的字没有回来：%d 个像素", after)
	}
	// 离开之后文字还在，子控件不再藏着
	pSendMessageW.Call(uintptr(s.win.Handle()), win32.WM_LBUTTONDOWN, 1, uintptr(uint32(400)|uint32(400)<<16))
	pSendMessageW.Call(uintptr(s.win.Handle()), win32.WM_LBUTTONUP, 0, 0)
	pump(80)
	if text := win32.GetControlText(edit); text != "ab1" {
		t.Errorf("点走之后输入框里的文字变成了 %q", text)
	}
	if !win32.ControlVisible(edit) {
		t.Error("里面有字的输入框不该被藏起来")
	}
}

// TestSettingsThemeSwitchLive 设置窗口开着时换外观（深色 → 浅色 → 深色）：填了字的输入框要跟着换颜色。
// 输入框是系统画的子控件，父窗口带 WS_CLIPCHILDREN，重绘盖不到它们——以前不叫它们重画，
// 切到浅色后它们还留着深色主题的底色（黑底白字），看起来就是"浅色下填 API 的地方是黑的"。
//
//	HUACI_UI_TEST=1 go test ./internal/ui -run SettingsThemeSwitchLive -v
func TestSettingsThemeSwitchLive(t *testing.T) {
	if os.Getenv("HUACI_UI_TEST") == "" {
		t.Skip("会真的弹出设置窗口（不抢焦点）；设 HUACI_UI_TEST=1 再跑")
	}
	if win32.SessionLocked() {
		t.Skip("屏幕锁着")
	}
	runtime.LockOSThread()
	win32.SetDPIAware()
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	theme.Configure("dark")
	defer theme.Configure("dark")
	cfg := config.Defaults()
	cfg.Appearance = "dark"
	s := NewSettings(NewScale(), func() config.Config { return cfg }, func(config.Config) {}, nil)
	s.passive = true
	s.Show()
	defer s.Hide()
	// 这个测试要从屏幕上取色：把窗口提到前台，免得上面压着别的窗口（比如微信）采到人家的颜色
	s.win.Activate()
	pump(250)

	// 量"模型"输入框里靠右一点的底色（文字后面那一截纯背景）的平均亮度
	bg := func() (r, g, b int) {
		t.Helper()
		h := s.edits["llm_model"]
		cr := win32.ControlRect(h, s.win.Handle())
		ox, oy := win32.ClientOrigin(s.win.Handle())
		x := ox + cr[2] - 14
		y := oy + (cr[1]+cr[3])/2
		if under := win32.WindowFromPoint(x, y); under != h {
			t.Skipf("采样点 (%d,%d) 被别的窗口 %#x 挡住了，这次量不了", x, y, under)
		}
		dib := win32.CaptureScreen(x-4, y-2, 8, 4)
		if dib == nil {
			t.Fatal("抓不到输入框")
		}
		defer dib.Free()
		img := dib.ToRGBA()
		np := len(img.Pix) / 4
		for i := 0; i+2 < len(img.Pix); i += 4 {
			r += int(img.Pix[i])
			g += int(img.Pix[i+1])
			b += int(img.Pix[i+2])
		}
		return r / np, g / np, b / np
	}
	avg := func(r, g, b int) int { return (r + g + b) / 3 }

	r, g, b := bg()
	t.Logf("深色外观下输入框底色 %d,%d,%d", r, g, b)
	if avg(r, g, b) > 90 {
		t.Errorf("深色外观下输入框该是深底，实际 %d,%d,%d", r, g, b)
	}

	s.setChip("appearance", "light") // 和真的点「浅色」走同一条路
	pump(300)
	r, g, b = bg()
	t.Logf("点「浅色」后输入框底色 %d,%d,%d", r, g, b)
	if avg(r, g, b) < 170 {
		t.Errorf("切到浅色后输入框还是深底（%d,%d,%d）：子控件没跟着换颜色重画", r, g, b)
	}

	s.setChip("appearance", "dark")
	pump(300)
	r, g, b = bg()
	t.Logf("再点「深色」后输入框底色 %d,%d,%d", r, g, b)
	if avg(r, g, b) > 90 {
		t.Errorf("切回深色后输入框该是深底，实际 %d,%d,%d", r, g, b)
	}
}
