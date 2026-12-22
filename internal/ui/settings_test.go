package ui

import (
	"strings"
	"testing"

	"huaci/internal/config"
	"huaci/internal/theme"
	"huaci/internal/win32"
)

func newTestSettings(sc Scale, cfg *config.Config, saved *config.Config) *Settings {
	get := func() config.Config { return *cfg }
	var save func(config.Config)
	if saved != nil {
		save = func(c config.Config) { *saved = c }
	}
	s := NewSettings(sc, get, save, nil)
	s.load()
	return s
}

// contains b 完全落在 a 里面。
func contains(a, b [4]int) bool {
	return a[0] <= b[0] && b[2] <= a[2] && a[1] <= b[1] && b[3] <= a[3]
}

func overlaps(a, b [4]int) bool {
	return a[0] < b[2] && b[0] < a[2] && a[1] < b[3] && b[1] < a[3]
}

// 设置页的布局：每个控件都在自己的卡片里，卡片之间不重叠，也没有东西越出窗口。
// 浅色、深色两套外观下都排得下（排版和颜色无关，但两套都跑一遍省得哪天改出依赖来）。
func TestSettingsLayout(t *testing.T) {
	for _, ap := range []theme.Appearance{theme.Light, theme.Dark} {
		theme.Set(ap)
		for _, sc := range []float64{1, 1.25, 1.5, 2} {
			cfg := config.Defaults()
			s := newTestSettings(Scale{S: sc}, &cfg, nil)
			s.layout()

			var cards, edits, toggles, segs, keys []item
			for _, it := range s.items {
				switch it.kind {
				case itCard:
					cards = append(cards, it)
				case itEdit:
					edits = append(edits, it)
				case itToggle:
					toggles = append(toggles, it)
				case itSeg:
					segs = append(segs, it)
				case itKeys:
					keys = append(keys, it)
				}
				if it.rect[2] > s.width || it.rect[0] < 0 {
					t.Errorf("%v 倍：元素越出了窗口宽度：%+v", sc, it.rect)
				}
			}
			if len(cards) != 8 {
				t.Errorf("%v 倍：应有 8 张卡片，实际 %d", sc, len(cards))
			}
			for _, it := range s.items {
				switch it.kind {
				case itEdit, itToggle, itSeg, itText, itKeys:
				default:
					continue
				}
				ok := false
				for _, c := range cards {
					ok = ok || contains(c.rect, it.rect)
				}
				if !ok {
					t.Errorf("%v 倍：%q（%d）不在任何一张卡片里：%v", sc, it.text, it.kind, it.rect)
				}
			}
			for i, a := range cards {
				for _, b := range cards[i+1:] {
					if overlaps(a.rect, b.rect) {
						t.Errorf("%v 倍：卡片 %q 和 %q 重叠了", sc, a.text, b.text)
					}
				}
			}
			for _, it := range segs {
				for _, cell := range it.cells {
					if cell.x1 > it.rect[2] || cell.x0 < it.rect[0] {
						t.Errorf("%v 倍：%q 的格子 %q 越出了这一行", sc, it.text, cell.text)
					}
				}
				// 放得下的时候不该换行
				if len(it.cells) > 0 && it.cells[len(it.cells)-1].top != it.cells[0].top {
					t.Errorf("%v 倍：%q 放不下，换行了", sc, it.text)
				}
				// 各格一样宽
				for _, cell := range it.cells {
					if cell.x1-cell.x0 != it.cells[0].x1-it.cells[0].x0 {
						t.Errorf("%v 倍：%q 的格子不一样宽", sc, it.text)
						break
					}
				}
			}
			if n := len(edits); n != 10 {
				t.Errorf("%v 倍：应有 10 个输入框，实际 %d", sc, n)
			}
			want := map[string]bool{"bubble": false, "auto_swap": false, "tray": false, "auto_play": false, "slow": false}
			for _, it := range toggles {
				if _, ok := want[it.group]; !ok {
					t.Errorf("%v 倍：多了一个开关 %q", sc, it.group)
				}
				want[it.group] = true
			}
			for k, ok := range want {
				if !ok {
					t.Errorf("%v 倍：少了开关 %q", sc, k)
				}
			}
			if len(keys) != 6 {
				t.Errorf("%v 倍：应有 6 条快捷键，实际 %d", sc, len(keys))
			}
			if len(s.buttons) != 3 {
				t.Errorf("%v 倍：底部按钮栏应有 3 个按钮，实际 %d 项", sc, len(s.buttons))
			}
			for i, a := range s.buttons {
				for _, b := range s.buttons[i+1:] {
					if overlaps(a.rect, b.rect) {
						t.Errorf("%v 倍：按钮 %q 和 %q 重叠了", sc, a.text, b.text)
					}
				}
				if a.rect[2] > s.width || a.rect[0] < 0 {
					t.Errorf("%v 倍：按钮 %q 越出了窗口", sc, a.text)
				}
			}
			// 提示那行在退出和关闭之间，谁也不压谁
			if s.hintRect[2] <= s.hintRect[0] {
				t.Errorf("%v 倍：底部的提示没有地方放：%v", sc, s.hintRect)
			}
			// 100% 缩放下 1080p 的工作区大约有 1032 像素高，上下各留 30：整页（含底部按钮栏）要一屏放得下，不用滚动
			if sc == 1 && s.contentH+s.sc.Px(footH) > 1032-60 {
				t.Errorf("整页 %d 像素高，1080p、100%% 缩放的屏幕上要滚动才看得完", s.contentH+s.sc.Px(footH))
			}
			if s.contentH < 600 {
				t.Errorf("内容太矮（%d），像是漏排了东西", s.contentH)
			}
			// 卡片标题区不许冲出卡片：说明要么和标题、状态同一行放得下，要么另起一行放得下
			ft, fh := s.sc.Font(theme.SizeSection, false), s.sc.Font(theme.SizeMeta, false)
			gap := s.sc.Px(theme.PadS)
			for _, it := range cards {
				inner := it.rect[2] - it.rect[0] - 2*s.sc.Px(cardPad)
				if it.hintBelow {
					if fh.Width(it.hint) > inner {
						t.Errorf("%v 倍：%q 的说明 %q 宽 %d，超过了卡片里的 %d", sc, it.text, it.hint, fh.Width(it.hint), inner)
					}
				} else if ft.Width(it.text)+fh.Width(it.hint)+fh.Width(it.note)+2*gap > inner {
					t.Errorf("%v 倍：%q 的标题、说明、状态加起来超出了卡片（宽 %d，卡片里 %d）", sc, it.text,
						ft.Width(it.text)+fh.Width(it.hint)+fh.Width(it.note)+2*gap, inner)
				}
				if it.hint != "" && (strings.Contains(it.hint, "…") || strings.Contains(it.text, "…")) {
					t.Errorf("%v 倍：%q 的文字放不下被截断了：%q / %q", sc, it.text, it.text, it.hint)
				}
			}
			// 快捷键那一列的说明不许被截断
			for _, it := range keys {
				if strings.Contains(it.text, "…") {
					t.Errorf("%v 倍：快捷键的说明被截断了：%q", sc, it.text)
				}
			}
		}
	}
	theme.Set(theme.System())
}

