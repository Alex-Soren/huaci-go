package translate

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// mymemory 返回 (译文, 源语言)。
//
// 这个公共接口没有自动识别语言：源语言靠本地粗判，中日韩之外一律按英文发。480 字符一块。
func mymemory(text, tl string) (string, string, error) {
	src := map[string]string{"zh": "zh-CN", "ja": "ja", "ko": "ko"}[ScriptOf(text)]
	if src == "" {
		src = "en"
	}
	var parts []string
	for _, piece := range Chunks(text, 480) {
		q := url.Values{"q": {piece}, "langpair": {src + "|" + tl}}
		body, err := mustGet(mymemoryURL+"?"+q.Encode(), mymemoryTimeout)
		if err != nil {
			return "", "", fmt.Errorf("MyMemory 失败：%s", errName(err))
		}
		var d struct {
			ResponseData *struct {
				TranslatedText *string `json:"translatedText"`
			} `json:"responseData"`
		}
		if json.Unmarshal(body, &d) != nil {
			return "", "", errors.New("MyMemory 失败：JSONDecodeError")
		}
		if d.ResponseData != nil && d.ResponseData.TranslatedText != nil && *d.ResponseData.TranslatedText != "" {
			parts = append(parts, *d.ResponseData.TranslatedText)
		}
	}
	return strings.TrimSpace(strings.Join(parts, " ")), src, nil
}
