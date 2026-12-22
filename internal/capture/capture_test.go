package capture

import (
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/disintegration/gift"

	"huaci/internal/win32"
)

// 这一组要真的抓屏、建窗口（不上屏、不动鼠标、不抢焦点），只在本机跑。

func live(t *testing.T) {
	if testing.Short() {
		t.Skip("跳过需要桌面的测试")
	}
	runtime.LockOSThread()
	win32.SetDPIAware()
}

// dibImage 把 DIB 的像素读成图，方便比较和存盘。
func dibImage(d *win32.DIB) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, d.W, d.H))
	bits := d.Bits()
	for i, p := 0, 0; i < len(bits); i, p = i+1, p+4 {
		v := bits[i]
		img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = byte(v>>16), byte(v>>8), byte(v), 255
	}
	return img
}

func countWhite(img *image.RGBA, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 230 && c.G > 230 && c.B > 230 {
				n++
			}
		}
	}
	return n
}

// dimmed 一个像素被蒙层压暗之后应该的样子。
func dimmed(r, g, b byte) (uint32, uint32, uint32) {
	k := uint32(255 - dimAlpha)
	return uint32(r) * k / 255, uint32(g) * k / 255, uint32(b) * k / 255
}

// TestVirtualScreenLive 真抓一次桌面：尺寸要和虚拟桌面一致，不能是一片黑。
func TestVirtualScreenLive(t *testing.T) {
	live(t)
	vx, vy, vw, vh := win32.VirtualScreen()
	t0 := time.Now()
	img, err := VirtualScreen()
	if err != nil {
		t.Fatalf("%v", err)
	}
	t.Logf("虚拟桌面 %d,%d %d×%d，抓到 %d×%d，耗时 %v", vx, vy, vw, vh, img.Bounds().Dx(), img.Bounds().Dy(), time.Since(t0))
	if img.Bounds() != image.Rect(0, 0, vw, vh) {
		t.Errorf("尺寸不对：抓到 %v，应为 %d×%d", img.Bounds(), vw, vh)
	}
	// 取屏幕中间一小块，看是不是有内容（不是全黑、也不是全一个色）
	mid := img.RGBAAt(vw/2, vh/2)
	dark, same := 0, 0
	for y := vh/2 - 100; y < vh/2+100; y++ {
		for x := vw/2 - 100; x < vw/2+100; x++ {
			c := img.RGBAAt(x, y)
			if c.R < 8 && c.G < 8 && c.B < 8 {
				dark++
			}
			if c == mid {
				same++
			}
		}
	}
	t.Logf("中间 200×200：全黑像素 %d，与中心同色 %d，中心 %+v", dark, same, mid)
	// 多显示器时正中那块可能落在一块黑屏（关着的副屏）上，所以再看一眼主屏左上角那一带
	left := 0
	for y := 300; y < 500; y++ {
		for x := 300; x < 500; x++ {
			if c := img.RGBAAt(x, y); c.R < 8 && c.G < 8 && c.B < 8 {
				left++
			}
		}
	}
	t.Logf("左上角 200×200：全黑像素 %d", left)
	if dark == 40000 && left == 40000 {
		t.Error("抓到的是全黑")
	}
}

