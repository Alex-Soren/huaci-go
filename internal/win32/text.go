package win32

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 文字全部走 GDI（CreateFontW / GetTextExtentPoint32W / ExtTextOutW）：全是整数参数，
// 不需要 cgo，ClearType 质量也和原生程序一致。GDI+ 只用来画图形。
//
// 别用 GdipCreateFontFromLogfontW：那样建出来的字体绘制时走 GDI 互操作路径，结果不可靠；
// 而 GDI+ 原生的建字体函数要传浮点参数，syscall 在 x64 上传不了。
var (
	pCreateFontW    = gdi32.NewProc("CreateFontW")
	pGetTextExtent  = gdi32.NewProc("GetTextExtentPoint32W")
	pExtTextOut     = gdi32.NewProc("ExtTextOutW")
	pGetTextMetrics = gdi32.NewProc("GetTextMetricsW")
)

const (
	fontQualityClearType = 5 // CLEARTYPE_QUALITY：不透明背景上的界面文字
	fontQualityAA        = 4 // ANTIALIASED_QUALITY：灰度抗锯齿，用来生成 alpha 蒙版

	// QualityClearType 不透明背景上显示用的字体质量（ClearType）。
	QualityClearType     = fontQualityClearType
	fontWeightNormal     = 400
	fontWeightBold       = 700
	defaultCharset       = 1
	outDefaultPrecision  = 0
	clipDefaultPrecision = 0
	defaultPitch         = 0
	ETO_OPAQUE           = 0x0002
)

// Font 一个 GDI 逻辑字体。宽度测量带缓存。
type Font struct {
	handle HFONT
	// Family 字族名；Size 字符高度（像素）；Bold 是否加粗
	Family string
	Size   int
	Bold   bool

	metricsOnce sync.Once
	lineH       int
	ascent      int
	cache       sync.Map
}

var (
	fontMu       sync.Mutex
	fontCache    = map[string]*Font{}
	screenDC     HDC
	screenDCOnce sync.Once
	uiFamilyOnce sync.Once
	uiFamily     string
)

// screenDC 一个常驻的屏幕 DC，量字宽、取字体度量用。
func measureDC() HDC {
	screenDCOnce.Do(func() {
		r, _, _ := pGetDC.Call(0)
		screenDC = HDC(r)
	})
	return screenDC
}

// FamilyInstalled 系统里是否装了这个字族。GDI 对不认识的名字会静默替换，所以要用 GDI+ 来问。
func FamilyInstalled(name string) bool {
	n, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	var fam uintptr
	// 传的是字符串本身的指针。写成 &n（指针的指针）的话 GDI+ 读到的是地址值当成的乱码，
	// 哪个字族都找不到，界面会一路退到兜底字族。
	ret, _, _ := pCreateFamily.Call(uintptr(unsafe.Pointer(n)), 0, uintptr(unsafe.Pointer(&fam)))
	if ret != 0 || fam == 0 {
		return false
	}
	pDeleteFamily.Call(fam)
	return true
}

// logfontW LOGFONTW。
type logfontW struct {
	Height, Width, Escapement, Orientation, Weight int32
	Italic, Underline, StrikeOut, CharSet          byte
	OutPrecision, ClipPrecision, Quality, Pitch    byte
	FaceName                                       [32]uint16
}

// nonclientMetrics NONCLIENTMETRICSW。注意 iPaddedBorderWidth 排在最后（Vista 加的），不在前面那些整数里。
type nonclientMetrics struct {
	Size                                                          uint32
	BorderWidth, ScrollWidth, ScrollHeight, CaptionWidth          int32
	CaptionHeight, SmCaptionWidth, SmCaptionHeight, MenuWidth     int32
	MenuHeight                                                    int32
	CaptionFont, SmCaptionFont, MenuFont, StatusFont, MessageFont logfontW
	PaddedBorderWidth                                             int32
}

// messageFont 系统的消息字体：字族和字符高度（像素，负数表示"字符高度"这个含义）。
// 中文系统的字族是「Microsoft YaHei UI」，英文是「Segoe UI」，日文是「Yu Gothic UI」。读不到时返回空。
func messageFont() (name string, height int) {
	var m nonclientMetrics
	m.Size = uint32(unsafe.Sizeof(m))
	r, _, _ := pSystemParametersInfo.Call(spiGetNonclientMetrics, uintptr(m.Size), uintptr(unsafe.Pointer(&m)), 0)
	if r == 0 {
		return "", 0
	}
	name = windows.UTF16ToString(m.MessageFont.FaceName[:])
	if strings.HasPrefix(name, "@") { // "@Microsoft YaHei" 是竖排用的变体
		name = name[1:]
	}
	return name, int(m.MessageFont.Height)
}

// MessageFontFamily 系统界面用的字族。读不到时返回空串。
func MessageFontFamily() string {
	name, _ := messageFont()
	return name
}

