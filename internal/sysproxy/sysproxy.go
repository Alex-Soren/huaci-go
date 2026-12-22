// Package sysproxy 读取 Windows 系统代理（注册表里的 Internet 设置）。
//
// Go 的 http.ProxyFromEnvironment 只认环境变量，不读系统代理。国内用户通常只在
// 代理软件里开"系统代理"，不读这里就连不上谷歌。Python 的 requests 默认会读。
package sysproxy

import (
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows/registry"
)

// keyPath 注册表里的 Internet 设置项；测试时会指到临时键。
var keyPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

var (
	mu       sync.Mutex
	cached   *settings
	cachedAt time.Time
	ttl      = 5 * time.Second
)

type settings struct {
	enabled bool
	server  string // 可能是 "host:port"，也可能是 "http=a:1;https=b:2;socks=c:3"
	bypass  []string
}

// reset 丢掉缓存（测试用）。
func reset() {
	mu.Lock()
	cached, cachedAt = nil, time.Time{}
	mu.Unlock()
}

func load() *settings {
	mu.Lock()
	defer mu.Unlock()
	if cached != nil && time.Since(cachedAt) < ttl {
		return cached
	}
	s := &settings{}
	if k, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.QUERY_VALUE); err == nil {
		if n, _, err := k.GetIntegerValue("ProxyEnable"); err == nil && n != 0 {
			s.enabled = true
		}
		s.server, _, _ = k.GetStringValue("ProxyServer")
		ov, _, _ := k.GetStringValue("ProxyOverride")
		if ov != "" {
			for _, p := range strings.Split(ov, ";") {
				if p = strings.TrimSpace(p); p != "" {
					s.bypass = append(s.bypass, p)
				}
			}
		}
		k.Close()
	}
	cached, cachedAt = s, time.Now()
	return s
}

// ForURL 按系统代理设置给出访问 u 应该用的代理；不用代理或没开系统代理时返回 nil。
func ForURL(u *url.URL) *url.URL {
	s := load()
	if !s.enabled {
		return nil
	}
	if bypassed(s.bypass, u.Hostname()) {
		return nil
	}
	raw := pick(s.server, u.Scheme)
	if raw == "" {
		return nil
	}
	p, err := url.Parse(raw)
	if err != nil || p.Host == "" {
		return nil
	}
	return p
}

// pick 从 ProxyServer 里取出适用于某个协议的地址，并补全 http:// 前缀。
func pick(server, scheme string) string {
	server = strings.TrimSpace(server)
	if server == "" {
		return ""
	}
	if strings.Contains(server, "=") {
		found := ""
		for _, part := range strings.Split(server, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			k = strings.ToLower(strings.TrimSpace(k))
			if k == scheme {
				return withScheme(v)
			}
			if k == "socks" && found == "" {
				found = "socks5://" + strings.TrimSpace(v) // 别当成 http 代理
			}
		}
		// https 没单独配时退回 http 的设置
		if scheme == "https" {
			for _, part := range strings.Split(server, ";") {
				if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok && strings.EqualFold(k, "http") {
					return withScheme(v)
				}
			}
		}
		return withScheme(found)
	}
	return withScheme(server)
}

func withScheme(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if !strings.Contains(addr, "://") {
		return "http://" + addr
	}
	return addr
}

var patternCache sync.Map // 原始模式 → 编译好的正则

// bypassed 主机名是否命中例外列表。条目形如 localhost、127.*、*.local、<local>。
func bypassed(list []string, host string) bool {
	for _, raw := range list {
		pat := strings.TrimPrefix(raw, ".")
		if pat == "" {
			continue
		}
		if pat == "<local>" {
			if !strings.Contains(host, ".") {
				return true
			}
			continue
		}
		// ".example.com"：本级和所有子域
		if strings.HasPrefix(raw, ".") && (host == pat || strings.HasSuffix(host, "."+pat)) {
			return true
		}
		re := compile(pat)
		if re != nil && re.MatchString(host) {
			return true
		}
	}
	return false
}

func compile(pat string) *regexp.Regexp {
	if v, ok := patternCache.Load(pat); ok {
		return v.(*regexp.Regexp)
	}
	var b strings.Builder
	b.WriteString("(?i)^")
	for _, r := range pat {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil
	}
	patternCache.Store(pat, re)
	return re
}
