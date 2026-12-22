package translate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"huaci/internal/httpx"
)

// UA 浏览器 UA（同 Python 版）。
const UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Client 所有引擎共用的 HTTP 客户端。
var Client = httpx.New()

// 各引擎的超时（同 Python 版）
const (
	googleTimeout   = 8 * time.Second
	mymemoryTimeout = 8 * time.Second
	aliyunTimeout   = 8 * time.Second
	llmTimeout      = 30 * time.Second
	visionTimeout   = 60 * time.Second
)

// maxInput 输入上限（字符数），超过就截断。
const maxInput = 6000

var errHTTP = errors.New("HTTPError")

type httpStatusError struct{ code int }

func (e *httpStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.code) }

// Is 让 errors.Is(err, errHTTP) 成立。
func (e *httpStatusError) Is(target error) bool { return target == errHTTP }

// errName 把 Go 的网络错误归类成 Python requests 的异常类名，报错文案与 Python 版一致。
func errName(err error) string {
	switch {
	case errors.Is(err, errHTTP):
		return "HTTPError"
	case errors.Is(err, context.DeadlineExceeded):
		return "ReadTimeout"
	default:
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return "ReadTimeout"
		}
	}
	return "ConnectionError"
}

// getRaw 发 GET，返回状态码和正文。
func getRaw(u string, timeout time.Duration) (int, []byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, err
	}
	return doRaw(req, timeout)
}

// postJSON 发 JSON POST，返回状态码和正文。
func postJSON(u string, body []byte, headers map[string]string, timeout time.Duration) (int, []byte, error) {
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return doRaw(req, timeout)
}

// postForm 发表单 POST，返回状态码和正文。
func postForm(u string, form url.Values, timeout time.Duration) (int, []byte, error) {
	req, err := http.NewRequest(http.MethodPost, u, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return doRaw(req, timeout)
}

func doRaw(req *http.Request, timeout time.Duration) (int, []byte, error) {
	req.Header.Set("User-Agent", UA)
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	// 超时分两段：等响应头一段，读响应体再给一段。大模型是算完了才回响应头、正文紧接着一口气来；
	// 只给总时长的话，回得慢一点的模型刚要吐正文就被掐了（Python 的 timeout 是"两次收到数据之间"的间隔，没这个问题）。
	timedOut := &atomic.Bool{}
	timer := time.AfterFunc(timeout, func() {
		timedOut.Store(true)
		cancel()
	})
	defer timer.Stop()
	resp, err := Client.Do(req.WithContext(ctx))
	if err != nil {
		if timedOut.Load() || errors.Is(err, context.DeadlineExceeded) {
			return 0, nil, context.DeadlineExceeded
		}
		return 0, nil, err
	}
	defer resp.Body.Close()
	if !timer.Stop() && timedOut.Load() { // 响应头刚到就超时了
		return resp.StatusCode, nil, context.DeadlineExceeded
	}
	timer.Reset(timeout)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		if timedOut.Load() {
			return resp.StatusCode, nil, context.DeadlineExceeded
		}
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, body, nil
}

// mustGet 发 GET，要求 200。
func mustGet(u string, timeout time.Duration) ([]byte, error) {
	code, body, err := getRaw(u, timeout)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		return nil, &httpStatusError{code: code}
	}
	return body, nil
}

// firstChars 取前 n 个字符（Python 的 s[:n]）。
func firstChars(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
