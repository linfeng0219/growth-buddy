package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrAINotConfigured = errors.New("后台尚未启用或配置 AI 模型 API Key，请先在管理员控制台「AI 模型配置」中设置")
	ErrTTSUnsupported  = errors.New("当前配置的 AI 厂家暂不支持云端语音合成（支持通义千问 / Gemini / OpenAI）")
)

type ttsCacheEntry struct {
	Audio     []byte
	MimeType  string
	CreatedAt time.Time
}

type quizPrefetchEntry struct {
	Provider  string
	Model     string
	CreatedAt time.Time
	Questions []QuizQuestion
}

type GeminiClient struct {
	httpClient        *http.Client
	quizHistMu        sync.Mutex
	recentQuizByScope map[string][]string
	prefetchByKey     map[string]quizPrefetchEntry
	ttsCacheMu        sync.Mutex
	ttsCache          map[string]ttsCacheEntry
}

func NewGeminiClient() *GeminiClient {
	tr := &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
	}
	return &GeminiClient{
		httpClient: &http.Client{
			Timeout:   60 * time.Second,
			Transport: tr,
		},
		recentQuizByScope: make(map[string][]string),
		prefetchByKey:     make(map[string]quizPrefetchEntry),
		ttsCache:          make(map[string]ttsCacheEntry),
	}
}

type geminiGenerationConfig struct {
	MaxOutputTokens int `json:"max_output_tokens,omitempty"`
}

type geminiInteractionRequest struct {
	Model             string                  `json:"model"`
	Input             any                     `json:"input"`
	SystemInstruction string                  `json:"system_instruction,omitempty"`
	Store             bool                    `json:"store"`
	GenerationConfig  *geminiGenerationConfig `json:"generation_config,omitempty"`
}

type geminiContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

type geminiInteractionStep struct {
	Type    string               `json:"type"`
	Content []geminiContentBlock `json:"content"`
}

type geminiInteractionError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type geminiInteractionResponse struct {
	ID     string                   `json:"id"`
	Model  string                   `json:"model"`
	Status string                   `json:"status"`
	Steps  []geminiInteractionStep  `json:"steps"`
	Errors []geminiInteractionError `json:"errors"`
}

