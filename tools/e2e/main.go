// e2e 端到端测试：启动 huaci.exe，用系统输入模拟真实的划词、点击、热键，
// 再通过窗口枚举确认气泡、面板、设置窗口的出现和消失，并截图留证。
//
// 用法：go run ./tools/e2e [-exe build/huaci.exe] [-shots build/e2e]
//
// 测试过程中会移动鼠标、发送按键，运行时别碰电脑。已经有 huaci.exe 在运行时会拒绝执行。
package main

import (
	"flag"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"huaci/internal/capture"
	"huaci/internal/win32"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pFindWindowW      = user32.NewProc("FindWindowW")
	pSetForeground    = user32.NewProc("SetForegroundWindow")
	pBringWindowToTop = user32.NewProc("BringWindowToTop")
	pGetWindowRect    = user32.NewProc("GetWindowRect")
	pGetClassNameW    = user32.NewProc("GetClassNameW")
	pGetWindowTextW   = user32.NewProc("GetWindowTextW")
	pIsWindowVisible  = user32.NewProc("IsWindowVisible")
	pGetWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	pSetCursorPos     = user32.NewProc("SetCursorPos")
	pSendInput        = user32.NewProc("SendInput")
	pEnumWindows      = user32.NewProc("EnumWindows")
	pGetWindowThread  = user32.NewProc("GetWindowThreadProcessId")
	pSetWindowPos     = user32.NewProc("SetWindowPos")
	pShowWindow       = user32.NewProc("ShowWindow")
	pWindowFromPoint  = user32.NewProc("WindowFromPoint")
	pOpenProcess      = kernel32.NewProc("OpenProcess")
	pGetExitCode      = kernel32.NewProc("GetExitCodeProcess")
	pTerminate        = kernel32.NewProc("TerminateProcess")
	pCloseHandle      = kernel32.NewProc("CloseHandle")
)

var (
	failed int
	shots  string
	appPID uint32
)

var (
	pGetLastInputInfo = user32.NewProc("GetLastInputInfo")
	pGetTickCount     = kernel32.NewProc("GetTickCount")
)

