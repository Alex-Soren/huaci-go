package app

import (
	"testing"
	"time"

	"huaci/internal/config"
	"huaci/internal/win32"
)

// waitFor 轮询到条件成立；超时算失败。
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("等不到：%s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// onUI 到界面线程上跑 fn，把结果带回来。托盘、设置窗口这些状态只归界面线程，
// 测试线程要看得走这条路，直接读是数据竞争。
func onUI[R any](la *liveApp, fn func() R) R {
	done := make(chan R, 1)
	la.push(evUI{func() { done <- fn() }})
	return <-done
}

// TestTrayFlowLive 托盘：建出来、菜单动作改配置、运行中关掉；再走一遍 --settings / --quit 用的那条通道。
func TestTrayFlowLive(t *testing.T) {
	uiTest(t)
	noPromote(t)
	cfg := config.Defaults()
	cfg.Tray = true
	la := startLiveApp(t, cfg)

	trayAlive := func() bool { return onUI(la, func() bool { return la.tray != nil && la.tray.Alive() }) }
	trayGone := func() bool { return onUI(la, func() bool { return la.tray == nil }) }
	trayPaused := func() bool { return onUI(la, func() bool { return la.tray != nil && la.tray.Paused() }) }
	settingsOpen := func() bool {
		return onUI(la, func() bool { return la.settings != nil && la.settings.Visible() })
	}

	waitFor(t, "托盘建好", trayAlive)
	// [是否拿到, 左, 上, 右, 下]
	if r := onUI(la, func() [5]int {
		l, top, right, bottom, ok := la.tray.Rect()
		if !ok {
			return [5]int{}
		}
		return [5]int{1, l, top, right, bottom}
	}); r[0] != 0 {
		t.Logf("托盘图标在屏幕上的位置：(%d, %d)-(%d, %d)", r[1], r[2], r[3], r[4])
	} else {
		t.Log("暂时问不到托盘图标的位置（折叠区里的图标就这样）")
	}
	if trayPaused() {
		t.Error("刚开始划词是开着的，「暂停划词」不该打勾")
	}

	// 菜单：暂停划词 → 配置跟着变，勾也跟着变
	la.push(evTray{win32.TrayToggle})
	waitFor(t, "暂停划词", func() bool { return !la.Config().Bubble })
	waitFor(t, "托盘的勾更新", trayPaused)
	saved, _ := config.Load()
	if saved.Bubble {
		t.Error("暂停划词应写进配置")
	}
	la.push(evTray{win32.TrayToggle})
	waitFor(t, "恢复划词", func() bool { return la.Config().Bubble })
	waitFor(t, "托盘的勾更新", func() bool { return !trayPaused() })

	// 设置里把托盘关掉：图标当场收掉
	off := la.Config()
	off.Tray = false
	la.push(evConfig{off})
	waitFor(t, "托盘收掉", trayGone)
	if win32.FindMsgWindow() == 0 {
		t.Error("控制窗口应该一直在")
	}

	// 再打开
	on := la.Config()
	on.Tray = true
	la.push(evConfig{on})
	waitFor(t, "托盘重新建好", trayAlive)

	// --settings / --quit：第二个实例走的就是这条路
	if !win32.SendRemote(win32.RemoteSettings) {
		t.Fatal("没找到运行中实例的控制窗口")
	}
	waitFor(t, "设置窗口打开", settingsOpen)
	if !win32.SendRemote(win32.RemoteQuit) {
		t.Fatal("没找到运行中实例的控制窗口")
	}
	select {
	case <-la.runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("--quit 之后程序没有退出")
	}
	if win32.FindMsgWindow() != 0 {
		t.Error("退出后控制窗口应已销毁")
	}
}

// noPromote 测试里不往注册表写"常显"：那会给出测试程序自己留一条托盘设置。
func noPromote(t *testing.T) {
	old := trayPromoteHook
	trayPromoteHook = func() bool { return false }
	t.Cleanup(func() { trayPromoteHook = old })
}