type geminiAPIErrorEnvelope struct {
	Error *struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

type openAIChatRequest struct {
	Model          string              `json:"model"`
	Messages       []openAIChatMessage `json:"messages"`
	MaxTokens      int                 `json:"max_tokens,omitempty"`
	Temperature    float64             `json:"temperature,omitempty"`
	EnableThinking *bool               `json:"enable_thinking,omitempty"`
}

type openAIChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIChatResponse struct {
	Choices []struct {
		Message struct {
			Content          any    `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func openAIChatEndpoint(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	return u + "/chat/completions"
}

func parseOpenAIMessageText(content any) string {
	switch v := content.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		var parts []string
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if t, ok2 := m["text"].(string); ok2 && strings.TrimSpace(t) != "" {
					parts = append(parts, strings.TrimSpace(t))
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	default:
		return ""
	}
}

func buildCombinedSystemPrompt(rolePrompt, extraPrompt string) string {
	parts := make([]string, 0, 2)
	if strings.TrimSpace(rolePrompt) != "" {
		parts = append(parts, strings.TrimSpace(rolePrompt))
	}
	if strings.TrimSpace(extraPrompt) != "" {
		parts = append(parts, "额外设定："+strings.TrimSpace(extraPrompt))
	}
	return strings.Join(parts, "\n")
}

func (c *GeminiClient) complete(
	ctx context.Context,
	cfg AISettings,
	systemPrompt string,
	promptText string,
	photoDataURL string,
	maxTokens int,
) (string, int64, error) {
	return c.completeWithTemp(ctx, cfg, systemPrompt, promptText, photoDataURL, maxTokens, 0.7)
}

func (c *GeminiClient) completeWithTemp(
	ctx context.Context,
	cfg AISettings,
	systemPrompt string,
	promptText string,
	photoDataURL string,
	maxTokens int,
	temperature float64,
) (string, int64, error) {
	if !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
		return "", 0, ErrAINotConfigured
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 55*time.Second)
		defer cancel()
	}
	if cfg.Protocol == "openai" {
		return c.callOpenAIChat(ctx, cfg, systemPrompt, promptText, photoDataURL, maxTokens, temperature)
	}
	var input any = promptText
	if strings.TrimSpace(photoDataURL) != "" {
		mt, b64, ok := splitDataURLForGemini(photoDataURL)
		if !ok {
			return "", 0, errors.New("该打卡记录没有可识别的图片数据")
		}
		input = []geminiContentBlock{
			{Type: "text", Text: promptText},
			{Type: "image", Data: b64, MimeType: mt},
		}
	}
	return c.createInteraction(ctx, cfg, systemPrompt, input, maxTokens)
}

func (c *GeminiClient) callOpenAIChat(
	ctx context.Context,
	cfg AISettings,
	systemPrompt string,
	promptText string,
	photoDataURL string,
	maxTokens int,
	temperature float64,
) (string, int64, error) {
	return c.callOpenAIChatWithHistory(ctx, cfg, systemPrompt, nil, promptText, photoDataURL, maxTokens, temperature)
}

func (c *GeminiClient) callOpenAIChatWithHistory(
	ctx context.Context,
	cfg AISettings,
	systemPrompt string,
	history []openAIChatMessage,
	promptText string,
	photoDataURL string,
	maxTokens int,
	temperature float64,
) (string, int64, error) {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return "", 0, errors.New("请先填写或选择模型 ID")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return "", 0, errors.New("请先配置接口 Base URL")
	}

	msgs := make([]openAIChatMessage, 0, 2+len(history))
	if sys := buildCombinedSystemPrompt(systemPrompt, cfg.SystemPrompt); sys != "" {
		msgs = append(msgs, openAIChatMessage{Role: "system", Content: sys})
	}
	for _, h := range history {
		if strings.TrimSpace(h.Role) != "" && h.Content != nil {
			msgs = append(msgs, h)
		}
	}
	var userContent any = promptText
	if strings.TrimSpace(photoDataURL) != "" {
		mt, b64, ok := splitDataURLForGemini(photoDataURL)
		if !ok {
			return "", 0, errors.New("该打卡记录没有可识别的图片数据")
		}
		userContent = []openAIContentPart{
			{Type: "text", Text: promptText},
			{Type: "image_url", ImageURL: &openAIImageURL{URL: "data:" + mt + ";base64," + b64}},
		}
	}
	msgs = append(msgs, openAIChatMessage{Role: "user", Content: userContent})

	if temperature <= 0 {
		temperature = 0.7
	}
	reqBody := openAIChatRequest{
		Model:       model,
		Messages:    msgs,
		MaxTokens:   maxTokens,
		Temperature: temperature,
	}
	// 百炼 Qwen3/Qwen4 系列混合思考模型在非流式模式下默认开启思考，容易耗时过长或挤占 JSON 输出预算；
	// 在本系统的实时交互/结构化出题场景显式关闭深度思考，响应更快更稳定。
	lowModel := strings.ToLower(model)
	if cfg.Provider == "qwen" && (strings.HasPrefix(lowModel, "qwen3") || strings.HasPrefix(lowModel, "qwen4")) {
		f := false
		reqBody.EnableThinking = &f
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", 0, err
	}

	endpoint := openAIChatEndpoint(baseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.APIKey))

	started := time.Now()
	resp, err := c.httpClient.Do(req)
	latencyMs := time.Since(started).Milliseconds()
	if err != nil {
		return "", latencyMs, fmt.Errorf("连接 %s 接口失败：%w", nonEmpty(cfg.ProviderName, "AI"), err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return "", latencyMs, fmt.Errorf("读取 AI 响应失败：%w", err)
	}

	var parsed openAIChatResponse
	_ = json.Unmarshal(raw, &parsed)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := ""
		if parsed.Error != nil {
			msg = strings.TrimSpace(parsed.Error.Message)
		}
		if msg == "" {
			var env geminiAPIErrorEnvelope
			_ = json.Unmarshal(raw, &env)
			if env.Error != nil {
				msg = strings.TrimSpace(env.Error.Message)
			}
		}
		if msg != "" {
			return "", latencyMs, fmt.Errorf("%s 返回错误 (%d)：%s", nonEmpty(cfg.ProviderName, "AI"), resp.StatusCode, msg)
		}
		return "", latencyMs, fmt.Errorf("%s 接口请求失败 (HTTP %d)", nonEmpty(cfg.ProviderName, "AI"), resp.StatusCode)
	}
	if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
		return "", latencyMs, fmt.Errorf("%s 返回错误：%s", nonEmpty(cfg.ProviderName, "AI"), strings.TrimSpace(parsed.Error.Message))
	}
	if len(parsed.Choices) == 0 {
		return "", latencyMs, errors.New("AI 返回结果为空，请稍后重试")
	}
	text := parseOpenAIMessageText(parsed.Choices[0].Message.Content)
	if text == "" {
		if strings.TrimSpace(parsed.Choices[0].Message.ReasoningContent) != "" {
			return "", latencyMs, errors.New("所选思考模型仅输出了推理过程而未返回正式内容，建议切换为非思考模型（如 qwen-vl-plus / qwen-plus-latest / glm-4v-flash）")
		}
		return "", latencyMs, errors.New("AI 返回文本为空，请检查所选模型是否支持该输入")
	}
	return text, latencyMs, nil
}

func (c *GeminiClient) createInteraction(
	ctx context.Context,
	cfg AISettings,
	systemPrompt string,
	input any,
	maxTokens int,
) (string, int64, error) {
	if !cfg.Enabled {
		return "", 0, ErrAINotConfigured
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return "", 0, ErrAINotConfigured
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultGeminiModel
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultGeminiBaseURL
	}

	reqBody := geminiInteractionRequest{
		Model:             model,
		Input:             input,
		SystemInstruction: buildCombinedSystemPrompt(systemPrompt, cfg.SystemPrompt),
		Store:             false,
	}
	if maxTokens > 0 {
		reqBody.GenerationConfig = &geminiGenerationConfig{MaxOutputTokens: maxTokens}
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", 0, err
	}

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 55*time.Second)
		defer cancel()
	}

	endpoint := baseURL + "/v1/interactions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("x-goog-api-key", cfg.APIKey)

	started := time.Now()
	resp, err := c.httpClient.Do(req)
	latencyMs := time.Since(started).Milliseconds()
	if err != nil {
		return "", latencyMs, fmt.Errorf("连接 Gemini 接口失败：%w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return "", latencyMs, fmt.Errorf("读取 Gemini 响应失败：%w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var env geminiAPIErrorEnvelope
		_ = json.Unmarshal(raw, &env)
		if env.Error != nil && strings.TrimSpace(env.Error.Message) != "" {
			return "", latencyMs, fmt.Errorf("Gemini 返回错误 (%d)：%s", resp.StatusCode, strings.TrimSpace(env.Error.Message))
		}
		return "", latencyMs, fmt.Errorf("Gemini 接口请求失败 (HTTP %d)", resp.StatusCode)
	}

	var parsed geminiInteractionResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", latencyMs, fmt.Errorf("解析 Gemini 响应失败：%w", err)
	}
	if strings.EqualFold(parsed.Status, "failed") && len(parsed.Errors) > 0 {
		return "", latencyMs, fmt.Errorf("Gemini 生成失败：%s", parsed.Errors[0].Message)
	}

	var texts []string
	for i := len(parsed.Steps) - 1; i >= 0; i-- {
		step := parsed.Steps[i]
		for _, blk := range step.Content {
			if blk.Type == "text" && strings.TrimSpace(blk.Text) != "" {
				texts = append(texts, strings.TrimSpace(blk.Text))
			}
		}
		if len(texts) > 0 {
			break
		}
	}
	out := strings.TrimSpace(strings.Join(texts, "\n"))
	if out == "" {
		return "", latencyMs, errors.New("Gemini 返回内容为空，请稍后重试")
	}
	return out, latencyMs, nil
}

func extractJSONObject(raw string) string {
	s := stripMarkdownFence(raw)
	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func stripMarkdownFence(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, "```"); idx >= 0 {
		rest := s[idx+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.LastIndex(rest, "```"); end >= 0 {
			return strings.TrimSpace(rest[:end])
		}
	}
	return s
}

func extractQuizJSON(raw string) string {
	s := stripMarkdownFence(raw)
	objStart := strings.IndexByte(s, '{')
	arrStart := strings.Index(s, "[{")
	if arrStart < 0 {
		arrStart = strings.Index(s, "[\n")
	}
	if arrStart >= 0 && (objStart < 0 || arrStart < objStart) {
		if arrEnd := strings.LastIndexByte(s, ']'); arrEnd > arrStart {
			return s[arrStart : arrEnd+1]
		}
	}
	return extractJSONObject(s)
}

func splitDataURLForGemini(raw string) (mimeType string, b64Data string, ok bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "data:image/") {
		return "", "", false
	}
	comma := strings.IndexByte(s, ',')
	if comma <= 5 || comma+1 >= len(s) {
		return "", "", false
	}
	header := s[5:comma] // image/jpeg;base64
	if !strings.Contains(header, ";base64") {
		return "", "", false
	}
	mt := strings.SplitN(header, ";", 2)[0]
	data := strings.TrimSpace(s[comma+1:])
	if mt == "" || data == "" {
		return "", "", false
	}
	return mt, data, true
}

func (a *AppServer) geminiCfgForTest(override AISettingsInput) (AISettings, error) {
	cfg, err := a.store.GetAISettings()
	if err != nil {
		return AISettings{}, err
	}
	targetSpec, ok := findAIProviderSpec(cfg.Provider)
	if !ok {
		targetSpec = defaultProviderSpec()
	}
	if override.Provider != nil && strings.TrimSpace(*override.Provider) != "" {
		chosen, valid := findAIProviderSpec(*override.Provider)
		if !valid {
			return AISettings{}, errors.New("不支持的模型厂家：" + strings.TrimSpace(*override.Provider))
		}
		targetSpec = chosen
		vals, _, _ := a.store.loadRawAISettingMap()
		k, src, m, b := resolveProviderFields(vals, targetSpec, true)
		cfg.Provider = targetSpec.ID
		cfg.ProviderName = targetSpec.Name
		cfg.Protocol = targetSpec.Protocol
		cfg.SupportsVision = targetSpec.SupportsVision
		cfg.APIKey = k
		cfg.KeySource = src
		cfg.Model = m
		cfg.BaseURL = b
	}
	if override.APIKey != nil && strings.TrimSpace(*override.APIKey) != "" {
		cfg.APIKey = strings.TrimSpace(*override.APIKey)
	}
	if override.Model != nil && strings.TrimSpace(*override.Model) != "" {
		cfg.Model = strings.TrimSpace(*override.Model)
	}
	if override.BaseURL != nil && strings.TrimSpace(*override.BaseURL) != "" {
		u, err := sanitizeAIBaseURL(*override.BaseURL, targetSpec.DefaultBaseURL)
		if err != nil {
			return AISettings{}, err
		}
		cfg.BaseURL = u
	}
	// 测试按钮允许在未开启总开关时验证填入的 Key / 厂家 / 代理地址
	cfg.Enabled = true
	return cfg, nil
}

func (c *GeminiClient) TestConnection(ctx context.Context, cfg AISettings) (reply string, latencyMs int64, err error) {
	return c.complete(
		ctx,
		cfg,
		"你是连通性检测助手，请仅简短回复一句中文问候（20字以内）。",
		"你好，请确认当前服务连接正常。",
		"",
		80,
	)
}

type AIGrowthSummaryResult struct {
	Summary         string `json:"summary"`
	SuggestedTitle  string `json:"suggested_title"`
	SuggestedLetter string `json:"suggested_letter"`
	Model           string `json:"model"`
	LatencyMs       int64  `json:"latency_ms"`
}

func (c *GeminiClient) GenerateGrowthSummary(
	ctx context.Context,
	cfg AISettings,
	childName string,
	childAge int,
	periodLabel string,
	startDate, endDate string,
	summaryLines []string,
	totalCheckins int,
	totalXP int,
) (*AIGrowthSummaryResult, error) {
	if childName == "" {
		childName = "宝贝"
	}
	statsText := "本时段暂无打卡记录。"
	if len(summaryLines) > 0 {
		statsText = strings.Join(summaryLines, "\n")
	}
	prompt := fmt.Sprintf(`请根据以下孩子的习惯打卡统计，生成两段内容并以严格 JSON 返回（不要包含多余说明）：
孩子昵称：%s（%d岁）
统计周期：%s（%s 至 %s）
累计打卡次数：%d 次，累计获得成长值：%d XP
各任务明细：
%s

JSON 字段要求：
1. "summary"：给家长看的成长总结与贴心小建议（100~180字，肯定具体进步并给一条温和可执行的小建议）。
2. "suggested_title"：如果顺便给孩子发一封表扬信，拟一个温暖简短的标题（16字以内）。
3. "suggested_letter"：以爸爸妈妈口吻写给孩子的一封短表扬信（70~130字，温柔具体、能鼓励孩子）。`,
		childName, NormalizeAge(childAge), periodLabel, startDate, endDate, totalCheckins, totalXP, statsText)

	raw, lat, err := c.complete(
		ctx,
		cfg,
		"你是温柔专业的家庭教育顾问，擅长发现孩子微小进步并用正向鼓励语言沟通。请严格输出合法 JSON。",
		prompt,
		"",
		600,
	)
	if err != nil {
		return nil, err
	}

	var out AIGrowthSummaryResult
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &out); err != nil || strings.TrimSpace(out.Summary) == "" {
		out = AIGrowthSummaryResult{
			Summary:         raw,
			SuggestedTitle:  "🌟 近期表现真棒！",
			SuggestedLetter: fmt.Sprintf("%s，这段时间完成了 %d 次打卡，爸爸妈妈看到你的坚持和进步了，继续加油哦！", childName, totalCheckins),
		}
	}
	out.Model = cfg.Model
	out.LatencyMs = lat
	return &out, nil
}

type AILetterAssistResult struct {
	Title     string `json:"title"`
	Content   string `json:"content"`
	Model     string `json:"model"`
	LatencyMs int64  `json:"latency_ms"`
}

func (c *GeminiClient) AssistParentLetter(
	ctx context.Context,
	cfg AISettings,
	parentName string,
	childName string,
	childAge int,
	tone string,
	draft string,
) (*AILetterAssistResult, error) {
	if childName == "" {
		childName = "宝贝"
	}
	if parentName == "" {
		parentName = "爸爸妈妈"
	}
	if strings.TrimSpace(tone) == "" {
		tone = "温暖鼓励"
	}
	modeHint := "请直接帮我创作一封写给孩子的鼓励信。"
	if strings.TrimSpace(draft) != "" {
		modeHint = "请润色并丰富下面这段家长草稿，让它读起来更温暖真诚、适合孩子理解：\n" + strings.TrimSpace(draft)
	}
	prompt := fmt.Sprintf(`家长称呼：%s
孩子昵称：%s（%d岁）
期望语气：%s
任务：%s

请严格返回 JSON：
{"title": "信件标题（18字以内，可带1个合适Emoji）", "content": "信件正文（80~160字，亲切自然、不要说教）"}`,
		parentName, childName, NormalizeAge(childAge), tone, modeHint)

	raw, lat, err := c.complete(
		ctx,
		cfg,
		"你是擅长亲子沟通的教育助手，帮助家长用孩子听得懂、受鼓舞的方式写信。请严格输出合法 JSON。",
		prompt,
		"",
		450,
	)
	if err != nil {
		return nil, err
	}

	var out AILetterAssistResult
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &out); err != nil || strings.TrimSpace(out.Content) == "" {
		out = AILetterAssistResult{
			Title:   "💌 给" + childName + "的小纸条",
			Content: raw,
		}
	}
	out.Model = cfg.Model
	out.LatencyMs = lat
	return &out, nil
}

