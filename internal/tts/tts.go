// Package tts 朗读：把文字变成语音。
//
// 两个来源：谷歌朗读（免 Key，和谷歌翻译同一网络条件）和 Windows 本地语音（SAPI，离线兜底）。
// 谷歌接口是非官方的，随时可能变，所以按"主接口 → 备用接口 → 本地语音"逐级退让。
package tts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"huaci/internal/config"
	"huaci/internal/httpx"
	"huaci/internal/logging"
)

// Client 朗读请求用的 HTTP 客户端（对谷歌域名自动在 HTTP/1.1 和 HTTP/2 间切换）。
var Client = httpx.New()

const requestTimeout = 12 * time.Second

// ErrNoAudio 一个接口都没给出声音。
var ErrNoAudio = errors.New("没有拿到语音")

// Source 实际出声的来源。
type Source string

const (
	SourceGoogle Source = "google"
	SourceSAPI   Source = "sapi"
)

// Result 一次朗读的结果。
type Result struct {
	Source Source
	Used   string // 给提示条用的一句话，比如"谷歌朗读不可用，已改用本地语音"
}

var (
	mu      sync.Mutex
	player  *Player // 谷歌语音的播放器
	sapi    *SAPI   // 本地语音
	playing bool
	stopFn  func()
	gen     uint64 // 每次开始或停止都加一：上一次朗读的"结束"要是晚到了，对不上号就不算数
	req     *pendingRequest
)

// pendingRequest 正在取语音的那次请求。Stop 的时候取消它：点了停止，语音取回来也不能再读。
type pendingRequest struct {
	g      uint64
	cancel context.CancelFunc
}

// ErrStopped 这次朗读中途被停掉了，或者换成了别的朗读。
var ErrStopped = errors.New("朗读已停止")

// googleBudget 整次谷歌朗读（所有分段都取回）最多花这么久。连不上谷歌的时候别让喇叭亮半天。
const googleBudget = 8 * time.Second

// Stop 停掉当前朗读。
func Stop() {
	mu.Lock()
	gen++
	stop, pending := stopFn, req
	stopFn, playing, req = nil, false, nil
	p, s := player, sapi
	mu.Unlock()
	if pending != nil {
		pending.cancel()
	}
	if p != nil {
		p.Stop()
	}
	if s != nil {
		s.Stop()
	}
	_ = stop
}

// Playing 是否正在朗读。
func Playing() bool {
	mu.Lock()
	defer mu.Unlock()
	return playing
}

// Speak 朗读一段文字。lang 是目标语言代码（zh-CN / en / ja / ko …）。
// 返回实际用的来源；正在朗读时会先停掉上一次。
func Speak(ctx context.Context, text, lang string, cfg config.TTS) (Result, error) {
	Stop()
	text = strings.TrimSpace(text)
	if text == "" {
		return Result{}, errors.New("没有可朗读的文字")
	}
	// 取语音的请求跟着这一次朗读走：Stop 会把它取消掉
	ctx, cancel := context.WithCancel(ctx)
	g := current()
	mu.Lock()
	req = &pendingRequest{g: g, cancel: cancel}
	mu.Unlock()
	defer func() {
		cancel()
		mu.Lock()
		if req != nil && req.g == g {
			req = nil
		}
		mu.Unlock()
	}()

	if cfg.Provider == "sapi" {
		if err := speakSAPI(text, lang, cfg, g); err != nil {
			return Result{}, err
		}
		return Result{Source: SourceSAPI}, nil
	}
	gctx, gcancel := context.WithTimeout(ctx, googleBudget)
	chunks, err := googleChunks(gctx, text, lang, cfg.Slow)
	gcancel()
	if err != nil || len(chunks) == 0 {
		logging.Log("谷歌朗读不可用：%v", err)
	} else if !isCurrent(g) {
		return Result{}, ErrStopped // 取的时候被停掉了
	} else if err := speakGoogle(chunks, cfg.Volume, g); err == nil {
		return Result{Source: SourceGoogle}, nil
	} else {
		logging.Log("朗读播放失败：%v", err)
	}
	if !isCurrent(g) {
		return Result{}, ErrStopped
	}
	// 谷歌不通：退到本地语音
	if err := speakSAPI(text, lang, cfg, g); err != nil {
		return Result{}, err
	}
	return Result{Source: SourceSAPI, Used: "谷歌朗读不可用，已改用本地语音"}, nil
}

