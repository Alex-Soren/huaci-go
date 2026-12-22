package config

import (
	"os"
	"strings"
	"testing"
)

func TestDefaultsWhenMissing(t *testing.T) {
	SetDir(t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	d := Defaults()
	if cfg.Provider != d.Provider || cfg.Target != d.Target || !cfg.AutoSwap || cfg.PanelWidth != 460 {
		t.Fatalf("缺省配置不对：%+v", cfg)
	}
	if cfg.LLM.BaseURL != "https://api.deepseek.com" || cfg.Vision.Model != "gpt-4o-mini" || cfg.TTS.Volume != 100 {
		t.Fatalf("嵌套默认值不对：%+v %+v %+v", cfg.LLM, cfg.Vision, cfg.TTS)
	}
	// 没有配置文件时用内置默认值就行，不生成文件：下载下来就能直接用
	if _, err := os.Stat(Path()); !os.IsNotExist(err) {
		t.Error("没有配置文件时不应生成文件")
	}
}

func TestMergeKeepsDefaults(t *testing.T) {
	SetDir(t.TempDir())
	// 只给一部分键：给了的生效（包括 false 和空串），没给的保持默认
	raw := `{"target":"en","auto_swap":false,"bubble":false,"llm":{"api_key":"sk-1"},"vision":{"model":""},"unknown_key":123}`
	if err := os.WriteFile(Path(), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Target != "en" {
		t.Errorf("target 应为 en，实际 %q", cfg.Target)
	}
	if cfg.AutoSwap || cfg.Bubble {
		t.Error("显式给的 false 不应被默认值 true 覆盖")
	}
	if cfg.Provider != "google" {
		t.Errorf("没给的 provider 应保持默认 google，实际 %q", cfg.Provider)
	}
	if cfg.LLM.APIKey != "sk-1" || cfg.LLM.Model != "deepseek-chat" || cfg.LLM.BaseURL != "https://api.deepseek.com" {
		t.Errorf("嵌套对象应只覆盖给出的键，实际 %+v", cfg.LLM)
	}
	if cfg.Vision.Model != "" {
		t.Errorf("显式给的空串应原样保留（保存时才回落默认值），实际 %q", cfg.Vision.Model)
	}
}

func TestBOMAndBrokenFile(t *testing.T) {
	SetDir(t.TempDir())
	// 带 BOM 的文件能读
	os.WriteFile(Path(), append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"target":"ja"}`)...), 0o644)
	if cfg, _ := Load(); cfg.Target != "ja" {
		t.Errorf("带 BOM 的配置应能读出 target=ja，实际 %q", cfg.Target)
	}
	// 坏文件回退默认值
	os.WriteFile(Path(), []byte(`{not json`), 0o644)
	if cfg, _ := Load(); cfg.Target != Defaults().Target {
		t.Errorf("坏文件应回退默认值，实际 target=%q", cfg.Target)
	}
}

func TestSaveFillsDefaultsAndRoundTrips(t *testing.T) {
	SetDir(t.TempDir())
	cfg := Defaults()
	cfg.LLM.BaseURL = "" // 设置窗口里清空了接口地址
	cfg.LLM.APIKey = "k<>&"
	cfg.Target = "ko"
	cfg.Aliyun.AccessKeySecret = "sécret"
	if err := Save(cfg); err != nil {
		t.Fatal(err)
	}
	back, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if back.LLM.BaseURL != "https://api.deepseek.com" {
		t.Errorf("空的接口地址保存时应回落默认值，实际 %q", back.LLM.BaseURL)
	}
	if back.Target != "ko" || back.LLM.APIKey != "k<>&" || back.Aliyun.AccessKeySecret != "sécret" {
		t.Errorf("保存后读回不一致：%+v", back)
	}
	raw, _ := os.ReadFile(Path())
	if strings.Contains(string(raw), `\u00`) {
		t.Error("保存的 json 不应出现 \\u00XX 转义（ensure_ascii=False 的效果）")
	}
	if !strings.Contains(string(raw), `"target": "ko"`) || !strings.Contains(string(raw), "\n  ") {
		t.Error("保存的 json 应是两空格缩进的可读格式")
	}
}

func TestAliyunConfigured(t *testing.T) {
	a := Aliyun{AccessKeyID: "id"}
	if a.Configured() {
		t.Error("只有 ID 没有 Secret 不算配置好")
	}
	a.AccessKeySecret = " "
	if a.Configured() {
		t.Error("Secret 是空白不算配置好")
	}
	a.AccessKeySecret = "s"
	if !a.Configured() {
		t.Error("ID 和 Secret 都有才算配置好")
	}
}