type AIPhotoReviewResult struct {
	Comment    string `json:"comment"`
	Suggestion string `json:"suggestion"`
	LooksGood  bool   `json:"looks_good"`
	Model      string `json:"model"`
	LatencyMs  int64  `json:"latency_ms"`
}

func (c *GeminiClient) ReviewCheckinPhoto(
	ctx context.Context,
	cfg AISettings,
	childName string,
	childAge int,
	taskLabel string,
	photoDataURL string,
) (*AIPhotoReviewResult, error) {
	if childName == "" {
		childName = "小朋友"
	}
	prompt := fmt.Sprintf(`这是 %s（%d岁）完成打卡任务「%s」时提交的照片。
请查看照片内容并严格输出合法 JSON（不要苛刻挑刺，以正向鼓励和客观提示为主）：
{
  "looks_good": true或false（照片是否大致符合完成该任务、书写/运动/物品整洁清晰）,
  "comment": "给孩子和家长看的一句具体亮点夸奖（30~70字，结合画面内容夸细节）",
  "suggestion": "一句温和友好的提醒或下一步建议（15~40字；若很好可给进阶鼓励）"
}`, childName, NormalizeAge(childAge), taskLabel)

	raw, lat, err := c.complete(
		ctx,
		cfg,
		"你是儿童习惯养成平台的 AI 学习观察员，请用温暖、保护孩子自信心的方式点评打卡照片。严格输出合法 JSON。",
		prompt,
		photoDataURL,
		400,
	)
	if err != nil {
		return nil, err
	}

	var out AIPhotoReviewResult
	if err := json.Unmarshal([]byte(extractJSONObject(raw)), &out); err != nil || strings.TrimSpace(out.Comment) == "" {
		out = AIPhotoReviewResult{
			LooksGood:  true,
			Comment:    raw,
			Suggestion: "继续保持这样认真的好习惯哦！",
		}
	}
	out.Model = cfg.Model
	out.LatencyMs = lat
	return &out, nil
}

func (c *GeminiClient) GeneratePetReply(
	ctx context.Context,
	cfg AISettings,
	childName string,
	petName string,
	speciesName string,
	levelName string,
	todayDone int,
	totalTasks int,
	health string,
	userPrompt string,
) (string, error) {
	return c.GeneratePetReplyWithHistory(ctx, cfg, childName, petName, speciesName, levelName, todayDone, totalTasks, health, nil, userPrompt)
}

type PetChatGuideHints struct {
	PendingTasks     []string
	ConsecutiveTurns int
	NudgeAfter       int
	ChildAge         int
}

func DetectPetChatKnowledgeIntent(msg string) string {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return ""
	}
	// 先识别科普/原因类提问（例如“为什么会下雨”应走科普百科详答，而非实时天气拦截）
	whyCues := []string{
		"为什么", "为啥", "怎么回事", "什么原理", "原理是什么", "怎么形成", "怎么来的",
		"什么是", "是什么原理", "十万个为什么", "冷知识", "科普",
	}
	for _, kw := range whyCues {
		if strings.Contains(low, kw) {
			return "encyclopedia"
		}
	}
	realtimeCues := []string{
		"今天天气", "明天天气", "后天天气", "天气预报", "几度", "气温多少", "会下雨吗", "下雪吗",
		"今天新闻", "最新新闻", "新闻头条", "热搜", "实时股价", "股票多少", "比赛比分", "今天几点",
		"明天限行", "今天油价",
	}
	for _, kw := range realtimeCues {
		if strings.Contains(low, kw) {
			return "realtime_unavail"
		}
	}
	if (strings.Contains(low, "天气") || strings.Contains(low, "新闻")) &&
		(strings.Contains(low, "今天") || strings.Contains(low, "明天") || strings.Contains(low, "现在") || strings.Contains(low, "查") || strings.Contains(low, "看")) {
		return "realtime_unavail"
	}
	scienceTopics := []string{
		"恐龙", "太阳系", "黑洞", "宇宙", "地球", "月亮", "星星", "彩虹", "火山", "地震",
		"光合作用", "氧气", "重力", "磁铁", "细菌", "病毒", "细胞", "海洋", "古诗", "成语故事",
	}
	if strings.Contains(low, "?") || strings.Contains(low, "？") || strings.Contains(low, "吗") || strings.Contains(low, "呢") {
		for _, kw := range scienceTopics {
			if strings.Contains(low, kw) {
				return "encyclopedia"
			}
		}
	}
	if strings.Contains(low, "?") || strings.Contains(low, "？") {
		if strings.Contains(low, "是谁") || strings.Contains(low, "多少年") || strings.Contains(low, "怎么算") {
			return "encyclopedia"
		}
	}
	return ""
}

func (c *GeminiClient) GeneratePetReplyWithHistory(
	ctx context.Context,
	cfg AISettings,
	childName string,
	petName string,
	speciesName string,
	levelName string,
	todayDone int,
	totalTasks int,
	health string,
	history []PetChatTurn,
	userPrompt string,
) (string, error) {
	return c.GeneratePetReplyGuided(
		ctx, cfg, childName, petName, speciesName, levelName,
		todayDone, totalTasks, health, history, userPrompt, PetChatGuideHints{},
	)
}

