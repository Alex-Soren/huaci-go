package win32

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GDI+ 的扁平 API，只用来画图形（圆角、渐变、贴图）。文字走 GDI，见 text.go。
// 注意：这里只调用参数全是整数的函数——syscall 在 x64 上传不了浮点参数（除非用 cgo）。
var (
	gp = windows.NewLazySystemDLL("gdiplus.dll")

	pStartup            = gp.NewProc("GdiplusStartup")
	pCreateFromHDC      = gp.NewProc("GdipCreateFromHDC")
	pDeleteGraphics     = gp.NewProc("GdipDeleteGraphics")
	pGraphicsClear      = gp.NewProc("GdipGraphicsClear")
	pSetSmoothing       = gp.NewProc("GdipSetSmoothingMode")
	pSetInterp          = gp.NewProc("GdipSetInterpolationMode")
	pSetPixelOffset     = gp.NewProc("GdipSetPixelOffsetMode")
	pCreateSolidFill    = gp.NewProc("GdipCreateSolidFill")
	pDeleteBrush        = gp.NewProc("GdipDeleteBrush")
	pCreateLineBrushI   = gp.NewProc("GdipCreateLineBrushI")
	pCreatePath         = gp.NewProc("GdipCreatePath")
	pDeletePath         = gp.NewProc("GdipDeletePath")
	pCreatePath2I       = gp.NewProc("GdipCreatePath2I")
	pCloseFigure        = gp.NewProc("GdipClosePathFigure")
	pFillPath           = gp.NewProc("GdipFillPath")
	pFillRectangleI     = gp.NewProc("GdipFillRectangleI")
	pCreateFamily       = gp.NewProc("GdipCreateFontFamilyFromName")
	pDeleteFamily       = gp.NewProc("GdipDeleteFontFamily")
	pCreateBitmapScan0  = gp.NewProc("GdipCreateBitmapFromScan0")
	pLockBits           = gp.NewProc("GdipBitmapLockBits")
	pUnlockBits         = gp.NewProc("GdipBitmapUnlockBits")
	pDisposeImage       = gp.NewProc("GdipDisposeImage")
	pDrawImageRectRectI = gp.NewProc("GdipDrawImageRectRectI")

	pGetDIBits = gdi32.NewProc("GetDIBits")
)

const (
	smoothAntiAlias   = 4 // SmoothingModeAntiAlias
	interpHighQuality = 2 // InterpolationModeHighQualityBicubic
	// PixelOffsetModeHalf：整数坐标对齐到像素的边。不加这个的话 GDI+ 把整数坐标当像素中心，
	// 画出来的矩形左、上两条边是半透明的，右、下两条边是实的，1 像素的细线会摊成 2 像素各一半——描边看着发虚、不对称。
	pixelOffsetHalf = 4          // PixelOffsetModeHalf
	formatPARGB     = 0x000E200B // PixelFormat32bppPARGB（预乘）
	fillModeWinding = 0
	unitPixel       = 2
	wrapTileFlipXY  = 3
)

// Color 32 位颜色：0xAARRGGBB。
type Color uint32

// RGB 不透明的 RGB 颜色。
func RGB(r, g, b uint8) Color { return Color(0xFF000000 | uint32(r)<<16 | uint32(g)<<8 | uint32(b)) }

// RGBA 带透明度的颜色。
func RGBA(r, g, b, a uint8) Color {
	return Color(uint32(a)<<24 | uint32(r)<<16 | uint32(g)<<8 | uint32(b))
}

// MustHex 解析 "#RRGGBB"；解析不了就是黑色。
func MustHex(s string) Color {
	var r, g, b uint8
	if len(s) == 7 && s[0] == '#' {
		fmt.Sscanf(s[1:], "%2x%2x%2x", &r, &g, &b)
	}
	return RGB(r, g, b)
}

// WithAlpha 换一个透明度（0-255），RGB 不变。
func (c Color) WithAlpha(a uint8) Color { return Color(uint32(a)<<24 | uint32(c)&0xFFFFFF) }

var (
	gdiplusOnce  sync.Once
	gdiplusErr   error
	gdiplusToken uintptr
)

