package config

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func write(t *testing.T, s string) {
	t.Helper()
	if err := os.WriteFile(Path(), []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// 手改配置时把类型写错（tray 写成 1）：只有那一项回落默认，其余的照常读进来；原文件备份一份。
func TestLoadBadTypeKeepsOtherKeys(t *testing.T) {
	SetDir(t.TempDir())
	defer SetDir("")
	write(t, `{"provider": "llm", "tray": 1, "llm": {"api_key": "sk-test", "model": "m1"}, "aliyun": {"access_key_id": "ak"}}`)
	cfg, err := Load()
	if err == nil {
		t.Fatal("类型不对应该报错")
	}
	if cfg.Provider != "llm" || cfg.LLM.APIKey != "sk-test" || cfg.LLM.Model != "m1" || cfg.Aliyun.AccessKeyID != "ak" {
		t.Errorf("写错的那一项之外的键要照常读进来，实际 %+v", cfg)
	}
	if cfg.Tray != Defaults().Tray {
		t.Errorf("写错的那一项应该回落默认值，实际 tray=%v", cfg.Tray)
	}
	if !exists(Path() + ".bad") {
		t.Error("原文件应该备份成 config.json.bad")
	}
	if LoadNotice() == "" || LoadError() == nil {
		t.Error("应该有给用户看的说明")
	}
	if err := Save(cfg); err != nil {
		t.Errorf("备份之后应该能正常保存：%v", err)
	}
	if !exists(Path()) {
		t.Error("保存后应该有新的 config.json")
	}
}

// 本版本不认识的顶层键写回时要原样带上。
func TestSaveKeepsUnknownKeys(t *testing.T) {
	SetDir(t.TempDir())
	defer SetDir("")
	write(t, `{"provider": "aliyun", "future_key": {"a": [1, 2], "b": "x"}, "another": "y"}`)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(Path())
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("写出来的不是合法 JSON：%v\n%s", err, raw)
	}
	var compact bytes.Buffer
	_ = json.Compact(&compact, []byte(got["future_key"]))
	if compact.String() != `{"a":[1,2],"b":"x"}` || string(got["another"]) != `"y"` {
		t.Errorf("不认识的键丢了：%s", raw)
	}
	var back Config
	if json.Unmarshal(raw, &back) != nil || back.Provider != "aliyun" {
		t.Errorf("认识的键要照常写回：%s", raw)
	}
	// 接上去的键缩进要像样：每行都是偶数个空格开头，不能多出一行只有逗号的
	for i, line := range strings.Split(string(raw), "\n") {
		if n := len(line) - len(strings.TrimLeft(line, " ")); n%2 != 0 || strings.TrimSpace(line) == "," {
			t.Errorf("第 %d 行的格式不对：%q", i+1, line)
		}
	}
}

// 原文件读不出来（被占着、没权限）：这次用默认值，但不能拿默认值把它盖掉。
func TestUnreadableConfigIsNotOverwritten(t *testing.T) {
	SetDir(t.TempDir())
	defer SetDir("")
	if err := os.Mkdir(Path(), 0o755); err != nil { // 用一个同名目录冒充读不出来的文件
		t.Fatal(err)
	}
	cfg, err := Load()
	if err == nil {
		t.Fatal("读不出来应该报错")
	}
	if cfg != Defaults() {
		t.Error("读不出来时应该用默认值")
	}
	if err := Save(Defaults()); err == nil {
		t.Error("读不出来的时候不该写回")
	}
	if notice := LoadNotice(); notice == "" || !contains(notice, "没有改动") {
		t.Errorf("说明应该告诉用户原文件没动，实际 %q", notice)
	}

	// 下一次能正常读了，写回也就恢复
	if err := os.Remove(Path()); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	if err := Save(Defaults()); err != nil {
		t.Errorf("恢复正常后应该能保存：%v", err)
	}
	if !exists(Path()) {
		t.Error("保存之后应该有文件")
	}
	if _, err := Load(); err != nil {
		t.Errorf("读刚写出来的配置不该报错：%v", err)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