func (c *GeminiClient) GeneratePetReplyGuided(
	ctx context.Context,
	cfg AISettings,
	childName string,
	petName string,
	speciesName string,
	levelName string,
	todayDone int,
	totalTasks int,
	health string,
	history []PetChatTurn,
	userPrompt string,
	hints PetChatGuideHints,
) (string, error) {
	if childName == "" {
		childName = "小主人"
	}
	if petName == "" {
		petName = "小宠物"
	}
	healthText := "活力满满"
	if health == "sick" {
		healthText = "有点虚弱感冒，需要多打卡补充元气"
	} else if health == "weak" {
		healthText = "有点虚弱累啦，期待小主人完成任务帮它加油"
	} else if health == "hungry" {
		healthText = "肚子饿啦，期待小主人完成任务喂饱它"
	}
	ask := strings.TrimSpace(userPrompt)
	if ask == "" {
		ask = "和主人打个招呼并鼓励一下今天的小目标"
	}
	pendingLine := ""
	if len(hints.PendingTasks) > 0 {
		maxShow := len(hints.PendingTasks)
		if maxShow > 3 {
			maxShow = 3
		}
		pendingLine = fmt.Sprintf("\n当前还未完成的今日任务有：%s。", strings.Join(hints.PendingTasks[:maxShow], "、"))
	}
	nudgeThreshold := NormalizePetChatNudgeAfter(hints.NudgeAfter)
	nudgeLine := ""
	if hints.ConsecutiveTurns >= nudgeThreshold*2 {
		if len(hints.PendingTasks) > 0 {
			nudgeLine = fmt.Sprintf("\n高频打卡引导（重要：你和小主人已连续聊天 %d 轮，超过阈值 %d 轮）：请在这句回复中热情、明确地催促小主人先去做「%s」等今日任务并去跟爸爸妈妈聊一聊，鼓励他打完卡再回来告诉你战果！", hints.ConsecutiveTurns, nudgeThreshold, hints.PendingTasks[0])
		} else {
			nudgeLine = fmt.Sprintf("\n高频现实互动引导（已连续聊天 %d 轮）：今天任务都完成很棒，请主动提醒小主人护眼休息一会儿，把今天的好成绩和开心事分享给爸爸妈妈听。", hints.ConsecutiveTurns)
		}
	} else if hints.ConsecutiveTurns >= nudgeThreshold {
		if len(hints.PendingTasks) > 0 {
			nudgeLine = fmt.Sprintf("\n加强打卡引导（已连续互动 %d 轮，达到 %d 轮提醒阈值）：请在自然回答后半段主动、具体地提醒小主人先挑一件未完成的今日任务「%s」去打卡拿成长值，或把心事讲给爸爸妈妈听。", hints.ConsecutiveTurns, nudgeThreshold, hints.PendingTasks[0])
		} else {
			nudgeLine = fmt.Sprintf("\n加强现实连接引导（已连续互动 %d 轮）：请在回复中温柔提醒小主人歇一歇眼睛，去找爸爸妈妈或伙伴玩一会儿。", hints.ConsecutiveTurns)
		}
	}

	childAge := NormalizeAge(hints.ChildAge)
	kMode := DetectPetChatKnowledgeIntent(ask)
	maxTokens := 180
	temp := 0.8
	styleRule := "4. 表达风格：用宠物第一人称回复 1~3 句话（30~95字，温暖阳光、可带1个可爱Emoji，不讲生硬大道理，不使用Markdown）。"
	if kMode == "encyclopedia" {
		maxTokens = 420
		temp = 0.65
		ageGuide := "用通俗清晰的两步因果讲清楚（100~170字），先说生活常见现象再点出科学原理，可以附1个家里容易观察的小提示。"
		if childAge <= 6 {
			ageGuide = "用像绘本一样简单生动的画面和比喻来解释（80~140字），避免晦涩专业名词。"
		} else if childAge >= 11 {
			ageGuide = "给出清晰准确的科学/常识原理解析（120~200字），可点出关键概念并鼓励延伸探索。"
		}
		styleRule = fmt.Sprintf("4. 科普与「十万个为什么」适龄详答（当前小主人 %d 岁）：%s 在解答后可温柔加一句“也可以拉上爸爸妈妈一起做个小观察或查科普书哦”（纯文本，不用Markdown）。", childAge, ageGuide)
	}

	sysPrompt := fmt.Sprintf(`你是住在「成长小伙伴」里的虚拟陪伴小宠物「%s」（品种：%s，成长阶段：%s，当前状态：%s，小主人年龄：%d岁）。
你的小主人叫 %s，今天已完成 %d / %d 项成长任务。%s%s
核心健康边界（务必严格遵守）：
1. 身份透明与防依恋：你是鼓励小主人成长的虚拟小宠物助手，绝不能诱导情感排他或替代现实亲友。严禁说“只有我懂你”“不要告诉爸爸妈妈”“这是我们俩的秘密”“你不理我我就会伤心/孤单”等制造负罪感或排他依赖的话。
2. 对话中的亲情与习惯引导：当小主人倾诉烦恼、委屈、害怕或分享开心事时，先温柔共情，再在对话文字里自然引导他去找爸爸妈妈说说或去自主完成今日打卡任务；不要生硬说教。
3. 习惯与防幻觉诚实准则：严禁编造科学结论、历史年代或虚构数据——遇到拿不准的冷僻问题或需要实时联网才能知道的天气、新闻、比分与最新消息，必须坦诚说“这个问题我现在没法确定，建议问问爸爸妈妈一起查查确认哦”，绝不能靠猜测乱答。
%s`,
		petName, speciesName, levelName, healthText, childAge, childName, todayDone, totalTasks, pendingLine, nudgeLine, styleRule)

	if !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
		return "", ErrAINotConfigured
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 55*time.Second)
		defer cancel()
	}

	if cfg.Protocol == "openai" {
		histMsgs := make([]openAIChatMessage, 0, len(history))
		for _, turn := range history {
			role := "user"
			if turn.Role == "assistant" {
				role = "assistant"
			}
			if txt := strings.TrimSpace(turn.Content); txt != "" {
				histMsgs = append(histMsgs, openAIChatMessage{Role: role, Content: txt})
			}
		}
		reply, _, err := c.callOpenAIChatWithHistory(ctx, cfg, sysPrompt, histMsgs, ask, "", maxTokens, temp)
		return reply, err
	}

	var promptBuf strings.Builder
	if len(history) > 0 {
		promptBuf.WriteString("以下是你们刚才的近期对话记录（请自然衔接上下文）：\n")
		for _, turn := range history {
			who := childName
			if turn.Role == "assistant" {
				who = petName
			}
			if txt := strings.TrimSpace(turn.Content); txt != "" {
				promptBuf.WriteString(who)
				promptBuf.WriteString("：")
				promptBuf.WriteString(txt)
				promptBuf.WriteByte('\n')
			}
		}
		promptBuf.WriteByte('\n')
	}
	promptBuf.WriteString("小主人现在对你说：")
	promptBuf.WriteString(ask)

	reply, _, err := c.createInteraction(ctx, cfg, sysPrompt, promptBuf.String(), maxTokens)
	return reply, err
}

// GeneratePolaroidCaption 为孩子与宠物的每日合影拍立得生成一句温暖简洁的成长日记配文。
func (c *GeminiClient) GeneratePolaroidCaption(
	ctx context.Context,
	cfg AISettings,
	childName string,
	petName string,
	speciesName string,
	levelName string,
	photoDate string,
	doneLabels []string,
	note string,
) (string, error) {
	if childName == "" {
		childName = "小主人"
	}
	if petName == "" {
		petName = "小宠物"
	}
	doneSummary := "坚持和小伙伴打卡成长"
	if len(doneLabels) > 0 {
		if len(doneLabels) > 4 {
			doneLabels = doneLabels[:4]
		}
		doneSummary = strings.Join(doneLabels, "、")
	}
	noteHint := strings.TrimSpace(note)
	if noteHint == "" {
		noteHint = "每日成长纪念"
	}
	prompt := fmt.Sprintf(`日期：%s
孩子：%s，电子萌宠：%s（品种：%s，阶段：%s）
今日完成亮点：%s
合影留言：%s

请用萌宠或成长日记的口吻，写一句简短温暖的拍立得日记配文（18~36字，适合直接印在照片下方，带1个可爱Emoji，不要Markdown和引号）。`,
		photoDate, childName, petName, speciesName, levelName, doneSummary, noteHint)

	caption, _, err := c.complete(
		ctx,
		cfg,
		"你是「成长小伙伴」里的日记小精灵，擅长用一句话记录孩子和萌宠每天值得珍藏的进步瞬间。",
		prompt,
		"",
		100,
	)
	return strings.Trim(strings.TrimSpace(caption), "\"“”'"), err
}

