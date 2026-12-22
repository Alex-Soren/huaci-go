package translate

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"huaci/internal/config"
)

// 阿里云机器翻译（alimt）的 Translate 接口，RPC 风格 + HMAC-SHA1 签名。
//
// 签名算法对照过阿里云官方 Python SDK 的 rpc_signature_composer.py：
// 参数按名字排序 → 每项 percentEncode(k)=percentEncode(v) 用 & 连接 → 整串再 percentEncode 一次
// → StringToSign = "GET&%2F&" + 它 → 以 AccessKeySecret+"&" 为密钥做 HMAC-SHA1 → Base64。
const (
	aliyunVersion   = "2018-10-12"
	aliyunChunkSize = 4500 // 接口上限 5000 字符
	aliyunSuccess   = "200"
)

// DefaultAliyunEndpoint 默认接入点；测试里可以替换 aliyunEndpoint。
const DefaultAliyunEndpoint = "https://mt.aliyuncs.com"

var aliyunEndpoint = DefaultAliyunEndpoint

// AliReady 是否配了阿里云 Key。
func AliReady(cfg config.Config) bool { return cfg.Aliyun.Configured() }

// aliLang 把界面上的语言代码换成阿里云的语言代码。
func aliLang(code string) string {
	switch strings.ToLower(code) {
	case "zh", "zh-cn":
		return "zh"
	case "zh-tw":
		return "zh-tw"
	}
	return strings.ToLower(code)
}

func newNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// aliPercentEncode RFC 3986 严格编码：除 A-Z a-z 0-9 - _ . ~ 之外全部编成 %XX（大写）。
func aliPercentEncode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// aliCanonical 规范化查询串：按参数名排序，percentEncode(k)=percentEncode(v) 用 & 连接。
// aliMaxURL 查询串超过这个长度就改用 POST。
const aliMaxURL = 4000

// aliForm 把参数变成表单体。
func aliForm(params map[string]string) url.Values {
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	return form
}

func aliCanonical(params map[string]string) string {
	names := make([]string, 0, len(params))
	for k := range params {
		names = append(names, k)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, k := range names {
		parts = append(parts, aliPercentEncode(k)+"="+aliPercentEncode(params[k]))
	}
	return strings.Join(parts, "&")
}

// aliSign 计算 RPC 风格签名并写进 params["Signature"]。method 是请求实际用的 HTTP 方法，它参与签名。
func aliSign(params map[string]string, secret, method string) {
	stringToSign := method + "&%2F&" + aliPercentEncode(aliCanonical(params))
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(stringToSign))
	params["Signature"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// aliyun 返回 (译文, 识别到的源语言)。
func aliyun(text, tl string, cfg config.Config) (string, string, error) {
	a := cfg.Aliyun
	endpoint := strings.TrimRight(a.Endpoint, "/")
	if endpoint == "" {
		endpoint = aliyunEndpoint
	}
	var out strings.Builder
	detected := ""
	for _, piece := range Chunks(text, aliyunChunkSize) {
		params := map[string]string{
			"Action":           "TranslateGeneral", // 通用版机器翻译（Translate 是电商领域的，Scene 只收 title/communication 那些）
			"Format":           "JSON",
			"Version":          aliyunVersion,
			"AccessKeyId":      a.AccessKeyID,
			"SignatureMethod":  "HMAC-SHA1",
			"SignatureVersion": "1.0",
			"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
			"SignatureNonce":   newNonce(),
			"FormatType":       "text",
			"SourceLanguage":   "auto",
			"TargetLanguage":   aliLang(tl),
			"SourceText":       piece,
		}
		var status int
		var body []byte
		var err error
		if len(aliCanonical(params)) <= aliMaxURL {
			aliSign(params, a.AccessKeySecret, http.MethodGet)
			status, body, err = getRaw(endpoint+"/?"+aliCanonical(params), aliyunTimeout)
		} else {
			// 长文本的查询串能有几十 KB，走 URL 会被网关拒掉：改用 POST，参数放进表单体，
			// 签名的算法不变（规范化的查询串还是由全部参数组成），只是方法名换成 POST
			aliSign(params, a.AccessKeySecret, http.MethodPost)
			status, body, err = postForm(endpoint+"/", aliForm(params), aliyunTimeout)
		}
		if err != nil {
			return "", "", fmt.Errorf("阿里云接口失败：%s", errName(err))
		}
		t, det, perr := parseAliyun(body)
		if perr != nil {
			if status != http.StatusOK && strings.Contains(perr.Error(), "返回格式异常") {
				return "", "", fmt.Errorf("阿里云接口失败：HTTP %d", status)
			}
			return "", "", perr
		}
		out.WriteString(t)
		if detected == "" {
			detected = det
		}
	}
	return strings.TrimSpace(out.String()), detected, nil
}

// parseAliyun 解析返回。成功时 Code 是 200，Data.Translated 是译文；
// 出错时 Code 是 "10001"、"InvalidAccessKeyId.NotFound" 之类的编码，Message 是说明。
func parseAliyun(body []byte) (out, detected string, err error) {
	var r struct {
		Code    json.RawMessage `json:"Code"`
		Message string          `json:"Message"`
		Data    *struct {
			Translated       *string `json:"Translated"`
			DetectedLanguage *string `json:"DetectedLanguage"`
		} `json:"Data"`
	}
	if json.Unmarshal(body, &r) != nil || len(r.Code) == 0 {
		return "", "", errors.New("阿里云返回格式异常")
	}
	code := strings.Trim(string(r.Code), `"`)
	if code != aliyunSuccess {
		msg := r.Message
		if msg == "" {
			msg = "错误码 " + code
		}
		return "", "", fmt.Errorf("阿里云返回 %s：%s", code, msg)
	}
	if r.Data == nil || r.Data.Translated == nil {
		return "", "", errors.New("阿里云返回格式异常")
	}
	if r.Data.DetectedLanguage != nil {
		detected = *r.Data.DetectedLanguage
	}
	return *r.Data.Translated, detected, nil
}
