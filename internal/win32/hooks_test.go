package win32

import (
	"testing"
	"time"
	"unsafe"
)

// 用假数据直接驱动钩子过程函数，不需要真的装钩子。
func fire(h *GlobalHooks, msg uintptr, x, y int32) uintptr {
	info := MSLLHOOKSTRUCT{Pt: POINT{X: x, Y: y}}
	return h.mouseProc(0, msg, uintptr(unsafe.Pointer(&info)))
}

func fireKey(h *GlobalHooks, msg uintptr, vk uint32) uintptr {
	info := KBDLLHOOKSTRUCT{VkCode: vk}
	return h.kbProc(0, msg, uintptr(unsafe.Pointer(&info)))
}

func types(evs []HookEvent) string {
	s := ""
	for _, e := range evs {
		s += e.Type + " "
	}
	return s
}

func TestDragEnd(t *testing.T) {
	var evs []HookEvent
	h := NewGlobalHooks(func(e HookEvent) bool { evs = append(evs, e); return false })

	// 划选：按下 → 移动 → 抬起，距离够
	fire(h, WM_LBUTTONDOWN, 100, 100)
	fire(h, WM_MOUSEMOVE, 130, 100)
	fire(h, WM_LBUTTONUP, 130, 100)
	if got := types(evs); got != "down up drag_end " {
		t.Fatalf("划选应产生 down up drag_end，实际 %q", got)
	}

	// 单击：距离不够，不算划选
	evs = nil
	fire(h, WM_LBUTTONDOWN, 100, 100)
	fire(h, WM_LBUTTONUP, 103, 100)
	if got := types(evs); got != "down up " {
		t.Fatalf("3px 不应算划选，实际 %q", got)
	}

	// 没有 move 事件、但抬起点和按下点不同，也算划选
	evs = nil
	fire(h, WM_LBUTTONDOWN, 100, 100)
	fire(h, WM_LBUTTONUP, 100, 140)
	if got := types(evs); got != "down up drag_end " {
		t.Fatalf("按下抬起不同点应算划选，实际 %q", got)
	}
}

func TestDragTooSlow(t *testing.T) {
	var evs []HookEvent
	h := NewGlobalHooks(func(e HookEvent) bool { evs = append(evs, e); return false })
	fire(h, WM_LBUTTONDOWN, 100, 100)
	h.downT = time.Now().Add(-7 * time.Second) // 按住超过 6 秒
	fire(h, WM_LBUTTONUP, 200, 200)
	if got := types(evs); got != "down up " {
		t.Fatalf("按住超过 6 秒不应算划选，实际 %q", got)
	}
}

func TestSwallow(t *testing.T) {
	// 钩子只如实转发处理器的决定：返回 true 就吞掉（返回 1）。
	// 「吞掉气泡上的按下、再吞掉配套的抬起」这对配对逻辑在应用层做（同 Python 版的 _swallow_up）。
	h := NewGlobalHooks(func(e HookEvent) bool { return e.Type == "down" || e.Type == "up" })
	if r := fire(h, WM_LBUTTONDOWN, 10, 10); r != 1 {
		t.Fatalf("处理器返回 true 时 down 应被吞掉（返回 1），实际 %d", r)
	}
	if r := fire(h, WM_LBUTTONUP, 10, 10); r != 1 {
		t.Fatalf("处理器返回 true 时 up 应被吞掉（返回 1），实际 %d", r)
	}

	h2 := NewGlobalHooks(func(e HookEvent) bool { return false })
	if r := fire(h2, WM_LBUTTONDOWN, 10, 10); r == 1 {
		t.Fatal("处理器返回 false 时不应吞掉")
	}
}

func TestHandlerPanicDoesNotEscape(t *testing.T) {
	h := NewGlobalHooks(func(e HookEvent) bool { panic("boom") })
	if r := fire(h, WM_LBUTTONDOWN, 10, 10); r == 1 {
		t.Fatal("处理器panic不应吞掉输入")
	}
}

func TestKeyRepeatFiltered(t *testing.T) {
	var evs []HookEvent
	h := NewGlobalHooks(func(e HookEvent) bool { evs = append(evs, e); return false })
	fireKey(h, WM_KEYDOWN, 'A')
	fireKey(h, WM_KEYDOWN, 'A') // 长按重复
	fireKey(h, WM_KEYUP, 'A')
	fireKey(h, WM_KEYDOWN, 'A') // 松开后再按，应该再报一次
	if len(evs) != 2 {
		t.Fatalf("应报 2 次按键（重复的被过滤），实际 %d", len(evs))
	}
	if evs[0].Vk != 'A' || evs[0].Type != "key" {
		t.Fatalf("事件内容不对：%+v", evs[0])
	}
}

// "up" 事件带上这一次按着的时候挪了多远：点气泡要靠它区分"点了一下"和"按住拖走了"。
func TestUpCarriesDrag(t *testing.T) {
	var evs []HookEvent
	h := NewGlobalHooks(func(e HookEvent) bool {
		evs = append(evs, e)
		return false
	})
	fire(h, WM_LBUTTONDOWN, 100, 100)
	fire(h, WM_LBUTTONUP, 103, 104) // 挪了 5：按下点和抬起点之间的直线距离，正好够划选
	if len(evs) != 3 || types(evs) != "down up drag_end " || evs[1].Drag < 5 || evs[1].Drag > 5.1 {
		t.Fatalf("up 事件应带上 5 的拖动距离，实际 %+v", evs)
	}
	evs = nil
	fire(h, WM_LBUTTONDOWN, 100, 100)
	fire(h, WM_LBUTTONUP, 101, 100)
	if len(evs) != 2 || evs[1].Drag != 1 {
		t.Fatalf("up 事件应带上 1 的拖动距离，实际 %+v", evs)
	}
}
