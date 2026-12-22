package app

import (
	"huaci/internal/config"
	"huaci/internal/ui"
)

// openSettings 打开设置窗口。已经开着就提到前面。
func openSettings(a *App) {
	if a.settings == nil {
		a.settings = ui.NewSettings(a.ov.Scale,
			func() config.Config { return *a.cfg.Load() },
			func(cfg config.Config) {
				a.SetConfig(cfg)
				a.ov.Toast("已保存")
			},
			func() { a.Quit() })
		// 在设置里点「浅色 / 深色」：开着的面板也跟着换
		a.settings.OnAppearance = func() { a.ov.Repaint() }
	}
	a.settings.Show()
}

// toggleBubble 暂停/恢复划词气泡（托盘菜单用）。
func (a *App) ToggleBubble() {
	cfg := *a.cfg.Load()
	cfg.Bubble = !cfg.Bubble
	a.SetConfig(cfg)
	if cfg.Bubble {
		a.ov.Toast("划词已恢复")
	} else {
		a.ov.Toast("划词已暂停，热键仍可用")
	}
}
