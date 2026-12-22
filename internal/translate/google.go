package translate

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// 各引擎的接口地址；测试里可以替换成 httptest 服务。
var (
	googleURL   = "https://translate.googleapis.com/translate_a/single"
	mymemoryURL = "https://api.mymemory.translated.net/get"
)

var errBadFormat = errors.New("返回格式异常")

// google 返回 (译文, 识别到的源语言)。
//
// 走的是免费接口 client=gtx，只带浏览器 UA。3600 字符一块；单块不足 1500 字符用 GET，否则用 POST 表单。
func google(text, tl string) (string, string, error) {
	common := url.Values{"client": {"gtx"}, "sl": {"auto"}, "tl": {tl}, "dt": {"t"}}
	var out strings.Builder
	detected := ""
	for _, piece := range Chunks(text, 3600) {
		var body []byte
		var err error
		if utf8.RuneCountInString(piece) < 1500 {
			q := url.Values{"client": {"gtx"}, "sl": {"auto"}, "tl": {tl}, "dt": {"t"}, "q": {piece}}
			body, err = mustGet(googleURL+"?"+q.Encode(), googleTimeout)
		} else {
			code, b, e := postForm(googleURL+"?"+common.Encode(), url.Values{"q": {piece}}, googleTimeout)
			switch {
			case e != nil:
				err = e
			case code != http.StatusOK:
				err = &httpStatusError{code: code}
			default:
				body = b
			}
		}
		if err != nil {
			return "", "", fmt.Errorf("Google 接口失败：%s", errName(err))
		}
		t, det, perr := parseGoogle(body)
		if perr != nil {
			return "", "", errors.New("Google 返回格式异常")
		}
		out.WriteString(t)
		if detected == "" {
			detected = det
		}
	}
	return strings.TrimSpace(out.String()), detected, nil
}

// parseGoogle 解析 translate_a/single 的返回：
//
//	[[["你好世界","hello world",null,null,10]],null,"en",...]
//
// data[0] 是分段列表，每段第 0 项是译文；data[2] 是识别到的源语言。
func parseGoogle(body []byte) (out, detected string, err error) {
	var data []json.RawMessage
	if json.Unmarshal(body, &data) != nil {
		return "", "", errBadFormat
	}
	if len(data) == 0 {
		return "", "", errBadFormat
	}
	var segs []json.RawMessage
	if string(data[0]) != "null" {
		if json.Unmarshal(data[0], &segs) != nil {
			return "", "", errBadFormat
		}
	}
	var b strings.Builder
	for _, s := range segs {
		var arr []json.RawMessage
		if json.Unmarshal(s, &arr) != nil || len(arr) == 0 {
			continue
		}
		var first *string
		if json.Unmarshal(arr[0], &first) == nil && first != nil {
			b.WriteString(*first)
		}
	}
	if len(data) > 2 {
		var d *string
		if json.Unmarshal(data[2], &d) == nil && d != nil {
			detected = *d
		}
	}
	return b.String(), detected, nil
}