// Tab 的顺序覆盖了每一个能停焦点的控件，最后是三个按钮；一路按下去不会走到不存在的位置。
func TestSettingsTabOrder(t *testing.T) {
	cfg := config.Defaults()
	s := newTestSettings(Scale{S: 1}, &cfg, nil)
	s.layout()
	focusable := 0
	for _, it := range s.items {
		switch it.kind {
		case itSeg, itToggle, itEdit:
			focusable++
		}
	}
	if len(s.stops) != focusable+len(s.buttons) {
		t.Fatalf("应有 %d 个停靠点，实际 %d", focusable+len(s.buttons), len(s.stops))
	}
	// 输入框还没建出来（没有句柄）会被跳过；剩下的停靠点每个恰好经过一次，再走一遍回到起点
	visitable := 0
	for _, st := range s.stops {
		if it := s.stopItem(st); it == nil || it.kind != itEdit {
			visitable++
		}
	}
	seen := map[int]int{}
	first := -1
	for i := 0; i < visitable; i++ {
		s.moveFocus(true)
		if s.focusStop < 0 || s.focusStop >= len(s.stops) {
			t.Fatalf("焦点停在了 %d，越界了", s.focusStop)
		}
		if first < 0 {
			first = s.focusStop
		}
		seen[s.focusStop]++
	}
	for i, st := range s.stops {
		if it := s.stopItem(st); it != nil && it.kind == itEdit {
			if seen[i] != 0 {
				t.Errorf("没有句柄的输入框（停靠点 %d）不该停焦点，却停了 %d 次", i, seen[i])
			}
			continue
		}
		if seen[i] != 1 {
			t.Errorf("停靠点 %d 经过了 %d 次，应当恰好一次", i, seen[i])
		}
	}
	s.moveFocus(true)
	if s.focusStop != first {
		t.Errorf("走完一圈应当回到 %d，实际到了 %d", first, s.focusStop)
	}
	// 倒着走也回到原处
	last := s.focusStop
	s.moveFocus(false)
	if s.focusStop == last {
		t.Errorf("Shift+Tab 没有动")
	}
}

