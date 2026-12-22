package translate

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"huaci/internal/config"
)

// 与 Python 版的对拍：testdata/lang_py.json 是用 Python 版（translate.py）对同一批输入算出来的结果，
// 由 tools 里的一段一次性脚本生成。语言判断、单词判定、分块这些纯逻辑必须和 Python 版一致。
type pyGolden struct {
	Script [][2]string `json:"script"` // [文本, script_of]
	Word   [][2]any    `json:"word"`   // [文本, is_word_like]
	Pick   [][2]any    `json:"pick"`   // [文本, [src, target]]
	Same   [][3]any    `json:"same"`   // [原文, 译文, looks_untranslated]
	Chunks [][3]any    `json:"chunks"` // [文本, size, [块...]]
}

func loadGolden(t *testing.T) pyGolden {
	t.Helper()
	raw, err := os.ReadFile("testdata/lang_py.json")
	if err != nil {
		t.Fatal(err)
	}
	var g pyGolden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestParityScriptOf(t *testing.T) {
	for _, c := range loadGolden(t).Script {
		if got := ScriptOf(c[0]); got != c[1] {
			t.Errorf("ScriptOf(%q) = %q，Python 版是 %q", c[0], got, c[1])
		}
	}
}

func TestParityIsWordLike(t *testing.T) {
	for _, c := range loadGolden(t).Word {
		want := c[1] == true
		if got := IsWordLike(c[0].(string)); got != want {
			t.Errorf("IsWordLike(%q) = %v，Python 版是 %v", c[0], got, want)
		}
	}
}

func TestParityPickTargets(t *testing.T) {
	g := loadGolden(t)
	configs := []config.Config{
		{Target: "zh-CN", AutoSwap: true},
		{Target: "zh-CN", AutoSwap: false},
		{Target: "ja", AutoSwap: true},
	}
	if len(g.Pick) != len(g.Script)*len(configs) {
		t.Fatalf("黄金数据条数不对：%d", len(g.Pick))
	}
	for i, c := range g.Pick {
		var want []string
		raw, _ := json.Marshal(c[1])
		if err := json.Unmarshal(raw, &want); err != nil || len(want) != 2 {
			t.Fatalf("黄金数据格式不对：%v", c[1])
		}
		cfg := configs[i%len(configs)]
		src, target := PickTargets(c[0].(string), cfg)
		if src != want[0] || target != want[1] {
			t.Errorf("PickTargets(%q, %+v) = (%q, %q)，Python 版是 (%q, %q)", c[0], cfg, src, target, want[0], want[1])
		}
	}
}

func TestParityLooksUntranslated(t *testing.T) {
	for _, c := range loadGolden(t).Same {
		src, out := c[0].(string), c[1].(string)
		want := c[2] == true
		if got := LooksUntranslated(src, out); got != want {
			t.Errorf("LooksUntranslated(%q, %q) = %v，Python 版是 %v", src, out, got, want)
		}
	}
}

func TestParityChunks(t *testing.T) {
	for _, c := range loadGolden(t).Chunks {
		text, size := c[0].(string), int(c[1].(float64))
		var want []string
		raw, _ := json.Marshal(c[2])
		json.Unmarshal(raw, &want)
		got := Chunks(text, size)
		if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Errorf("Chunks(%q, %d) 切法与 Python 版不同\n go: %q\n py: %q", text, size, got, want)
		}
	}
}
