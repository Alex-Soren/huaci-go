package app

import (
	"testing"

	"huaci/internal/config"
	"huaci/internal/usage"
	"huaci/internal/win32"
)

func drainHook(a *App) []any {
	var out []any
	for {
		select {
		case ev := <-a.q:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func onlyType(evs []any) string {
	s := ""
	for _, e := range evs {
		switch e.(type) {
		case evBubble:
			s += "bubble "
		case evDown:
			s += "down "
		case evDrag:
			s += "drag "
		default:
			s += "other "
		}
	}
	return s
}

// 点气泡是"松开"那一刻才触发的：按下先吃掉不发翻译，松开时还停在气泡上、中间没拖动，才算点了一下。
// 从气泡上按住拖走的不算（那多半是想划新的文字，只是起点落在了气泡上）。
func TestBubbleClickOnRelease(t *testing.T) {
	config.SetDir(t.TempDir())
	usage.SetDir(t.TempDir())
	defer config.SetDir("")
	a := New(config.Defaults(), Options{})
	a.ov.SetBubbleRect(&[4]int{100, 100, 200, 150})

	a.onHook(win32.HookEvent{Type: "down", X: 150, Y: 120})
	if got := onlyType(drainHook(a)); got != "" {
		t.Fatalf("刚按下气泡不应触发翻译，实际推出了 %q", got)
	}
	a.onHook(win32.HookEvent{Type: "up", X: 150, Y: 120, Drag: 0})
	if got := onlyType(drainHook(a)); got != "bubble " {
		t.Fatalf("按下、松开都在气泡上应当触发翻译，实际推出了 %q", got)
	}

	// 在气泡上按下、拖到别处再松开：不算点气泡
	a.onHook(win32.HookEvent{Type: "down", X: 150, Y: 120})
	a.onHook(win32.HookEvent{Type: "up", X: 260, Y: 120, Drag: 110})
	if got := onlyType(drainHook(a)); got != "" {
		t.Fatalf("从气泡上拖走再松开不应触发翻译，实际推出了 %q", got)
	}

	// 在气泡上按下、松开时气泡已经不在了（或挪走了）：不触发
	a.onHook(win32.HookEvent{Type: "down", X: 150, Y: 120})
	a.onHook(win32.HookEvent{Type: "up", X: 150, Y: 400, Drag: 280})
	if got := onlyType(drainHook(a)); got != "" {
		t.Fatalf("松开时已经不在气泡上，不应触发翻译，实际推出了 %q", got)
	}

	// 点在气泡外面：按下、松开都照常放行（不吞），推的是普通的 down 事件
	if a.onHook(win32.HookEvent{Type: "down", X: 400, Y: 400}) {
		t.Fatal("点在气泡外面不该吞掉按下")
	}
	if a.onHook(win32.HookEvent{Type: "up", X: 400, Y: 400}) {
		t.Fatal("点在气泡外面不该吞掉松开")
	}
	if got := onlyType(drainHook(a)); got != "down " {
		t.Fatalf("点在气泡外面应推出一个 down，实际 %q", got)
	}
}