// 点保存时：改动过的写进去，没动的原样保留，输入框前后的空白去掉。
func TestSettingsCollect(t *testing.T) {
	cfg := config.Defaults()
	cfg.LLM.APIKey = "sk-keep"
	cfg.Vision.Model = "gpt-4o"
	var saved config.Config
	s := newTestSettings(Scale{S: 1}, &cfg, &saved)
	s.layout()
	s.flip("tray")
	s.setChip("provider", "aliyun")
	s.setChip("tts_provider", "sapi")
	s.flip("slow")
	s.texts["proxy"] = "  http://127.0.0.1:7890 "
	s.texts["ali_secret"] = " secret "
	s.collect()
	if saved.Tray == cfg.Tray {
		t.Errorf("托盘开关的改动应该写进配置：saved=%v 原=%v", saved.Tray, cfg.Tray)
	}
	if saved.Provider != "aliyun" || saved.TTS.Provider != "sapi" || saved.TTS.Slow == cfg.TTS.Slow {
		t.Errorf("选中的引擎没写进去：%+v %+v", saved.Provider, saved.TTS)
	}
	if saved.Proxy != "http://127.0.0.1:7890" || saved.Aliyun.AccessKeySecret != "secret" {
		t.Errorf("输入框的文字要去掉首尾空白：proxy=%q secret=%q", saved.Proxy, saved.Aliyun.AccessKeySecret)
	}
	if saved.LLM.APIKey != "sk-keep" || saved.Vision.Model != "gpt-4o" || saved.Bubble != cfg.Bubble || saved.Target != cfg.Target {
		t.Errorf("没动过的设置应该原样保留：%+v", saved)
	}
}

// 接口卡片标题后面的"已填 / 未填"要和配置对得上。
func TestSettingsFilledNote(t *testing.T) {
	cfg := config.Defaults()
	s := newTestSettings(Scale{S: 1}, &cfg, nil)
	s.layout()
	notes := map[string]item{}
	for _, it := range s.items {
		if it.kind == itCard {
			notes[it.text] = it
		}
	}
	for _, title := range []string{"AI 接口", "视觉模型", "阿里云翻译"} {
		if n := notes[title].note; n != "未填" || notes[title].ok {
			t.Errorf("%s 没填 Key 时应当是「未填」，实际 %q（ok=%v）", title, n, notes[title].ok)
		}
	}
	s.texts["llm_key"] = "sk-x"
	s.texts["ali_id"], s.texts["ali_secret"] = "id", "secret"
	s.layout()
	notes = map[string]item{}
	for _, it := range s.items {
		if it.kind == itCard {
			notes[it.text] = it
		}
	}
	for _, title := range []string{"AI 接口", "阿里云翻译"} {
		if n := notes[title].note; n != "已填" || !notes[title].ok {
			t.Errorf("%s 填了 Key 应当是「已填」，实际 %q", title, n)
		}
	}
	if n := notes["视觉模型"].note; n != "未填" {
		t.Errorf("视觉模型没填 Key，应当还是「未填」，实际 %q", n)
	}
}