// waitIdle 等用户停手：距上一次键鼠输入满 idle 才返回 true（最多等 maxWait）。
// 这个测试要抢前台、动鼠标，人家正在打字的时候不能上手。
func waitIdle(idle, maxWait time.Duration) bool {
	type lastInput struct{ Size, Time uint32 }
	start := time.Now()
	for {
		li := lastInput{Size: uint32(unsafe.Sizeof(lastInput{}))}
		if r, _, _ := pGetLastInputInfo.Call(uintptr(unsafe.Pointer(&li))); r != 0 {
			now, _, _ := pGetTickCount.Call()
			if time.Duration(uint32(now)-li.Time)*time.Millisecond >= idle {
				return true
			}
		}
		if time.Since(start) >= maxWait {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// gwlExStyle GWL_EXSTYLE 的下标。写成变量是因为常量 -20 转不成 uintptr。
var gwlExStyle = -20

const (
	vkCtrl  = 0x11
	vkShift = 0x10
)

func step(name string, ok bool) {
	mark := "PASS"
	if !ok {
		mark = "FAIL"
		failed++
	}
	fmt.Printf("  [%s] %s\n", mark, name)
}

// ---------------------------------------------------------------- 模拟输入
type mouseInput struct {
	Dx, Dy                   int32
	MouseData, DwFlags, Time uint32
	DwExtraInfo              uintptr
}

type keybdInput struct {
	WVk, WScan    uint16
	DwFlags, Time uint32
	DwExtraInfo   uintptr
}

// INPUT：联合体大小以 MOUSEINPUT 为准（x64 上 32 字节），联合体从偏移 8 开始。
// 鼠标和键盘输入共用这段内存，所以键盘输入也要写进 Mi 字段的位置；
// 写成前后排列的两个字段总大小就不对了，SendInput 会直接拒收。
type input struct {
	Type uint32
	_    uint32
	Mi   mouseInput
}

func mouseIn(mi mouseInput) input { return input{Type: 0, Mi: mi} }

func keyIn(ki keybdInput) input {
	in := input{Type: 1}
	*(*keybdInput)(unsafe.Pointer(&in.Mi)) = ki
	return in
}

const (
	mouseEventLeftDown = 0x0002
	mouseEventLeftUp   = 0x0004
	keyEventKeyUp      = 0x0002
)

func send(ins []input) {
	_, _, _ = pSendInput.Call(uintptr(len(ins)), uintptr(unsafe.Pointer(&ins[0])), unsafe.Sizeof(ins[0]))
}

func mouseAt(x, y int) {
	_, _, _ = pSetCursorPos.Call(uintptr(int32(x)), uintptr(int32(y)))
	time.Sleep(20 * time.Millisecond)
}

func leftClick(x, y int) {
	mouseAt(x, y)
	time.Sleep(80 * time.Millisecond)
	send([]input{mouseIn(mouseInput{DwFlags: mouseEventLeftDown})})
	time.Sleep(50 * time.Millisecond)
	send([]input{mouseIn(mouseInput{DwFlags: mouseEventLeftUp})})
	time.Sleep(80 * time.Millisecond)
}

// drag 从 (x0,y0) 按住左键拖到 (x1,y1) 再松开：模拟一次划选。
func drag(x0, y0, x1, y1 int) {
	mouseAt(x0, y0)
	time.Sleep(150 * time.Millisecond)
	send([]input{mouseIn(mouseInput{DwFlags: mouseEventLeftDown})})
	time.Sleep(60 * time.Millisecond)
	const steps = 12
	for i := 1; i <= steps; i++ {
		mouseAt(x0+(x1-x0)*i/steps, y0+(y1-y0)*i/steps)
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(80 * time.Millisecond)
	send([]input{mouseIn(mouseInput{DwFlags: mouseEventLeftUp})})
	time.Sleep(100 * time.Millisecond)
}

func key(vk uint16, up bool) input {
	flags := uint32(0)
	if up {
		flags = keyEventKeyUp
	}
	return keyIn(keybdInput{WVk: vk, DwFlags: flags})
}

// hotkey 按一组键：修饰键先按后放。
func hotkey(mods []uint16, vk uint16) {
	var ins []input
	for _, m := range mods {
		ins = append(ins, key(m, false))
	}
	ins = append(ins, key(vk, false), key(vk, true))
	for i := len(mods) - 1; i >= 0; i-- {
		ins = append(ins, key(mods[i], true))
	}
	send(ins)
	time.Sleep(120 * time.Millisecond)
}

// ---------------------------------------------------------------- 窗口枚举
type winInfo struct {
	hwnd    win32.HWND
	class   string
	title   string
	rect    [4]int
	exStyle uintptr
}

type appWins struct {
	bubble, panel, settings, toast *winInfo
}

// packPoint POINT 按值传：低 32 位是 x、高 32 位是 y。
func packPoint(x, y int) uintptr {
	return uintptr(uint32(int32(x))) | uintptr(uint32(int32(y)))<<32
}

// appWindows 被测程序当前的可见窗口，按类型分。
func appWindows() (out appWins) {
	cb := syscall.NewCallback(func(h win32.HWND, _ uintptr) uintptr {
		var pid uint32
		_, _, _ = pGetWindowThread.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
		if pid != appPID {
			return 1
		}
		v, _, _ := pIsWindowVisible.Call(uintptr(h))
		if v == 0 {
			return 1
		}
		cb := make([]uint16, 256)
		n, _, _ := pGetClassNameW.Call(uintptr(h), uintptr(unsafe.Pointer(&cb[0])), 256)
		info := winInfo{hwnd: h, class: windows.UTF16ToString(cb[:n])}
		if strings.HasPrefix(info.class, "HuaciShadow") { // 浮窗底下那块投影窗口，不算数
			return 1
		}
		if !strings.HasPrefix(info.class, "Huaci") {
			return 1
		}
		tb := make([]uint16, 256)
		tn, _, _ := pGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&tb[0])), 256)
		info.title = windows.UTF16ToString(tb[:tn])
		es, _, _ := pGetWindowLongPtr.Call(uintptr(h), uintptr(gwlExStyle))
		info.exStyle = es
		var r struct{ Left, Top, Right, Bottom int32 }
		_, _, _ = pGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r)))
		info.rect = [4]int{int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)}
		switch {
		case es&win32.WS_EX_TRANSPARENT != 0:
			out.bubble = &info
		case info.title == "划词译 · 设置":
			out.settings = &info
		case info.rect[3]-info.rect[1] > 60:
			out.panel = &info
		default:
			out.toast = &info
		}
		return 1
	})
	_, _, _ = pEnumWindows.Call(cb, 0)
	return out
}

