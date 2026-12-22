package win32

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// 圆角要真的圆，边要实：
//   - 描出来的边界离圆心的距离处处等于半径（不是折线逼近出来的棱角）；
//   - 角上有抗锯齿的过渡；
//   - 左右对称，直边的像素是实的（不是左上半透明、右下实的那种半个像素的错位）。
//
// 设置 HUACI_DUMP_DIR 会把左上角放大 8 倍存成图，给人看。
func TestRoundRectSmooth(t *testing.T) {
	StartGDIPlus()
	const w, h, r = 160, 80, 28
	const W, H = w + 2, h + 2
	c := NewCanvas(W, H)
	if c == nil {
		t.Fatal("建不了画布")
	}
	defer c.Free()
	c.Clear(RGB(255, 255, 255))
	c.FillRoundRect(1, 1, w, h, r, RGB(0, 0, 0))
	px := c.Pixels()

	if dir := os.Getenv("HUACI_DUMP_DIR"); dir != "" {
		const zoom, size = 8, 36
		img := image.NewNRGBA(image.Rect(0, 0, size*zoom, size*zoom))
		for y := 0; y < size*zoom; y++ {
			for x := 0; x < size*zoom; x++ {
				v := uint8(px[(y/zoom)*W+x/zoom] >> 16)
				img.SetNRGBA(x, y, color.NRGBA{v, v, v, 255})
			}
		}
		f, _ := os.Create(filepath.Join(dir, "roundrect_corner_zoom.png"))
		png.Encode(f, img)
		f.Close()
	}

	covOf := func(i, j int) float64 { // 像素 (i, j) 的覆盖度：0 白底，1 黑形状
		if i < 0 || j < 0 || i >= W || j >= H {
			return 0
		}
		return 1 - float64(uint8(px[j*W+i]>>16))/255
	}

	// 直边是实的：左、上、右、下四条边上紧挨着里面的那一圈像素全覆盖，紧挨着外面的那一圈全不盖
	edges := []struct {
		name  string
		inOut [][2]int
	}{
		{"左", [][2]int{{1, h / 2}, {0, h / 2}}},
		{"右", [][2]int{{w, h / 2}, {w + 1, h / 2}}},
		{"上", [][2]int{{w / 2, 1}, {w / 2, 0}}},
		{"下", [][2]int{{w / 2, h}, {w / 2, h + 1}}},
	}
	for _, e := range edges {
		if in, out := covOf(e.inOut[0][0], e.inOut[0][1]), covOf(e.inOut[1][0], e.inOut[1][1]); in < 0.97 || out > 0.03 {
			t.Errorf("%s边：里圈覆盖 %.2f、外圈覆盖 %.2f，应当是 1 和 0（整数的坐标没有对齐到像素边上）", e.name, in, out)
		}
	}
	corners := [][2]float64{
		{1 + r, 1 + r}, {1 + w - r, 1 + r}, {1 + w - r, 1 + h - r}, {1 + r, 1 + h - r},
	}
	worst, worstAt := 0.0, ""
	for ci, ctr := range corners {
		base := 180.0 + 90*float64(ci) // 这个角覆盖的角度范围
		for a := 0.0; a <= 90; a += 3 {
			th := (base + a) * math.Pi / 180
			// 沿这条射线把经过的像素按"像素中心离圆心的距离"排起来，找覆盖度过半的那一点（线性插值）
			type sample struct{ d, cv float64 }
			var samples []sample
			seen := map[[2]int]bool{}
			for d := float64(r) - 4; d <= float64(r)+4; d += 0.02 {
				x, y := ctr[0]+d*math.Cos(th), ctr[1]+d*math.Sin(th)
				i, j := int(math.Floor(x)), int(math.Floor(y))
				if seen[[2]int{i, j}] {
					continue
				}
				seen[[2]int{i, j}] = true
				samples = append(samples, sample{math.Hypot(float64(i)+0.5-ctr[0], float64(j)+0.5-ctr[1]), covOf(i, j)})
			}
			cross := -1.0
			for k := 1; k < len(samples); k++ {
				p, q := samples[k-1], samples[k]
				if (p.cv >= 0.5) != (q.cv >= 0.5) {
					cross = p.d + (q.d-p.d)*(0.5-p.cv)/(q.cv-p.cv)
					break
				}
			}
			if cross < 0 {
				t.Fatalf("角 %d 的 %.0f° 方向上找不到边界", ci, a)
			}
			if dev := math.Abs(cross - float64(r)); dev > worst {
				worst, worstAt = dev, fmt.Sprintf("角 %d 的 %.0f° 方向", ci, a)
			}
		}
	}
	if worst > 0.5 {
		t.Errorf("圆角边界离半径最远偏了 %.2f 像素（%s）：像是用折线逼近的", worst, worstAt)
	}
	t.Logf("圆角边界与半径的最大偏差 %.3f 像素（%s）", worst, worstAt)

	// 角上要有过渡
	mid := 0
	for j := 0; j < r; j++ {
		for i := 0; i < r; i++ {
			if v := covOf(i, j); v > 0.15 && v < 0.85 {
				mid++
			}
		}
	}
	if mid < 20 {
		t.Errorf("左上角只有 %d 个抗锯齿的过渡像素，边缘是硬的", mid)
	}

	// 对称：左上角和右上角镜像位置应当一样。GDI+ 把圆弧细分之后左右不会像素级完全一致，
	// 所以看平均差（整体错位会让平均差变大），单个像素允许差得多一点。
	var sum, worstMirror float64
	n := 0
	for j := 0; j < r; j++ {
		for i := 0; i < r; i++ {
			a, b := covOf(i, j), covOf(W-1-i, j)
			d := math.Abs(a - b)
			sum, n, worstMirror = sum+d, n+1, math.Max(worstMirror, d)
		}
	}
	if mean := sum / float64(n); mean > 0.02 {
		t.Errorf("左上角和右上角的镜像像素平均差 %.3f 的覆盖度：整体错位了", mean)
	}
	t.Logf("圆角左右镜像：平均差 %.4f，单个像素最大差 %.2f", sum/float64(n), worstMirror)
}

// 1 像素的细线（分隔线、描边）只占一行 / 一列，而且是实的，不摊成两行各一半。
func TestHairlineIsCrisp(t *testing.T) {
	StartGDIPlus()
	c := NewCanvas(40, 40)
	if c == nil {
		t.Fatal("建不了画布")
	}
	defer c.Free()
	c.Clear(RGB(255, 255, 255))
	c.FillRect(10, 20, 20, 1, RGB(0, 0, 0)) // 横线
	c.FillRect(20, 2, 1, 8, RGB(0, 0, 0))   // 竖线
	px := c.Pixels()
	covOf := func(i, j int) float64 { return 1 - float64(uint8(px[j*40+i]>>16))/255 }
	for _, j := range []int{19, 20, 21} {
		if v := covOf(25, j); (j == 20 && v < 0.97) || (j != 20 && v > 0.03) {
			t.Errorf("横线：第 %d 行的覆盖度是 %.2f", j, v)
		}
	}
	for _, i := range []int{19, 20, 21} {
		if v := covOf(i, 5); (i == 20 && v < 0.97) || (i != 20 && v > 0.03) {
			t.Errorf("竖线：第 %d 列的覆盖度是 %.2f", i, v)
		}
	}
}
