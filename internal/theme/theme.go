// Package theme 设计 token：两套外观（浅色 / 深色）的语义配色、字阶、间距、圆角、投影和动效时长。
//
// 颜色一律按用途命名（正文、次要文字、卡片……）。默认用深色那一套；设置里可以改成浅色，
// 或者跟随系统的深浅色设置（config 的 appearance）。
// 要调色只改这里；每对"文字 + 底色"的对比度有测试盯着（theme_test.go），低于 4.5:1 会直接失败。
package theme

import (
	"math"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/windows/registry"

	"huaci/internal/win32"
)

// Appearance 外观。
type Appearance int

const (
	Light Appearance = iota
	Dark
)

// Palette 一套外观的全部颜色。带透明度的（Hairline、Stroke、Hover 这些）是叠在底色上的，由 GDI+ 混合。
type Palette struct {
	IsDark bool

	// 底色，由低到高：窗口 → 卡片 → 浮窗；Sunken 是凹下去的轨道，Field 是输入框
	Window, Card, Raised, Sunken, Field win32.Color

	// 文字
	Text         win32.Color // 正文
	Text2        win32.Color // 次要：原文、没选中的选项、开关的标签
	Text3        win32.Color // 三级：页脚、提示语、占位符
	TextDisabled win32.Color // 不可用
	OnAccent     win32.Color // 压在强调色填充上的文字

	// 强调色：只给"选中 / 正在读 / 主操作"这几件事用
	Accent      win32.Color // 填充：打开的开关、固定住的图标、译文左侧的竖线
	AccentHover win32.Color // 强调填充悬停时的颜色（浅色压暗，深色也压暗：这样上面的白字两种外观下都够亮）
	AccentInk   win32.Color // 当文字用的强调色（浅色底上要更深、深色底上要更浅才够对比）

	Danger  win32.Color // 出错、退出
	Success win32.Color // 复制成功

	// 悬停提示：一小块深色的墨底、浅色的字。两种外观下都是深色的底——浅色界面上它不用描边也分得开
	TipBg   win32.Color
	TipText win32.Color

	// 叠加色
	Hover     win32.Color // 悬停
	Pressed   win32.Color // 按下
	Selected  win32.Color // 选中 / 激活的底色（强调色的淡版）
	Hairline  win32.Color // 分隔线、卡片和浮窗的描边
	Stroke    win32.Color // 输入框的描边
	Inset     win32.Color // 凹进去的面：原文那一块、操作栏的底
	SelFill   win32.Color // 分段选择器里选中的那一格（比轨道高一层）
	ToggleOff win32.Color // 开关关着时的轨道
	Skeleton  win32.Color // 加载时的占位条
	Shimmer   win32.Color // 占位条上扫过的高光

	// 浮窗投影：黑色，最大不透明度。深色桌面上的深色面板要更重的投影才分得开
	ShadowAlpha int
}

var light = Palette{
	IsDark:       false,
	Window:       win32.MustHex("#F3F3F3"),
	Card:         win32.MustHex("#FFFFFF"),
	Raised:       win32.MustHex("#FBFBFB"),
	Sunken:       win32.MustHex("#ECECEC"),
	Field:        win32.MustHex("#FFFFFF"),
	Text:         win32.MustHex("#1A1A1A"),
	Text2:        win32.MustHex("#5A5A5A"),
	Text3:        win32.MustHex("#6E6E6E"),
	TextDisabled: win32.MustHex("#A0A0A0"),
	OnAccent:     win32.MustHex("#FFFFFF"),
	Accent:       win32.MustHex("#0F6CBD"),
	AccentHover:  win32.MustHex("#0D61AA"),
	AccentInk:    win32.MustHex("#0C63A8"),
	Danger:       win32.MustHex("#B32417"),
	Success:      win32.MustHex("#0F7B0F"),
	TipBg:        win32.MustHex("#2C2C2E"),
	TipText:      win32.MustHex("#F2F2F7"),
	Hover:        win32.RGBA(0, 0, 0, 14),
	Pressed:      win32.RGBA(0, 0, 0, 22),
	Selected:     win32.RGBA(15, 108, 189, 28),
	Hairline:     win32.RGBA(0, 0, 0, 24),
	Stroke:       win32.MustHex("#8A8A8A"),
	Inset:        win32.RGBA(0, 0, 0, 12),
	SelFill:      win32.MustHex("#FFFFFF"),
	ToggleOff:    win32.MustHex("#D4D4D4"),
	Skeleton:     win32.RGBA(0, 0, 0, 22),
	Shimmer:      win32.RGBA(255, 255, 255, 230),
	ShadowAlpha:  51, // 20%
}

var dark = Palette{
	IsDark:       true,
	Window:       win32.MustHex("#202020"),
	Card:         win32.MustHex("#2B2B2B"),
	Raised:       win32.MustHex("#2C2C2E"),
	Sunken:       win32.MustHex("#3A3A3C"),
	Field:        win32.MustHex("#1C1C1E"),
	Text:         win32.MustHex("#F2F2F7"),
	Text2:        win32.MustHex("#C8C8CC"),
	Text3:        win32.MustHex("#A6A6AC"),
	TextDisabled: win32.MustHex("#6C6C70"),
	OnAccent:     win32.MustHex("#FFFFFF"),
	Accent:       win32.MustHex("#1F78D1"),
	AccentHover:  win32.MustHex("#1B6FC2"),
	AccentInk:    win32.MustHex("#7CBDF8"),
	Danger:       win32.MustHex("#FF6B5E"),
	Success:      win32.MustHex("#6CCB5F"),
	TipBg:        win32.MustHex("#404044"),
	TipText:      win32.MustHex("#F2F2F7"),
	Hover:        win32.RGBA(255, 255, 255, 18),
	Pressed:      win32.RGBA(255, 255, 255, 28),
	Selected:     win32.RGBA(124, 189, 248, 46),
	Hairline:     win32.RGBA(255, 255, 255, 23),
	Stroke:       win32.MustHex("#7A7A7E"),
	Inset:        win32.RGBA(255, 255, 255, 15),
	SelFill:      win32.MustHex("#55555A"),
	ToggleOff:    win32.MustHex("#4A4A4E"),
	Skeleton:     win32.RGBA(255, 255, 255, 22),
	Shimmer:      win32.RGBA(255, 255, 255, 44),
	ShadowAlpha:  153, // 60%
}

