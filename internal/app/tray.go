package app

import (
	"time"

	"huaci/assets"
	"huaci/internal/config"
	"huaci/internal/logging"
	"huaci/internal/startup"
	"huaci/internal/win32"
)

// 托盘：按配置启停，菜单动作转成事件在 UI 线程上处理。

const trayTooltip = "划词译 · 选中文字点小圆点"

// trayPromoteHook 托盘"常显"的做法；测试会换成不写注册表的。
var trayPromoteHook = func() bool { return win32.PromoteTrayIcon(win32.ExePathOr("")) }

type (
	evTray        struct{ action win32.TrayAction }
	evTrayPromote struct{}                    // 启动后隔一会儿再补一次"常显"
	evConfig      struct{ cfg config.Config } // 在 UI 线程上换一份配置（设置窗口保存、远程命令、测试）
	evUI          struct{ fn func() }         // 到 UI 线程上跑一段（别的线程要安全地读界面状态时用）
)

// syncTray 让托盘和配置保持一致：该有就有、该没就没，勾也跟着配置走。只在 UI 线程上调用。
func (a *App) syncTray() {
	cfg := *a.cfg.Load()
	if cfg.Tray && a.tray == nil {
		a.tray = win32.NewTray(assets.ICO(), trayTooltip, func(action win32.TrayAction) { a.handle(evTray{action}) })
		a.tray.PromoteHook = trayPromoteHook
		if !a.tray.Start() {
			logging.Log("托盘图标创建失败（不影响划词）")
			a.tray = nil
			return
		}
		// 有些机器上注册表项要等图标加完之后才建出来：稍后再补一次"常显"
		time.AfterFunc(1400*time.Millisecond, func() { a.push(evTrayPromote{}) })
	} else if !cfg.Tray && a.tray != nil {
		a.tray.Stop()
		a.tray = nil
		return
	}
	if a.tray != nil {
		a.tray.SetPaused(!cfg.Bubble)
		a.tray.SetAutostart(startup.Enabled())
	}
}

// toggleAutostart 托盘菜单的"开机自启"。
func (a *App) toggleAutostart() {
	on := !startup.Enabled()
	if err := startup.Set(on); err != nil {
		logging.Log("设置开机自启失败：%v", err)
		a.ov.Toast("设置开机自启失败：" + err.Error())
		return
	}
	a.syncTray()
	if on {
		a.ov.Toast("开机自启：已开启")
	} else {
		a.ov.Toast("开机自启：已关闭")
	}
}
