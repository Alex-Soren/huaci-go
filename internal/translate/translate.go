// Package translate 翻译引擎（对应 translate.py）。
//
// 四个文字引擎，可切换、可自动兜底：google（免 Key，默认）、aliyun（阿里云机器翻译）、
// llm（任意 OpenAI 兼容接口）、mymemory（免 Key 公共接口，最后兜底）；另外还有视觉模型
// 直接看图翻译。同时负责语言判断、中文→英文自动互换、长文本分块、单词/短语走"词典式"提示词。
package translate

import (
	"strings"

	"huaci/internal/config"
	"huaci/internal/logging"
)

// Result 一次翻译的结果。字段顺序与 Python 版的字典一致。
type Result struct {
	OK        bool    `json:"ok"`
	Text      string  `json:"text,omitempty"`
	Provider  string  `json:"provider,omitempty"`
	Src       string  `json:"src,omitempty"`
	Target    string  `json:"target"`
	Truncated bool    `json:"truncated,omitempty"`
	Same      bool    `json:"same,omitempty"`
	Elapsed   float64 `json:"elapsed,omitempty"`
	Usage     *Usage  `json:"usage,omitempty"`
	Error     string  `json:"error,omitempty"`
}

// 引擎名
const (
	Google   = "google"
	Aliyun   = "aliyun"
	LLM      = "llm"
	MyMemory = "mymemory"
	Vision   = "vision"
)

// Chain 按配置排出要依次尝试的引擎。配了阿里云 Key 时，它排在谷歌之后、MyMemory 之前。
func Chain(cfg config.Config) []string {
	ali := AliReady(cfg)
	switch {
	case strings.EqualFold(cfg.Provider, LLM):
		return withAli([]string{LLM, Google}, ali, MyMemory)
	case strings.EqualFold(cfg.Provider, MyMemory):
		return withAli([]string{MyMemory, Google}, ali)
	case strings.EqualFold(cfg.Provider, Aliyun) && ali:
		return []string{Aliyun, Google, MyMemory}
	default:
		return withAli([]string{Google}, ali, MyMemory)
	}
}

// withAli 在前面几个引擎之后、兜底引擎之前插入阿里云（仅在配了 Key 时）。
func withAli(head []string, ali bool, tail ...string) []string {
	out := append([]string{}, head...)
	if ali {
		out = append(out, Aliyun)
	}
	return append(out, tail...)
}

func autoDirOn(cfg config.Config) bool {
	return cfg.AutoSwap && strings.HasPrefix(cfg.Target, "zh")
}

// Translate 翻译一段文字。fromOCR 为 true 表示文字来自截屏识别（大模型会先纠错再翻译）。
func Translate(text string, cfg config.Config, fromOCR bool) Result {
	text = strings.TrimSpace(text)
	if text == "" {
		return Result{Error: "没有文字可翻译"}
	}
	limited := firstChars(text, maxInput)

	targetCfg := cfg.Target
	if targetCfg == "" {
		targetCfg = "zh-CN"
	}
	autoDir := autoDirOn(cfg)
	srcHint, target := PickTargets(limited, cfg)

	last := ""
	srcForce := ""
	for _, name := range Chain(cfg) {
		var usage *Usage
		var out, det string
		var err error
		switch name {
		case LLM:
			out, det, usage, err = llm(limited, target, cfg, autoDir, fromOCR)
		case Google:
			out, det, err = google(limited, target)
			// Google 会回报检测到的源语言：方向不对就补一次
			if err == nil && autoDir && det != "" {
				want := targetCfg
				if strings.HasPrefix(strings.ToLower(det), "zh") {
					want = "en"
				}
				if want != target {
					out2, det2, err2 := google(limited, want)
					switch {
					case err2 != nil:
						err = err2
					case out2 != "":
						out, det, target = out2, det2, want
					}
				}
			}
		case Aliyun:
			out, det, err = aliyun(limited, target, cfg)
		default:
			out, det, err = mymemory(limited, target)
		}
		if err != nil {
			logging.Debug("翻译引擎 %s 失败：%v", name, err)
			last = err.Error()
			continue
		}
		if out == "" {
			logging.Debug("翻译引擎 %s 返回空结果", name)
			last = name + " 返回空结果"
			continue
		}
		// LLM 自己决定了方向，按输出文字反推真实方向
		if autoDir && name == LLM {
			outIsEn := ScriptOf(out) == "auto"
			if outIsEn {
				target = "en"
			} else {
				target = targetCfg
			}
			if !outIsEn && (srcHint == "zh" || srcHint == "auto") {
				srcForce = "auto" // 模型判定原文不是中文，就别硬写"中文"
			}
		}
		var srcShow string
		switch {
		case srcForce != "":
			srcShow = srcForce
		case det != "" && det != "auto":
			srcShow = det
		case srcHint != "auto":
			srcShow = srcHint
		default:
			srcShow = ScriptOf(limited)
		}
		res := Result{
			OK:        true,
			Text:      out,
			Provider:  name,
			Src:       srcShow,
			Target:    target,
			Truncated: len([]rune(text)) > maxInput,
			Same:      LooksUntranslated(limited, out),
		}
		if usage != nil {
			res.Usage = usage
		}
		return res
	}
	if last == "" {
		last = "翻译失败"
	}
	return Result{Error: last, Target: target}
}

// ProviderLabel 引擎在面板上的显示名。llmModel 是大模型的名字：DeepSeek 显示成 "DeepSeek"，
// 其它模型显示成小写的模型名（与 Python 版一致）。
func ProviderLabel(name, llmModel string) string {
	switch name {
	case Google:
		return "Google"
	case Aliyun:
		return "阿里云"
	case MyMemory:
		return "MyMemory"
	case Vision:
		return "视觉模型"
	case LLM:
		m := strings.ToLower(llmModel)
		if strings.Contains(m, "deepseek") {
			return "DeepSeek"
		}
		if m == "" {
			return "AI"
		}
		return m
	}
	return name
}
