package app

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"huaci/internal/config"
	"huaci/internal/theme"
	"huaci/internal/translate"
	"huaci/internal/ui"
	"huaci/internal/win32"
)

// TestPanelLive 翻译面板真的上屏：圆角、投影、在最上层、点击命中、展开动画。不联网、不抢焦点、不动鼠标。
//
//	HUACI_UI_TEST=1 go test ./internal/app -run PanelLive -v
//
// 设了 HUACI_DUMP_DIR 的话把屏幕截图存进去（这是真的从屏幕上抓下来的，连投影一起）。
// 屏幕锁着的时候看不见也抓不到，直接跳过。
func TestPanelLive(t *testing.T) {
	uiTest(t)
	// 屏幕锁着的时候面板会被锁屏盖住，从屏幕上抓不到、也问不出谁在最上层：这几项跳过，
	// 其余（贴屏、点击命中、展开动画）不依赖屏幕内容，照样验。
	locked := win32.SessionLocked()
	if locked {
		t.Log("屏幕锁着：跳过要从屏幕上抓图的几项")
	}
	cfg := config.Defaults()
	cfg.Tray = false
	la := startLiveApp(t, cfg)
	dir := os.Getenv("HUACI_DUMP_DIR")
	if dir == "" {
		dir = t.TempDir()
	}

	// grab 把面板四周（各留 pad 像素）从屏幕上抓下来
	grab := func(name string, pad int) (*image.RGBA, [4]int) {
		t.Helper()
		rect := la.ov.Hit().Panel
		if rect == nil {
			t.Fatalf("%s：面板没显示", name)
		}
		dib := win32.CaptureScreen(rect[0]-pad, rect[1]-pad, rect[2]-rect[0]+2*pad, rect[3]-rect[1]+2*pad)
		if dib == nil {
			t.Fatalf("%s：抓屏失败", name)
		}
		defer dib.Free()
		img := dib.ToRGBA()
		if f, err := os.Create(filepath.Join(dir, name+".png")); err == nil {
			png.Encode(f, img)
			f.Close()
			t.Logf("%s：%s", name, f.Name())
		}
		return img, *rect
	}
	click := func(panel *ui.Panel, r [4]int) {
		t.Helper()
		h := panel.Handle()
		x, y := (r[0]+r[2])/2, (r[1]+r[3])/2
		mouse(h, win32.WM_LBUTTONDOWN, 1, x, y)
		mouse(h, win32.WM_LBUTTONUP, 0, x, y)
	}
	rgb := func(img *image.RGBA, x, y int) [3]int {
		i := img.PixOffset(x, y)
		return [3]int{int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])}
	}
	near := func(a, b [3]int, tol int) bool {
		for i := range a {
			if d := a[i] - b[i]; d < -tol || d > tol {
				return false
			}
		}
		return true
	}
	// 面板的底色每次用时再读：测试线程和界面线程是并发的，读早了会读到配置还没读进来时的那一套
	raisedNow := func() [3]int {
		T := theme.Current()
		return [3]int{int(T.Raised >> 16 & 0xFF), int(T.Raised >> 8 & 0xFF), int(T.Raised & 0xFF)}
	}
	const pad = 80 // 抓图时四周多留的像素

	// ---- 1) 出现：圆角外透出桌面、主体是浮窗的底色、底下有投影、盖在最上层
	res := ui.PanelResult{Src: "en", Target: "zh-CN", Label: "Google", CanSwap: true, SpeakLang: "zh-CN", OrigLang: "en",
		Text: "敏捷的棕色狐狸跳过了懒狗。", Usage: &translate.Usage{Total: 1234}, Elapsed: 0.42}
	onUI(la, func() bool {
		la.ov.ShowResult(900, 500, res, "The quick brown fox jumps over the lazy dog.")
		return true
	})
	waitFor(t, "面板出现", func() bool { return la.ov.Hit().Panel != nil })
	time.Sleep(700 * time.Millisecond) // 等淡入走完
	panel := onUI(la, func() *ui.Panel { return la.ov.Panel() })
	if panel == nil || panel.Handle() == 0 {
		t.Fatal("拿不到面板")
	}
	if err := panel.PresentError(); err != nil {
		t.Fatalf("面板贴不上屏：%v", err)
	}
	if !locked {
		checkOnScreen(t, la, panel, grab, pad, rgb, near, raisedNow())
	}

	// ---- 2) 点击命中：点"固定"钉住，再点一下取消；点"关闭"收掉
	click(panel, panel.CellRect(0))
	if !panel.Pinned() || !la.ov.Hit().PanelPinned {
		t.Error("点「固定」后面板应当钉住")
	}
	click(panel, panel.CellRect(0))
	if panel.Pinned() {
		t.Error("再点一下「固定」应当取消钉住")
	}
	click(panel, panel.CellRect(3))
	waitFor(t, "点「关闭」后面板收掉", func() bool { return !la.ov.PanelVisible() })

	// ---- 2b) 两个小喇叭：译文旁边一个、原文旁边一个，排在同一列；点哪个就读哪一段。
	// 朗读要联网，这里把回调换成一个只记数的。
	var asked []int
	onUI(la, func() bool {
		la.ov.OnSpeak = func(which int) { asked = append(asked, which) }
		la.ov.ShowResult(900, 500, res, "The quick brown fox jumps over the lazy dog.")
		return true
	})
	t.Cleanup(func() { onUI(la, func() bool { la.ov.OnSpeak = nil; return true }) })
	waitFor(t, "面板出现", func() bool { return la.ov.Hit().Panel != nil })
	if panel = onUI(la, func() *ui.Panel { return la.ov.Panel() }); panel == nil {
		t.Fatal("拿不到面板")
	}
	tr, orig := panel.SpeakRect(1), panel.SpeakRect(2)
	t.Logf("译文的喇叭 %v，原文的喇叭 %v", tr, orig)
	if tr == ([4]int{}) || orig == ([4]int{}) {
		t.Errorf("译文、原文旁边都该有喇叭：译文的 %v，原文的 %v", tr, orig)
	} else {
		if tr[0] != orig[0] || tr[3] > orig[1] {
			t.Errorf("两个喇叭该排在同一列、译文的在上面：译文的 %v，原文的 %v", tr, orig)
		}
		click(panel, tr)
		click(panel, orig)
		got := onUI(la, func() []int { return append([]int(nil), asked...) })
		if len(got) != 2 || got[0] != 1 || got[1] != 2 {
			t.Errorf("点译文的喇叭、再点原文的喇叭，应当依次要读译文、原文，实际 %v", got)
		}
	}
	// 出错的面板没有东西可读：不该有喇叭
	onUI(la, func() bool { la.ov.ShowError(900, 500, "程序没有响应复制"); return true })
	time.Sleep(200 * time.Millisecond)
	if panel = onUI(la, func() *ui.Panel { return la.ov.Panel() }); panel == nil {
		t.Fatal("拿不到出错面板")
	}
	if r := panel.SpeakRect(1); r != ([4]int{}) {
		t.Errorf("出错的面板上不该有喇叭，实际在 %v", r)
	}
	la.push(evEsc{})
	waitFor(t, "Esc 收掉面板", func() bool { return !la.ov.PanelVisible() })

	// ---- 3) 展开：从"正在翻译"的小面板长成结果面板
	onUI(la, func() bool { la.ov.ShowLoading(900, 500, "", "zh-CN"); return true })
	waitFor(t, "加载面板出现", func() bool { return la.ov.PanelVisible() })
	// 先钉住：不然量高度的这一会儿，用户在别处点一下就把面板点关了
	if lp := onUI(la, func() *ui.Panel { return la.ov.Panel() }); lp != nil {
		click(lp, lp.CellRect(0))
	}
	time.Sleep(400 * time.Millisecond)
	var loadingRect [4]int
	if !locked {
		_, loadingRect = grab("panel_live_loading", pad)
	} else {
		loadingRect = onUI(la, func() [4]int { return la.ov.Panel().WindowRect() })
	}
	long := res
	long.Text = "设计不只是看上去的样子和感觉。设计是它运作的方式。这句话出自史蒂夫·乔布斯，意思是：一个产品好不好，不能只看外观，" +
		"更要看它用起来顺不顺手、能不能真的解决问题。很多看起来漂亮的东西，如果用起来别扭，那就算不上好的设计。"
	onUI(la, func() bool {
		la.ov.ShowResult(900, 500, long, "Design is not just what it looks like and feels like. Design is how it works.")
		return true
	})
	var h0, h1 int
	var final [4]int
	// 展开中的高度直接量窗口：展开动画中窗口的高度就是此刻露出来的高度。
	// （以前是从屏幕截图里数"底色"的像素行，可桌面恰好和面板底色接近时会连桌面一起数进去，数不准。）
	earlyRect := onUI(la, func() [4]int { return la.ov.Panel().WindowRect() })
	h0 = earlyRect[3] - earlyRect[1]
	final = *la.ov.Hit().Panel
	if !locked {
		grab("panel_live_growing", pad) // 留一张截图
	}
	time.Sleep(700 * time.Millisecond)
	if locked {
		lateRect := onUI(la, func() [4]int { return la.ov.Panel().WindowRect() })
		h1 = lateRect[3] - lateRect[1]
	} else {
		_, lateRect := grab("panel_live_long", pad)
		h1 = lateRect[3] - lateRect[1]
	}
	t.Logf("加载 %d → 刚出结果 %d → 稳定 %d（最终高度 %d）", loadingRect[3]-loadingRect[1], h0, h1, final[3]-final[1])
	if !(h0 < h1-8) {
		t.Errorf("结果刚出来时面板应当还在长（%d），稳定后 %d", h0, h1)
	}
	if d := h1 - (final[3] - final[1]); d < -4 || d > 4 {
		t.Errorf("稳定后的可见高度 %d 和最终高度 %d 差太多", h1, final[3]-final[1])
	}
	// ---- 4) 气泡的深浅跟着外观走：深色外观下是深色的，浅色外观下是浅色的
	bubbleInk := func(appearance string) [3]int {
		t.Helper()
		onUI(la, func() bool { theme.Configure(appearance); la.ov.ShowBubble(1300, 1100); return true })
		waitFor(t, "气泡出现", func() bool { return la.ov.Hit().Bubble != nil })
		defer onUI(la, func() bool { la.ov.HideBubble(); return true })
		time.Sleep(250 * time.Millisecond)
		br := *la.ov.Hit().Bubble
		dib := win32.CaptureScreen(br[0], br[1], br[2]-br[0], br[3]-br[1])
		if dib == nil {
			t.Fatal("抓不到气泡")
		}
		defer dib.Free()
		img := dib.ToRGBA()
		i := img.PixOffset(6, (br[3]-br[1])/2) // 胶囊左边留白处，没有字
		return [3]int{int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])}
	}
	darkInk, lightInk := bubbleInk("dark"), bubbleInk("light")
	theme.Configure("dark")
	t.Logf("气泡底色：深色外观下 %v，浅色外观下 %v", darkInk, lightInk)
	if darkInk[0]+darkInk[1]+darkInk[2] >= 300 {
		t.Errorf("深色外观下气泡应当是深色的，实际 %v", darkInk)
	}
	if lightInk[0]+lightInk[1]+lightInk[2] < 600 {
		t.Errorf("浅色外观下气泡应当是浅色的，实际 %v", lightInk)
	}

	la.push(evEsc{})
	waitFor(t, "Esc 收掉面板", func() bool { return !la.ov.PanelVisible() })
}