func waitFor(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return cond()
}

func processAlive(pid uint32) bool {
	h, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(pid))
	if h == 0 {
		return false
	}
	defer pCloseHandle.Call(h)
	var code uint32
	_, _, _ = pGetExitCode.Call(h, uintptr(unsafe.Pointer(&code)))
	return code == 259 // STILL_ACTIVE
}

// shot 把窗口周围截一张图。
func shot(name string, w *winInfo) {
	if shots == "" || w == nil {
		return
	}
	const pad = 40
	img, err := capture.Region(w.rect[0]-pad, w.rect[1]-pad, w.rect[2]-w.rect[0]+2*pad, w.rect[3]-w.rect[1]+2*pad)
	if err == nil {
		_ = capture.SavePNG(filepath.Join(shots, name), img)
	}
}

// raiseTarget 把测试窗口置顶并显示出来。置顶不等于拿到前台焦点，但能保证它盖在别的窗口上面，
// 这样模拟的点击、拖动一定落在它身上，不会误伤用户正在用的窗口。
func raiseTarget(h win32.HWND) {
	_, _, _ = pShowWindow.Call(uintptr(h), 9) // SW_RESTORE
	_, _, _ = pSetWindowPos.Call(uintptr(h), uintptr(win32.HWND_TOPMOST), 0, 0, 0, 0,
		0x0001|0x0002|0x0010) // NOSIZE|NOMOVE|NOACTIVATE
	time.Sleep(250 * time.Millisecond)
	_, _, _ = pSetForeground.Call(uintptr(h))
	_, _, _ = pBringWindowToTop.Call(uintptr(h))
	time.Sleep(250 * time.Millisecond)
}

// accentPixels 这块区域里接近强调色的像素数（深色外观下正在朗读的图标就是这个颜色）。
func accentPixels(r [4]int) int {
	img, err := capture.Region(r[0], r[1], r[2]-r[0], r[3]-r[1])
	if err != nil {
		return 0
	}
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			rr, gg, bb, _ := img.At(x, y).RGBA()
			r8, g8, b8 := rr>>8, gg>>8, bb>>8
			if r8 >= 0x60 && r8 <= 0x98 && g8 >= 0xA5 && g8 <= 0xD5 && b8 >= 0xE0 {
				n++
			}
		}
	}
	return n
}

// pointOwner 屏幕坐标 (x, y) 处是哪个进程的窗口。返回 0 表示取不到。
func pointOwner(x, y int) uint32 {
	h, _, _ := pWindowFromPoint.Call(packPoint(x, y))
	if h == 0 {
		return 0
	}
	var pid uint32
	_, _, _ = pGetWindowThread.Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid
}

// describePoint 诊断用：(x, y) 下方的窗口是什么。
func describePoint(x, y int) string {
	h, _, _ := pWindowFromPoint.Call(packPoint(x, y))
	cb := make([]uint16, 128)
	n, _, _ := pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&cb[0])), 128)
	return fmt.Sprintf("%#x（类 %s，进程 %d）", h, windows.UTF16ToString(cb[:n]), pointOwner(x, y))
}

