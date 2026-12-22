package tts

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

// SAPI Windows 自带的语音合成（离线，不用联网）。
//
// 通过 COM 自动化调 SAPI.SpVoice：按目标语言挑一个已安装的语音，同步朗读。
// COM 以多线程套间初始化；SpVoice 是自由线程对象，一个线程阻塞着朗读时，
// 另一个线程可以清空它。
type SAPI struct {
	mu     sync.Mutex
	voice  *ole.IDispatch
	inited bool
	err    error
	lang   string
}

func NewSAPI() *SAPI { return &SAPI{} }

// sapiMaxSpeak 一次本地朗读最多等这么久。
const sapiMaxSpeak = 30 * time.Minute

// clearVariant VARIANT 可能为空时也安全地释放。
func clearVariant(v *ole.VARIANT) {
	if v != nil {
		v.Clear()
	}
}

// SAPI 的常量：
const (
	svsFlagsAsync        = 1 // SVSFlagsAsync
	svsfPurgeBeforeSpeak = 2 // SVSFPurgeBeforeSpeak
)

// sapiLangID 语言代码 → SAPI 语音的 Language 属性（十六进制的 LANGID）。
var sapiLangID = map[string]string{
	"zh": "804", "zh-CN": "804", "zh-TW": "404", "en": "409", "ja": "411", "ko": "412",
	"fr": "40c", "de": "407", "es": "c0a", "ru": "419",
}

func (s *SAPI) ensure() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inited {
		return s.err
	}
	s.inited = true
	runtime.LockOSThread()
	comInit()
	obj, err := oleutil.CreateObject("SAPI.SpVoice")
	if err != nil {
		s.err = fmt.Errorf("系统语音不可用：%w", err)
		return s.err
	}
	v, err := obj.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		s.err = fmt.Errorf("系统语音不可用：%w", err)
		return s.err
	}
	s.voice = v
	return nil
}

// selectVoice 按语言挑语音；挑不到就用系统默认的。
func (s *SAPI) selectVoice(lang string) {
	want := sapiLangID[lang]
	if s.lang == lang {
		return
	}
	s.lang = lang
	if want == "" {
		s.useDefaultVoice() // 映射表里没有的语言（越南语、泰语…）：回到系统默认语音，别接着用上一个语言的
		return
	}
	tokens, err := oleutil.CallMethod(s.voice, "GetVoices", "")
	if err != nil {
		return
	}
	defer tokens.Clear()
	toks := tokens.ToIDispatch()
	for i, n := 0, voiceCount(toks); i < n; i++ {
		tok, err := oleutil.CallMethod(toks, "Item", i)
		if err != nil {
			continue
		}
		voice := tok.ToIDispatch()
		// GetAttribute 直接返回字符串，可能是 "409"，也可能是 "409;9" 这样的多值
		tags, err := oleutil.CallMethod(voice, "GetAttribute", "Language")
		if err != nil {
			tok.Clear()
			continue
		}
		for _, part := range strings.Split(tags.ToString(), ";") {
			if strings.EqualFold(strings.TrimSpace(part), want) {
				_, _ = oleutil.CallMethod(s.voice, "SetVoice", voice)
				tags.Clear()
				break
			}
		}
		tags.Clear()
		tok.Clear()
		if s.voiceMatches(want) {
			return
		}
	}
}

// useDefaultVoice 回到系统默认语音（语音列表里的第一个）。
func (s *SAPI) useDefaultVoice() {
	tokens, err := oleutil.CallMethod(s.voice, "GetVoices", "")
	if err != nil {
		return
	}
	defer tokens.Clear()
	toks := tokens.ToIDispatch()
	if voiceCount(toks) > 0 {
		if tok, err := oleutil.CallMethod(toks, "Item", 0); err == nil {
			_, _ = oleutil.CallMethod(s.voice, "SetVoice", tok.ToIDispatch())
			tok.Clear()
		}
	}
}