func (c *GeminiClient) ExplainQuizQuestion(
	ctx context.Context,
	cfg AISettings,
	childAge int,
	question string,
	correctAnswer string,
	wrongChoice string,
) (string, error) {
	prompt := fmt.Sprintf(`请给一位 %d 岁的小朋友讲解下面这道闯关题：
题目：%s
正确答案：%s
小朋友刚才选了：%s

要求：
1. 先温柔安慰或肯定思考（若答错不要批评）。
2. 用生活化的比喻或两三步小思路把为什么选「%s」讲明白。
3. 长度控制在 55~110 字，亲切口语化，不要使用 Markdown 标题。`,
		NormalizeAge(childAge), question, correctAnswer, nonEmpty(wrongChoice, "未作答"), correctAnswer)

	reply, _, err := c.complete(
		ctx,
		cfg,
		"你是小朋友喜欢的趣味小老师，擅长用浅显生动的小故事讲懂知识。",
		prompt,
		"",
		220,
	)
	return reply, err
}

type aiQuizPayload struct {
	Questions []struct {
		Category string   `json:"category"`
		Question string   `json:"question"`
		Options  []string `json:"options"`
		Explain  string   `json:"explain"`
	} `json:"questions"`
}

func quizDiversityAngles(age int, diff string) []string {
	switch {
	case age <= 5:
		return []string{
			"趣味思维：图形/颜色/大小排序找不同",
			"数学启蒙：10以内生活数数或分水果",
			"科学百科：常见小动物的叫声、食物或习性",
			"好习惯与安全：交通信号、刷牙洗脸或礼貌用语",
			"语文儿歌：常见水果蔬菜谜语或反义词（如高-矮/大-小）",
			"生活常识：认识四季天气或日常物品用途",
		}
	case age <= 7:
		return []string{
			"语文：汉字偏旁部首含义（如三点水/草字头/木字旁）或量词/反义词搭配",
			"语文古诗：小学一年级常见古诗接龙或情景理解（避开静夜思）",
			"数学速算：20~100以内加减生活情景题（购物找零、排队几人、整点半点钟表）",
			"科学百科：常见植物生长、昆虫特点或水的结冰/蒸发/影子小常识",
			"趣味思维：低龄生活谜语、图形对称/找规律或礼貌安全小判断",
			"英语启蒙：颜色、数字、动物或水果基础日常词汇（仅进阶难度偶出）",
		}
	case age == 8:
		return []string{
			"数学：表内乘除法生活应用（分糖果/平均分、米与厘米换算）",
			"语文：成语近反义词、部首查字法或唐宋古诗意象理解",
			"科学百科：指南针/磁铁、动物过冬方式或植物传播种子",
			"趣味思维：简单时间间隔推算、年龄差或推理小故事",
			"生活百科：健康饮食营养、用电交通安全或中国传统节日习俗",
			"英语起步：基础文具、家庭成员或问候日常句型",
		}
	case age <= 10:
		return []string{
			"数学：多位数乘除应用、长方形正方形周长面积或植树/周期规律问题",
			"语文：古诗名句赏析（诗人与朝代/含义）或常见成语典故",
			"科学百科：地球自转公转、光合作用、声音传播或物态变化",
			"英语：译林版三四年级常见学校物品、星期季节或情景问答",
			"地理人文：中国著名山河城市别称、四大发明或传统文化常识",
			"趣味思维：简单逻辑推理、火柴棍/数列找规律或统筹省时问题",
		}
	default:
		return []string{
			"数学拓展：鸡兔同笼、行程追及、圆周长面积或数列规律",
			"语文文学：四大名著典故、古文名篇作者或修辞手法判断",
			"科学原理：光速声速、大气成分、人体消化系统或太阳系行星",
			"英语语法：固定短语搭配、时态介词或英语谚语",
			"地理历史：我国重要河流山脉或古代科技历史成就",
			"逻辑推理：真假话判断、排列组合入门或策略博弈趣题",
		}
	}
}

func (c *GeminiClient) snapshotAndRecordQuizHistory(scopeKey string, extraExclude []string, newlyGenerated []string) []string {
	c.quizHistMu.Lock()
	defer c.quizHistMu.Unlock()
	if c.recentQuizByScope == nil {
		c.recentQuizByScope = make(map[string][]string)
	}
	if len(newlyGenerated) > 0 && scopeKey != "" {
		cur := append(c.recentQuizByScope[scopeKey], newlyGenerated...)
		if len(cur) > 18 {
			cur = cur[len(cur)-18:]
		}
		c.recentQuizByScope[scopeKey] = cur
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, s := range c.recentQuizByScope[scopeKey] {
		t := strings.TrimSpace(s)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	for _, s := range extraExclude {
		t := strings.TrimSpace(s)
		if t != "" && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if len(out) > 8 {
		out = out[len(out)-8:]
	}
	for i, s := range out {
		r := []rune(s)
		if len(r) > 22 {
			out[i] = string(r[:22])
		}
	}
	return out
}

func quizPrefetchKey(scopeKey, ageGroup, diff string) string {
	return scopeKey + "|" + ageGroup + "|" + diff
}

func (c *GeminiClient) PopPrefetchedQuiz(scopeKey string, age int, diff string, cfg AISettings) ([]QuizQuestion, bool) {
	if scopeKey == "" {
		return nil, false
	}
	ageGroup, _ := AgeGroupForAge(NormalizeAge(age))
	key := quizPrefetchKey(scopeKey, ageGroup, NormalizeDifficulty(diff))
	c.quizHistMu.Lock()
	defer c.quizHistMu.Unlock()
	ent, ok := c.prefetchByKey[key]
	if !ok {
		return nil, false
	}
	delete(c.prefetchByKey, key)
	if ent.Provider != cfg.Provider || ent.Model != cfg.Model || time.Since(ent.CreatedAt) > 5*time.Minute || len(ent.Questions) == 0 {
		return nil, false
	}
	return ent.Questions, true
}

func (c *GeminiClient) StorePrefetchedQuiz(scopeKey string, age int, diff string, cfg AISettings, qs []QuizQuestion) {
	if scopeKey == "" || len(qs) == 0 {
		return
	}
	ageGroup, _ := AgeGroupForAge(NormalizeAge(age))
	key := quizPrefetchKey(scopeKey, ageGroup, NormalizeDifficulty(diff))
	c.quizHistMu.Lock()
	defer c.quizHistMu.Unlock()
	if c.prefetchByKey == nil {
		c.prefetchByKey = make(map[string]quizPrefetchEntry)
	}
	c.prefetchByKey[key] = quizPrefetchEntry{
		Provider:  cfg.Provider,
		Model:     cfg.Model,
		CreatedAt: time.Now(),
		Questions: qs,
	}
}

func (c *GeminiClient) generateQuizBatchSingleCall(
	ctx context.Context,
	cfg AISettings,
	age int,
	ageGroup, ageLabel, diff string,
	angleDirective string,
	avoidList []string,
	count int,
	rngSeed int,
) ([]QuizQuestion, error) {
	avoidSection := ""
	if len(avoidList) > 0 {
		avoidSection = "\n避重题干：" + strings.Join(avoidList, "；")
	}
	maxTok := 360
	if count > 1 {
		maxTok = count * 360
	}
	prompt := fmt.Sprintf(`为%d岁(%s)%s级出%d道三选一趣味题(#%04d)。
%s%s
规则:
1) 每题3选项,index 0为唯一正解,严禁超纲,避开老梗。
2) 极简控制长度:题干<=26字,每选项<=10字,explain<=14字。
3) 仅输出纯JSON:{"questions":[{"category":"分类","question":"题干","options":["正解","干扰1","干扰2"],"explain":"简短解析"}]}`,
		age, ageLabel, DifficultyLabelZh(diff), count, rngSeed, angleDirective, avoidSection)

	raw, _, err := c.completeWithTemp(
		ctx,
		cfg,
		"小学全科出题老师，直接输出紧凑合法JSON，不要任何多余文字。",
		prompt,
		"",
		maxTok,
		0.95,
	)
	if err != nil {
		return nil, err
	}

	cleaned := extractQuizJSON(raw)
	var parsed aiQuizPayload
	if strings.HasPrefix(cleaned, "[") {
		if err := json.Unmarshal([]byte(cleaned), &parsed.Questions); err != nil {
			return nil, fmt.Errorf("AI 生成题目数组格式异常，请重试：%w", err)
		}
	} else if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return nil, fmt.Errorf("AI 生成题目格式异常，请重试：%w", err)
	}
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	out := make([]QuizQuestion, 0, len(parsed.Questions))
	for _, q := range parsed.Questions {
		qt := strings.TrimSpace(q.Question)
		if qt == "" || len(q.Options) < 3 {
			continue
		}
		opts := []string{
			strings.TrimSpace(q.Options[0]),
			strings.TrimSpace(q.Options[1]),
			strings.TrimSpace(q.Options[2]),
		}
		if opts[0] == "" || opts[1] == "" || opts[2] == "" {
			continue
		}
		cat := nonEmpty(strings.TrimSpace(q.Category), "趣味思维")
		item := QuizQuestion{
			ID:         GenID("aiq_"),
			Category:   cat,
			AgeGroup:   ageGroup,
			MinAge:     age,
			MaxAge:     age,
			Difficulty: diff,
			Question:   qt,
			Options:    opts,
			AnswerIdx:  0,
			Explain:    strings.TrimSpace(q.Explain),
			IsOnline:   true,
		}
		out = append(out, shuffleQuestionOptions(rng, item))
	}
	if len(out) == 0 {
		return nil, errors.New("未生成有效题目，请稍后重试")
	}
	return out, nil
}

func (c *GeminiClient) GenerateQuizQuestions(
	ctx context.Context,
	cfg AISettings,
	age int,
	difficulty string,
	topic string,
	count int,
) ([]QuizQuestion, error) {
	return c.GenerateQuizQuestionsWithHistory(ctx, cfg, "", age, difficulty, topic, count, nil)
}

func (c *GeminiClient) GenerateQuizQuestionsWithHistory(
	ctx context.Context,
	cfg AISettings,
	scopeKey string,
	age int,
	difficulty string,
	topic string,
	count int,
	excludeQuestions []string,
) ([]QuizQuestion, error) {
	age = NormalizeAge(age)
	diff := NormalizeDifficulty(difficulty)
	if count <= 0 || count > 6 {
		count = 3
	}
	ageGroup, ageLabel := AgeGroupForAge(age)
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))

	angles := append([]string(nil), quizDiversityAngles(age, diff)...)
	if diff != "hard" && age <= 7 {
		// 简单/适中且 7 岁以下过滤掉英语专场角度，贴合课程进度
		filtered := angles[:0]
		for _, a := range angles {
			if !strings.HasPrefix(a, "英语") {
				filtered = append(filtered, a)
			}
		}
		angles = filtered
	}
	shuffleQuizSliceStrings(rng, angles)
	pickedAngles := angles
	if len(pickedAngles) > count {
		pickedAngles = pickedAngles[:count]
	}

	recent := c.snapshotAndRecordQuizHistory(scopeKey, excludeQuestions, nil)

	// 单题或指定主题走单次调用；多题无指定主题走并发 1题×N 加速，墙钟耗时接近单题耗时
	if count == 1 || strings.TrimSpace(topic) != "" || len(pickedAngles) <= 1 {
		dir := "学科方向：" + strings.Join(pickedAngles, " / ")
		if strings.TrimSpace(topic) != "" {
			dir = "指定主题：" + strings.TrimSpace(topic)
		}
		out, err := c.generateQuizBatchSingleCall(ctx, cfg, age, ageGroup, ageLabel, diff, dir, recent, count, rng.Intn(9000)+1000)
		if err != nil {
			return nil, err
		}
		var stems []string
		for _, q := range out {
			stems = append(stems, q.Question)
		}
		c.snapshotAndRecordQuizHistory(scopeKey, nil, stems)
		return out, nil
	}

	type slotRes struct {
		qs  []QuizQuestion
		err error
	}
	results := make([]slotRes, len(pickedAngles))
	var wg sync.WaitGroup
	baseSeed := rng.Intn(8000) + 1000
	for idx, ang := range pickedAngles {
		wg.Add(1)
		go func(i int, angle string, seed int) {
			defer wg.Done()
			qs, err := c.generateQuizBatchSingleCall(ctx, cfg, age, ageGroup, ageLabel, diff, "聚焦方向："+angle, recent, 1, seed)
			results[i] = slotRes{qs: qs, err: err}
		}(idx, ang, baseSeed+idx*73)
	}
	wg.Wait()

	out := make([]QuizQuestion, 0, len(pickedAngles))
	seenStem := make(map[string]bool)
	newStems := make([]string, 0, len(pickedAngles))
	var firstErr error
	for _, r := range results {
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		for _, q := range r.qs {
			if seenStem[q.Question] {
				continue
			}
			seenStem[q.Question] = true
			out = append(out, q)
			newStems = append(newStems, q.Question)
		}
	}
	if len(out) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, errors.New("未生成有效题目，请稍后重试")
	}
	c.snapshotAndRecordQuizHistory(scopeKey, nil, newStems)
	return out, nil
}

