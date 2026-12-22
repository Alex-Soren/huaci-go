// Package config 配置读写（对应 config.py）。文件在程序目录下的 config.json。
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"huaci/internal/appdir"
)

// Creds 一个 OpenAI 兼容接口的凭据（LLM 和视觉模型共用）。
type Creds struct {
	APIKey  string `json:"api_key"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
}

// Aliyun 阿里云机器翻译（alimt）的 AccessKey。
type Aliyun struct {
	AccessKeyID     string `json:"access_key_id"`
	AccessKeySecret string `json:"access_key_secret"`
	Endpoint        string `json:"endpoint"`
}

// Configured 是否配了阿里云 Key。
func (a Aliyun) Configured() bool {
	return strings.TrimSpace(a.AccessKeyID) != "" && strings.TrimSpace(a.AccessKeySecret) != ""
}

// TTS 朗读设置。
type TTS struct {
	Provider string `json:"provider"`  // google | sapi
	AutoPlay bool   `json:"auto_play"` // 出结果后自动朗读
	Slow     bool   `json:"slow"`      // 慢速
	Volume   int    `json:"volume"`    // 0-100
}

// Config 全部配置项。字段顺序 = 写进 json 的顺序，前半段与 Python 版一致。
type Config struct {
	Provider         string `json:"provider"` // google | aliyun | llm | mymemory
	Target           string `json:"target"`   // 译成什么语言
	AutoSwap         bool   `json:"auto_swap"`
	Bubble           bool   `json:"bubble"` // 划词后浮出小气泡
	BubbleStyle      string `json:"bubble_style"`
	BubbleNeedIBeam  bool   `json:"bubble_need_ibeam"`
	Tray             bool   `json:"tray"`
	OcrEngine        string `json:"ocr_engine"` // auto / windows（rapidocr 在 Go 版里不可用）
	OcrMode          string `json:"ocr_mode"`   // ocr（本地识别）| vision（视觉模型直翻）
	RestoreClipboard bool   `json:"restore_clipboard"`
	PanelWidth       int    `json:"panel_width"` // 96 DPI 下的像素
	Hotkey           string `json:"hotkey"`      // 沿用 Python 版的键，暂未生效
	Proxy            string `json:"proxy"`       // 空 = 跟随系统代理
	Vision           Creds  `json:"vision"`
	LLM              Creds  `json:"llm"`
	Aliyun           Aliyun `json:"aliyun"`
	TTS              TTS    `json:"tts"`
	Appearance       string `json:"appearance"` // dark（默认）| light | system（跟随系统）
}

// Defaults 默认配置（对应 config.py 的 DEFAULTS）。
func Defaults() Config {
	return Config{
		Provider:         "google",
		Target:           "zh-CN",
		AutoSwap:         true,
		Bubble:           true,
		BubbleStyle:      "pill_light",
		BubbleNeedIBeam:  true,
		Tray:             true,
		OcrEngine:        "auto",
		OcrMode:          "ocr",
		RestoreClipboard: true,
		PanelWidth:       460,
		Hotkey:           "ctrl+shift+t",
		Proxy:            "",
		Vision:           Creds{APIKey: "", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini"},
		LLM:              Creds{APIKey: "", BaseURL: "https://api.deepseek.com", Model: "deepseek-chat"},
		Aliyun:           Aliyun{Endpoint: "https://mt.aliyuncs.com"},
		TTS:              TTS{Provider: "google", Volume: 100},
		Appearance:       "dark",
	}
}

// dir 非空时覆盖数据目录（仅测试用）
var dir string

// SetDir 覆盖配置文件所在目录；传空串恢复默认（程序目录）。仅供测试。
func SetDir(d string) {
	stateMu.Lock()
	defer stateMu.Unlock()
	dir, extras, loadErr, protect = d, nil, nil, false
}

// Normalize 把留空的接口地址、模型、接入点补回默认值。
// 设置里把这几项清空再保存时，文件里是默认值；内存里也要是默认值，不然下次打开设置页这几个框是空的。
func Normalize(cfg Config) Config {
	d := Defaults()
	if cfg.Vision.BaseURL == "" {
		cfg.Vision.BaseURL = d.Vision.BaseURL
	}
	if cfg.Vision.Model == "" {
		cfg.Vision.Model = d.Vision.Model
	}
	if cfg.LLM.BaseURL == "" {
		cfg.LLM.BaseURL = d.LLM.BaseURL
	}
	if cfg.LLM.Model == "" {
		cfg.LLM.Model = d.LLM.Model
	}
	if cfg.Aliyun.Endpoint == "" {
		cfg.Aliyun.Endpoint = d.Aliyun.Endpoint
	}
	switch cfg.Appearance {
	case "system", "light", "dark":
	default:
		cfg.Appearance = d.Appearance
	}
	return cfg
}

// Path 配置文件路径。
func Path() string {
	if dir != "" {
		return filepath.Join(dir, "config.json")
	}
	return appdir.Join("config.json")
}

// 读配置时记下的状态，连同配置文件的读写，都由 stateMu 保护。
var (
	stateMu sync.Mutex
	extras  map[string]json.RawMessage // 文件里本版本不认识的顶层键，写回时原样带上
	loadErr error
	protect bool // 原文件读不出来：这次别拿默认值把它盖掉
)

// Load 读配置：先把结构体填成默认值再解码，缺的键就保持默认（等价于 Python 的深合并）。
// 没有配置文件时返回默认值，不生成文件。
//
// 文件有问题时不丢用户的东西：
//   - 某个键的类型写错了：encoding/json 只跳过那一个键，其余的照常读进来。原文件备份成
//     config.json.bad，程序接着用读进来的部分（LoadNotice 有给用户看的说明）。
//   - 文件根本读不出来（被别的程序占着、没权限）：这次用默认值，并且这次运行期间不往回写。
//   - 本版本不认识的顶层键记下来，Save 时原样带上（换回 Python 版、以后加新键都不丢）。
func Load() (Config, error) {
	stateMu.Lock()
	defer stateMu.Unlock()
	return load()
}

func load() (Config, error) {
	cfg := Defaults()
	extras, loadErr, protect = nil, nil, false
	raw, err := os.ReadFile(Path())
	switch {
	case err == nil:
		raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) // utf-8-sig
		extras = unknownKeys(raw)
		if jerr := json.Unmarshal(raw, &cfg); jerr != nil {
			loadErr = jerr
			if os.Rename(Path(), Path()+".bad") != nil {
				protect = true // 备份不了就别覆盖：原样留着，让用户自己看
			}
		}
	case errors.Is(err, fs.ErrNotExist):
		// 没有配置文件：用内置的默认值就行，不在这里生成文件（下载下来就能直接用）。
		// 用户在设置里改了东西，Save 才会写。
	default:
		loadErr, protect = err, true
	}
	return cfg, loadErr
}

// LoadError 这次读配置遇到的问题；没有就是 nil。
func LoadError() error {
	stateMu.Lock()
	defer stateMu.Unlock()
	return loadErr
}

// LoadNotice 读配置遇到问题时给用户看的一句话；没有问题返回空串。
func LoadNotice() string {
	stateMu.Lock()
	defer stateMu.Unlock()
	if loadErr == nil {
		return ""
	}
	if protect {
		return "config.json 读不出来，这次先按默认值用；原文件没有改动"
	}
	return "config.json 里有格式不对的项，那一项先按默认值用；原文件备份成了 config.json.bad"
}

// unknownKeys 文件里结构体没有的顶层键。
func unknownKeys(raw []byte) map[string]json.RawMessage {
	var top, known map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return nil
	}
	knownJSON, _ := json.Marshal(Defaults())
	_ = json.Unmarshal(knownJSON, &known)
	var out map[string]json.RawMessage
	for k, v := range top {
		if _, ok := known[k]; !ok {
			if out == nil {
				out = map[string]json.RawMessage{}
			}
			out[k] = v
		}
	}
	return out
}

// appendExtras 把结构体没有的键接在编码结果后面，缩进和前面保持一致。
func appendExtras(body []byte, extras map[string]json.RawMessage) []byte {
	if len(extras) == 0 {
		return body
	}
	names := make([]string, 0, len(extras))
	for k := range extras {
		names = append(names, k)
	}
	sort.Strings(names)
	// 去掉结尾的换行和最外层的 "}"：后面还要接着放键值对，最后再补回来
	body = bytes.TrimRight(bytes.TrimSuffix(bytes.TrimRight(body, "\n"), []byte("}")), "\n")
	for _, k := range names {
		var compact, indented bytes.Buffer
		if json.Compact(&compact, []byte(extras[k])) != nil || json.Indent(&indented, compact.Bytes(), "  ", "  ") != nil {
			continue
		}
		body = append(body, []byte(",\n  "+strconv.Quote(k)+": ")...)
		body = append(body, bytes.TrimRight(indented.Bytes(), "\n")...)
	}
	return append(body, '\n', '}')
}

// Save 写配置。空值字段回落成默认值，和设置窗口「保存」的行为一致。
// Load 的时候原文件读不出来的话，这次不写（见 Load）。
func Save(cfg Config) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	return save(cfg)
}

func save(cfg Config) error {
	if protect {
		return errors.New("config.json 读不出来，这次没有写回")
	}
	cfg = Normalize(cfg)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cfg); err != nil {
		return err
	}
	body := appendExtras(buf.Bytes(), extras)
	// 先写临时文件再替换，避免写到一半崩了把配置清空
	tmp := Path() + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, Path())
}
