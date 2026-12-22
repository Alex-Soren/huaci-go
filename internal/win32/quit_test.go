package win32

import (
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

// PostQuit 从别的线程调用也要能让消息循环退出。以前它发给了"当前线程"，
// 结果"已在运行"的提示消失后进程退不掉，成了握着单实例互斥量的僵尸。
func TestPostQuitFromOtherThread(t *testing.T) {
	done := make(chan struct{})
	go func() {
		MessageLoop()
		close(done)
	}()
	deadline := time.Now().Add(3 * time.Second)
	for loopThread.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if loopThread.Load() == 0 {
		t.Fatal("消息循环没启动")
	}
	PostQuit() // 这里已经不是跑消息循环的那个线程了
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("从别的线程发 WM_QUIT，消息循环没有退出")
	}
	if loopThread.Load() != 0 {
		t.Error("循环退出后应该清掉线程号")
	}
}

// 热键被吞掉之后，按住不放产生的重复按键也要一直吞：不然浏览器会收到重复的 Ctrl+Shift+T，把关掉的标签页全打开。
func TestSwallowedKeyRepeats(t *testing.T) {
	var calls int32
	h := NewGlobalHooks(func(ev HookEvent) bool {
		atomic.AddInt32(&calls, 1)
		return ev.Vk == 'T'
	})
	tKey := KBDLLHOOKSTRUCT{VkCode: 'T'}
	down := uintptr(unsafe.Pointer(&tKey))
	if r := h.kbProc(0, WM_KEYDOWN, down); r != 1 {
		t.Fatalf("第一下应该被吞，返回 %d", r)
	}
	if r := h.kbProc(0, WM_KEYDOWN, down); r != 1 {
		t.Errorf("按住不放的重复按键也要吞，返回 %d", r)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Errorf("重复的按键不该再交给处理函数，实际调了 %d 次", n)
	}
	h.kbProc(0, WM_KEYUP, down)
	if r := h.kbProc(0, WM_KEYDOWN, down); r != 1 {
		t.Errorf("松开再按是新的按键，应该照样被吞，返回 %d", r)
	}
	if n := atomic.LoadInt32(&calls); n != 2 {
		t.Errorf("松开再按应该再交给处理函数一次，实际共 %d 次", n)
	}
	other := KBDLLHOOKSTRUCT{VkCode: 'A'}
	if r := h.kbProc(0, WM_KEYDOWN, uintptr(unsafe.Pointer(&other))); r == 1 {
		t.Error("没被吞的键不该拦")
	}
}