// current 当前这次朗读的代号。
func current() uint64 {
	mu.Lock()
	defer mu.Unlock()
	return gen
}

// isCurrent g 还是不是当前这一次（中间 Stop 过或者换了别的朗读就不是了）。
func isCurrent(g uint64) bool {
	mu.Lock()
	defer mu.Unlock()
	return g == gen
}

// reportEnd 一次播放结束：只有它还是当前这一次时才更新状态。
func reportEnd(g uint64) {
	if !isCurrent(g) {
		return
	}
	setPlaying(false)
	if OnStateChange != nil {
		OnStateChange(false)
	}
}

// setPlaying 更新"正在朗读"状态（UI 线程之外也会调用）。
func setPlaying(v bool) {
	mu.Lock()
	playing = v
	if !v {
		stopFn = nil
	}
	mu.Unlock()
}

// OnStateChange 朗读状态变化时的回调（面板用它把喇叭图标切回去）。在任意线程上调用。
var OnStateChange func(playing bool)

func speakGoogle(chunks [][]byte, volume int, g uint64) error {
	mu.Lock()
	if player == nil {
		player = NewPlayer()
	}
	p := player
	mu.Unlock()
	if !isCurrent(g) {
		return ErrStopped
	}
	pending := true // 播放器的"结束"只报一次
	onEnd := func() {
		if pending {
			pending = false
			reportEnd(g)
		}
	}
	stop, err := p.Play(chunks, volume, onEnd)
	if err != nil {
		return err
	}
	mu.Lock()
	stopFn, playing = stop, true
	mu.Unlock()
	return nil
}

func speakSAPI(text, lang string, cfg config.TTS, g uint64) error {
	mu.Lock()
	if sapi == nil {
		sapi = NewSAPI()
	}
	s := sapi
	playing = isCurrent(g) // 取语音的工夫被停掉的话，这次就不算了
	mu.Unlock()
	if !isCurrent(g) {
		return ErrStopped
	}
	pending := true
	onEnd := func() {
		if pending {
			pending = false
			reportEnd(g)
		}
	}
	if err := s.Speak(text, lang, cfg.Volume, onEnd); err != nil {
		return err
	}
	return nil
}

// Split 把文字按句子切成不超过 max 字符的段（谷歌接口单次有长度上限）。
// 先在句末标点处断，断不开再在逗号、空格处断，实在不行硬切。
func Split(text string, max int) []string {
	if max < 8 {
		max = 8
	}
	var out []string
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		r := []rune(strings.TrimSpace(para))
		for len(r) > 0 {
			if len(r) <= max {
				out = append(out, string(r))
				break
			}
			cut := -1
			for _, marks := range []string{"。！？!?…", "，,；;：:", "、"} {
				if i := lastIndexOfAny(r[:max], marks); i >= 0 {
					cut = i + 1
					break
				}
			}
			if cut < 0 {
				if i := lastIndexSpace(r[:max]); i > 0 {
					cut = i
				} else {
					cut = max
				}
			}
			out = append(out, strings.TrimSpace(string(r[:cut])))
			r = []rune(strings.TrimSpace(string(r[cut:])))
		}
	}
	return out
}

func lastIndexOfAny(r []rune, marks string) int {
	for i := len(r) - 1; i >= 0; i-- {
		if strings.ContainsRune(marks, r[i]) {
			return i
		}
	}
	return -1
}

func lastIndexSpace(r []rune) int {
	for i := len(r) - 1; i >= 1; i-- {
		if unicode.IsSpace(r[i]) && !unicode.IsSpace(r[i-1]) {
			return i
		}
	}
	return -1
}

// Probe 自检用：试合成一小段（不出声），并列出系统里装的语音。
func Probe() (googleOK bool, googleErr error, voices []string) {
	useTempCacheForProbe()
	_, googleErr = googleOne(context.Background(), "你好", "zh-CN", false)
	googleOK = googleErr == nil
	voices = NewSAPI().Voices()
	return
}

// useTempCacheForProbe 自检时把缓存指到临时目录，别污染正常缓存。
func useTempCacheForProbe() {
	old := cacheDirPath
	cacheDirOnce = true
	cacheDirPath = filepath.Join(os.TempDir(), "huaci-tts-probe")
	_ = old
}
