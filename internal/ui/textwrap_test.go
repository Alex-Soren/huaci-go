package ui

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"huaci/internal/theme"
)

// stubMeasure 固定宽度的假测量：ASCII 6 像素，其它 10 像素。和生成黄金数据的 Python 版一致。
func stubMeasure(s string) float64 {
	sum := 0.0
	for _, r := range s {
		if r < 0x2E80 {
			sum += 6
		} else {
			sum += 10
		}
	}
	return sum
}

// testdata/wrap_py.json 是 Python 版 ui.wrap_text 对同一批输入的输出。
func TestParityWrapText(t *testing.T) {
	raw, err := os.ReadFile("testdata/wrap_py.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases [][]json.RawMessage
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	checked, truncated := 0, 0
	for _, c := range cases {
		var text string
		var width, cap int
		var want []string
		var wantCut bool
		json.Unmarshal(c[0], &text)
		json.Unmarshal(c[1], &width)
		json.Unmarshal(c[2], &cap)
		json.Unmarshal(c[3], &want)
		json.Unmarshal(c[4], &wantCut)
		got, cut := WrapText(text, stubMeasure, width, cap)
		checked++
		if wantCut {
			truncated++
		}
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") || cut != wantCut {
			t.Errorf("WrapText(%q, 宽 %d, 上限 %d)\n go: %q %v\n py: %q %v", text, width, cap, got, cut, want, wantCut)
		}
	}
	if checked != 135 || truncated != 45 {
		t.Errorf("黄金数据条数不对：%d 条 / %d 个截断", checked, truncated)
	}
}

func TestUnits(t *testing.T) {
	got := units("你好 world 一个mixed词 tail")
	want := []string{"你", "好", " ", "world", " ", "一", "个", "mixed", "词", " ", "tail"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("units = %q，应为 %q", got, want)
	}
}

func TestWrapRealFont(t *testing.T) {
	// 用真实字体的宽度量一次，确保每行都不超宽（除悬挂的标点）
	f := NewScale().Font(theme.SizeTranslation, false)
	m := FontMeasure(f)
	lines, cut := WrapText("The quick brown fox jumps over the lazy dog. 敏捷的棕色狐狸跳过了懒惰的狗。", m, 200, 0)
	if cut || len(lines) < 2 {
		t.Fatalf("应折成多行且不截断：%q %v", lines, cut)
	}
	for _, ln := range lines {
		if w := f.Width(ln); w > 200+f.Width("。")+1 {
			t.Errorf("行 %q 宽 %d 超出太多", ln, w)
		}
	}
	// 限 1 行时以省略号结尾
	lines, cut = WrapText("这是一段很长很长很长很长很长很长的中文文本", m, 120, 1)
	if !cut || len(lines) != 1 || !strings.HasSuffix(lines[0], "…") {
		t.Errorf("限 1 行应以省略号结尾：%q %v", lines, cut)
	}
}
