package translate

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"huaci/internal/config"
)

// VisionReady 是否配了视觉模型的 Key。
func VisionReady(cfg config.Config) bool {
	return strings.TrimSpace(cfg.Vision.APIKey) != ""
}

// VisionTranslate 把截图交给多模态模型：识别 + 翻译一步到位，不需要本地 OCR。
func VisionTranslate(imagePath string, cfg config.Config, target string) (string, *Usage, error) {
	v := cfg.Vision
	key := strings.TrimSpace(v.APIKey)
	if key == "" {
		return "", nil, errors.New("视觉模型没配 Key")
	}
	raw, err := os.ReadFile(imagePath)
	if err != nil {
		return "", nil, fmt.Errorf("读不了截图：%v", err)
	}
	base := strings.TrimRight(v.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	model := strings.TrimSpace(v.Model)
	if model == "" {
		model = "gpt-4o-mini"
	}
	targetName := LangDisplay(target)
	prompt := fmt.Sprintf("识别图片里的所有文字，并翻译成%s。", targetName) +
		"保留原有换行和段落；游戏名、作品名、品牌等专有名词用通行中文译名；" +
		"如果原文已经是目标语言，就原样输出。只输出译文，不要解释。"
	body, err := json.Marshal(chatRequest{
		Model: model,
		Messages: []chatMessage{{
			Role: "user",
			Content: []map[string]any{
				{"type": "text", "text": prompt},
				{"type": "image_url", "image_url": map[string]string{
					"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw),
				}},
			},
		}},
		Temperature: 0.2,
	})
	if err != nil {
		return "", nil, err
	}
	code, respBody, err := postJSON(base+"/chat/completions", body,
		map[string]string{"Authorization": "Bearer " + key}, visionTimeout)
	if err != nil {
		return "", nil, fmt.Errorf("视觉模型连不上：%s", errName(err))
	}
	if code != http.StatusOK {
		return "", nil, fmt.Errorf("视觉模型返回 %d：%s", code, firstChars(string(respBody), 120))
	}
	var resp chatResponse
	if json.Unmarshal(respBody, &resp) != nil || len(resp.Choices) == 0 || resp.Choices[0].Message.Content == nil {
		return "", nil, errors.New("视觉模型返回格式异常")
	}
	return strings.TrimSpace(*resp.Choices[0].Message.Content), resp.usage(), nil
}