// TextScale 系统「文本大小」（设置 → 辅助功能 → 文本大小）相对默认值的倍数。
// 默认的消息字体在 96 DPI 下字符高 12 像素；把它放大就是开了这个设置。
// 读不到、或者有人把字调得比默认还小，都当作 1（界面不跟着缩小）。最大按 1.6 算。
func TextScale() float64 {
	_, h := messageFont()
	if h >= 0 {
		return 1
	}
	s := float64(-h) / (12 * DPIScale())
	if s < 1 {
		return 1
	}
	if s > 1.6 {
		return 1.6
	}
	return s
}

const spiGetNonclientMetrics = 0x0029

var pSystemParametersInfo = user32.NewProc("SystemParametersInfoW")

// PickUIFamily 界面用的字族：系统的界面字族 → Microsoft YaHei UI → Microsoft YaHei → Segoe UI。
func PickUIFamily() string {
	uiFamilyOnce.Do(func() {
		uiFamily = "Segoe UI"
		for _, name := range []string{MessageFontFamily(), "Microsoft YaHei UI", "Microsoft YaHei"} {
			if name != "" && FamilyInstalled(name) {
				uiFamily = name
				return
			}
		}
	})
	return uiFamily
}

// MotionEnabled 系统「动画效果」开关（SPI_GETCLIENTAREAANIMATION）是否开着。
// 关着的话（有人在「辅助功能」里关了动画，或者远程桌面）就不要做出现/展开/滑块滑动这些动效。
func MotionEnabled() bool {
	var on int32
	r, _, _ := pSystemParametersInfo.Call(spiGetClientAreaAnimation, 0, uintptr(unsafe.Pointer(&on)), 0)
	return r == 0 || on != 0 // 读不到就当作开着
}

const spiGetClientAreaAnimation = 0x1042

// GetFont 取界面字体的一个字号（像素），不透明背景上显示用（ClearType）。
func GetFont(px int, bold bool) *Font {
	return GetFamilyFont(PickUIFamily(), px, bold, fontQualityClearType)
}

// GetMaskFont 取灰度抗锯齿的字体，用来生成 alpha 蒙版（气泡上的字形）。
func GetMaskFont(family string, px int, bold bool) *Font {
	return GetFamilyFont(family, px, bold, fontQualityAA)
}

// GetFamilyFont 建一个字体并缓存。字号是字符高度（像素），最小 1。
func GetFamilyFont(family string, px int, bold bool, quality uintptr) *Font {
	if px < 1 {
		px = 1
	}
	key := fmt.Sprintf("%s|%d|%v|%d", family, px, bold, quality)
	fontMu.Lock()
	defer fontMu.Unlock()
	if f := fontCache[key]; f != nil {
		return f
	}
	weight := fontWeightNormal
	if bold {
		weight = fontWeightBold
	}
	name, _ := windows.UTF16PtrFromString(family)
	h, _, _ := pCreateFontW.Call(uintptr(int32(-px)), 0, 0, 0, uintptr(weight), 0, 0, 0,
		defaultCharset, outDefaultPrecision, clipDefaultPrecision, quality, defaultPitch, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return nil
	}
	f := &Font{handle: HFONT(h), Family: family, Size: px, Bold: bold}
	f.metrics()
	fontCache[key] = f
	return f
}

// metrics 取一次字体度量（行高、上升部）。
func (f *Font) metrics() {
	f.metricsOnce.Do(func() {
		f.lineH, f.ascent = f.Size, f.Size
		dc := uintptr(measureDC())
		if dc == 0 {
			return
		}
		old, _, _ := pSelectObject.Call(dc, uintptr(f.handle))
		var tm [64]byte
		if r, _, _ := pGetTextMetrics.Call(dc, uintptr(unsafe.Pointer(&tm[0]))); r != 0 {
			// TEXTMETRIC：tmHeight、tmAscent 是开头两个 32 位整数
			f.lineH = int(int32(uint32(tm[0]) | uint32(tm[1])<<8 | uint32(tm[2])<<16 | uint32(tm[3])<<24))
			f.ascent = int(int32(uint32(tm[4]) | uint32(tm[5])<<8 | uint32(tm[6])<<16 | uint32(tm[7])<<24))
		}
		pSelectObject.Call(dc, old)
	})
}

// LineH 一行的高度（含行距），像素。
func (f *Font) LineH() int {
	if f == nil {
		return 16
	}
	return f.lineH
}