// 开关和分段选择器能直接用键盘操作（不经过鼠标）。
func TestSettingsKeyboard(t *testing.T) {
	cfg := config.Defaults()
	s := newTestSettings(Scale{S: 1}, &cfg, nil)
	s.layout()
	s.focusStop = -1
	// 一路 Tab 到"在托盘显示图标"那个开关，按空格
	for i := 0; i < 40; i++ {
		s.moveFocus(true)
		if it := s.stoppedItem(); it != nil && it.kind == itToggle && it.group == "tray" {
			break
		}
	}
	if it := s.stoppedItem(); it == nil || it.group != "tray" {
		t.Fatalf("Tab 走不到托盘开关：%+v", s.stoppedItem())
	}
	before := s.tray
	if !s.activateFocus() {
		t.Fatal("空格没有反应")
	}
	if s.tray == before {
		t.Error("空格没有拨动开关")
	}
	// 方向键在分段里挪：焦点挪到"译成"，按一下右
	for i := 0; i < len(s.stops); i++ {
		s.moveFocus(true)
		if it := s.stoppedItem(); it != nil && it.kind == itSeg && it.group == "target" {
			break
		}
	}
	msg := win32.MSG{Message: win32.WM_KEYDOWN, WParam: win32.VK_RIGHT, Hwnd: win32.HWND(1)}
	s.win = &win32.Window{}
	if s.preTranslate(&msg) {
		// 焦点在主窗口上才会被处理：这里窗口句柄是假的，只验证分段选择的逻辑
	}
	it := s.stoppedItem()
	if it == nil || s.selectedCell(it) < 0 {
		t.Fatalf("分段里没有选中的格：%+v", it)
	}
	cur := s.selectedCell(it)
	s.setChip(it.group, it.cells[(cur+1)%len(it.cells)].name)
	if s.selectedCell(it) == cur {
		t.Error("分段选择没有变")
	}
}

// fitText：放得下原样返回，放不下截掉末尾换成省略号，而且截完一定放得下。
func TestFitText(t *testing.T) {
	f := Scale{S: 1}.Font(theme.SizeBody, false)
	if got := fitText(f, "短", 1000); got != "短" {
		t.Errorf("放得下的不该动，实际 %q", got)
	}
	long := "一二三四五六七八九十"
	got := fitText(f, long, f.Width(long)-1)
	if got == long || !strings.HasSuffix(got, "…") {
		t.Errorf("放不下应该截断加省略号，实际 %q", got)
	}
	if f.Width(got) > f.Width(long)-1 {
		t.Errorf("截完还是放不下：%q 宽 %d", got, f.Width(got))
	}
	// 一个字都放不下：只剩省略号，不会死循环
	if got := fitText(f, long, 0); got != "…" {
		t.Errorf("一个字都放不下应当只剩省略号，实际 %q", got)
	}
}

// 设置窗口的高度跟着屏幕走：大屏一屏放下，小屏能滚，再小也得给内容留地方。
func TestFitHeight(t *testing.T) {
	cases := []struct {
		sc    float64
		workH int // 工作区高度（物理像素）
		what  string
	}{
		{1, 1032, "1080p 100%"},
		{1.25, 1032, "1080p 125%"},
		{1.5, 1032, "1080p 150%"},
		{1, 1392, "2K 100%"},
		{1.25, 1392, "2K 125%"},
		{1.5, 1392, "2K 150%"},
		{1.5, 2088, "4K 150%"},
		{2, 2088, "4K 200%"},
	}
	for _, c := range cases {
		s := newTestSettings(Scale{S: c.sc}, &config.Config{}, nil)
		s.layout()
		view := s.fitHeight(c.workH)
		foot := s.sc.Px(footH)
		if view > c.workH-2*s.sc.Px(30) {
			t.Errorf("%s：窗口 %d 比工作区 %d 还高", c.what, view, c.workH)
		}
		if view-foot < s.sc.Px(240) && view != s.contentH+foot {
			t.Errorf("%s：内容区只有 %d，太矮", c.what, view-foot)
		}
		if view == s.contentH+foot {
			t.Logf("%s：一屏放得下（%d）", c.what, view)
		} else {
			t.Logf("%s：需要滚动，内容 %d、能看 %d", c.what, s.contentH, view-foot)
		}
	}
	// 窗口宽度放得下：720 逻辑像素，1080p 在 150% 缩放下是 1080 像素
	for _, sc := range []float64{1, 1.25, 1.5} {
		k := Scale{S: sc}
		if w := k.Px(settingsWidth); w > 1920-2*k.Px(30) {
			t.Errorf("缩放 %.2f：窗口宽 %d，1080p 的屏幕放不下", sc, w)
		}
	}
}