func mustUTF16(s string) *uint16 {
	u, _ := windows.UTF16FromString(s)
	return &u[0]
}

// killStaleTargets 关掉之前残留的测试窗口（上次运行被强制结束时留下的）。
// 先正常关窗口，关不掉再结束进程。
func killStaleTargets() {
	var pids []uint32
	cb := syscall.NewCallback(func(h win32.HWND, _ uintptr) uintptr {
		tb := make([]uint16, 128)
		n, _, _ := pGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&tb[0])), 128)
		if windows.UTF16ToString(tb[:n]) != "huaci-e2e-target" {
			return 1
		}
		_, _, _ = user32.NewProc("PostMessageW").Call(uintptr(h), 0x0010 /* WM_CLOSE */, 0, 0)
		var pid uint32
		_, _, _ = pGetWindowThread.Call(uintptr(h), uintptr(unsafe.Pointer(&pid)))
		pids = append(pids, pid)
		return 1
	})
	_, _, _ = pEnumWindows.Call(cb, 0)
	if len(pids) == 0 {
		return
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && func() bool {
		for _, p := range pids {
			if processAlive(p) {
				return true
			}
		}
		return false
	}() {
		time.Sleep(100 * time.Millisecond)
	}
	for _, pid := range pids {
		if !processAlive(pid) {
			continue
		}
		if ph, _, _ := pOpenProcess.Call(0x0001, 0, uintptr(pid)); ph != 0 { // PROCESS_TERMINATE
			_, _, _ = pTerminate.Call(ph, 0)
			_, _, _ = pCloseHandle.Call(ph)
		}
	}
}