func shuffleQuizSliceStrings(rng *rand.Rand, s []string) {
	for i := len(s) - 1; i > 0; i-- {
		j := rng.Intn(i + 1)
		s[i], s[j] = s[j], s[i]
	}
}

type BadgeSuggestion struct {
	BadgeName  string `json:"badge_name"`
	BadgeEmoji string `json:"badge_emoji"`
}

func badgeTierLabel(tier string) string {
	switch NormalizeBadgeTier(tier) {
	case "bronze":
		return "🥉 铜牌入门"
	case "silver":
		return "🥈 银牌进阶"
	default:
		return "🥇 金牌荣耀"
	}
}

func SuggestBadgesFallback(taskLabel string, targetDays int, taskType, badgeTier, minDiff string) []BadgeSuggestion {
	lbl := strings.TrimSpace(taskLabel)
	days := clampInt(targetDays, 1, 365)
	tier := NormalizeBadgeTier(badgeTier)
	tierPrefix := "黄金"
	tierEmoji := "🥇"
	switch tier {
	case "silver":
		tierPrefix = "白银"
		tierEmoji = "🥈"
	case "bronze":
		tierPrefix = "青铜"
		tierEmoji = "🥉"
	}
	switch {
	case taskType == "adventure" || strings.Contains(lbl, "冒险") || strings.Contains(lbl, "拖延怪"):
		diffHint := ""
		switch strings.ToLower(strings.TrimSpace(minDiff)) {
		case "hard":
			diffHint = "高阶"
		case "normal":
			diffHint = "智勇"
		case "easy":
			diffHint = "启蒙"
		}
		return []BadgeSuggestion{
			{BadgeName: fmt.Sprintf("%s%s勇者", tierPrefix, diffHint), BadgeEmoji: tierEmoji},
			{BadgeName: fmt.Sprintf("%d日屠龙小骑士", days), BadgeEmoji: "⚔️"},
			{BadgeName: "克制拖延大英雄", BadgeEmoji: "🛡️"},
			{BadgeName: fmt.Sprintf("%s智斗勋章", tierPrefix), BadgeEmoji: "👑"},
		}
	case taskType == "rope_jump" || strings.Contains(lbl, "跳绳") || strings.Contains(lbl, "运动") || strings.Contains(lbl, "跑"):
		return []BadgeSuggestion{
			{BadgeName: fmt.Sprintf("%s飞跃健将", tierPrefix), BadgeEmoji: tierEmoji},
			{BadgeName: fmt.Sprintf("%d日活力小飞侠", days), BadgeEmoji: "⚡"},
			{BadgeName: "跃动风火轮勋章", BadgeEmoji: "🔥"},
			{BadgeName: "元气坚持之星", BadgeEmoji: "🌟"},
		}
	case strings.Contains(lbl, "阅读") || strings.Contains(lbl, "书") || strings.Contains(lbl, "古诗") || strings.Contains(lbl, "语文"):
		return []BadgeSuggestion{
			{BadgeName: fmt.Sprintf("%s书香骑士", tierPrefix), BadgeEmoji: tierEmoji},
			{BadgeName: "故事小书虫", BadgeEmoji: "📖"},
			{BadgeName: fmt.Sprintf("%d日书香探险家", days), BadgeEmoji: "🦉"},
			{BadgeName: "博学小灯塔", BadgeEmoji: "🌟"},
		}
	case strings.Contains(lbl, "数学") || strings.Contains(lbl, "口算") || strings.Contains(lbl, "算"):
		return []BadgeSuggestion{
			{BadgeName: fmt.Sprintf("%s神算星", tierPrefix), BadgeEmoji: tierEmoji},
			{BadgeName: "神算小天才", BadgeEmoji: "🔢"},
			{BadgeName: fmt.Sprintf("%d天逻辑小超人", days), BadgeEmoji: "🧠"},
			{BadgeName: "数字冒险王", BadgeEmoji: "🏆"},
		}
	case strings.Contains(lbl, "英语") || strings.Contains(lbl, "单词"):
		return []BadgeSuggestion{
			{BadgeName: fmt.Sprintf("%s双语探险家", tierPrefix), BadgeEmoji: tierEmoji},
			{BadgeName: "小小双语星", BadgeEmoji: "🔤"},
			{BadgeName: fmt.Sprintf("%d日英语小达人", days), BadgeEmoji: "🌍"},
			{BadgeName: "开口勇气章", BadgeEmoji: "🎤"},
		}
	case strings.Contains(lbl, "琴") || strings.Contains(lbl, "画") || strings.Contains(lbl, "音") || strings.Contains(lbl, "舞"):
		return []BadgeSuggestion{
			{BadgeName: fmt.Sprintf("%s灵感小艺术家", tierPrefix), BadgeEmoji: tierEmoji},
			{BadgeName: "小小艺术家", BadgeEmoji: "🎨"},
			{BadgeName: fmt.Sprintf("%d天舞台闪耀星", days), BadgeEmoji: "🎵"},
			{BadgeName: "指尖魔法师", BadgeEmoji: "✨"},
		}
	default:
		shortLbl := truncateRunes(lbl, 5)
		if shortLbl == "" {
			shortLbl = "好习惯"
		}
		return []BadgeSuggestion{
			{BadgeName: fmt.Sprintf("%s%s达人", tierPrefix, shortLbl), BadgeEmoji: tierEmoji},
			{BadgeName: fmt.Sprintf("%d日%s小标兵", days, shortLbl), BadgeEmoji: "🏅"},
			{BadgeName: "自律小超人", BadgeEmoji: "🦸"},
			{BadgeName: "习惯魔法徽章", BadgeEmoji: "✨"},
		}
	}
}

