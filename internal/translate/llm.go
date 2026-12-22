package translate

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"huaci/internal/config"
)

// 四套系统提示词，与 Python 版逐字一致。
const (
	SYS_SENTENCE = "你是专业翻译。把用户给的原文翻译成{target}。" +
		"只输出译文本身：不要解释、不要加引号、不要复述原文、不要加前缀。" +
		"保留原文换行与标点风格，专有名词用通行译法，代码/变量名/数学符号保持原样。"
	SYS_OCR = "以下文字由 OCR 从截图中识别，可能有个别字符识别错误（例如 R 认成 A、0 认成 O）。" +
		"请先结合上下文推断并纠正明显的识别错误，再翻译成{target}。" +
		"游戏名、作品名、品牌等专有名词使用通行中文译名。" +
		"只输出译文本身：不要解释、不要加引号、不要复述原文。"
	SYS_AUTO = "你是专业翻译。先判断原文的主要语言：如果是中文，翻译成英文；" +
		"如果是其它语言（日语、韩语、英语等），翻译成简体中文。" +
		"只输出译文本身：不要解释、不要加引号、不要复述原文、不要加前缀。" +
		"保留原文换行与标点风格，专有名词用通行译法，代码/变量名/数学符号保持原样。"
	SYS_WORD = "用户在阅读时划选了一个词或短语。请给出紧凑的词典式解释，用{target}输出：" +
		"若有音标就给出音标；给出词性；2-3 条简明释义；如有常见搭配或一个例句就加一行。" +
		"只输出这些，不要寒暄，不要标题。"
)

func fill(tpl, target string) string { return strings.ReplaceAll(tpl, "{target}", target) }

// llmPrompt 选提示词。
//
// OCR 来源一律用 SYS_OCR：Python 版先 tidy 掉了中文之间的空格，短的中文/日文行会被误判成
// "单词"而走词典提示词，这里修掉。autoDir 时让模型自己判方向：纯汉字的日文在字符层面和中文
// 无法区分，本地方案做不到。
func llmPrompt(text, tl string, autoDir, fromOCR bool) string {
	targetName := LangDisplay(tl)
	switch {
	case fromOCR:
		return fill(SYS_OCR, targetName)
	case autoDir && !IsWordLike(text):
		return SYS_AUTO
	case IsWordLike(text):
		return fill(SYS_WORD, targetName)
	default:
		return fill(SYS_SENTENCE, targetName)
	}
}

// Usage 一次大模型调用的 token 用量。
type Usage struct {
	Prompt     int `json:"prompt"`
	Completion int `json:"completion"`
	Total      int `json:"total"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"` // 字符串，或多模态的分段数组
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content *string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     *int `json:"prompt_tokens"`
		CompletionTokens *int `json:"completion_tokens"`
		TotalTokens      *int `json:"total_tokens"`
	} `json:"usage"`
}

func (r *chatResponse) usage() *Usage {
	if r.Usage == nil {
		return nil
	}
	orZero := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	return &Usage{Prompt: orZero(r.Usage.PromptTokens), Completion: orZero(r.Usage.CompletionTokens), Total: orZero(r.Usage.TotalTokens)}
}

// llm 任意 OpenAI 兼容接口。返回 (内容, "auto", 用量)。
func llm(text, tl string, cfg config.Config, autoDir, fromOCR bool) (string, string, *Usage, error) {
	p := cfg.LLM
	key := strings.TrimSpace(p.APIKey)
	if key == "" {
		return "", "", nil, errors.New("未配置 API Key")
	}
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://api.deepseek.com"
	}
	model := p.Model
	if model == "" {
		model = "deepseek-chat"
	}
	body, err := json.Marshal(chatRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "system", Content: llmPrompt(text, tl, autoDir, fromOCR)},
			{Role: "user", Content: text},
		},
		Temperature: 0.2,
	})
	if err != nil {
		return "", "", nil, err
	}
	code, respBody, err := postJSON(base+"/chat/completions", body,
		map[string]string{"Authorization": "Bearer " + key}, llmTimeout)
	if err != nil {
		return "", "", nil, fmt.Errorf("LLM 接口连不上：%s", errName(err))
	}
	if code != http.StatusOK {
		return "", "", nil, fmt.Errorf("LLM 返回 %d：%s", code, firstChars(string(respBody), 120))
	}
	var resp chatResponse
	if json.Unmarshal(respBody, &resp) != nil || len(resp.Choices) == 0 || resp.Choices[0].Message.Content == nil {
		return "", "", nil, errors.New("LLM 返回格式异常")
	}
	return strings.TrimSpace(*resp.Choices[0].Message.Content), "auto", resp.usage(), nil
}