// TestSelectorPaintLive 在内存 DC 上画框选层：选区里面保持原亮度、外面压暗，边框、把手、提示都在，
// 局部重绘之后和整屏重画一模一样。
func TestSelectorPaintLive(t *testing.T) {
	live(t)
	var done *image.RGBA
	cancelled := 0
	t0 := time.Now()
	s, err := NewSelector(func(img *image.RGBA) { done = img }, func() { cancelled++ })
	if err != nil {
		t.Fatalf("%v", err)
	}
	t.Logf("建框选层耗时 %v", time.Since(t0))
	vw, vh := s.dib.W, s.dib.H
	frame := dibImage(s.dib) // 先留一份冻结帧的拷贝当参照（close() 之后位图就放掉了）

	mem := win32.NewDIB(vw, vh)
	defer mem.Free()
	full := win32.RECT{Right: int32(vw), Bottom: int32(vh)}

	check := func(img *image.RGBA, r image.Rectangle, want func(x, y int) (uint32, uint32, uint32)) {
		t.Helper()
		c := img.RGBAAt(r.Min.X, r.Min.Y)
		wr, wg, wb := want(r.Min.X, r.Min.Y)
		if d := abs(int(c.R)-int(wr)) + abs(int(c.G)-int(wg)) + abs(int(c.B)-int(wb)); d > 4 {
			t.Errorf("像素 %v 是 #%02X%02X%02X，应为 #%02X%02X%02X", r.Min, c.R, c.G, c.B, wr, wg, wb)
		}
	}
	framePixel := func(x, y int) (uint32, uint32, uint32) {
		c := frame.RGBAAt(x, y)
		return uint32(c.R), uint32(c.G), uint32(c.B)
	}
	dimmedFrame := func(x, y int) (uint32, uint32, uint32) {
		c := frame.RGBAAt(x, y)
		return dimmed(c.R, c.G, c.B)
	}

	// 1) 还没按下去：整屏压暗，顶上一条标题胶囊
	s.paintDC(mem.DC(), &full)
	img := dibImage(mem)
	check(img, image.Rect(vw/3, vh/3, vw/3+1, vh/3+1), dimmedFrame)
	check(img, image.Rect(vw/4, vh/5, vw/4+1, vh/5+1), dimmedFrame)
	heading := s.headingRect()
	if n := countWhite(img, heading); n < 100 {
		t.Errorf("标题 %v 里的白色像素只有 %d", heading, n)
	}
	if heading.Min.Y < 0 || heading.Max.X > vw {
		t.Errorf("标题胶囊超出了屏幕：%v", heading)
	}
	if c := img.SubImage(image.Rect(vw/2-420, 0, vw/2+420, 130)); c != nil {
		_ = SavePNG(filepath.Join(os.TempDir(), "huaci_selector_heading.png"), c)
	}

	// 2) 按下、拖出选框：里面是原图，外面是压暗的，四角有把手
	s.mouseDown(1000, 600, win32.ButtonLeft)
	s.mouseMove(1400, 900)
	s.paintDC(mem.DC(), &full)
	img = dibImage(mem)
	box := image.Rect(1000, 600, 1400, 900)
	for _, p := range [][2]int{{1200, 750}, {1030, 630}, {1370, 870}, {1204, 604}} { // 离边框和把手都远一点
		check(img, image.Rect(p[0], p[1], p[0]+1, p[1]+1), framePixel)
	}
	for _, p := range [][2]int{{1200, 500}, {1200, 1000}, {900, 750}, {1500, 750}} {
		check(img, image.Rect(p[0], p[1], p[0]+1, p[1]+1), dimmedFrame)
	}
	pad := s.framePad()
	for _, c := range [][2]int{{1000, 600}, {1399, 600}, {1000, 899}, {1399, 899}} {
		if n := countAccent(img, image.Rect(c[0]-pad, c[1]-pad, c[0]+pad+1, c[1]+pad+1)); n < 8 {
			t.Errorf("选框角 %v 附近强调色像素只有 %d", c, n)
		}
	}
	tip := s.tipRect(box)
	if tip.Min.X != box.Min.X || tip.Min.Y <= box.Max.Y {
		t.Errorf("尺寸提示应该贴着选框左下角的下面：%v（选框 %v）", tip, box)
	}
	if n := countWhite(img, tip); n < 20 {
		t.Errorf("尺寸提示 %v 里的白色像素只有 %d", tip, n)
	}
	if n := countWhite(img, heading); n >= 100 {
		t.Errorf("拖框时标题应该消失，白色像素还有 %d", n)
	}
	// 原始分辨率的局部图：看边框、把手、提示的实际观感
	if c := img.SubImage(image.Rect(930, 520, 1570, 1020)); c != nil {
		_ = SavePNG(filepath.Join(os.TempDir(), "huaci_selector_crop.png"), c)
	}
	if c := img.SubImage(image.Rect(vw/2-420, 0, vw/2+420, 130)); c != nil {
		_ = SavePNG(filepath.Join(os.TempDir(), "huaci_selector_crop_none.png"), c)
	}
	preview := filepath.Join(os.TempDir(), "huaci_selector_preview.png")
	if err := savePreview(preview, img); err != nil {
		t.Log(err)
	} else {
		t.Logf("预览图：%s", preview)
	}

	// 3) 一路拖回去、再往左上拖、再贴到右下角：每一步只重绘脏区，结果必须和整屏重画一模一样
	moves := [][2]int{{1500, 800}, {1200, 700}, {1005, 605}, {900, 500}, {600, 300}, {3000, 1200},
		{vw - 1, vh - 1}, {vw - 1, vh - 1}, {vw - 30, vh - 30}, {7000, 1500}}
	for i, m := range moves {
		dirty := s.dirtyBetween(s.last, image.Point{m[0], m[1]})
		s.mouseMove(m[0], m[1])
		s.paintDC(mem.DC(), &win32.RECT{Left: int32(dirty.Min.X), Top: int32(dirty.Min.Y), Right: int32(dirty.Max.X), Bottom: int32(dirty.Max.Y)})
		step := dibImage(mem)
		s.paintDC(mem.DC(), &full)
		whole := dibImage(mem)
		if diff := diffPixels(step, whole); diff != 0 {
			t.Errorf("第 %d 步 %v：局部重绘后和整屏重画差 %d 个像素", i, m, diff)
		}
		if i == 6 {
			if p := s.tipRect(s.boxAt(s.last)); p.Max.X > vw || p.Max.Y > vh || p.Min.X < 0 || p.Min.Y < 0 {
				t.Errorf("贴到右下角时提示 %v 出界了", p)
			}
		}
	}
	preview2 := filepath.Join(os.TempDir(), "huaci_selector_preview2.png")
	if err := savePreview(preview2, dibImage(mem)); err == nil {
		t.Logf("预览图：%s", preview2)
	}

	// 4) 松开：裁出来的就是冻结帧上那一块
	s.mouseUp(7000, 1500, win32.ButtonLeft)
	if done == nil {
		t.Fatal("松开后没有交出裁剪结果")
	}
	box = frameRect(image.Point{1000, 600}, image.Point{7000, 1500})
	if done.Bounds() != image.Rect(0, 0, box.Dx(), box.Dy()) {
		t.Errorf("裁剪尺寸 %v，应为 %v", done.Bounds(), box)
	} else if diff := diffPixels(done, sub(image.Point{box.Dx(), box.Dy()}, frame, box.Min)); diff != 0 {
		t.Errorf("裁剪内容和冻结帧对不上，差 %d 个像素", diff)
	}
	if s.dib != nil || s.dim != nil {
		t.Error("框选结束后应释放位图")
	}

	// 5) 取消的几条路：框太小、右键（松开才收）、重复取消只通知一次
	s, err = NewSelector(func(*image.RGBA) { t.Error("取消不应交出结果") }, func() { cancelled++ })
	if err != nil {
		t.Fatalf("%v", err)
	}
	s.mouseDown(500, 500, win32.ButtonLeft)
	s.mouseMove(505, 505)
	s.mouseUp(505, 505, win32.ButtonLeft)
	if cancelled != 1 || s.dib != nil {
		t.Errorf("框太小应取消：cancelled=%d", cancelled)
	}

	s, err = NewSelector(nil, func() { cancelled++ })
	if err != nil {
		t.Fatalf("%v", err)
	}
	s.mouseDown(500, 500, win32.ButtonRight)
	if cancelled != 1 {
		t.Errorf("右键按下时不该立刻取消：cancelled=%d", cancelled)
	}
	s.mouseUp(500, 500, win32.ButtonRight)
	s.Cancel() // 窗口已经收了，再来一次也不该重复通知
	if cancelled != 2 {
		t.Errorf("右键松开应取消一次：cancelled=%d", cancelled)
	}

	s, err = NewSelector(nil, func() { cancelled++ })
	if err != nil {
		t.Fatalf("%v", err)
	}
	if !s.win.OnKeyDown(win32.VK_ESCAPE) {
		t.Error("Esc 应被框选层处理")
	}
	if cancelled != 3 || s.dib != nil {
		t.Errorf("Esc 应取消：cancelled=%d", cancelled)
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func countAccent(img *image.RGBA, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if abs(int(c.R)-0x2F) < 14 && abs(int(c.G)-0x6F) < 14 && abs(int(c.B)-0xEB) < 14 {
				n++
			}
		}
	}
	return n
}

// diffPixels 两张同样大小的图有多少个像素不一样。只比 RGB（两边的 A 都是 255）。
func diffPixels(a, b *image.RGBA) int {
	n := 0
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		pa, pb := y*a.Stride, y*b.Stride
		for x := 0; x < r.Dx(); x++ {
			if a.Pix[pa] != b.Pix[pb] || a.Pix[pa+1] != b.Pix[pb+1] || a.Pix[pa+2] != b.Pix[pb+2] {
				n++
			}
			pa += 4
			pb += 4
		}
	}
	return n
}

// sub 取 src 上 (pos, pos+size) 那一块。
func sub(size image.Point, src *image.RGBA, pos image.Point) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, size.X, size.Y))
	draw.Draw(out, out.Bounds(), src, pos, draw.Src)
	return out
}

// savePreview 存一张缩小过的预览图（整屏太大，看不清）。
func savePreview(path string, img *image.RGBA) error {
	small := image.NewRGBA(image.Rect(0, 0, img.Bounds().Dx()/4, img.Bounds().Dy()/4))
	gift.New(gift.Resize(small.Bounds().Dx(), small.Bounds().Dy(), gift.LanczosResampling)).Draw(small, img)
	return SavePNG(path, small)
}