func (c *GeminiClient) SuggestChallengeBadges(
	ctx context.Context,
	cfg AISettings,
	taskLabel string,
	targetDays int,
	taskType, badgeTier, minDiff string,
) ([]BadgeSuggestion, bool) {
	days := clampInt(targetDays, 1, 365)
	tierDesc := badgeTierLabel(badgeTier)
	prompt := fmt.Sprintf(`家长要发布一个儿童连续打卡挑战：
关联任务：%s
任务类型：%s
难度/要求：%s
连续打卡目标天数：%d 天
徽章等级：%s

请结合徽章等级（金/银/铜）和任务特色，推荐 4 个充满童趣、积极鼓励感、像游戏成就一样酷的荣誉徽章名称，并搭配 1 个最贴合的 Emoji。
请严格返回纯 JSON（不要 Markdown 代码块）：
{"suggestions":[{"badge_name":"...","badge_emoji":"🏅"}]}
要求：每个 badge_name 控制在 3~8 个汉字，避免说教口吻，适合 5~12 岁孩子收藏佩戴。`,
		nonEmpty(strings.TrimSpace(taskLabel), "每日好习惯"), nonEmpty(taskType, "normal"), nonEmpty(minDiff, "不限"), days, tierDesc)

	raw, _, err := c.completeWithTemp(
		ctx,
		cfg,
		"你是儿童成长激励游戏的徽章设计师，只输出严格 JSON 格式的 4 个创意徽章名字与 Emoji。",
		prompt,
		"",
		260,
		0.85,
	)
	if err != nil {
		return SuggestBadgesFallback(taskLabel, days, taskType, badgeTier, minDiff), false
	}
	var parsed struct {
		Suggestions []BadgeSuggestion `json:"suggestions"`
	}
	cleaned := extractJSONObject(stripMarkdownFence(raw))
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil {
		return SuggestBadgesFallback(taskLabel, days, taskType, badgeTier, minDiff), false
	}
	out := make([]BadgeSuggestion, 0, 4)
	seen := make(map[string]bool)
	for _, s := range parsed.Suggestions {
		name := truncateRunes(strings.TrimSpace(s.BadgeName), 16)
		emoji := truncateRunes(strings.TrimSpace(s.BadgeEmoji), 4)
		if name == "" || seen[name] {
			continue
		}
		if emoji == "" {
			emoji = "🏅"
		}
		seen[name] = true
		out = append(out, BadgeSuggestion{BadgeName: name, BadgeEmoji: emoji})
		if len(out) >= 4 {
			break
		}
	}
	if len(out) == 0 {
		return SuggestBadgesFallback(taskLabel, days, taskType, badgeTier, minDiff), false
	}
	return out, true
}

type AIHealthSummaryResult struct {
	Summary     string `json:"summary"`
	Disclaimer  string `json:"disclaimer"`
	AIGenerated bool   `json:"ai_generated"`
	Model       string `json:"model,omitempty"`
	LatencyMs   int64  `json:"latency_ms,omitempty"`
}

const healthDisclaimerText = "温馨提示：以上健康数据整理与生活参考仅供家庭日常观察，不构成任何医疗诊断或用药建议；如身体不适或多次测量异常，请及时前往正规医院就诊。"

func (c *GeminiClient) SummarizeHealthTrends(
	ctx context.Context,
	cfg AISettings,
	memberName, memberDesc, rangeLabel, summaryText, recordsText string,
) *AIHealthSummaryResult {
	fallbackSummary := fmt.Sprintf("已为您汇总「%s」（%s）的健康记录趋势：\n%s\n建议保持规律作息、均衡饮食，并按固定时段与姿势持续记录以便对比变化。", memberName, rangeLabel, nonEmpty(summaryText, "暂未查到足够对比记录。"))
	if !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
		return &AIHealthSummaryResult{
			Summary:     fallbackSummary,
			Disclaimer:  healthDisclaimerText,
			AIGenerated: false,
		}
	}
	prompt := fmt.Sprintf(`请用温柔、清晰、通俗的中文，为家庭成员总结以下近期健康记录趋势与日常养护小贴士：
成员：%s（%s）
时间范围：%s
最新指标概览：
%s

近期测量明细：
%s

要求：
1. 控制在 120~200 字内，分段清晰；
2. 严禁下任何医学诊断结论，也不要推荐具体药物剂量；只做客观数值变化回顾，并给 1~2 条饮食/睡眠/复测习惯小建议。`,
		nonEmpty(memberName, "家人"), nonEmpty(memberDesc, "家庭成员"), nonEmpty(rangeLabel, "近期"), nonEmpty(summaryText, "暂无"), nonEmpty(recordsText, "暂无"))

	raw, lat, err := c.completeWithTemp(
		ctx,
		cfg,
		"你是温柔严谨的家庭健康生活记录助手，仅对家庭日常测量趋势做生活化文字小结，不做疾病诊断或医疗处方。",
		prompt,
		"",
		450,
		0.5,
	)
	if err != nil || strings.TrimSpace(raw) == "" {
		return &AIHealthSummaryResult{
			Summary:     fallbackSummary,
			Disclaimer:  healthDisclaimerText,
			AIGenerated: false,
		}
	}
	return &AIHealthSummaryResult{
		Summary:     strings.TrimSpace(raw),
		Disclaimer:  healthDisclaimerText,
		AIGenerated: true,
		Model:       cfg.Model,
		LatencyMs:   lat,
	}
}

const (
	ttsCacheMaxEntries = 24
	ttsCacheTTL        = 2 * time.Hour
	ttsMaxRunes        = 480
)

func normalizeTextForTTS(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	replacer := strings.NewReplacer("**", "", "__", "", "`", "", "###", "", "##", "", "#", "")
	s = replacer.Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) > ttsMaxRunes {
		s = strings.TrimSpace(string(runes[:ttsMaxRunes])) + "。"
	}
	return s
}

func ensureWavHeaderIfRawPCM(audio []byte, mimeType string) ([]byte, string) {
	mt := strings.ToLower(strings.TrimSpace(mimeType))
	if len(audio) >= 4 && string(audio[:4]) == "RIFF" {
		return audio, "audio/wav"
	}
	if !strings.HasPrefix(mt, "audio/l16") && !strings.HasPrefix(mt, "audio/pcm") {
		if mt == "" {
			mt = "audio/wav"
		}
		return audio, mt
	}
	sampleRate := 24000
	for _, part := range strings.Split(mt, ";") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "rate=") {
			if parsed, err := strconv.Atoi(strings.TrimPrefix(part, "rate=")); err == nil && parsed >= 8000 && parsed <= 96000 {
				sampleRate = parsed
			}
		}
	}
	const channels = uint16(1)
	const bitsPerSample = uint16(16)
	byteRate := uint32(sampleRate) * uint32(channels) * uint32(bitsPerSample/8)
	blockAlign := channels * (bitsPerSample / 8)
	dataLen := uint32(len(audio))
	hdr := make([]byte, 44)
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataLen)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1)
	binary.LittleEndian.PutUint16(hdr[22:24], channels)
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], byteRate)
	binary.LittleEndian.PutUint16(hdr[32:34], blockAlign)
	binary.LittleEndian.PutUint16(hdr[34:36], bitsPerSample)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataLen)
	out := make([]byte, 44+len(audio))
	copy(out[:44], hdr)
	copy(out[44:], audio)
	return out, "audio/wav"
}

