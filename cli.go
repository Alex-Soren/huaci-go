package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"huaci/internal/config"
	"huaci/internal/httpx"
	"huaci/internal/selftest"
	"huaci/internal/translate"
	"huaci/internal/tts"
)

func indexOf(args []string, name string) int {
	for i, a := range args {
		if a == name {
			return i
		}
	}
	return -1
}

// flagValue 取 "--name value" 形式的参数值。
func flagValue(args []string, name string) string {
	if i := indexOf(args, name); i >= 0 && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
		return args[i+1]
	}
	return ""
}

// translateCmd huaci.exe --translate "文本" [--provider 引擎] [--json]。文本省略时从标准输入读。
func translateCmd(args []string) int {
	text := ""
	if i := indexOf(args, "--translate"); i >= 0 && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
		text = args[i+1]
	} else {
		b, _ := io.ReadAll(os.Stdin)
		text = string(b)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		fmt.Println(`用法：huaci.exe --translate "文本" [--provider google|aliyun|llm|mymemory] [--json]`)
		return 2
	}
	cfg, _ := config.Load()
	if v := flagValue(args, "--provider"); v != "" {
		cfg.Provider = v
	}
	httpx.SetManualProxy(cfg.Proxy)

	t0 := time.Now()
	res := translate.Translate(text, cfg, false)
	res.Elapsed = time.Since(t0).Seconds()

	if hasFlag(args, "--json") {
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
	} else if res.OK {
		fmt.Printf("%s → %s  [%s]  %.2fs\n%s\n", translate.LangDisplay(res.Src), translate.LangDisplay(res.Target),
			translate.ProviderLabel(res.Provider, cfg.LLM.Model), res.Elapsed, res.Text)
	} else {
		fmt.Printf("翻译失败：%s  %.2fs\n", res.Error, res.Elapsed)
	}
	if !res.OK {
		return 1
	}
	return 0
}

// 自检里的翻译检查：谷歌必测；配了 Key 的引擎顺带测一下（都很短，几乎不花钱）。
func init() { selftest.Register("翻译", checkTranslate) }

func checkTranslate() (string, bool) {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Sprintf("读不了配置：%v", err), false
	}
	httpx.SetManualProxy(cfg.Proxy)

	var b strings.Builder
	ok := true
	run := func(provider, text string) {
		c := cfg
		c.Provider = provider
		t0 := time.Now()
		res := translate.Translate(text, c, false)
		elapsed := time.Since(t0).Seconds()
		// 标签写实际应答的引擎：默认引擎挂了、被兜底引擎接住时要点出来
		actual := translate.ProviderLabel(res.Provider, c.LLM.Model)
		if res.OK {
			fmt.Fprintf(&b, "%-8s %-14q -> %q  (%s → %s，%.2fs)\n", actual, text, res.Text,
				translate.LangDisplay(res.Src), translate.LangDisplay(res.Target), elapsed)
		} else {
			ok = false
			fmt.Fprintf(&b, "%-8s %-14q -> 失败：%s  (%.2fs)\n", provider, text, res.Error, elapsed)
		}
		if res.OK && res.Provider != provider {
			ok = false
			fmt.Fprintf(&b, "         注意：是兜底引擎 %s 应答的，%s 没通\n", actual, translate.ProviderLabel(provider, c.LLM.Model))
		}
	}
	run("google", "hello world")
	run("google", "photosynthesis")
	if cfg.Aliyun.Configured() {
		run("aliyun", "hello world")
	} else {
		fmt.Fprintf(&b, "%-8s 未配置 Key，跳过\n", "阿里云")
	}
	if cfg.LLM.APIKey != "" {
		run("llm", "photosynthesis")
	} else {
		fmt.Fprintf(&b, "%-8s 未配置 Key，跳过\n", "AI")
	}
	if cfg.Aliyun.Configured() || cfg.LLM.APIKey != "" {
		fmt.Fprintf(&b, "         （配了 Key 的引擎各发了一条很短的请求，只用掉几个 token）\n")
	}
	return strings.TrimRight(b.String(), "\n"), ok
}

// 自检里的朗读检查：谷歌合成一小段（不出声）、列出系统语音。
func init() { selftest.Register("朗读", checkTTS) }

func checkTTS() (string, bool) {
	ok := true
	var b strings.Builder
	googleOK, googleErr, voices := tts.Probe()
	if googleOK {
		b.WriteString("谷歌   合成成功（不出声）\n")
	} else {
		ok = false
		fmt.Fprintf(&b, "谷歌   合成失败：%v\n", googleErr)
	}
	if len(voices) == 0 {
		ok = false
		b.WriteString("本地   系统里没有可用的语音\n")
	} else {
		fmt.Fprintf(&b, "本地   %d 个语音：", len(voices))
		for i, v := range voices {
			if i > 0 {
				b.WriteString("；")
			}
			b.WriteString(v)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n"), ok
}