// voiceMatches 当前选中的语音是不是要的语言。
func (s *SAPI) voiceMatches(want string) bool {
	tok, err := oleutil.GetProperty(s.voice, "Voice")
	if err != nil {
		return false
	}
	defer tok.Clear()
	tags, err := oleutil.CallMethod(tok.ToIDispatch(), "GetAttribute", "Language")
	if err != nil {
		return false
	}
	defer tags.Clear()
	for _, part := range strings.Split(tags.ToString(), ";") {
		if strings.EqualFold(strings.TrimSpace(part), want) {
			return true
		}
	}
	return false
}

// voiceCount 语音列表里有几个语音；问不出来返回 0。
func voiceCount(toks *ole.IDispatch) int {
	count, err := oleutil.GetProperty(toks, "Count")
	if err != nil || count == nil || count.VT == ole.VT_EMPTY {
		return 0
	}
	return int(count.Val)
}

// Voices 列出已安装语音的说明和语言，给自检用。
func (s *SAPI) Voices() []string {
	if err := s.ensure(); err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	tokens, err := oleutil.CallMethod(s.voice, "GetVoices", "")
	if err != nil {
		return nil
	}
	toks := tokens.ToIDispatch()
	for i, n := 0, voiceCount(toks); i < n; i++ {
		tok, err := oleutil.CallMethod(toks, "Item", i)
		if err != nil {
			continue
		}
		voice := tok.ToIDispatch()
		desc, err1 := oleutil.CallMethod(voice, "GetDescription")
		tags, err2 := oleutil.CallMethod(voice, "GetAttribute", "Language")
		if err1 == nil && err2 == nil {
			out = append(out, fmt.Sprintf("%s（语言 %s）", desc.ToString(), tags.ToString()))
		}
		clearVariant(desc)
		clearVariant(tags)
		tok.Clear()
	}
	return out
}

// Speak 朗读一段文字，读完或被 Stop 打断后调用 onEnd（在后台线程上）。
//
// 异步朗读 + WaitUntilDone 等它读完：
//   - 不能用同步朗读：读的时候另一个线程的"停止"调用会排在它后面，要等整篇读完才生效；
//   - 也不能轮询 Status.RunningState：实测它的取值和文档枚举对不上，也不稳定
//     （刚创建是 1、清空后是 0、朗读中是 2、读完有时回 1）。
func (s *SAPI) Speak(text, lang string, volume int, onEnd func()) error {
	if err := s.ensure(); err != nil {
		return err
	}
	s.Stop()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.selectVoice(lang)
	if volume < 0 {
		volume = 0
	}
	if volume > 100 {
		volume = 100
	}
	_, _ = oleutil.PutProperty(s.voice, "Volume", volume)
	_, _ = oleutil.PutProperty(s.voice, "Rate", 0)
	voice := s.voice
	go func() {
		comInit()
		if _, err := oleutil.CallMethod(voice, "Speak", text, svsFlagsAsync|svsfPurgeBeforeSpeak); err == nil {
			// WaitUntilDone 每次最多等 200ms，返回 True 表示读完；被 Stop 清空后也会立刻返回
			// 万一语音卡住永远"读不完"，最多等半小时：不然 onEnd 不触发，面板上的喇叭一直亮着
			deadline := time.Now().Add(sapiMaxSpeak)
			for time.Now().Before(deadline) {
				done, err := oleutil.CallMethod(voice, "WaitUntilDone", 200)
				if err != nil || done.VT != ole.VT_BOOL || done.Val != 0 {
					break
				}
			}
		}
		if onEnd != nil {
			onEnd()
		}
	}()
	return nil
}

// Stop 立刻停掉：清空待读的内容。
func (s *SAPI) Stop() {
	comInit() // 调用方所在线程可能没初始化过 COM（比如 UI 线程）
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.voice == nil {
		return
	}
	_, _ = oleutil.CallMethod(s.voice, "Speak", "", svsFlagsAsync|svsfPurgeBeforeSpeak)
}

// comInit 在当前线程初始化 COM（多线程套间）。重复调用是安全的。
func comInit() {
	_ = ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED)
}