// StartGDIPlus 初始化 GDI+，进程启动时调一次。
func StartGDIPlus() error {
	gdiplusOnce.Do(func() {
		// GdiplusStartupInput{GdiplusVersion=1, DebugEventCallback, SuppressBackgroundThread, SuppressExternalCodecs}
		input := struct {
			Version                  uint32
			_                        uint32
			DebugEventCallback       uintptr
			SuppressBackgroundThread int32
			SuppressExternalCodecs   int32
		}{Version: 1}
		var output [32]byte // GdiplusStartupOutput，用不上
		r, _, _ := pStartup.Call(uintptr(unsafe.Pointer(&gdiplusToken)), uintptr(unsafe.Pointer(&input)), uintptr(unsafe.Pointer(&output)))
		if r != 0 {
			gdiplusErr = fmt.Errorf("GdiplusStartup 失败：%d", int32(uint32(r)))
			return
		}
		// 用到的扁平函数逐个确认存在：LazyProc 只在真正调用时才报错，那样太晚了
		var missing []string
		for _, proc := range []*windows.LazyProc{pCreateFromHDC, pDeleteGraphics, pGraphicsClear, pSetSmoothing,
			pSetInterp, pSetPixelOffset, pCreateSolidFill, pDeleteBrush, pCreateLineBrushI,
			pCreatePath, pCreatePath2I, pDeletePath, pCloseFigure, pFillPath, pFillRectangleI,
			pCreateFamily, pDeleteFamily, pCreateBitmapScan0, pLockBits, pUnlockBits, pDisposeImage, pDrawImageRectRectI} {
			if err := proc.Find(); err != nil {
				missing = append(missing, proc.Name)
			}
		}
		if len(missing) > 0 {
			gdiplusErr = fmt.Errorf("gdiplus.dll 里找不到：%v", missing)
		}
	})
	return gdiplusErr
}

// ---------------------------------------------------------------- 位图
// Bitmap 一张预乘 ARGB 的 GDI+ 位图。内存由 GDI+ 持有，像素进出都通过 LockBits。
//
// 别用"外部缓冲区 + GetImageGraphicsContext"的写法：那样 GDI+ 画到的是它自己的内部表面，
// 我们给的缓冲区不会同步更新。
type Bitmap struct {
	handle uintptr
	pixels []uint32 // 本地副本：uint32 = A<<24 | R<<16 | G<<8 | B，预乘
	W, H   int
}

// bitmapData Gdiplus::BitmapData。
type bitmapData struct {
	Width, Height, Stride int32
	PixelFormat           uint32
	Scan0                 uintptr
	Reserved              uintptr
}

const (
	lockModeRead  = 1
	lockModeWrite = 2
)

// NewBitmapFromPixels 用预乘像素建位图。
func NewBitmapFromPixels(pixels []uint32, w, h int) *Bitmap {
	if len(pixels) != w*h || w <= 0 || h <= 0 {
		return nil
	}
	var hp uintptr
	if r, _, _ := pCreateBitmapScan0.Call(uintptr(w), uintptr(h), 0, formatPARGB, 0, uintptr(unsafe.Pointer(&hp))); r != 0 || hp == 0 {
		return nil
	}
	bm := &Bitmap{handle: hp, pixels: pixels, W: w, H: h}
	if !bm.transfer(lockModeWrite) {
		pDisposeImage.Call(hp)
		return nil
	}
	return bm
}

// NewBitmapFromImage 从通用图像建位图。image.Image 的 RGBA() 本来就是预乘值，直接降精度即可。
func NewBitmapFromImage(img image.Image) *Bitmap {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	pixels := make([]uint32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			pixels[y*w+x] = uint32(a>>8)<<24 | uint32(r>>8)<<16 | uint32(g>>8)<<8 | uint32(b>>8)
		}
	}
	return NewBitmapFromPixels(pixels, w, h)
}

