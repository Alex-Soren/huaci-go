// Package httpx 所有网络请求共用的 HTTP 客户端。
//
// 代理优先级：手动配置 > 环境变量（HTTP_PROXY 等）> Windows 系统代理。
package httpx

import (
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"huaci/internal/logging"
	"huaci/internal/sysproxy"
)

var manual atomic.Pointer[string]

// SetManualProxy 设置手动代理地址（空串 = 不用手动代理）。
func SetManualProxy(proxy string) {
	manual.Store(&proxy)
}

// ProxyFunc 按"手动 > 环境变量 > 系统代理"的顺序选代理。本机地址一律直连。
func ProxyFunc(req *http.Request) (*url.URL, error) {
	if isLoopback(req.URL.Hostname()) {
		return nil, nil // 本机的 Ollama、LM Studio 之类不该绕到代理去
	}
	if p := manual.Load(); p != nil && *p != "" {
		return parseProxy(*p)
	}
	if u, err := http.ProxyFromEnvironment(req); err == nil && u != nil {
		return u, nil
	}
	return sysproxy.ForURL(req.URL), nil
}

// isLoopback 主机是不是本机。
func isLoopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// parseProxy 解析手动填的代理地址。没写协议的补上 http://："127.0.0.1:7890" 这种写法很常见，
// 直接交给 url.Parse 会被当成 scheme=127.0.0.1，解析失败之后就被静默忽略了。
func parseProxy(p string) (*url.URL, error) {
	p = strings.TrimSpace(p)
	if !strings.Contains(p, "://") {
		p = "http://" + p
	}
	u, err := url.Parse(p)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("代理地址看不懂：%q（应该像 http://127.0.0.1:7890）", p)
	}
	return u, nil
}

// newTransport 建一个传输层。h2 为 true 时启用 HTTP/2，否则只用 HTTP/1.1。
func newTransport(h2 bool) *http.Transport {
	tr := &http.Transport{
		Proxy:               ProxyFunc,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConns:        8,
		IdleConnTimeout:     60 * time.Second,
		ForceAttemptHTTP2:   h2,
	}
	if !h2 {
		tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	}
	return tr
}

// New 新建客户端。超时由各调用方用 context 自己控制。
func New() *http.Client {
	return &http.Client{Transport: NewAdaptive()}
}

// googleBlockTTL 一个版本被拒、而另一个版本同一轮成功了：这是"它被封了"的证据，这么久之内不再先试它。
const googleBlockTTL = 10 * time.Minute

// bothRejectedCooldown 两个版本都被拒：多半是出口被临时限流（共用代理时很常见），首选版本只冷这么一会儿，
// 下一个请求换个顺序先试另一个。以前这种情况会把两个都封 10 分钟，谷歌一断就是十分钟。
const bothRejectedCooldown = 15 * time.Second

// outageCooldown 两个版本都被拒：谷歌这会儿对这个出口就是不开放的，这么久之内不再去碰它，
// 请求直接按被拒处理（各引擎马上退到兜底的），省得限流期间每翻一句都先白等一两秒。
const outageCooldown = 30 * time.Second

// Adaptive 对特定域名在 HTTP/1.1 / HTTP/2 之间自动切换的传输层；其它域名一律 HTTP/1.1。
//
// 谷歌的免费翻译接口会按 TLS 指纹 + 协议版本拦截"自动化查询"，直接回 429。实测（2026-12）：
// 在同样的编译设置下，HTTP/1.1 和 HTTP/2 里恰好只有一种能通，而哪一种能通取决于二进制层面
// 的 GODEBUG tlssha1，没法按传输层切换。所以两种都备着，被拒就换另一种，并记住哪种能通。
type Adaptive struct {
	h1, h2 *http.Transport
	match  func(host string) bool

	mu        sync.Mutex
	lastOK    bool               // 上一次成功的版本是否是 h2
	blocked   map[bool]time.Time // 被封锁的版本 → 封锁到期时间
	downUntil time.Time          // 两个版本都被拒之后，到这个时间为止不再试
}

// NewAdaptive 面向谷歌域名的自适应传输层。
func NewAdaptive() *Adaptive {
	return newAdaptive(func(host string) bool {
		return host == "translate.googleapis.com" || host == "translate.google.com" ||
			host == "translate.google.cn" || host == "tts.google.com"
	})
}