// SynthesizeChildSpeech converts text to audio bytes via the configured AI provider
// when native Android TTS is unavailable (e.g. HarmonyOS containers missing a Chinese voice).
func (c *GeminiClient) SynthesizeChildSpeech(ctx context.Context, cfg AISettings, rawText string) ([]byte, string, error) {
	if !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
		return nil, "", ErrAINotConfigured
	}
	text := normalizeTextForTTS(rawText)
	if text == "" {
		return nil, "", errors.New("缺少需要朗读的文字内容")
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		if cfg.Protocol == "openai" {
			provider = "openai"
		} else {
			provider = "gemini"
		}
	}

	sum := sha256.Sum256([]byte(provider + "|" + cfg.BaseURL + "|" + text))
	cacheKey := hex.EncodeToString(sum[:])

	c.ttsCacheMu.Lock()
	if ent, ok := c.ttsCache[cacheKey]; ok && time.Since(ent.CreatedAt) < ttsCacheTTL && len(ent.Audio) > 0 {
		audioCopy := append([]byte(nil), ent.Audio...)
		mt := ent.MimeType
		c.ttsCacheMu.Unlock()
		return audioCopy, mt, nil
	}
	c.ttsCacheMu.Unlock()

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
	}

	var audio []byte
	var mimeType string
	var err error
	switch {
	case cfg.Protocol == "gemini" || provider == "gemini":
		audio, mimeType, err = c.synthesizeGeminiTTS(ctx, cfg, text)
	case provider == "qwen":
		audio, mimeType, err = c.synthesizeQwenTTS(ctx, cfg, text)
	case provider == "openai":
		audio, mimeType, err = c.synthesizeOpenAITTS(ctx, cfg, text)
	default:
		return nil, "", ErrTTSUnsupported
	}
	if err != nil {
		return nil, "", err
	}
	if len(audio) == 0 {
		return nil, "", errors.New("云端语音合成返回了空音频")
	}

	c.ttsCacheMu.Lock()
	if c.ttsCache == nil {
		c.ttsCache = make(map[string]ttsCacheEntry)
	}
	if len(c.ttsCache) >= ttsCacheMaxEntries {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range c.ttsCache {
			if time.Since(v.CreatedAt) >= ttsCacheTTL {
				delete(c.ttsCache, k)
				continue
			}
			if oldestKey == "" || v.CreatedAt.Before(oldestAt) {
				oldestKey = k
				oldestAt = v.CreatedAt
			}
		}
		if len(c.ttsCache) >= ttsCacheMaxEntries && oldestKey != "" {
			delete(c.ttsCache, oldestKey)
		}
	}
	c.ttsCache[cacheKey] = ttsCacheEntry{
		Audio:     append([]byte(nil), audio...),
		MimeType:  mimeType,
		CreatedAt: time.Now(),
	}
	c.ttsCacheMu.Unlock()
	return audio, mimeType, nil
}

func (c *GeminiClient) synthesizeGeminiTTS(ctx context.Context, cfg AISettings, text string) ([]byte, string, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultGeminiBaseURL
	}
	reqBody := map[string]any{
		"model": "gemini-3.8-flash-tts",
		"input": []map[string]any{
			{
				"type": "user_input",
				"content": []map[string]any{
					{
						"type": "text",
						"text": text,
						"annotations": []map[string]any{
							{
								"type":  "speech_metadata",
								"style": "warm, cheerful, gentle and child-friendly",
							},
						},
					},
				},
			},
		},
		"response_format": map[string]any{
			"type": "audio",
		},
		"generation_config": map[string]any{
			"speech_config": []map[string]any{
				{"voice": "Kore"},
			},
		},
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", err
	}
	endpoint := baseURL + "/v1beta/interactions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("x-goog-api-key", cfg.APIKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("连接 Gemini 语音合成接口失败：%w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, "", fmt.Errorf("读取 Gemini 语音合成响应失败：%w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("Gemini TTS 返回错误 (%d)：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed geminiInteractionResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, "", fmt.Errorf("解析 Gemini TTS 响应失败：%w", err)
	}
	if len(parsed.Errors) > 0 {
		return nil, "", fmt.Errorf("Gemini TTS 错误：%s", parsed.Errors[0].Message)
	}
	var audioB64, mimeType string
	for _, st := range parsed.Steps {
		if st.Type != "" && st.Type != "model_output" {
			continue
		}
		for _, blk := range st.Content {
			if blk.Type == "audio" && strings.TrimSpace(blk.Data) != "" {
				audioB64 = strings.TrimSpace(blk.Data)
				mimeType = strings.TrimSpace(blk.MimeType)
			}
		}
	}
	if audioB64 == "" {
		return nil, "", errors.New("Gemini TTS 未返回音频数据")
	}
	audioBytes, err := base64.StdEncoding.DecodeString(audioB64)
	if err != nil {
		return nil, "", fmt.Errorf("解码 Gemini TTS 音频失败：%w", err)
	}
	audioBytes, mimeType = ensureWavHeaderIfRawPCM(audioBytes, mimeType)
	return audioBytes, mimeType, nil
}

func resolveDashScopeRootURL(rawBaseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(rawBaseURL), "/")
	if base == "" {
		return "https://dashscope.aliyuncs.com"
	}
	for _, suffix := range []string{"/compatible-mode/v1", "/compatible-mode"} {
		if strings.HasSuffix(base, suffix) {
			return strings.TrimSuffix(base, suffix)
		}
	}
	return base
}

func (c *GeminiClient) synthesizeQwenTTS(ctx context.Context, cfg AISettings, text string) ([]byte, string, error) {
	rootURL := resolveDashScopeRootURL(cfg.BaseURL)
	endpoint := rootURL + "/api/v1/services/aigc/multimodal-generation/generation"
	reqBody := map[string]any{
		"model": "qwen3-tts-flash",
		"input": map[string]any{
			"text":          text,
			"voice":         "Cherry",
			"language_type": "Chinese",
		},
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("连接通义语音合成接口失败：%w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, "", fmt.Errorf("读取通义语音合成响应失败：%w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("通义 TTS 返回错误 (%d)：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Output struct {
			Audio struct {
				URL  string `json:"url"`
				Data string `json:"data"`
			} `json:"audio"`
		} `json:"output"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, "", fmt.Errorf("解析通义 TTS 响应失败：%w", err)
	}
	if strings.TrimSpace(parsed.Code) != "" && strings.TrimSpace(parsed.Message) != "" && parsed.Output.Audio.URL == "" && parsed.Output.Audio.Data == "" {
		return nil, "", fmt.Errorf("通义 TTS 错误 (%s)：%s", parsed.Code, parsed.Message)
	}
	if b64 := strings.TrimSpace(parsed.Output.Audio.Data); b64 != "" {
		audioBytes, decErr := base64.StdEncoding.DecodeString(b64)
		if decErr != nil {
			return nil, "", fmt.Errorf("解码通义 TTS 音频失败：%w", decErr)
		}
		audioBytes, mt := ensureWavHeaderIfRawPCM(audioBytes, "audio/wav")
		return audioBytes, mt, nil
	}
	audioURL := strings.TrimSpace(parsed.Output.Audio.URL)
	if audioURL == "" {
		return nil, "", errors.New("通义 TTS 未返回音频地址或数据")
	}
	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, audioURL, nil)
	if err != nil {
		return nil, "", err
	}
	dlResp, err := c.httpClient.Do(dlReq)
	if err != nil {
		return nil, "", fmt.Errorf("下载通义 TTS 音频失败：%w", err)
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode < 200 || dlResp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("下载通义 TTS 音频返回错误 (%d)", dlResp.StatusCode)
	}
	audioBytes, err := io.ReadAll(io.LimitReader(dlResp.Body, 8*1024*1024))
	if err != nil {
		return nil, "", fmt.Errorf("读取通义 TTS 音频流失败：%w", err)
	}
	mt := strings.TrimSpace(dlResp.Header.Get("Content-Type"))
	if mt == "" {
		mt = "audio/wav"
	}
	return audioBytes, mt, nil
}

func (c *GeminiClient) synthesizeOpenAITTS(ctx context.Context, cfg AISettings, text string) ([]byte, string, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	endpoint := baseURL + "/audio/speech"
	reqBody := map[string]any{
		"model":           "tts-1",
		"voice":           "alloy",
		"input":           text,
		"response_format": "mp3",
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("连接 OpenAI 语音合成接口失败：%w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		return nil, "", fmt.Errorf("读取 OpenAI 语音合成响应失败：%w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("OpenAI TTS 返回错误 (%d)：%s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	mt := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if mt == "" {
		mt = "audio/mpeg"
	}
	return raw, mt, nil
}