// transfer 在本地副本和位图之间按方向拷贝像素。mode 为 lockModeWrite 是本地 → 位图。
func (bm *Bitmap) transfer(mode uint32) bool {
	rect := struct{ X, Y, W, H int32 }{0, 0, int32(bm.W), int32(bm.H)}
	var d bitmapData
	r, _, _ := pLockBits.Call(bm.handle, uintptr(unsafe.Pointer(&rect)), uintptr(mode), formatPARGB, uintptr(unsafe.Pointer(&d)))
	if r != 0 || d.Scan0 == 0 {
		return false
	}
	defer pUnlockBits.Call(bm.handle, uintptr(unsafe.Pointer(&d)))
	stride := int(d.Stride)
	rows := unsafe.Slice((*byte)(toPointer(d.Scan0)), stride*bm.H)
	for y := 0; y < bm.H; y++ {
		line := rows[y*stride : y*stride+bm.W*4]
		if mode == lockModeWrite {
			for x := 0; x < bm.W; x++ {
				v := bm.pixels[y*bm.W+x]
				line[x*4], line[x*4+1], line[x*4+2], line[x*4+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
			}
		} else {
			for x := 0; x < bm.W; x++ {
				bm.pixels[y*bm.W+x] = uint32(line[x*4]) | uint32(line[x*4+1])<<8 | uint32(line[x*4+2])<<16 | uint32(line[x*4+3])<<24
			}
		}
	}
	runtime.KeepAlive(bm)
	return true
}

// Pixels 底层的预乘像素副本。
func (bm *Bitmap) Pixels() []uint32 { return bm.pixels }

// Dispose 释放位图。
func (bm *Bitmap) Dispose() {
	if bm != nil && bm.handle != 0 {
		pDisposeImage.Call(bm.handle)
		bm.handle = 0
	}
	runtime.KeepAlive(bm)
}

// ToImage 把位图导出成非预乘的通用图像（存 PNG、做预览用）。
func (bm *Bitmap) ToImage() *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, bm.W, bm.H))
	for i, p := range bm.pixels {
		a := uint8(p >> 24)
		out.Pix[i*4+3] = a
		if a == 0 {
			continue
		}
		un := func(c uint32) uint8 {
			v := c * 255 / uint32(a)
			if v > 255 {
				v = 255
			}
			return uint8(v)
		}
		// uint32 = A<<24 | R<<16 | G<<8 | B
		out.Pix[i*4+0] = un(p >> 16 & 0xFF)
		out.Pix[i*4+1] = un(p >> 8 & 0xFF)
		out.Pix[i*4+2] = un(p & 0xFF)
	}
	return out
}

// ---------------------------------------------------------------- 画布
// Canvas 一块离屏的 32 位画布（DIB），上面盖着一个 GDI+ Graphics。自绘窗口用它做双缓冲。
type Canvas struct {
	memDC  HDC
	bmp    HBITMAP
	oldObj uintptr
	g      uintptr
	w, h   int
}

// BITMAPINFOHEADER DIB 头。
type BITMAPINFOHEADER struct {
	Size          uint32
	Width, Height int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// NewCanvas 建一块 w×h 的画布，初始为纯黑不透明。
func NewCanvas(w, h int) *Canvas {
	if w <= 0 || h <= 0 {
		return nil
	}
	c := &Canvas{w: w, h: h}
	screen, _, _ := pGetDC.Call(0)
	if screen == 0 {
		return nil
	}
	defer pReleaseDC.Call(0, uintptr(screen))
	r, _, _ := pCreateCompatibleDC.Call(screen)
	c.memDC = HDC(r)
	bi := BITMAPINFOHEADER{Size: uint32(unsafe.Sizeof(BITMAPINFOHEADER{})), Width: int32(w), Height: int32(-h),
		Planes: 1, BitCount: 32}
	var bits uintptr
	r, _, _ = pCreateDIBSection.Call(uintptr(c.memDC), uintptr(unsafe.Pointer(&bi)), 0,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	c.bmp = HBITMAP(r)
	if c.bmp == 0 || bits == 0 {
		c.Free()
		return nil
	}
	c.oldObj, _, _ = pSelectObject.Call(uintptr(c.memDC), uintptr(c.bmp))
	if r, _, _ := pCreateFromHDC.Call(uintptr(c.memDC), uintptr(unsafe.Pointer(&c.g))); r != 0 || c.g == 0 {
		c.Free()
		return nil
	}
	pSetSmoothing.Call(c.g, smoothAntiAlias)
	pSetPixelOffset.Call(c.g, pixelOffsetHalf)
	pSetInterp.Call(c.g, interpHighQuality)
	c.Clear(RGB(0, 0, 0))
	return c
}

// Free 释放画布资源。
func (c *Canvas) Free() {
	if c == nil {
		return
	}
	if c.g != 0 {
		pDeleteGraphics.Call(c.g)
		c.g = 0
	}
	if c.oldObj != 0 {
		pSelectObject.Call(uintptr(c.memDC), c.oldObj)
		c.oldObj = 0
	}
	if c.bmp != 0 {
		pDeleteObject.Call(uintptr(c.bmp))
		c.bmp = 0
	}
	if c.memDC != 0 {
		pDeleteDC.Call(uintptr(c.memDC))
		c.memDC = 0
	}
}

// DC 画布对应的内存 DC（BitBlt、GDI 文字输出用）。
func (c *Canvas) DC() HDC { return c.memDC }

// Size 画布尺寸。
func (c *Canvas) Size() (width, height int) { return c.w, c.h }

// Clear 整块清成一种颜色。
func (c *Canvas) Clear(color Color) { pGraphicsClear.Call(c.g, uintptr(color)) }

// Pixels 把画布内容读出来：预乘 BGRA（内存里依次是 B、G、R、A，这里不透明所以就是 BGRA），自上而下。
func (c *Canvas) Pixels() []uint32 {
	bi := BITMAPINFOHEADER{Size: uint32(unsafe.Sizeof(BITMAPINFOHEADER{})), Width: int32(c.w), Height: int32(-c.h),
		Planes: 1, BitCount: 32}
	out := make([]uint32, c.w*c.h)
	_, _, _ = pGetDIBits.Call(uintptr(c.memDC), uintptr(c.bmp), 0, uintptr(c.h), uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&bi)), 0)
	return out
}

