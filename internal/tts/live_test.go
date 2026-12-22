package tts

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// 出声实测：谷歌语音走播放器、本地语音走 SAPI。需要 HUACI_TTS_PLAY=1。
func TestPlayLive(t *testing.T) {
	if os.Getenv("HUACI_TTS_PLAY") == "" {
		t.Skip("设置 HUACI_TTS_PLAY=1 才出声")
	}
	useTempCache(t)
	mp3, err := googleOne(context.Background(), "你好", "zh-CN", false)
	if err != nil {
		t.Fatalf("谷歌合成失败：%v", err)
	}
	done := make(chan struct{})
	p := NewPlayer()
	t0 := time.Now()
	_, err = p.Play([][]byte{mp3}, 100, func() { close(done) })
	if err != nil {
		t.Fatalf("播放失败：%v", err)
	}
	select {
	case <-done:
		t.Logf("谷歌语音播放完成，用时 %.2fs（%d 字节 MP3）", time.Since(t0).Seconds(), len(mp3))
	case <-time.After(15 * time.Second):
		t.Fatal("播放 15 秒还没结束")
	}

	s := NewSAPI()
	done2 := make(chan struct{})
	t0 = time.Now()
	if err := s.Speak("你好，世界", "zh-CN", 100, func() { close(done2) }); err != nil {
		t.Fatalf("本地语音失败：%v", err)
	}
	select {
	case <-done2:
		t.Logf("本地语音读完了，用时 %.2fs", time.Since(t0).Seconds())
	case <-time.After(15 * time.Second):
		t.Fatal("本地语音 15 秒还没读完")
	}
}

// 停止要立刻生效：读一篇长的，中途按停，应该在很短时间内安静。
func TestStopLive(t *testing.T) {
	if os.Getenv("HUACI_TTS_PLAY") == "" {
		t.Skip("设置 HUACI_TTS_PLAY=1 才出声")
	}
	s := NewSAPI()
	done := make(chan struct{})
	if err := s.Speak("这是一段比较长的话，用来测试中途停止。它还会继续读一会儿，读很多很多字，直到被打断为止。"+strings.Repeat("再读一句。", 20), "zh-CN", 100, func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	t0 := time.Now()
	s.Stop()
	select {
	case <-done:
		t.Logf("停止后 %.2fs 内安静", time.Since(t0).Seconds())
	case <-time.After(10 * time.Second):
		t.Fatal("停不下来")
	}
}