func newAdaptive(match func(string) bool) *Adaptive {
	return &Adaptive{h1: newTransport(false), h2: newTransport(true), match: match,
		lastOK: true, blocked: map[bool]time.Time{}} // 默认先试 h2：现在的程序默认指纹下是它通
}

func (a *Adaptive) get(useH2 bool) *http.Transport {
	if useH2 {
		return a.h2
	}
	return a.h1
}

func (a *Adaptive) isBlocked(useH2 bool, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	until, ok := a.blocked[useH2]
	return ok && now.Before(until)
}

// block 让一个版本在 d 之内不被优先尝试。
func (a *Adaptive) block(useH2 bool, d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.blocked[useH2] = time.Now().Add(d)
}

// succeeded 记下哪个版本能通。
func (a *Adaptive) succeeded(useH2 bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lastOK = useH2
	delete(a.blocked, useH2)
	a.downUntil = time.Time{}
}

// isDown 两个版本刚都被拒、还在冷却期内。
func (a *Adaptive) isDown(now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return now.Before(a.downUntil)
}

// rejected 造一个 429 响应：和真被拒时一样，调用方照常走兜底。
func rejected(req *http.Request) *http.Response {
	return &http.Response{StatusCode: http.StatusTooManyRequests, Status: "429 Too Many Requests",
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{},
		Body: io.NopCloser(strings.NewReader("")), Request: req, ContentLength: 0}
}

// coolDown 两个版本都不通：首选版本短暂冷静，下一个请求会先试另一个；另一个的封锁清掉。
func (a *Adaptive) coolDown(first bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	a.blocked[first] = now.Add(bothRejectedCooldown)
	delete(a.blocked, !first)
	a.downUntil = now.Add(outageCooldown)
}

// RoundTrip 发请求。对匹配的域名：先走上次成功的版本，被 429/403 拒绝就换另一种再试一次。
//
// 封锁只在"先试谁"的时候看：被封锁的版本要是排在第二个，照样会试。这样谁先恢复，下一个请求就能用上。
func (a *Adaptive) RoundTrip(req *http.Request) (*http.Response, error) {
	if a.match == nil || !a.match(req.URL.Host) {
		return a.h1.RoundTrip(req)
	}
	if a.isDown(time.Now()) {
		return rejected(req), nil // 刚被拒过、还在冷却：不白跑一趟
	}
	a.mu.Lock()
	first := a.lastOK
	a.mu.Unlock()
	var firstResp *http.Response // 首选版本被拒时的响应：另一个也不通时把它交回去
	for i, useH2 := range []bool{first, !first} {
		if i == 0 && a.isBlocked(useH2, time.Now()) {
			continue // 首选版本正被封锁，直接试另一个
		}
		if i == 1 && firstResp != nil && !replayable(req) {
			return firstResp, nil // 请求体重放不了，没法再试一次
		}
		resp, err := a.get(useH2).RoundTrip(req)
		if err != nil {
			if firstResp != nil {
				return firstResp, nil // 另一个版本连都没连上：把第一个被拒的响应交回去
			}
			return nil, err
		}
		rejected := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden
		if !rejected {
			a.succeeded(useH2)
			if i == 1 {
				a.block(first, googleBlockTTL) // 首选版本刚被拒、这个成了：首选的那个是真被封了
			}
			if firstResp != nil {
				drain(firstResp)
			}
			return resp, nil
		}
		logging.Debug("HTTP/%s 请求 %s 被拒绝（%d）", protoName(useH2), req.URL.Host, resp.StatusCode)
		if i == 0 {
			firstResp = resp
			if !replayable(req) {
				return firstResp, nil
			}
			if req.GetBody != nil {
				body, err := req.GetBody()
				if err != nil {
					return firstResp, nil
				}
				req.Body = body
			}
			continue
		}
		// 第二个版本也被拒
		drain(resp)
		a.coolDown(first)
		if firstResp != nil {
			return firstResp, nil
		}
		return resp, nil
	}
	return firstResp, nil
}

// replayable 请求体为空，或者能重建（GET，以及用 strings/bytes.Reader 构造的 POST）。
func replayable(req *http.Request) bool {
	return req.Body == nil || req.GetBody != nil
}

func drain(resp *http.Response) {
	if resp != nil && resp.Body != nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

func protoName(h2 bool) string {
	if h2 {
		return "2"
	}
	return "1.1"
}