var (
	brushMu    sync.Mutex
	brushCache = map[Color]uintptr{}
)

func brush(color Color) uintptr {
	brushMu.Lock()
	defer brushMu.Unlock()
	if b := brushCache[color]; b != 0 {
		return b
	}
	// 注意 ARGB 是按值传的，不是指针
	var b uintptr
	pCreateSolidFill.Call(uintptr(color), uintptr(unsafe.Pointer(&b)))
	brushCache[color] = b
	return b
}

// FillRect 填充矩形。
func (c *Canvas) FillRect(x, y, w, h int, color Color) {
	if w <= 0 || h <= 0 {
		return
	}
	pFillRectangleI.Call(c.g, brush(color), uintptr(int32(x)), uintptr(int32(y)), uintptr(int32(w)), uintptr(int32(h)))
}

// StrokeRect 画 1 像素的矩形边框（x, y, w, h 为外框）。
func (c *Canvas) StrokeRect(x, y, w, h int, color Color) {
	if w <= 1 || h <= 1 {
		c.FillRect(x, y, w, h, color)
		return
	}
	c.FillRect(x, y, w, 1, color)
	c.FillRect(x, y+h-1, w, 1, color)
	c.FillRect(x, y, 1, h, color)
	c.FillRect(x+w-1, y, 1, h, color)
}

var pAddPathArcI = gp.NewProc("GdipAddPathArcI")

// roundPath 圆角矩形路径：四个角是真正的圆弧（GdipAddPathArcI），GDI+ 会自己细分并抗锯齿。
//
// 别用"矩形 + 角上的椭圆"拼：多个子路径重叠的地方环绕数会相互抵消，填出来角上是镂空的。
// 也别用折线逼近：折线的顶点是整数坐标，圆角大的地方（卡片、胶囊、提示条）一眼能看出棱角，
// 细描边尤其明显。
//
// GdipAddPathArcI 的两个浮点参数（起止角）排在第 6、7 位，按 x64 调用约定是从栈上传的：
// 把 float32 的位模式当整数放进栈槽就行。Go 的 syscall 传不了寄存器里的浮点，栈上的没这个问题。
func roundPath(x, y, w, h, r int) uintptr {
	if r < 0 {
		r = 0
	}
	if r*2 > w {
		r = w / 2
	}
	if r*2 > h {
		r = h / 2
	}
	if r == 0 { // 直角矩形
		type point struct{ X, Y int32 }
		pts := []point{{int32(x), int32(y)}, {int32(x + w), int32(y)}, {int32(x + w), int32(y + h)}, {int32(x), int32(y + h)}}
		types := []byte{pathPointStart, pathPointLine, pathPointLine, pathPointLine}
		var path uintptr
		if ret, _, _ := pCreatePath2I.Call(uintptr(unsafe.Pointer(&pts[0])), uintptr(unsafe.Pointer(&types[0])),
			4, fillModeWinding, uintptr(unsafe.Pointer(&path))); ret != 0 || path == 0 {
			return 0
		}
		pCloseFigure.Call(path)
		return path
	}
	var path uintptr
	if ret, _, _ := pCreatePath.Call(fillModeWinding, uintptr(unsafe.Pointer(&path))); ret != 0 || path == 0 {
		return 0
	}
	// 从右上角起，顺时针：右上 → 右下 → 左下 → 左上。AddArc 会自动在前一段的终点和这一段的起点之间连直线。
	d := 2 * r
	arc := func(ax, ay int, start, sweep float32) bool {
		ret, _, _ := pAddPathArcI.Call(path, uintptr(int32(ax)), uintptr(int32(ay)), uintptr(d), uintptr(d),
			uintptr(math.Float32bits(start)), uintptr(math.Float32bits(sweep)))
		return ret == 0
	}
	if !(arc(x+w-d, y, 270, 90) && arc(x+w-d, y+h-d, 0, 90) && arc(x, y+h-d, 90, 90) && arc(x, y, 180, 90)) {
		pDeletePath.Call(path)
		return 0
	}
	pCloseFigure.Call(path)
	return path
}

