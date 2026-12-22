package win32

import (
	"fmt"
	"math"
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// HookEvent 全局钩子产生的一次输入。
//
//	Type "down"/"up"：左键按下/抬起，X/Y 为屏幕坐标；"up" 还带 Drag：这一次按着的时候挪了多远
//	Type "drag_end"：一次"按住拖动"结束（= 划选），Text 表示是在文字区域里划的
//	Type "key"：按键，Vk 为虚拟键码，Ctrl/Shift/Alt 为当时的修饰键状态
type HookEvent struct {
	Type             string
	X, Y             int
	Text             bool
	Drag             float64
	Vk               uint32
	Ctrl, Shift, Alt bool
}

// Handler 在钩子线程里同步执行，必须很快返回；返回 true 表示吞掉这次输入（不传给前台程序）。
type Handler func(HookEvent) bool

type MSLLHOOKSTRUCT struct {
	Pt          POINT
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type KBDLLHOOKSTRUCT struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

var hookThreadID uint32 // 仅在钩子线程启动时写、Stop 时读（有 errc 的同步）

// GlobalHooks 全局低级键鼠钩子（对应 sys_win.GlobalHooks）。
type GlobalHooks struct {
	handler Handler
	cbMouse uintptr
	cbKb    uintptr
	hMouse  uintptr
	hKb     uintptr
	stopped chan struct{}

	// 以下字段只在钩子线程（或测试里直接调用过程函数时）访问
	down       bool
	downX      int32
	downY      int32
	downT      time.Time
	drag       float64
	startedTxt bool
	keys       map[uint32]bool
	swallowed  map[uint32]bool // 被吞掉的键：按住不放时，后面的重复按键也得一直吞
}

// NewGlobalHooks 创建钩子对象，调用 Start 之后才开始工作。
func NewGlobalHooks(handler Handler) *GlobalHooks {
	return &GlobalHooks{handler: handler, keys: map[uint32]bool{}, swallowed: map[uint32]bool{}}
}

// Start 在独立线程上安装钩子并跑消息循环。低级钩子的回调只在该线程泵消息时才会被调用。
func (h *GlobalHooks) Start() error {
	h.cbMouse = windows.NewCallback(h.mouseProc)
	h.cbKb = windows.NewCallback(h.kbProc)
	errc := make(chan error, 1)
	h.stopped = make(chan struct{})
	go h.loop(errc)
	return <-errc
}

func (h *GlobalHooks) loop(errc chan<- error) {
	runtime.LockOSThread() // 钩子线程全程占住这个 OS 线程
	var msg MSG
	pPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0) // 先建好消息队列
	tid, _, _ := pGetCurrentThreadId.Call()
	hookThreadID = uint32(tid)

	var err error
	h.hMouse, _, err = pSetWindowsHookExW.Call(WH_MOUSE_LL, h.cbMouse, uintptr(HInstance()), 0)
	mouseErr := err
	h.hKb, _, err = pSetWindowsHookExW.Call(WH_KEYBOARD_LL, h.cbKb, uintptr(HInstance()), 0)
	if h.hMouse == 0 && h.hKb == 0 {
		errc <- fmt.Errorf("钩子安装失败：鼠标 %v，键盘 %v", mouseErr, err)
		close(h.stopped)
		return
	}
	errc <- nil

	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(uint32(r)) <= 0 { // 0 = WM_QUIT，-1 = 出错
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	if h.hMouse != 0 {
		pUnhookWindowsHookEx.Call(h.hMouse)
		h.hMouse = 0
	}
	if h.hKb != 0 {
		pUnhookWindowsHookEx.Call(h.hKb)
		h.hKb = 0
	}
	close(h.stopped)
}

// MouseOK 鼠标钩子是否装上了。
func (h *GlobalHooks) MouseOK() bool { return h.hMouse != 0 }

// KeyboardOK 键盘钩子是否装上了。
func (h *GlobalHooks) KeyboardOK() bool { return h.hKb != 0 }

// Stop 卸载钩子并结束钩子线程。
func (h *GlobalHooks) Stop() {
	if hookThreadID != 0 {
		pPostThreadMessageW.Call(uintptr(hookThreadID), WM_QUIT, 0, 0)
	}
	if h.stopped != nil {
		select {
		case <-h.stopped:
		case <-time.After(2 * time.Second):
		}
	}
}

func (h *GlobalHooks) emit(ev HookEvent) (swallow bool) {
	if h.handler == nil {
		return false
	}
	defer func() {
		if recover() != nil { // 钩子里绝不能让异常冒出去
			swallow = false
		}
	}()
	return h.handler(ev)
}

// mouseProc 低级鼠标钩子过程。
func (h *GlobalHooks) mouseProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(uint32(nCode)) >= 0 {
		info := (*MSLLHOOKSTRUCT)(toPointer(lParam))
		x, y := int(info.Pt.X), int(info.Pt.Y)
		switch wParam {
		case WM_LBUTTONDOWN:
			h.down = true
			h.downX, h.downY = info.Pt.X, info.Pt.Y
			h.downT = time.Now()
			h.drag = 0
			h.startedTxt = IsTextCursor()
			if h.emit(HookEvent{Type: "down", X: x, Y: y}) {
				return 1
			}
		case WM_MOUSEMOVE:
			if h.down {
				d := math.Hypot(float64(x-int(h.downX)), float64(y-int(h.downY)))
				if d > h.drag {
					h.drag = d
				}
			}
		case WM_LBUTTONUP:
			drag := h.drag
			started := h.down
			h.down = false
			h.drag = 0
			if started {
				// 除了记移动距离，也看"按下点 → 抬起点"的直线距离：
				// 有些输入路径不产生 move 事件，但划选一定会停在不同位置。
				drag = math.Max(drag, math.Hypot(float64(x-int(h.downX)), float64(y-int(h.downY))))
			}
			swallow := h.emit(HookEvent{Type: "up", X: x, Y: y, Drag: drag})
			if started && drag >= 5 && time.Since(h.downT) < 6*time.Second {
				// 是不是在文字上划的，按下和松开两个时刻有一个是文本光标就算：
				// 划得快的时候，指针刚落到文字上就按下了，程序还没来得及把光标换成 I 形，
				// 只看按下那一刻会把它当成"拖窗口"而不弹气泡。
				h.emit(HookEvent{Type: "drag_end", X: x, Y: y, Text: h.startedTxt || IsTextCursor()})
			}
			if swallow {
				return 1
			}
		}
	}
	return callNextHook(nCode, wParam, lParam)
}

// kbProc 低级键盘钩子过程。修饰键状态用 GetAsyncKeyState 现场采样，而不是取 KBDLLHOOKSTRUCT.flags。
func (h *GlobalHooks) kbProc(nCode, wParam, lParam uintptr) uintptr {
	if int32(uint32(nCode)) >= 0 {
		info := (*KBDLLHOOKSTRUCT)(toPointer(lParam))
		vk := info.VkCode
		switch wParam {
		case WM_KEYDOWN, WM_SYSKEYDOWN:
			if h.keys[vk] { // 长按重复
				if h.swallowed[vk] {
					return 1 // 这个键的第一下被吞了，后面重复的那几下同样不能漏给前台程序
				}
				return callNextHook(nCode, wParam, lParam)
			}
			h.keys[vk] = true
			swallow := h.emit(HookEvent{Type: "key", Vk: vk,
				Ctrl: keyDown(VK_CONTROL), Shift: keyDown(VK_SHIFT), Alt: keyDown(VK_MENU)})
			if swallow {
				h.swallowed[vk] = true
				return 1
			}
		case WM_KEYUP, WM_SYSKEYUP:
			delete(h.keys, vk)
			delete(h.swallowed, vk)
		}
	}
	return callNextHook(nCode, wParam, lParam)
}

func callNextHook(nCode, wParam, lParam uintptr) uintptr {
	r, _, _ := pCallNextHookEx.Call(0, nCode, wParam, lParam)
	return r
}