// 字号（96 DPI 下的像素，运行时按缩放换算）。五个字号、两个字重（常规 + 粗），
// 层次靠字号和颜色分，粗体只给页面标题和主按钮：中文字体没有 Semibold，小字加粗会显得很重。
const (
	SizeTitle       = 20 // 设置页标题
	SizeTranslation = 17 // 译文
	SizeSection     = 15 // 卡片标题
	SizeBody        = 13 // 标签、控件、原文
	SizeMeta        = 12 // 语言对、页脚、提示
)

// 间距：4 的倍数。
const (
	PadXS  = 4
	PadS   = 8
	PadM   = 12
	PadL   = 16
	PadXL  = 20
	PadXXL = 24
)

// 圆角。
const (
	RadiusControl = 6  // 按钮、输入框、分段选择器
	RadiusCard    = 10 // 设置页的卡片
	RadiusPopover = 12 // 翻译面板
	RadiusToast   = 10 // 提示条
)

// 浮窗投影：向下偏移 OffsetY，模糊半径 Blur（约等于高斯的 σ），四周留出 Margin 给投影。
const (
	ShadowMargin  = 28
	ShadowBlur    = 8
	ShadowOffsetY = 6
)

// 动效时长。悬停、开关、滑块这些常做的动作用 Fast；出现、展开用 Normal。
// 系统"动画效果"关着的时候（win32.MotionEnabled 为 false）一律不做。
const (
	FastMS   = 120
	NormalMS = 200
	FrameMS  = 16 // 动效的帧间隔
)

var current atomic.Pointer[Palette]

func init() { current.Store(&light) }

// Current 当前外观的调色板。程序启动时调一次 Refresh，之后每次建窗口前再 Refresh 一下就能跟上系统的切换。
func Current() *Palette { return current.Load() }

// Set 直接指定外观（测试和导出预览用）。平时用 Configure / Refresh。
func Set(a Appearance) {
	if a == Dark {
		current.Store(&dark)
	} else {
		current.Store(&light)
	}
}

// System 读系统设置里的应用外观：注册表 Personalize\AppsUseLightTheme，1 是浅色。读不到当作浅色。
func System() Appearance {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return Light
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	if err != nil {
		return Light
	}
	if v == 0 {
		return Dark
	}
	return Light
}

// 外观偏好：system 跟随系统，light / dark 固定用哪一套。默认跟随系统。
var (
	modeMu sync.Mutex
	mode   = "dark" // 配置还没读进来之前先用默认值
)

// Configure 设定外观偏好（system / light / dark，别的一律当 system），并立刻按它选一套配色。
// 外观真的变了才返回 true。
func Configure(appearance string) bool {
	m := strings.ToLower(strings.TrimSpace(appearance))
	if m != "light" && m != "dark" && m != "system" {
		m = "dark" // 和配置的默认值一致
	}
	modeMu.Lock()
	mode = m
	modeMu.Unlock()
	return apply()
}

// Mode 当前的外观偏好：system / light / dark。
func Mode() string {
	modeMu.Lock()
	defer modeMu.Unlock()
	return mode
}

// Refresh 按偏好重新选一套配色：跟随系统时就是看一眼系统现在是什么（系统切了深浅色之后调它）。
// 外观真的变了才返回 true。
func Refresh() bool { return apply() }

func apply() bool {
	want := System()
	switch Mode() {
	case "light":
		want = Light
	case "dark":
		want = Dark
	}
	if (want == Dark) == Current().IsDark {
		return false
	}
	Set(want)
	return true
}

// ---------------------------------------------------------------- 对比度
// Luminance 相对亮度（WCAG）。
func Luminance(c win32.Color) float64 {
	lin := func(v uint32) float64 {
		s := float64(v&0xFF) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(uint32(c>>16)) + 0.7152*lin(uint32(c>>8)) + 0.0722*lin(uint32(c))
}

// Contrast 两种不透明颜色的对比度（WCAG）。
func Contrast(a, b win32.Color) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Blend 把带透明度的 over 叠到不透明的 base 上。
func Blend(base, over win32.Color) win32.Color {
	a := int(over >> 24)
	if a == 255 {
		return over | 0xFF000000
	}
	mix := func(shift uint) uint8 {
		v := (int(over>>shift&0xFF)*a + int(base>>shift&0xFF)*(255-a)) / 255
		return uint8(v)
	}
	return win32.RGB(mix(16), mix(8), mix(0))
}

// Mix 两种颜色按 t（0 取 a，1 取 b）混合。透明度一起混。
func Mix(a, b win32.Color, t float64) win32.Color {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	mix := func(shift uint) uint32 {
		x, y := uint32(a>>shift&0xFF), uint32(b>>shift&0xFF)
		return uint32(float64(x) + (float64(y)-float64(x))*t + 0.5)
	}
	return win32.Color(mix(24)<<24 | mix(16)<<16 | mix(8)<<8 | mix(0))
}