const (
	pathPointStart = 0 // PathPointTypeStart
	pathPointLine  = 1 // PathPointTypeLine
)

// FillRoundRect 填充圆角矩形。
func (c *Canvas) FillRoundRect(x, y, w, h, r int, color Color) {
	path := roundPath(x, y, w, h, r)
	if path == 0 {
		return
	}
	defer pDeletePath.Call(path)
	pFillPath.Call(c.g, brush(color), path)
}

// RoundRect 画带边框的圆角矩形：先填外层（边框色），再填内层。
func (c *Canvas) RoundRect(x, y, w, h, r, border int, borderColor, fillColor Color) {
	c.FillRoundRect(x, y, w, h, r, borderColor)
	if w > 2*border && h > 2*border {
		c.FillRoundRect(x+border, y+border, w-2*border, h-2*border, r-border, fillColor)
	}
}

// GradientRoundRect 竖向渐变填充圆角矩形。
func (c *Canvas) GradientRoundRect(x, y, w, h, r int, top, bottom Color) {
	path := roundPath(x, y, w, h, r)
	if path == 0 {
		return
	}
	defer pDeletePath.Call(path)
	type point struct{ X, Y int32 }
	p1, p2 := point{0, int32(y)}, point{0, int32(y + h)}
	var br uintptr
	// ARGB 按值传（两个颜色都是）
	if ret, _, _ := pCreateLineBrushI.Call(uintptr(unsafe.Pointer(&p1)), uintptr(unsafe.Pointer(&p2)),
		uintptr(top), uintptr(bottom), wrapTileFlipXY, uintptr(unsafe.Pointer(&br))); ret != 0 || br == 0 {
		pFillPath.Call(c.g, brush(top), path)
		return
	}
	defer pDeleteBrush.Call(br)
	pFillPath.Call(c.g, br, path)
}

// Text 在 (x, y) 画一行字，左上角对齐（GDI，ClearType）。返回文字宽度。
func (c *Canvas) Text(s string, f *Font, color Color, x, y int) int {
	extTextOut(c.memDC, s, f, color, x, y, false, nil)
	return f.Width(s)
}

// TextCenter 在矩形里水平垂直居中画一行字。
func (c *Canvas) TextCenter(s string, f *Font, color Color, x, y, w, h int) {
	if s == "" || f == nil {
		return
	}
	c.Text(s, f, color, x+(w-f.Width(s))/2, y+(h-f.LineH())/2)
}

// TextRight 在矩形里靠右、垂直居中。
func (c *Canvas) TextRight(s string, f *Font, color Color, x, y, w, h int) {
	if s == "" || f == nil {
		return
	}
	c.Text(s, f, color, x+w-f.Width(s), y+(h-f.LineH())/2)
}

// BlitTo 把整块画布原样贴到目标 DC 的 (x, y)（不透明，SRCCOPY）。
func (c *Canvas) BlitTo(dst HDC, x, y int) {
	_, _, _ = pBitBlt.Call(uintptr(dst), uintptr(int32(x)), uintptr(int32(y)), uintptr(c.w), uintptr(c.h),
		uintptr(c.memDC), 0, 0, SRCCOPY)
	runtime.KeepAlive(c)
}

// DrawBitmap 把位图 1:1 贴到画布上（带 alpha 混合）。
func (c *Canvas) DrawBitmap(bm *Bitmap, x, y int) {
	if bm == nil || bm.handle == 0 {
		return
	}
	pDrawImageRectRectI.Call(c.g, bm.handle, uintptr(int32(x)), uintptr(int32(y)), uintptr(bm.W), uintptr(bm.H),
		0, 0, uintptr(bm.W), uintptr(bm.H), unitPixel, 0, 0, 0)
	runtime.KeepAlive(bm)
}

// DrawBitmapScaled 把位图缩放到 w×h 后贴到画布上。
func (c *Canvas) DrawBitmapScaled(bm *Bitmap, x, y, w, h int) {
	if bm == nil || bm.handle == 0 || w <= 0 || h <= 0 {
		return
	}
	pDrawImageRectRectI.Call(c.g, bm.handle, uintptr(int32(x)), uintptr(int32(y)), uintptr(w), uintptr(h),
		0, 0, uintptr(bm.W), uintptr(bm.H), unitPixel, 0, 0, 0)
	runtime.KeepAlive(bm)
}