// Width 文本的像素宽度。带缓存。
func (f *Font) Width(s string) int {
	if f == nil || f.handle == 0 || s == "" {
		return 0
	}
	if v, ok := f.cache.Load(s); ok {
		return v.(int)
	}
	u := utf16(s)
	if len(u) < 2 { // 只剩结尾的 0：没有字可量
		return 0
	}
	dc := uintptr(measureDC())
	var sz struct{ CX, CY int32 }
	old, _, _ := pSelectObject.Call(dc, uintptr(f.handle))
	pGetTextExtent.Call(dc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	pSelectObject.Call(dc, old)
	if len(s) <= shortText {
		// 只缓存短的：折行时量过的每个子串都会当键，长的话会把整段译文一直留在内存里
		f.cache.Store(s, int(sz.CX))
	}
	return int(sz.CX)
}

// shortText 量宽结果可以进缓存的长度上限（字节）。
const shortText = 48

// extTextOut 在 dc 上画一行字，(x, y) 是行框左上角。返回画的像素宽度。
func extTextOut(dc HDC, s string, f *Font, color Color, x, y int, opaque bool, rect *RECT) {
	if s == "" || f == nil || f.handle == 0 {
		return
	}
	u := utf16(s)
	if len(u) < 2 {
		return
	}
	d := uintptr(dc)
	old, _, _ := pSelectObject.Call(d, uintptr(f.handle))
	pSetTextColor.Call(d, colorRef(color))
	flags := uintptr(0)
	if opaque {
		flags = ETO_OPAQUE
		pSetBkColor.Call(d, 0)
	} else {
		pSetBkMode.Call(d, TRANSPARENT)
	}
	var rp uintptr
	if rect != nil {
		rp = uintptr(unsafe.Pointer(rect))
	}
	pExtTextOut.Call(d, uintptr(int32(x)), uintptr(int32(y)), flags, rp,
		uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), 0)
	pSelectObject.Call(d, old)
}

// pSetBkColor 画不透明背景色时用（生成蒙版：黑底）。
var pSetBkColor = gdi32.NewProc("SetBkColor")

// TextMask 把一行字画成 alpha 蒙版：白字画在黑底上，取每个像素的亮度当透明度。
// 返回 w×h 的字节数组。(x, y) 是行框左上角。
func TextMask(s string, f *Font, w, h, x, y int) []uint8 {
	dc, bits, bmp := newBlackDIB(w, h)
	if dc == 0 {
		return nil
	}
	defer func() {
		pDeleteDC.Call(uintptr(dc))
		pDeleteObject.Call(uintptr(bmp)) // DeleteDC 不会删选在 DC 里的位图，要自己删，不然每调一次漏一个
	}()
	rect := RECT{0, 0, int32(w), int32(h)}
	extTextOut(dc, s, f, RGB(255, 255, 255), x, y, true, &rect)
	out := make([]uint8, w*h)
	row := unsafe.Slice((*byte)(toPointer(bits)), w*h*4)
	for i := range out {
		// 取三个通道里最大的那个当覆盖度：灰度抗锯齿时三个通道一样；有的字体（比如图标字体）
		// GDI 不理会"要灰度"的要求、照样按 ClearType 画，只看蓝通道的话字的边上会缺一圈
		out[i] = max(row[i*4], row[i*4+1], row[i*4+2]) // 内存里依次是 B、G、R、A
	}
	return out
}

// newBlackDIB 建一块填成纯黑的 32 位 DIB 和它的内存 DC。用完调用方选回旧对象、删除 DC。
func newBlackDIB(w, h int) (HDC, uintptr, HBITMAP) {
	screen, _, _ := pGetDC.Call(0)
	if screen == 0 {
		return 0, 0, 0
	}
	defer pReleaseDC.Call(0, screen)
	dc, _, _ := pCreateCompatibleDC.Call(screen)
	bi := BITMAPINFOHEADER{Size: uint32(unsafe.Sizeof(BITMAPINFOHEADER{})), Width: int32(w), Height: int32(-h),
		Planes: 1, BitCount: 32}
	var bits uintptr
	bmp, _, _ := pCreateDIBSection.Call(uintptr(dc), uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == 0 {
		pDeleteDC.Call(uintptr(dc))
		return 0, 0, 0
	}
	black := unsafe.Slice((*uint32)(toPointer(bits)), w*h)
	for i := range black {
		black[i] = 0
	}
	pSelectObject.Call(uintptr(dc), bmp)
	return HDC(dc), bits, HBITMAP(bmp)
}

// utf16 文本转 UTF-16（带结尾的 0）。夹着 NUL 时把它去掉：windows.UTF16FromString 遇到 NUL 会报错、
// 返回空切片，后面取第一个元素就崩了（接口返回带 NUL 的垃圾文本时，崩的还是窗口过程）。
func utf16(s string) []uint16 {
	if strings.ContainsRune(s, 0) {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	u, _ := windows.UTF16FromString(s)
	return u
}

// TextWidth 文字的像素宽度（同 Font.Width）。
func TextWidth(s string, f *Font) int { return f.Width(s) }

// TextOut 在 dc 上画一行字（透明背景）。(x, y) 是行框左上角。
func TextOut(dc HDC, s string, f *Font, color Color, x, y int) {
	extTextOut(dc, s, f, color, x, y, false, nil)
}