// checkOnScreen 从屏幕上抓图看：圆角外透出桌面、主体是浮窗的底色、底下有投影、盖在最上层。
func checkOnScreen(t *testing.T, la *liveApp, panel *ui.Panel,
	grab func(string, int) (*image.RGBA, [4]int),
	pad int, rgb func(*image.RGBA, int, int) [3]int, near func([3]int, [3]int, int) bool, raised [3]int) {
	t.Helper()
	shot, rect := grab("panel_live_short", pad)
	w, h := rect[2]-rect[0], rect[3]-rect[1]
	corner := rgb(shot, pad, pad)      // 主体的左上角：圆角外面，应当透出桌面
	outside := rgb(shot, pad-3, pad-3) // 再往外 3 像素：肯定是桌面
	center := rgb(shot, pad+12, pad+h/2)
	if !near(corner, outside, 12) {
		t.Errorf("左上角 %v 没有透出桌面 %v：圆角的抗锯齿不对", corner, outside)
	}
	if !near(center, raised, 6) {
		t.Errorf("主体左侧 %v 不是浮窗的底色 %v", center, raised)
	}
	x := pad + w/2
	nearEdge, far := rgb(shot, x, pad+h+4), rgb(shot, x, pad+h+pad-6)
	a, b := nearEdge[0]+nearEdge[1]+nearEdge[2], far[0]+far[1]+far[2]
	switch {
	case b < 90:
		t.Logf("面板底下本来就是深色（%v），看不出投影，这项不算", far)
	case a < b-3:
		// 有投影
	default:
		t.Errorf("底边下面 %v 没有比远处 %v 暗：投影没画出来", nearEdge, far)
	}
	t.Logf("角 %v / 外 %v；主体 %v（底色 %v）；底边下 %v，远处 %v", corner, outside, center, raised, nearEdge, far)
	// 在最上层：面板中心点最上面的窗口就是面板；四角是透明的，点到的是下面的窗口
	body := panel.Handle()
	cx, cy := rect[0]+w/2, rect[1]+h/2
	if top := win32.WindowFromPoint(cx, cy); top != body {
		t.Errorf("面板中心 (%d,%d) 处最上面的窗口是 %#x，不是面板 %#x：面板被盖住了", cx, cy, top, body)
	}
	if top := win32.WindowFromPoint(rect[0], rect[1]); top == body {
		t.Errorf("面板左上角那个像素 (%d,%d) 是全透明的，不该被面板接住", rect[0], rect[1])
	}
}