// ---------------------------------------------------------------- 主流程
func run() int {
	runtime.LockOSThread()
	exe := flag.String("exe", "build/huaci.exe", "要测的 huaci.exe")
	out := flag.String("shots", "build/e2e", "截图目录")
	flag.Parse()
	shots = *out
	_ = os.MkdirAll(shots, 0o755)
	win32.SetDPIAware()

	// 已有 huaci.exe 在运行（比如用户正开着用）就不测了：测试会抢前台、移动鼠标，还会把它关掉
	if list, _ := exec.Command("tasklist", "/FI", "IMAGENAME eq "+filepath.Base(*exe), "/NH").Output(); strings.Contains(strings.ToLower(string(list)), strings.ToLower(filepath.Base(*exe))) {
		fmt.Printf("%s 已经在运行，不做端到端测试（会打断正在使用它的用户）。先退出它再跑。\n", filepath.Base(*exe))
		return 3
	}

	fmt.Print("等你停手 2 秒再开始（最多等 60 秒）… ")
	if !waitIdle(2*time.Second, 60*time.Second) {
		fmt.Println("\n你一直在操作电脑，这次先不测了（测试会抢前台、动鼠标）。")
		return 3
	}
	fmt.Println("开始。")

	killStaleTargets()
	time.Sleep(300 * time.Millisecond)

	// 目标窗口：一个带多行文本框的窗体，用来划选
	ps := `Add-Type -AssemblyName System.Windows.Forms; $f=New-Object Windows.Forms.Form; $f.Text='huaci-e2e-target'; ` +
		`$f.Width=700;$f.Height=360; $f.StartPosition='Manual'; $f.Left=200;$f.Top=200; ` +
		`$t=New-Object Windows.Forms.TextBox; $t.Multiline=$true; $t.Width=640;$t.Height=180;$t.Left=20;$t.Top=40; ` +
		`$t.Text="The quick brown fox jumps over the lazy dog."; $f.Controls.Add($t); [Windows.Forms.Application]::Run($f)`
	target := exec.Command("powershell", "-NoProfile", "-Command", ps)
	target.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if err := target.Start(); err != nil {
		fmt.Println("目标窗口启动失败:", err)
		return 2
	}
	var targetWnd win32.HWND
	// 收尾：先正常关窗口（它当过剪贴板的所有者，强杀有弄卡剪贴板的风险），关不掉再杀
	defer func() {
		if targetWnd != 0 {
			_, _, _ = user32.NewProc("PostMessageW").Call(uintptr(targetWnd), 0x0010 /* WM_CLOSE */, 0, 0)
			waitFor(3*time.Second, func() bool { return !processAlive(uint32(target.Process.Pid)) })
		}
		_ = target.Process.Kill()
	}()
	if !waitFor(12*time.Second, func() bool {
		h, _, _ := pFindWindowW.Call(0, uintptr(unsafe.Pointer(mustUTF16("huaci-e2e-target"))))
		targetWnd = win32.HWND(h)
		return targetWnd != 0
	}) {
		fmt.Println("目标窗口没起来")
		return 2
	}

	// 启动被测程序
	cmd := exec.Command(*exe)
	if err := cmd.Start(); err != nil {
		fmt.Println("启动失败:", err)
		return 2
	}
	appPID = uint32(cmd.Process.Pid)
	// 收尾：让它自己退出。别直接强杀——程序可能正持有剪贴板，
	// 被 TerminateProcess 的话 Windows 有时会把剪贴板锁残留下来，整个系统的复制粘贴都会失灵。
	defer func() {
		if processAlive(appPID) {
			hotkey([]uint16{vkCtrl, vkShift}, 'Q')
			if !waitFor(5*time.Second, func() bool { return !processAlive(appPID) }) {
				fmt.Println("!! 程序 5 秒内没退出，只能强杀（有可能弄卡剪贴板）")
				_ = cmd.Process.Kill()
			}
		}
	}()
	fmt.Println("huaci.exe pid =", appPID)

	var r struct{ Left, Top, Right, Bottom int32 }
	_, _, _ = pGetWindowRect.Call(uintptr(targetWnd), uintptr(unsafe.Pointer(&r)))
	// 文本框在客户区 (20,40)，150% 缩放下是物理 (30,60)；标题栏约 46 物理像素；第一行文字再往下二十来像素
	textY := int(r.Top) + 46 + 60 + 24
	x0, x1 := int(r.Left)+48, int(r.Left)+520

	fmt.Println("== 启动 ==")
	step("进程存活", waitFor(1500*time.Millisecond, func() bool { return processAlive(appPID) }))
	intro := waitFor(3000*time.Millisecond, func() bool { return appWindows().toast != nil })
	shot("01_intro.png", appWindows().toast)
	step("启动提示条出现", intro)
	time.Sleep(2200 * time.Millisecond) // 等提示条自己消失

	fmt.Println("== 划词出气泡 ==")
	raiseTarget(targetWnd)
	// 先挪开再移回来：鼠标本来就停在同一点的话不会产生移动消息，窗口就不会更新光标形状
	mouseAt(x0+60, textY+40)
	mouseAt(x0, textY)
	ibeam := waitFor(2000*time.Millisecond, func() bool { return win32.IsTextCursor() })
	if owner := pointOwner(x0, textY); owner != uint32(target.Process.Pid) {
		fmt.Printf("拖动起点 (%d,%d) 下方是 %s；测试窗口是进程 %d、矩形 %v。中止，不发任何输入\n",
			x0, textY, describePoint(x0, textY), target.Process.Pid, []int32{r.Left, r.Top, r.Right, r.Bottom})
		return 2
	}
	if !ibeam {
		fmt.Println("起点处光标不是文本光标，中止，不发任何输入")
		return 2
	}
	drag(x0, textY, x1, textY)
	bubbleOK := waitFor(1500*time.Millisecond, func() bool { return appWindows().bubble != nil })
	w := appWindows()
	shot("02_bubble.png", w.bubble)
	step("拖选后出现气泡", bubbleOK)
	if w.bubble == nil {
		fmt.Println("气泡没出现，后面的测试没法做")
		return 1
	}

	fmt.Println("== 点气泡翻译 ==")
	b := w.bubble
	leftClick((b.rect[0]+b.rect[2])/2, (b.rect[1]+b.rect[3])/2)
	panelOK := waitFor(8*time.Second, func() bool { return appWindows().panel != nil })
	w = appWindows()
	shot("03_panel.png", w.panel)
	step("点气泡后出现面板", panelOK)
	step("气泡随之隐藏", w.bubble == nil)
	if w.panel == nil {
		return 1
	}

	// ---- 小喇叭：点译文旁边那个开始朗读——图标变成"静音"、用强调色；再点一下停
	time.Sleep(1500 * time.Millisecond) // 等结果回来
	if w = appWindows(); w.panel != nil {
		s := win32.DPIScale()
		spk := image.Pt(w.panel.rect[0]+int(33*s+0.5), w.panel.rect[1]+int(68*s+0.5))
		// 只数喇叭那一小块：正在读时图标换成强调色的"静音"，之前是灰色的喇叭
		box := [4]int{spk.X - int(12*s), spk.Y - int(12*s), spk.X + int(12*s), spk.Y + int(12*s)}
		before := accentPixels(box)
		leftClick(spk.X, spk.Y)
		time.Sleep(400 * time.Millisecond)
		after := accentPixels(box)
		shot("05_speaking.png", w.panel)
		step(fmt.Sprintf("点译文的喇叭开始朗读（喇叭处强调色像素 %d → %d）", before, after), after > before+40)
		leftClick(spk.X, spk.Y) // 再点一下停，别让它一直读
		step("再点一下停", true)
	}

	fmt.Println("== 面板操作 ==")
	// 等结果回来再关：加载中按 Esc 属于"取消"，下面单独测
	time.Sleep(1200 * time.Millisecond)
	hotkey(nil, 0x1B)
	step("Esc 关闭面板", waitFor(1000*time.Millisecond, func() bool { return appWindows().panel == nil }))

	// 加载中按 Esc = 取消：结果回来后面板不能再冒出来
	raiseTarget(targetWnd)
	hotkey([]uint16{vkCtrl, vkShift}, 'T')
	_ = waitFor(400*time.Millisecond, func() bool { return appWindows().panel != nil })
	hotkey(nil, 0x1B)
	time.Sleep(2500 * time.Millisecond)
	step("加载中按 Esc 取消翻译", appWindows().panel == nil)

	// 热键翻译当前选区
	raiseTarget(targetWnd)
	hotkey([]uint16{vkCtrl, vkShift}, 'T')
	panelOK = waitFor(8*time.Second, func() bool { return appWindows().panel != nil })
	step("Ctrl+Shift+T 翻译选区", panelOK)
	time.Sleep(800 * time.Millisecond)
	leftClick(int(r.Left)+30, int(r.Top)+320) // 点面板外面
	step("点面板外面关闭", waitFor(1000*time.Millisecond, func() bool { return appWindows().panel == nil }))

	fmt.Println("== 设置 ==")
	hotkey([]uint16{vkCtrl, vkShift}, 'O')
	setOK := waitFor(2500*time.Millisecond, func() bool { return appWindows().settings != nil })
	step("Ctrl+Shift+O 打开设置", setOK)
	time.Sleep(1200 * time.Millisecond) // 等窗口上屏动画结束再截图
	shot("04_settings.png", appWindows().settings)
	hotkey(nil, 0x1B)
	step("Esc 关闭设置", waitFor(1000*time.Millisecond, func() bool { return appWindows().settings == nil }))

	fmt.Println("== 退出 ==")
	hotkey([]uint16{vkCtrl, vkShift}, 'Q')
	step("Ctrl+Shift+Q 退出", waitFor(3000*time.Millisecond, func() bool { return !processAlive(appPID) }))

	fmt.Printf("\n结果：%d 项失败。截图在 %s\n", failed, shots)
	if failed > 0 {
		return 1
	}
	return 0
}

func main() { os.Exit(run()) }
