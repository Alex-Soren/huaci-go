package ui

import (
	"image"
	"image/png"
	"math"
	"os"
	"strings"
	"time"

	"huaci/assets"
	"huaci/internal/config"
	"huaci/internal/theme"
	"huaci/internal/win32"
)

// Settings 设置窗口：正常窗口，可获取焦点、能输入 Key。
//
// 布局：按功能分的圆角卡片（翻译 / 划词与截屏 / 朗读 / 三个接口 / 网络 / 快捷键），
// 三张接口卡片并排，一屏基本放得下。屏幕不够高时内容区可以滚动，底部的按钮栏固定不动。
//
// 全部能用键盘操作：Tab 在分段选择器、开关、输入框和底部按钮之间走，方向键在分段里挪，
// 空格拨开关、按按钮，回车保存，Esc 关闭。有焦点的控件外面画一圈强调色的环。
type Settings struct {
	sc   Scale
	get  func() config.Config // 当前配置
	save func(config.Config)  // 点了保存
	quit func()               // 点了退出程序

	win     *win32.Window
	edits   map[string]win32.HWND // 输入框（随窗口创建和销毁）
	texts   map[string]string     // 打开时读进来的输入框文字
	brush   win32.HBRUSH          // 输入框背景
	icons   win32.WindowIcons     // 窗口的图标
	items   []item                // 滚动区里的全部元素（内容坐标）
	buttons []button              // 底部按钮栏（客户区坐标）
	stops   []stop                // Tab 的顺序

	hintRect                          [4]int // 底部那行"回车保存 · Esc 关闭"的位置
	focusStop                         int    // 有焦点的停靠点；-1 没有
	focusEdit                         win32.HWND
	kbFocus                           bool // 焦点是键盘走出来的（才画焦点环）
	scroll                            int
	wheelAcc                          int // 滚轮增量的零头
	maxScroll, viewH, footY, contentH int
	visible                           bool
	width                             int // 客户区宽度

	// 编辑中的状态
	// OnAppearance 用户在设置里点了外观（还没保存）：别的窗口跟着换。由主程序赋值。
	OnAppearance func()

	provider, target, ocrMode, ttsProvider, appearance string
	bubble, autoSwap, autoPlay, tray, slow             bool

	// 动效
	motion   bool
	animOn   bool
	lastTick time.Time
	passive  bool // 只显示、不抢前台（测试用）
	hover    int  // 悬停的元素；-1 没有
	hoverC   int  // 分段选择器里悬停的那一格
	hoverB   int  // 悬停的按钮；-1 没有
	pressed  int  // 按着没松的按钮；-1 没有
}

// 元素类型
const (
	itCard   = iota // 卡片背景 + 标题
	itText          // 输入框上面的标签
	itSeg           // 分段选择器
	itToggle        // 开关
	itEdit          // 输入框
	itKeys          // 一条快捷键：几个键帽 + 说明
)

// 底部按钮
const (
	btnQuit = iota
	btnCancel
	btnSave
)

// 尺寸（96 DPI 下的像素）
const (
	settingsWidth = 720
	// 间距取得比"好看优先"时紧一点：1080p、100% 缩放的屏幕工作区只有 1030 像素高，
	// 整页（含底部的按钮栏）要一屏放得下、不用滚动。
	pagePad     = 16  // 页边距
	cardGap     = 8   // 卡片之间
	cardPad     = 14  // 卡片内边距
	rowH        = 28  // 一行分段选择器 / 开关
	rowGap      = 8   // 行与行
	fieldH      = 32  // 输入框
	fieldGap    = 6   // 输入框与标签、下一个标签之间
	footH       = 52  // 底部按钮栏
	labelColGap = 12  // 分段选择器的标签列和控制之间
	keyColW     = 150 // 快捷键卡片里键帽那一列的宽度（说明文字左对齐用）
)

// stop 一个可以停焦点的位置：item >= 0 指向 items 里的分段选择器 / 开关 / 输入框，否则 btn 指向底部按钮。
type stop struct{ item, btn int }

func (st stop) isButton() bool { return st.item < 0 }

type item struct {
	kind  int
	rect  [4]int // 内容坐标（物理像素）；卡片：整个卡片
	text  string // 卡片标题 / 标签 / 开关的标签 / 分段选择器左边的标签 / 快捷键的说明
	hint  string // 卡片标题后面的说明；输入框：空着时的提示
	note  string // 标题行右边的状态（接口卡片：已填 / 未填）
	ok    bool   // 状态是好的（用成功色画）
	group string // 分段选择器的组名；开关和输入框：配置键
	mask  bool   // 密码框
	cells []segCell
	keys  []string // 键帽上的字

	hintBelow bool // 卡片的说明另起一行（标题旁边放不下）

	// 动效的当前值
	glow       float32 // 悬停（开关这一行）
	knob       float32 // 开关的钮：0 关，1 开
	selX, selW float32 // 分段选择器里选中的那一格：左边和宽度（会在格子之间滑过去）
}

// segCell 分段选择器里的一格。top 是它所在那一行的顶边（放不下会换行），tx0 是这一行轨道的左边。
type segCell struct {
	name, text string
	x0, x1     int
	top, tx0   int
	glow       float32
}

// button 底部按钮栏里的一个按钮。
type button struct {
	style      int
	rect       [4]int
	text       string
	glow, down float32 // 悬停、按下
}

func (s *Settings) add(it item) int {
	s.items = append(s.items, it)
	return len(s.items) - 1
}

// card 一张排到一半的卡片：记着背景那一项的下标和当前的游标 y。
type card struct {
	idx               int
	x0, x1, y         int
	labelW            int // 分段选择器的标签列有多宽（这一张卡片里的各行对齐用）
	keysY, keysN      int // 快捷键从哪一行开始排、排了几条
	hasSeg, hasToggle bool
}

// openCard 开一张卡片，之后的控件排在它里面，直到 closeCard。
// openCard 开一张卡片。标题行的排法：标题在左，状态（note，比如"已填"）靠右；说明（hint）
// 夹在标题和状态之间放得下就同一行，放不下（三栏的窄卡片）就另起一行。
// 任何一段放不下都截掉加省略号，绝不许冲出卡片。
func (s *Settings) openCard(x0, x1, y int, title, hint, note string, ok bool) *card {
	c := &card{x0: x0, x1: x1, y: y}
	ft, fh := s.sc.Font(theme.SizeSection, false), s.sc.Font(theme.SizeMeta, false)
	inner := x1 - x0 - 2*s.sc.Px(cardPad)
	gap := s.sc.Px(theme.PadS)
	if note != "" {
		note = fitText(fh, note, inner/3)
	}
	free := inner - ft.Width(title) - gap // 标题右边还剩多少
	if note != "" {
		free -= fh.Width(note) + gap
	}
	below := hint != "" && fh.Width(hint) > free
	if below {
		hint = fitText(fh, hint, inner)
	} else {
		hint = fitText(fh, hint, max(0, free))
	}
	c.idx = s.add(item{kind: itCard, rect: [4]int{x0, y, x1, y}, text: fitText(ft, title, inner), hint: hint, note: note,
		ok: ok, hintBelow: below})
	c.y = y + s.sc.Px(cardPad) + ft.LineH() + s.sc.Px(8)
	if below {
		c.y += fh.LineH() + s.sc.Px(4)
	}
	return c
}

