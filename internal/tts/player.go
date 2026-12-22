package tts

import (
	"bytes"
	"errors"
	"io"
	"math"
	"sync"

	"github.com/gopxl/beep"
	"github.com/gopxl/beep/effects"
	"github.com/gopxl/beep/mp3"
	"github.com/gopxl/beep/speaker"
)

// Player 播放谷歌给的 MP3：解码 → 重采样到扬声器的采样率 → 单声道展开成双声道 → 按顺序播。
const (
	speakerRate  = beep.SampleRate(44100)
	speakerChans = 2
)

type Player struct {
	mu    sync.Mutex
	ready bool
	stop  chan struct{}
}

func NewPlayer() *Player { return &Player{} }

func (p *Player) ensure() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ready {
		return nil
	}
	if err := speaker.Init(speakerRate, 4096); err != nil {
		return err
	}
	p.ready = true
	return nil
}

// Stop 停掉当前在播的。
func (p *Player) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
}

// stopLocked 停掉正在播的那条流。调用方要拿着 p.mu。
func (p *Player) stopLocked() {
	if p.stop != nil {
		close(p.stop)
		p.stop = nil
	}
}

// Play 依次播放若干段 MP3；onEnd 在播完或被停掉时调用一次。返回值无用，停止用 Stop。
func (p *Player) Play(chunks [][]byte, volume int, onEnd func()) (stop func(), err error) {
	if err := p.ensure(); err != nil {
		return nil, err
	}
	// 整个 Play 都拿着锁：两次朗读同时到这里时，后一次要等前一次换完，不然 stop 通道被覆盖、旧的流停不掉
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopLocked()
	var parts []beep.Streamer
	for _, c := range chunks {
		s, format, err := mp3.Decode(io.NopCloser(bytes.NewReader(c)))
		if err != nil {
			continue
		}
		parts = append(parts, toSpeakerFormat(s, format))
	}
	if len(parts) == 0 {
		return nil, errors.New("语音解码失败")
	}
	// 音量：effects.Volume 是指数的，Base^Volume；换成对数就能按线性比例控制音量
	gain := &effects.Volume{Streamer: beep.Seq(parts...), Base: 2}
	switch {
	case volume <= 0:
		gain.Silent = true
	case volume > 100:
		gain.Volume = 0 // 对数刻度上 0 就是原音量（写 1 会变成两倍）
	default:
		gain.Volume = math.Log(float64(volume)/100) / math.Log(2)
	}
	stopCh := make(chan struct{})
	finished := sync.OnceFunc(func() {
		if onEnd != nil {
			onEnd()
		}
	})
	stream := &stoppable{s: gain, stop: stopCh, done: finished}
	p.stop = stopCh
	speaker.Play(beep.Seq(stream, beep.Callback(finished)))
	return func() { p.Stop() }, nil
}

// toSpeakerFormat 重采样 + 声道数对齐。
func toSpeakerFormat(s beep.Streamer, format beep.Format) beep.Streamer {
	out := s
	if format.SampleRate != speakerRate {
		out = beep.Resample(2, format.SampleRate, speakerRate, out)
	}
	if format.NumChannels == 1 {
		out = &duplicate{s: out}
	}
	return out
}

// duplicate 把单声道复制到左右两个声道。
type duplicate struct {
	s beep.Streamer
}

func (d *duplicate) Stream(buf [][2]float64) (int, bool) {
	mono := make([][2]float64, len(buf))
	n, ok := d.s.Stream(mono)
	for i := 0; i < n; i++ {
		buf[i][0], buf[i][1] = mono[i][0], mono[i][0]
	}
	return n, ok
}

func (d *duplicate) Err() error { return d.s.Err() }

// stopper 可以被外部打断的流：Stop 之后立刻安静。
type stoppable struct {
	s    beep.Streamer
	stop chan struct{}
	done func()
}

func (st *stoppable) Stream(buf [][2]float64) (int, bool) {
	select {
	case <-st.stop:
		return 0, false
	default:
	}
	n, ok := st.s.Stream(buf)
	if !ok {
		st.done()
	}
	return n, ok
}

func (st *stoppable) Err() error { return st.s.Err() }