// fitText 文字比 maxW 宽就截掉末尾换成省略号，直到放得下。
func fitText(f *win32.Font, text string, maxW int) string {
	if text == "" || f.Width(text) <= maxW {
		return text
	}
	r := []rune(text)
	for len(r) > 0 && f.Width(string(r)+"…") > maxW {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

// closeCard 结掉卡片（回填底边），返回底边。
func (s *Settings) closeCard(c *card) int {
	// 分段选择器的控制统一挪到标签列后面，同一张卡片里各行就对齐了
	if c.hasSeg {
		tx := c.x0 + s.sc.Px(cardPad) + c.labelW + s.sc.Px(labelColGap)
		for i := c.idx + 1; i < len(s.items); i++ {
			it := &s.items[i]
			if it.kind != itSeg {
				continue
			}
			dx := tx - it.cells[0].tx0
			for k := range it.cells {
				it.cells[k].x0 += dx
				it.cells[k].x1 += dx
				it.cells[k].tx0 += dx
			}
		}
	}
	c.y -= s.sc.Px(rowGap) // 最后一行后面多留的那段行距不算
	bottom := c.y + s.sc.Px(cardPad)
	s.items[c.idx].rect[3] = bottom
	return bottom
}

// inside 卡片内容区的左右边界。
func (s *Settings) inside(c *card) (x0, x1 int) {
	return c.x0 + s.sc.Px(cardPad), c.x1 - s.sc.Px(cardPad)
}

// seg 一行分段选择器：各格一样宽。label 画在左边（同一张卡片里的控制按最宽的标签对齐）；一行放不下就换行。
func (s *Settings) seg(c *card, label, group string, opts [][2]string) {
	x0, x1 := s.inside(c)
	fText, fLabel := s.sc.Font(theme.SizeBody, false), s.sc.Font(theme.SizeBody, false)
	h := s.sc.Px(rowH)
	if c.hasToggle {
		c.y += s.sc.Px(6) // 开关和分段选择器之间隔开一点
	}
	c.hasSeg = true
	textW := 0
	for _, o := range opts {
		textW = max(textW, fText.Width(o[1]))
	}
	cw := max(s.sc.Px(60), textW+2*s.sc.Px(14))
	c.labelW = max(c.labelW, fLabel.Width(label))

	x, top := x0, c.y
	it := item{kind: itSeg, group: group, text: label, selX: -1}
	for _, o := range opts {
		if x > x0 && x+cw > x1 { // 这一行放不下了，换一行从头排
			top, x = top+h+s.sc.Px(4), x0
		}
		it.cells = append(it.cells, segCell{name: o[0], text: o[1], x0: x, x1: x + cw, top: top, tx0: x0})
		x += cw
	}
	it.rect = [4]int{x0, c.y, x1, top + h}
	c.y = it.rect[3] + s.sc.Px(rowGap)
	s.add(it)
}

// toggle 一行开关：标签在左，开关在右。
func (s *Settings) toggle(c *card, label, key string) {
	x0, x1 := s.inside(c)
	h := s.sc.Px(rowH)
	c.hasToggle = true
	s.add(item{kind: itToggle, group: key, text: label, rect: [4]int{x0, c.y, x1, c.y + h}})
	c.y += h + s.sc.Px(rowGap)
}

// field 一个输入框：标签在上、框在下。placeholder 是框里空着时的提示。
func (s *Settings) field(c *card, label, key string, mask bool, placeholder string) {
	x0, x1 := s.inside(c)
	fl := s.sc.Font(theme.SizeMeta, false)
	s.add(item{kind: itText, text: label, rect: [4]int{x0, c.y, x1, c.y + fl.LineH()}})
	c.y += fl.LineH() + s.sc.Px(4)
	h := s.sc.Px(fieldH)
	s.add(item{kind: itEdit, group: key, mask: mask, hint: placeholder, rect: [4]int{x0, c.y, x1, c.y + h}})
	c.y += h + s.sc.Px(fieldGap)
}

// fieldsCard 一张三个输入框的卡片（两家的接口和阿里云都用它），返回底边。
func (s *Settings) fieldsCard(x0, x1, top int, title, hint string, filled bool, fields [][3]string) int {
	note := "未填"
	if filled {
		note = "已填"
	}
	c := s.openCard(x0, x1, top, title, hint, note, filled)
	for _, f := range fields {
		s.field(c, f[0], f[1], f[2] != "", fieldPlaceholder(f[1]))
	}
	return s.closeCard(c)
}

// fieldPlaceholder 输入框空着时的提示：例子放这儿，不用挤在标签里。
func fieldPlaceholder(key string) string {
	switch key {
	case "proxy":
		return "http://127.0.0.1:7890"
	case "ali_endpoint":
		return "https://mt.aliyuncs.com"
	case "llm_base":
		return "https://api.deepseek.com"
	case "llm_model":
		return "deepseek-chat"
	case "vision_base":
		return "https://api.openai.com/v1"
	case "vision_model":
		return "gpt-4o-mini"
	}
	return ""
}

// keys 快捷键卡片里的一条：几个键帽 + 说明。两列排。
func (s *Settings) keys(c *card, keys []string, text string) {
	x0, x1 := s.inside(c)
	if c.keysN == 0 {
		c.keysY = c.y
	}
	h := s.sc.Px(22)
	colW := (x1 - x0 - s.sc.Px(theme.PadL)) / 2
	col := c.keysN % 2
	x := x0 + col*(colW+s.sc.Px(theme.PadL))
	y := c.keysY + (c.keysN/2)*(h+s.sc.Px(6))
	s.add(item{kind: itKeys, text: fitText(s.sc.Font(theme.SizeBody, false), text, colW-s.sc.Px(keyColW)),
		keys: keys, rect: [4]int{x, y, x + colW, y + h}})
	c.keysN++
	c.y = y + h + s.sc.Px(6)
}

// NewSettings 建设置窗口。窗口在第一次 Show 时才创建。
func NewSettings(sc Scale, get func() config.Config, save func(config.Config), quit func()) *Settings {
	return &Settings{sc: sc, get: get, save: save, quit: quit, width: sc.Px(settingsWidth), motion: win32.MotionEnabled(),
		hover: -1, hoverC: -1, hoverB: -1, pressed: -1, focusStop: -1, edits: map[string]win32.HWND{}}
}

// Visible 设置窗口是否开着。
func (s *Settings) Visible() bool { return s.visible }

// Show 打开设置窗口；已经开着就提到前面。
func (s *Settings) Show() {
	if s.win != nil && s.win.Handle() != 0 {
		s.win.Activate()
		return
	}
	theme.Refresh()
	s.load()
	s.layout()
	s.snapAnims()
	s.build()
}

// Hide 关掉设置窗口，不保存。
func (s *Settings) Hide() {
	win32.SetPreTranslate(nil)
	// 没点保存就关掉：外观换回配置里存的那一套（点了保存的话存的就是现在这一套，不会变）
	theme.Configure(s.get().Appearance)
	s.stopAnim()
	s.visible = false
	if s.win != nil {
		s.win.Destroy() // 子控件一起销毁
	}
	s.icons.Free()
	s.edits = map[string]win32.HWND{}
	s.focusEdit = 0
	s.focusStop = -1
	s.hover, s.hoverC, s.hoverB, s.pressed = -1, -1, -1, -1
	win32.DeleteBrush(s.brush)
	s.brush = 0
}

// onDestroy 窗口没走 Hide() 就没了：状态照样收拾干净。
func (s *Settings) onDestroy() {
	s.Hide()
}

// load 从配置读出编辑状态。
func (s *Settings) load() {
	cfg := s.get()
	s.provider, s.target, s.ocrMode = strings.ToLower(cfg.Provider), cfg.Target, cfg.OcrMode
	s.appearance = strings.ToLower(cfg.Appearance)
	if s.appearance != "light" && s.appearance != "dark" && s.appearance != "system" {
		s.appearance = "dark" // 和配置的默认值一致
	}
	s.ttsProvider = cfg.TTS.Provider
	if s.ttsProvider == "" {
		s.ttsProvider = "google"
	}
	s.bubble, s.autoSwap, s.autoPlay, s.tray, s.slow = cfg.Bubble, cfg.AutoSwap, cfg.TTS.AutoPlay, cfg.Tray, cfg.TTS.Slow
	s.texts = map[string]string{
		"llm_key": cfg.LLM.APIKey, "llm_base": cfg.LLM.BaseURL, "llm_model": cfg.LLM.Model,
		"vision_key": cfg.Vision.APIKey, "vision_base": cfg.Vision.BaseURL, "vision_model": cfg.Vision.Model,
		"ali_id": cfg.Aliyun.AccessKeyID, "ali_secret": cfg.Aliyun.AccessKeySecret, "ali_endpoint": cfg.Aliyun.Endpoint,
		"proxy": cfg.Proxy,
	}
}

// collect 把编辑状态写回一份配置并保存。
func (s *Settings) collect() {
	cfg := s.get()
	cfg.Provider, cfg.Target, cfg.OcrMode, cfg.Appearance = s.provider, s.target, s.ocrMode, s.appearance
	cfg.Bubble, cfg.AutoSwap, cfg.Tray = s.bubble, s.autoSwap, s.tray
	cfg.TTS.Provider, cfg.TTS.AutoPlay, cfg.TTS.Slow = s.ttsProvider, s.autoPlay, s.slow
	txt := func(key string) string {
		if h := s.edits[key]; h != 0 {
			return strings.TrimSpace(win32.GetControlText(h))
		}
		return strings.TrimSpace(s.texts[key])
	}
	cfg.LLM = config.Creds{APIKey: txt("llm_key"), BaseURL: txt("llm_base"), Model: txt("llm_model")}
	cfg.Vision = config.Creds{APIKey: txt("vision_key"), BaseURL: txt("vision_base"), Model: txt("vision_model")}
	cfg.Aliyun = config.Aliyun{AccessKeyID: txt("ali_id"), AccessKeySecret: txt("ali_secret"), Endpoint: txt("ali_endpoint")}
	cfg.Proxy = txt("proxy")
	s.save(cfg)
}

// ---------------------------------------------------------------- 布局
func (s *Settings) layout() {
	s.items = s.items[:0]
	sc := s.sc
	W := s.width
	pad := sc.Px(theme.PadXXL)
	gap := sc.Px(cardGap)
	col3 := (W - 2*pad - 2*gap) / 3 // 三栏
	col2 := (W - 2*pad - gap) / 2
	colX := func(i, colW int) int { return pad + i*(colW+gap) }

	// ---- 翻译（通栏）
	y := pad
	c := s.openCard(pad, W-pad, y, "常规", "翻译默认用谷歌，不用 Key", "", false)
	s.seg(c, "外观", "appearance", [][2]string{{"system", "跟随系统"}, {"light", "浅色"}, {"dark", "深色"}})
	s.seg(c, "翻译引擎", "provider", [][2]string{{"google", "Google（免密钥）"}, {"aliyun", "阿里云"}, {"llm", "AI / DeepSeek"}, {"mymemory", "MyMemory"}})
	s.seg(c, "译成", "target", [][2]string{{"zh-CN", "简体中文"}, {"en", "English"}, {"ja", "日本語"}, {"ko", "한국어"}})
	y = s.closeCard(c) + gap

	// ---- 划词与截屏 | 朗读
	rowTop := y
	c = s.openCard(colX(0, col2), colX(0, col2)+col2, rowTop, "划词与截屏", "", "", false)
	s.toggle(c, "划词后显示小气泡", "bubble")
	s.toggle(c, "选中中文自动翻成英文", "auto_swap")
	s.toggle(c, "在托盘显示图标", "tray")
	s.seg(c, "截屏翻译用", "ocr_mode", [][2]string{{"ocr", "本地 OCR"}, {"vision", "视觉模型"}})
	leftBottom := s.closeCard(c)
	c = s.openCard(colX(1, col2), colX(1, col2)+col2, rowTop, "朗读", "面板上的小喇叭", "", false)
	s.seg(c, "声音", "tts_provider", [][2]string{{"google", "谷歌朗读"}, {"sapi", "本地语音"}})
	s.toggle(c, "出结果后自动朗读", "auto_play")
	s.toggle(c, "朗读得慢一些", "slow")
	y = max(leftBottom, s.closeCard(c)) + gap

	// ---- 三个接口并排。标题后面带一句"已填 / 未填"，一眼看得出哪个引擎能直接用
	rowTop = y
	bottom := 0
	filled := func(keys ...string) bool {
		for _, k := range keys {
			if strings.TrimSpace(s.texts[k]) == "" {
				return false
			}
		}
		return true
	}
	for i, g := range []struct {
		title, hint string
		filled      bool
		fields      [][3]string
	}{
		{"AI 接口", "翻译引擎选「AI」时用", filled("llm_key"),
			[][3]string{{"API Key", "llm_key", "secret"}, {"接口地址", "llm_base", ""}, {"模型", "llm_model", ""}}},
		{"视觉模型", "截屏翻译选「视觉」时用", filled("vision_key"),
			[][3]string{{"API Key", "vision_key", "secret"}, {"接口地址", "vision_base", ""}, {"模型", "vision_model", ""}}},
		{"阿里云翻译", "翻译引擎选「阿里云」时用", filled("ali_id", "ali_secret"),
			[][3]string{{"AccessKey ID", "ali_id", ""}, {"AccessKey Secret", "ali_secret", "secret"}, {"接入点", "ali_endpoint", ""}}},
	} {
		x := colX(i, col3)
		bottom = max(bottom, s.fieldsCard(x, x+col3, rowTop, g.title, g.hint, g.filled, g.fields))
	}
	y = bottom + gap

	// ---- 网络
	c = s.openCard(pad, W-pad, y, "网络", "留空就跟随系统代理", "", false)
	s.field(c, "代理地址", "proxy", false, fieldPlaceholder("proxy"))
	y = s.closeCard(c) + gap

	// ---- 快捷键
	c = s.openCard(pad, W-pad, y, "快捷键", "", "", false)
	s.keys(c, []string{"Ctrl", "Shift", "T"}, "翻译选中的文字")
	s.keys(c, []string{"Ctrl", "Alt", "S"}, "框一块屏幕来翻译")
	s.keys(c, []string{"Ctrl", "Shift", "O"}, "打开设置")
	s.keys(c, []string{"Ctrl", "Shift", "Q"}, "退出")
	s.keys(c, []string{"Esc"}, "关闭面板、取消框选")
	s.keys(c, []string{"滚轮"}, "译文太长时滚动面板")
	y = s.closeCard(c)
	s.contentH = y + pad - sc.Px(rowGap) + sc.Px(rowGap)

	// ---- 底部按钮栏：左边是退出，右边是关闭、保存，中间靠右一行提示
	s.buttons = s.buttons[:0]
	bh, by := sc.Px(32), sc.Px(10)
	fBtn := sc.Font(theme.SizeBody, false)
	saveW := sc.Font(theme.SizeBody, true).Width("保存") + 2*sc.Px(theme.PadXL)
	cancelW := fBtn.Width("关闭") + 2*sc.Px(theme.PadL)
	quitW := fBtn.Width("退出程序")
	s.buttons = append(s.buttons,
		button{style: btnQuit, text: "退出程序", rect: [4]int{pad - sc.Px(theme.PadS), by, pad + quitW + sc.Px(theme.PadS), by + bh}},
		button{style: btnCancel, text: "关闭", rect: [4]int{W - pad - saveW - sc.Px(theme.PadS) - cancelW, by, W - pad - saveW - sc.Px(theme.PadS), by + bh}},
		button{style: btnSave, text: "保存", rect: [4]int{W - pad - saveW, by, W - pad, by + bh}},
	)
	hintRight := W - pad - saveW - cancelW - 2*sc.Px(theme.PadS) - sc.Px(theme.PadL)
	s.hintRect = [4]int{pad, by, hintRight, by + bh}

	// ---- Tab 的顺序：内容区从上到下，最后是底部按钮（从左到右）
	s.stops = s.stops[:0]
	for i := range s.items {
		switch s.items[i].kind {
		case itSeg, itToggle, itEdit:
			s.stops = append(s.stops, stop{item: i, btn: -1})
		}
	}
	for b := range s.buttons {
		s.stops = append(s.stops, stop{item: -1, btn: b})
	}
}

// build 排好版之后建窗口和控件。
func (s *Settings) build() {
	s.win = &win32.Window{
		OnPaint:      s.paint,
		OnMouseDown:  s.mouseDown,
		OnMouseUp:    s.mouseUp,
		OnMouseMove:  s.mouseMove,
		OnMouseLeave: s.mouseLeave,
		OnWheel:      s.wheel,
		OnCtlColor:   s.ctlColor,
		OnCommand:    s.command,
		OnDestroy:    s.onDestroy,
		OnTimer:      s.timer,
	}
	s.win.OnMessage = func(msg uint32, wParam, lParam uintptr) (uintptr, bool) {
		switch msg {
		case win32.WM_CLOSE: // 标题栏上的叉：和不保存关闭一样
			s.Hide()
			return 0, true
		case win32.WM_SETTINGCHANGE: // 系统切了深浅色：跟着换
			if win32.SettingChanged(lParam) && theme.Refresh() {
				s.retheme()
			}
			return 0, true
		}
		return 0, false
	}
	l, t, r, b := win32.WorkAreaCursor()
	T := theme.Current()
	foot := s.sc.Px(footH)
	s.viewH = s.fitHeight(b - t)
	s.footY = s.viewH - foot
	s.maxScroll = max(0, s.contentH-s.footY)
	s.scroll = 0
	// WS_CLIPCHILDREN：父窗口重绘（整块双缓冲上屏）时避开输入框子控件那一块。
	// 不加的话每次重绘都会把子控件画的字盖掉，等它自己重画才回来——悬停动效一来每 16 毫秒一次，字就一闪一闪。
	if err := win32.CreateWindow(win32.WS_EX_APPWINDOW, win32.WS_CAPTION|win32.WS_SYSMENU|win32.WS_CLIPCHILDREN,
		0, 0, s.width, s.viewH, T.Window, s.win); err != nil {
		return
	}
	s.win.SetText("划词译 · 设置")
	s.win.TitleBarDark(T.IsDark)
	s.icons = win32.LoadWindowIcons(assets.ICO()) // 标题栏左上角、任务栏上的图标
	s.icons.Apply(s.win.Handle())
	// CreateWindow 给的是整窗尺寸，这里换算成"客户区正好是 width × viewH"
	ol, ot, or, ob := s.win.Rect()
	cw, ch := s.win.ClientSize()
	outerW, outerH := s.width+(or-ol-cw), s.viewH+(ob-ot-ch)
	s.win.MoveWindow((l+r)/2-outerW/2, max(t+s.sc.Px(30), (t+b)/2-outerH/2), outerW, outerH, true)
	s.brush = win32.SolidBrush(T.Field)
	s.createEdits()
	s.placeEdits()
	s.win.Show()
	if !s.passive { // 测试用：只显示、不抢前台
		s.win.Activate()
	}
	s.visible = true
	win32.SetPreTranslate(s.preTranslate)
}

// fitHeight 工作区有 workH 像素高时设置窗口的客户区该多高：内容加按钮栏一屏放得下就那么高；
// 放得下多少给多少（内容区可以滚动），但至少要留 240 像素给内容。上下各留 30 像素。
func (s *Settings) fitHeight(workH int) int {
	foot := s.sc.Px(footH)
	return max(foot+s.sc.Px(240), min(s.contentH+foot, workH-2*s.sc.Px(30)))
}

// retheme 系统外观变了：输入框的刷子、标题栏都换一套，重画。
func (s *Settings) retheme() {
	T := theme.Current()
	s.win.TitleBarDark(T.IsDark)
	win32.DeleteBrush(s.brush)
	s.brush = win32.SolidBrush(T.Field)
	// 输入框是系统画的子控件，父窗口带 WS_CLIPCHILDREN，重绘盖不到它们：得叫它们自己重画一遍，
	// 否则它们还留着换外观之前的颜色——深色切到浅色后，填了字的输入框还是黑底白字。
	for _, h := range s.edits {
		win32.InvalidateControl(h)
	}
	s.win.Invalidate()
}

// preTranslate 键盘：Tab 在各个控件之间走，方向键在分段里挪，空格拨开关 / 按按钮，回车保存，Esc 关闭。
// 子控件的按键不会传给父窗口，只能在消息循环里拦。
func (s *Settings) preTranslate(msg *win32.MSG) bool {
	if !s.visible || s.win == nil || msg.Message != win32.WM_KEYDOWN {
		return false
	}
	h := win32.HWND(msg.Hwnd)
	ownEdit := s.isOwnEdit(h)
	if h != s.win.Handle() && !ownEdit {
		return false
	}
	onButton := s.focusStop >= 0 && s.stops[s.focusStop].isButton()
	switch msg.WParam {
	case win32.VK_TAB:
		s.moveFocus(!win32.KeyDown(win32.VK_SHIFT))
		return true
	case win32.VK_ESCAPE:
		s.Hide()
		return true
	case win32.VK_RETURN:
		if onButton {
			s.perform(s.buttons[s.stops[s.focusStop].btn].style)
		} else {
			s.collect() // 焦点在输入框、分段、开关上：回车就是保存（对话框的默认按钮）
			s.Hide()
		}
		return true
	case win32.VK_SPACE:
		if ownEdit {
			return false
		}
		return s.activateFocus()
	case win32.VK_LEFT, win32.VK_RIGHT, win32.VK_UP, win32.VK_DOWN:
		it := s.stoppedItem()
		if ownEdit || it == nil || it.kind != itSeg {
			return false
		}
		k := s.selectedCell(it)
		if k < 0 {
			return false
		}
		if msg.WParam == win32.VK_LEFT || msg.WParam == win32.VK_UP {
			k = max(0, k-1)
		} else {
			k = min(len(it.cells)-1, k+1)
		}
		s.setChip(it.group, it.cells[k].name)
		s.redraw()
		return true
	}
	return false
}

// stoppedItem 焦点停着的内容元素（不是按钮）；没有返回 nil。
func (s *Settings) stoppedItem() *item {
	if s.focusStop < 0 || s.stops[s.focusStop].isButton() {
		return nil
	}
	return &s.items[s.stops[s.focusStop].item]
}

func (s *Settings) selectedCell(it *item) int {
	for k, cell := range it.cells {
		if s.chipOn(it.group, cell.name) {
			return k
		}
	}
	return -1
}

// activateFocus 空格：焦点在开关上就翻转，在按钮上就按下。处理了返回 true。
// 分段选择器用方向键选，空格不做事。
func (s *Settings) activateFocus() bool {
	if s.focusStop < 0 {
		return false
	}
	st := s.stops[s.focusStop]
	if st.isButton() {
		s.perform(s.buttons[st.btn].style)
		return true
	}
	it := &s.items[st.item]
	if it.kind != itToggle {
		return it.kind == itSeg
	}
	s.flip(it.group)
	s.redraw()
	return true
}

// moveFocus 焦点挪到下一个（或上一个）能停的地方。
func (s *Settings) moveFocus(forward bool) {
	n := len(s.stops)
	if n == 0 {
		return
	}
	dir := 1
	if !forward {
		dir = -1
	}
	i := s.focusStop
	for range n {
		if i < 0 {
			i = 0
			if !forward {
				i = n - 1
			}
		} else {
			i = (i + dir + n) % n
		}
		st := s.stops[i]
		if it := s.stopItem(st); it != nil && it.kind == itEdit && s.edits[it.group] == 0 {
			continue // 这个输入框没建出来，跳过
		}
		s.kbFocus = true // 键盘走出来的焦点要让人看见
		s.setFocus(i)
		return
	}
}

func (s *Settings) stopItem(st stop) *item {
	if st.isButton() {
		return nil
	}
	return &s.items[st.item]
}

// setFocus 把键盘焦点交给第 i 个停靠点：输入框自己拿焦点，别的控件是画出来的，焦点留给主窗口。
func (s *Settings) setFocus(i int) {
	s.focusStop = i
	if s.win != nil { // 测试里没有窗口
		win32.Focus(s.win.Handle())
	}
	if it := s.stopItem(s.stops[i]); it != nil && it.kind == itEdit {
		if h := s.edits[it.group]; h != 0 {
			win32.ShowControl(h, true) // 空着的输入框平时是藏着的（见 placeEdits）
			win32.Focus(h)
		}
	}
	s.redraw()
}

func (s *Settings) isOwnEdit(h win32.HWND) bool {
	for _, e := range s.edits {
		if e == h {
			return true
		}
	}
	return false
}

// perform 底部按钮的动作。
func (s *Settings) perform(style int) {
	switch style {
	case btnSave:
		s.collect()
		s.Hide()
	case btnCancel:
		s.Hide()
	default:
		s.Hide()
		if s.quit != nil {
			s.quit()
		}
	}
}

// createEdits 给每个输入框建一个编辑框子控件（不带边框，边框由我们自己画成圆角的）。
func (s *Settings) createEdits() {
	parent := s.win.Handle()
	f := s.sc.Font(theme.SizeBody, false)
	for i := range s.items {
		it := &s.items[i]
		if it.kind != itEdit {
			continue
		}
		style := uint32(win32.ES_LEFT | win32.ES_AUTOHSCROLL | win32.WS_TABSTOP)
		if it.mask {
			style |= win32.ES_PASSWORD
		}
		h, err := win32.CreateChild(0, "EDIT", s.texts[it.group], style, 0, 0, 10, 10, parent)
		if err != nil {
			continue
		}
		win32.SetControlFont(h, f)
		s.edits[it.group] = h
	}
}

// placeEdits 按当前滚动位置摆编辑框：滚出内容区的藏起来，露出一半的裁掉多余的部分。
func (s *Settings) placeEdits() {
	for i := range s.items {
		it := &s.items[i]
		h := s.edits[it.group]
		if it.kind != itEdit || h == 0 {
			continue
		}
		x0, y0, x1, y1 := s.editInner(it)
		// 先摆好位置，再决定露不露出来。藏起来的也要摆：它一点进去就会显示出来接键盘，
		// 不摆的话它还在建出来的地方（左上角 10×10），看着像点进去打不了字。
		win32.MoveControl(h, x0, y0, x1-x0, y1-y0)
		win32.ClipControl(h, [4]int{x0, y0, x1, y1}, [4]int{0, 0, s.width, s.footY})
		// 空着又没有焦点的输入框把子控件藏起来，露出我们在底下画的提示语（子控件是不透明的，盖着就看不见）
		off := y1 <= 0 || y0 >= s.footY || (s.focusEdit != h && s.fieldEmpty(it.group, h))
		win32.ShowControl(h, !off)
	}
}

// editInner 编辑框子控件的位置：比画出来的圆角框往里缩一圈，方角的控件就不会盖住圆角。
func (s *Settings) editInner(it *item) (x0, y0, x1, y1 int) {
	eh := s.sc.Font(theme.SizeBody, false).LineH() + s.sc.Px(2)
	x0, y1 = it.rect[0]+s.sc.Px(10), it.rect[3]-s.scroll
	y0 = it.rect[1] - s.scroll
	return x0, y0 + (y1-y0-eh)/2, it.rect[2] - s.sc.Px(10), y0 + (y1-y0+eh)/2
}

// wheel 滚轮滚动内容。
func (s *Settings) wheel(delta int, _, _ int) {
	s.wheelAcc += delta // 触控板、高分辨率滚轮一次给不到 120：零头攒着，攒够一格再滚
	steps := s.wheelAcc / 120
	s.wheelAcc -= steps * 120
	next := clamp(s.scroll-steps*s.sc.Px(72), 0, s.maxScroll)
	if next != s.scroll {
		s.scroll = next
		s.placeEdits()
		s.win.Invalidate()
	}
}

// ---------------------------------------------------------------- 状态
func (s *Settings) chipOn(group, name string) bool {
	switch group {
	case "provider":
		return s.provider == name
	case "target":
		return s.target == name
	case "ocr_mode":
		return s.ocrMode == name
	case "tts_provider":
		return s.ttsProvider == name
	case "appearance":
		return s.appearance == name
	}
	return false
}

func (s *Settings) setChip(group, name string) {
	switch group {
	case "provider":
		s.provider = name
	case "target":
		s.target = name
	case "ocr_mode":
		s.ocrMode = name
	case "tts_provider":
		s.ttsProvider = name
	case "appearance":
		if s.appearance != name {
			s.appearance = name
			s.applyAppearance() // 先换上来看效果，点保存才落盘；不保存关掉的话 Hide() 会换回去
		}
	}
}

// applyAppearance 按设置窗口里选的外观换一套配色：设置窗口自己、标题栏，还有主程序管的别的窗口。
func (s *Settings) applyAppearance() {
	theme.Configure(s.appearance)
	if s.win != nil && s.win.Handle() != 0 {
		s.retheme()
	}
	if s.OnAppearance != nil {
		s.OnAppearance()
	}
}

func (s *Settings) toggleOn(name string) bool {
	switch name {
	case "bubble":
		return s.bubble
	case "auto_swap":
		return s.autoSwap
	case "auto_play":
		return s.autoPlay
	case "tray":
		return s.tray
	case "slow":
		return s.slow
	}
	return false
}

func (s *Settings) flip(name string) {
	switch name {
	case "bubble":
		s.bubble = !s.bubble
	case "auto_swap":
		s.autoSwap = !s.autoSwap
	case "auto_play":
		s.autoPlay = !s.autoPlay
	case "tray":
		s.tray = !s.tray
	case "slow":
		s.slow = !s.slow
	}
}

// ---------------------------------------------------------------- 动效
const timerSettingsAnim = 21

// snapAnims 把所有在动的量直接放到目标上（刚打开窗口时不要从别处滑过来）。
func (s *Settings) snapAnims() {
	for i := range s.items {
		it := &s.items[i]
		if it.kind == itToggle {
			it.knob = flag(s.toggleOn(it.group))
		}
		if it.kind == itSeg {
			for k := range it.cells {
				it.cells[k].glow = 0
				if s.chipOn(it.group, it.cells[k].name) {
					it.selX, it.selW = float32(it.cells[k].x0), float32(it.cells[k].x1-it.cells[k].x0)
				}
			}
		}
	}
	for b := range s.buttons {
		s.buttons[b].glow, s.buttons[b].down = 0, 0
	}
}

// redraw 状态变了：重画一帧；有东西还在动的话让定时器接着推。
func (s *Settings) redraw() {
	if s.win == nil || s.win.Handle() == 0 {
		return
	}
	if s.motion {
		s.startAnim()
	} else {
		s.snapAnims()
		s.win.Invalidate()
	}
}

func (s *Settings) startAnim() {
	if s.animOn || s.win == nil || s.win.Handle() == 0 {
		return
	}
	s.animOn = true
	s.lastTick = time.Now()
	s.win.SetTimer(timerSettingsAnim, theme.FrameMS)
}

func (s *Settings) stopAnim() {
	if s.animOn && s.win != nil {
		s.animOn = false
		s.win.KillTimer(timerSettingsAnim)
	}
}

func (s *Settings) timer(id uintptr) {
	if id == timerSettingsAnim {
		s.tick()
	}
}

// tick 动效的一帧：滑块、钮、悬停各自向目标靠近，全到位就停表。
func (s *Settings) tick() {
	if s.win == nil || s.win.Handle() == 0 {
		return
	}
	now := time.Now()
	dt := now.Sub(s.lastTick).Seconds()
	s.lastTick = now
	if dt <= 0 || dt > 0.1 {
		dt = theme.FrameMS / 1000.0
	}
	k := float32(1 - math.Exp(-dt/0.04))
	busy := false
	for i := range s.items {
		it := &s.items[i]
		switch it.kind {
		case itToggle:
			busy = approach(&it.glow, flag(s.hover == i), k, 0.02) || busy
			busy = approach(&it.knob, flag(s.toggleOn(it.group)), k, 0.01) || busy
		case itSeg:
			for j := range it.cells {
				busy = approach(&it.cells[j].glow, flag(s.hover == i && s.hoverC == j), k, 0.02) || busy
			}
			if sel := s.selectedCell(it); sel >= 0 {
				cell := it.cells[sel]
				busy = approach(&it.selX, float32(cell.x0), k, 0.5) || busy
				busy = approach(&it.selW, float32(cell.x1-cell.x0), k, 0.5) || busy
			}
		}
	}
	for b := range s.buttons {
		busy = approach(&s.buttons[b].glow, flag(s.hoverB == b), k, 0.02) || busy
		busy = approach(&s.buttons[b].down, flag(s.pressed == b), k, 0.05) || busy
	}
	if !busy {
		s.stopAnim()
	}
	s.win.Invalidate()
}

// ---------------------------------------------------------------- 绘制
func (s *Settings) paint(c *win32.Canvas) {
	T := theme.Current()
	c.Clear(T.Window)
	for i := range s.items {
		it := &s.items[i]
		r := it.rect
		r[1], r[3] = it.rect[1]-s.scroll, it.rect[3]-s.scroll
		if r[3] <= 0 || r[1] >= s.footY {
			continue
		}
		switch it.kind {
		case itCard:
			s.paintCard(c, T, it, &r)
		case itText:
			c.Text(it.text, s.sc.Font(theme.SizeMeta, false), T.Text2, r[0], r[1])
		case itSeg:
			s.paintSeg(c, T, i, it, &r)
		case itToggle:
			s.paintToggle(c, T, i, it, &r)
		case itEdit:
			s.paintEdit(c, T, i, it, &r)
		case itKeys:
			s.paintKeys(c, T, it, &r)
		}
	}
	s.paintFooter(c, T)
}

// focused 焦点是不是用键盘走到这个元素上的。鼠标点出来的焦点不画环（和 Windows 自己的控件一样：
// 用鼠标的人在哪儿点的自己知道，再多一圈蓝框只是噪音）；键盘走出来的才要让人看见焦点在哪。
func (s *Settings) focused(item int) bool {
	return s.kbFocus && s.focusStop >= 0 && !s.stops[s.focusStop].isButton() && s.stops[s.focusStop].item == item
}

// focusedButton 焦点是不是用键盘走到这个按钮上的。
func (s *Settings) focusedButton(idx int) bool {
	return s.kbFocus && s.focusStop >= 0 && s.stops[s.focusStop].isButton() && s.stops[s.focusStop].btn == idx
}

// focusRing 给有焦点的控件（r 是控件自己的矩形，不含标签）外面画一圈环：2 像素强调色，
// 里侧 1 像素底色把环和控件隔开。要在画控件之前画，控件盖住中间。
func (s *Settings) focusRing(c *win32.Canvas, T *theme.Palette, r [4]int, radius int, bg win32.Color) {
	x, y, w, h := r[0], r[1]-s.scroll, r[2]-r[0], r[3]-r[1]
	p := s.sc.Px(2)
	c.FillRoundRect(x-p-1, y-p-1, w+2*p+2, h+2*p+2, radius+p+1, T.AccentInk)
	c.FillRoundRect(x-1, y-1, w+2, h+2, radius+1, bg)
}

// paintFooter 底部按钮栏，盖在滚动内容上面。
func (s *Settings) paintFooter(c *win32.Canvas, T *theme.Palette) {
	w, h := c.Size()
	fy := s.footY
	c.FillRect(0, fy, w, h-fy, T.Window)
	c.FillRect(0, fy, w, 1, T.Hairline)
	c.TextRight("回车保存 · Esc 关闭", s.sc.Font(theme.SizeMeta, false), T.Text3,
		s.hintRect[0], s.hintRect[1]+fy, s.hintRect[2]-s.hintRect[0], s.hintRect[3]-s.hintRect[1])
	for i := range s.buttons {
		s.paintBtn(c, T, i, fy)
	}
}

func (s *Settings) paintCard(c *win32.Canvas, T *theme.Palette, it *item, r *[4]int) {
	pad := s.sc.Px(cardPad)
	c.RoundRect(r[0], r[1], r[2]-r[0], r[3]-r[1], s.sc.Px(theme.RadiusCard), 1, theme.Blend(T.Card, T.Hairline), T.Card)
	f := s.sc.Font(theme.SizeSection, false)
	ty := r[1] + pad
	c.Text(it.text, f, T.Text, r[0]+pad, ty)
	if it.hint == "" && it.note == "" {
		return
	}
	fh := s.sc.Font(theme.SizeMeta, false)
	if it.hint != "" {
		x, y := r[0]+pad+f.Width(it.text)+s.sc.Px(theme.PadS), ty+(f.LineH()-fh.LineH())/2
		if it.hintBelow {
			x, y = r[0]+pad, ty+f.LineH()+s.sc.Px(4)
		}
		c.Text(it.hint, fh, T.Text3, x, y)
	}
	if it.note != "" { // 状态靠右，和标题同一行
		col := T.Text3
		if it.ok {
			col = T.Success
		}
		c.TextRight(it.note, fh, col, r[0]+pad, ty, r[2]-r[0]-2*pad, f.LineH())
	}
}

// paintSeg 分段选择器：每一行一条轨道，选中的那格是浮起来的一块，换选择时它会滑过去。
func (s *Settings) paintSeg(c *win32.Canvas, T *theme.Palette, idx int, it *item, r *[4]int) {
	sc := s.sc
	f := sc.Font(theme.SizeBody, false)
	h := sc.Px(rowH)
	if s.focused(idx) {
		track := s.segTrack(it)
		s.focusRing(c, T, track, h/2, T.Card)
	}
	if it.text != "" {
		c.Text(it.text, f, T.Text2, r[0], r[1]+(h-f.LineH())/2)
	}
	for i := 0; i < len(it.cells); {
		j := i
		for j < len(it.cells) && it.cells[j].top == it.cells[i].top {
			j++
		}
		pad := sc.Px(3)
		x0, x1, top := it.cells[i].tx0-pad, it.cells[j-1].x1+pad, it.cells[i].top-s.scroll
		c.FillRoundRect(x0, top, x1-x0, h, h/2, T.Sunken)
		for k := i; k < j; k++ {
			cell := &it.cells[k]
			if cell.glow > 0.02 {
				c.FillRoundRect(cell.x0, top+2, cell.x1-cell.x0, h-4, (h-4)/2, scaleAlpha(T.Hover, cell.glow))
			}
		}
		// 选中的那一格：比轨道高一层的底，一圈很淡的边
		if it.selW > 0.5 {
			glow := it.cells[s.indexOfSelected(it)].glow
			sel := theme.Mix(T.SelFill, theme.Blend(T.SelFill, T.Hover), float64(q(glow)))
			c.RoundRect(int(it.selX), top+2, int(it.selW+0.5), h-4, (h-4)/2, 1, theme.Mix(T.Sunken, T.Text, 0.14), sel)
		}
		for k := i; k < j; k++ {
			cell := &it.cells[k]
			glow := max(flag(s.chipOn(it.group, cell.name)), q(cell.glow))
			c.TextCenter(cell.text, f, theme.Mix(T.Text2, T.Text, float64(glow)), cell.x0, top, cell.x1-cell.x0, h)
		}
		i = j
	}
}

// segTrack 分段选择器的轨道（两端各多 3 像素留白）；换行时是把各行都围起来的那一块。焦点环贴着它画。
func (s *Settings) segTrack(it *item) [4]int {
	p := s.sc.Px(3)
	track := [4]int{it.cells[0].tx0 - p, it.cells[0].top, it.cells[0].x1 + p, it.cells[0].top + s.sc.Px(rowH)}
	for _, cell := range it.cells[1:] {
		track[2] = max(track[2], cell.x1+p)
		track[3] = max(track[3], cell.top+s.sc.Px(rowH))
	}
	return track
}

// indexOfSelected 选中的那一格的下标；没有返回 0。
func (s *Settings) indexOfSelected(it *item) int {
	if k := s.selectedCell(it); k >= 0 {
		return k
	}
	return 0
}

// cellAt 点 (x, y)（客户区坐标）落在分段选择器的第几格；没有返回 -1。
func (s *Settings) cellAt(it *item, x, y int) int {
	for k, cell := range it.cells {
		top := cell.top - s.scroll
		if cell.x0 <= x && x <= cell.x1 && top <= y && y <= top+s.sc.Px(rowH) {
			return k
		}
	}
	return -1
}

// paintToggle 一行开关：标签在左，右边是一个带圆钮的开关。
func (s *Settings) paintToggle(c *win32.Canvas, T *theme.Palette, idx int, it *item, r *[4]int) {
	sc := s.sc
	if it.glow > 0.02 {
		c.FillRoundRect(r[0]-sc.Px(theme.PadS), r[1], r[2]-r[0]+2*sc.Px(theme.PadS), r[3]-r[1], sc.Px(6), scaleAlpha(T.Hover, it.glow))
	}
	w, h, inset := sc.Px(40), sc.Px(22), sc.Px(2)
	x, y := r[2]-w, r[1]+(r[3]-r[1]-h)/2
	if s.focused(idx) {
		s.focusRing(c, T, [4]int{x, y, r[2], y + h}, h/2, T.Card)
	}
	f := sc.Font(theme.SizeBody, false)
	c.Text(it.text, f, T.Text, r[0], r[1]+(r[3]-r[1]-f.LineH())/2)

	c.FillRoundRect(x, y, w, h, h/2, theme.Mix(T.ToggleOff, T.Accent, float64(it.knob)))
	d := h - 2*inset
	kx := float32(x+inset) + it.knob*float32(w-2*inset-d)
	// 钮底下一点阴影，才有浮在轨道上的感觉
	c.FillRoundRect(int(kx), y+inset+sc.Px(1), d, d, d/2, win32.RGBA(0, 0, 0, 38))
	c.FillRoundRect(int(kx), y+inset, d, d, d/2, win32.RGB(255, 255, 255))
}

// paintEdit 输入框：圆角的框，有焦点时描强调色。真正的编辑框子控件缩在框里面。
func (s *Settings) paintEdit(c *win32.Canvas, T *theme.Palette, idx int, it *item, r *[4]int) {
	sc := s.sc
	f := sc.Font(theme.SizeBody, false)
	focused := s.focusEdit != 0 && s.focusEdit == s.edits[it.group]
	// 有焦点：一圈 2 像素的强调色边（只此一圈，外面不再套环）；平时 1 像素灰边，悬停深一点
	border, width := T.Stroke, 1
	if focused {
		border, width = T.AccentInk, 2
	} else if s.hover == idx && it.glow > 0.02 {
		border = theme.Mix(T.Stroke, T.Text, float64(it.glow)*0.35)
	}
	c.RoundRect(r[0], r[1], r[2]-r[0], r[3]-r[1], sc.Px(theme.RadiusControl), width, border, T.Field)
	h := s.edits[it.group]
	x0, y0, _, _ := s.editInner(it)
	if h == 0 { // 子控件还没建的时候（导出预览图）把内容直接画出来，看着是个完整的页面
		if v := s.fieldText(it.group, it.mask); v != "" {
			c.Text(v, f, T.Text, x0, y0)
			return
		}
	}
	if it.hint != "" && h != s.focusEdit && s.fieldEmpty(it.group, h) {
		c.Text(it.hint, f, T.Text3, x0, y0)
	}
}

// fieldEmpty 这个输入框是不是空的（以子控件里现在的文字为准）。
func (s *Settings) fieldEmpty(key string, h win32.HWND) bool {
	if h != 0 {
		return strings.TrimSpace(win32.GetControlText(h)) == ""
	}
	return strings.TrimSpace(s.texts[key]) == ""
}

// fieldText 输入框里的文字；密码框显示成一串圆点。
func (s *Settings) fieldText(key string, mask bool) string {
	v := s.texts[key]
	if !mask || v == "" {
		return v
	}
	return strings.Repeat("•", min(len([]rune(v)), 20))
}

// paintKeys 一条快捷键：几个键帽，后面是说明。
func (s *Settings) paintKeys(c *win32.Canvas, T *theme.Palette, it *item, r *[4]int) {
	sc := s.sc
	f, fk := sc.Font(theme.SizeBody, false), sc.Font(theme.SizeMeta, false)
	x, h := r[0], sc.Px(22)
	y := r[1] + (r[3]-r[1]-h)/2
	for i, k := range it.keys {
		if i > 0 {
			c.Text("+", fk, T.Text3, x, y+(h-fk.LineH())/2)
			x += fk.Width("+") + sc.Px(6)
		}
		w := fk.Width(k) + 2*sc.Px(7)
		key := theme.Blend(T.Card, T.Inset)
		c.RoundRect(x, y, w, h, sc.Px(5), 1, theme.Mix(key, T.Text, 0.2), key)
		c.TextCenter(k, fk, T.Text, x, y, w, h)
		x += w + sc.Px(6)
	}
	c.Text(it.text, f, T.Text2, r[0]+sc.Px(keyColW), r[1]+(r[3]-r[1]-f.LineH())/2)
}

func (s *Settings) paintBtn(c *win32.Canvas, T *theme.Palette, idx int, footY int) {
	sc := s.sc
	b := &s.buttons[idx]
	r := [4]int{b.rect[0], b.rect[1] + footY, b.rect[2], b.rect[3] + footY}
	x, y, w, h := r[0], r[1], r[2]-r[0], r[3]-r[1]
	radius := sc.Px(theme.RadiusControl)
	if s.focusedButton(idx) {
		s.focusRing(c, T, b.rect, radius, T.Window)
	}
	var fill, ink win32.Color
	switch b.style {
	case btnSave:
		fill, ink = theme.Mix(T.Accent, T.AccentHover, float64(q(b.glow))), T.OnAccent
	case btnCancel:
		ink = T.Text
		c.FillRoundRect(x, y, w, h, radius, theme.Blend(T.Window, T.Hairline))
		x, y, w, h = x+1, y+1, w-2, h-2
		fill = theme.Blend(T.Window, theme.Mix(T.Inset, T.Pressed, float64(q(b.glow))))
	default:
		if b.glow > 0.02 {
			c.FillRoundRect(x, y, w, h, radius, scaleAlpha(T.Danger.WithAlpha(22), b.glow))
		}
		c.TextCenter(b.text, sc.Font(theme.SizeBody, false), theme.Mix(T.Text2, T.Danger, float64(q(b.glow))), r[0], r[1], r[2]-r[0], r[3]-r[1])
		return
	}
	if b.down > 0.02 { // 按下：整体压暗
		fill = theme.Mix(fill, theme.Blend(fill, T.TextDisabled.WithAlpha(60)), float64(q(b.down)))
	}
	c.FillRoundRect(x, y, w, h, radius, fill)
	c.TextCenter(b.text, sc.Font(theme.SizeBody, b.style == btnSave), ink, r[0], r[1], r[2]-r[0], r[3]-r[1])
}

// DumpPNG 把设置页画成一张图（导出预览用）：按全部内容的高度画，不滚动。
func (s *Settings) DumpPNG(path string) error {
	s.load()
	s.layout()
	s.snapAnims()
	s.viewH, s.footY, s.scroll = s.contentH+s.sc.Px(footH), s.contentH, 0
	c := win32.NewCanvas(s.width, s.viewH)
	if c == nil {
		return errNoCanvas
	}
	defer c.Free()
	s.paint(c)
	return saveOpaquePNG(path, c.Pixels(), s.width, s.viewH)
}

// saveOpaquePNG 存一张不透明的图。
//
// 不用 SavePNG：GDI 画抗锯齿文字时会把边缘像素的透明通道写成 0，按透明去解的话字的边缘会全变黑。
// 这些画面上屏时是整块贴过去的、不看透明通道，所以导出时也当它不透明，才和真实显示一致。
func saveOpaquePNG(path string, pixels []uint32, w, h int) error {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, p := range pixels {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = byte(p>>16), byte(p>>8), byte(p), 255
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// ---------------------------------------------------------------- 鼠标和控件消息
// hitAt 点 (x, y)（客户区坐标）落在哪个可点的内容元素上；没有返回 -1。
func (s *Settings) hitAt(x, y int) int {
	if y >= s.footY {
		return -1 // 被底部按钮栏盖住的地方点不到
	}
	for i := range s.items {
		it := &s.items[i]
		if it.kind != itSeg && it.kind != itEdit {
			continue
		}
		r := [4]int{it.rect[0], it.rect[1] - s.scroll, it.rect[2], it.rect[3] - s.scroll}
		if PointIn(&r, x, y) {
			return i
		}
	}
	return -1
}

// buttonAt 点 (x, y) 落在底部按钮栏的哪个按钮上；没有返回 -1。
func (s *Settings) buttonAt(x, y int) int {
	for i := range s.buttons {
		r := [4]int{s.buttons[i].rect[0], s.buttons[i].rect[1] + s.footY, s.buttons[i].rect[2], s.buttons[i].rect[3] + s.footY}
		if PointIn(&r, x, y) {
			return i
		}
	}
	return -1
}

func (s *Settings) mouseDown(x, y int, button int) {
	if button != win32.ButtonLeft {
		return
	}
	s.kbFocus = false // 鼠标点的，不画焦点环
	if b := s.buttonAt(x, y); b >= 0 {
		s.pressed = b // 按下只画按下的样子，松开时还在按钮上才触发
		s.redraw()
		return
	}
	idx := s.hitAt(x, y)
	if idx < 0 {
		return
	}
	it := &s.items[idx]
	switch it.kind {
	case itSeg:
		if k := s.cellAt(it, x, y); k >= 0 {
			s.setChip(it.group, it.cells[k].name)
			s.focusItem(idx)
		}
	case itToggle:
		s.flip(it.group)
		s.focusItem(idx)
	case itEdit:
		s.focusItem(idx) // 空着的输入框子控件是藏着的，点进来要先把它亮出来、给焦点
	}
	s.redraw()
}

// focusItem 焦点挪到第 idx 个内容元素上（鼠标点了它，键盘就从这儿接着走）。
func (s *Settings) focusItem(idx int) {
	for i, st := range s.stops {
		if st.item == idx {
			s.setFocus(i)
			return
		}
	}
}

func (s *Settings) mouseUp(x, y int, _ int) {
	if s.pressed < 0 {
		return
	}
	b := s.pressed
	s.pressed = -1
	if s.buttonAt(x, y) == b {
		s.perform(s.buttons[b].style)
	}
	s.redraw()
}

func (s *Settings) mouseMove(x, y int) {
	idx, cell, b := s.hitAt(x, y), -1, s.buttonAt(x, y)
	if idx >= 0 && s.items[idx].kind == itSeg {
		cell = s.cellAt(&s.items[idx], x, y)
	}
	if idx != s.hover || cell != s.hoverC || b != s.hoverB {
		s.hover, s.hoverC, s.hoverB = idx, cell, b
		s.redraw()
	}
	if idx >= 0 || b >= 0 {
		s.win.SetCursor(win32.IDC_HAND)
	} else {
		s.win.SetCursor(win32.IDC_ARROW)
	}
}

func (s *Settings) mouseLeave() {
	s.hover, s.hoverC, s.hoverB = -1, -1, -1
	s.redraw()
}

// ctlColor 给编辑框配上色：和画出来的框同一个底色，正文色。
func (s *Settings) ctlColor(dc win32.HDC, _ win32.HWND) win32.HBRUSH {
	T := theme.Current()
	win32.SetTextColors(dc, T.Text, T.Field)
	return s.brush
}

// command 编辑框的焦点变化：有焦点的框用强调色描边。
func (s *Settings) command(child win32.HWND, code uint32) {
	switch code {
	case win32.EN_SETFOCUS:
		s.focusEdit = child
		s.focusEditStop(child)
		s.win.Invalidate()
	case win32.EN_KILLFOCUS:
		if s.focusEdit == child {
			s.focusEdit = 0
		}
		if win32.GetControlText(child) == "" {
			win32.ShowControl(child, false) // 空着离开：藏起来，露出提示语
		}
		s.win.Invalidate()
	case win32.EN_CHANGE:
		// 输入框里的文字变了：藏着的那个（提示语）要跟着文字有没有出现
		if s.focusEdit != child && win32.GetControlText(child) == "" {
			win32.ShowControl(child, false)
		}
		s.win.Invalidate()
	}
}

// focusEditStop 焦点落在某个输入框里（比如鼠标点的）：Tab 的顺序也挪到它这儿。
func (s *Settings) focusEditStop(child win32.HWND) {
	for i, st := range s.stops {
		if it := s.stopItem(st); it != nil && it.kind == itEdit && s.edits[it.group] == child {
			s.focusStop = i
			return
		}
	}
}
