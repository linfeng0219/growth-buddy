package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"time"
)

var ErrAINotConfigured = errors.New("后台尚未启用或配置 AI 模型 API Key，请先在管理员控制台「AI 模型配置」中设置")

type GeminiClient struct {
	httpClient *http.Client
}

func NewGeminiClient() *GeminiClient {
	return &GeminiClient{
		httpClient: &http.Client{Timeout: 60 * time.Second},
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
	if !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
		return "", 0, ErrAINotConfigured
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 55*time.Second)
		defer cancel()
	}
	if cfg.Protocol == "openai" {
		return c.callOpenAIChat(ctx, cfg, systemPrompt, promptText, photoDataURL, maxTokens)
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
) (string, int64, error) {
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return "", 0, errors.New("请先填写或选择模型 ID")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		return "", 0, errors.New("请先配置接口 Base URL")
	}

	msgs := make([]openAIChatMessage, 0, 2)
	if sys := buildCombinedSystemPrompt(systemPrompt, cfg.SystemPrompt); sys != "" {
		msgs = append(msgs, openAIChatMessage{Role: "system", Content: sys})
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

	reqBody := openAIChatRequest{
		Model:       model,
		Messages:    msgs,
		MaxTokens:   maxTokens,
		Temperature: 0.7,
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
	if childName == "" {
		childName = "小主人"
	}
	if petName == "" {
		petName = "小宠物"
	}
	healthText := "活力满满"
	if health == "sick" {
		healthText = "有点虚弱感冒，需要多打卡补充元气"
	} else if health == "hungry" {
		healthText = "肚子饿啦，期待小主人完成任务喂饱它"
	}
	ask := strings.TrimSpace(userPrompt)
	if ask == "" {
		ask = "和主人打个招呼并鼓励一下今天的小目标"
	}
	prompt := fmt.Sprintf(`你是电子萌宠「%s」（品种：%s，成长阶段：%s，当前状态：%s）。
你的小主人叫 %s，今天已完成 %d / %d 项成长任务。
小主人现在对你说/点击互动：%s

请完全用宠物第一人称直接回复 1~2 句话（25~60字，可爱、暖心、有活力，可以带1个可爱Emoji，不要讲大道理，不要使用Markdown）。`,
		petName, speciesName, levelName, healthText, childName, todayDone, totalTasks, ask)

	reply, _, err := c.complete(
		ctx,
		cfg,
		"你是一只住在「成长小伙伴」里的小宠物，性格软萌、忠诚、擅长用简短活泼的儿童语言陪伴和鼓励小主人。",
		prompt,
		"",
		150,
	)
	return reply, err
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

func (c *GeminiClient) GenerateQuizQuestions(
	ctx context.Context,
	cfg AISettings,
	age int,
	difficulty string,
	topic string,
	count int,
) ([]QuizQuestion, error) {
	age = NormalizeAge(age)
	diff := NormalizeDifficulty(difficulty)
	if count <= 0 || count > 6 {
		count = 3
	}
	ageGroup, ageLabel := AgeGroupForAge(age)
	topicHint := "综合语文、数学、科学百科、英语或趣味思维"
	if strings.TrimSpace(topic) != "" {
		topicHint = strings.TrimSpace(topic)
	}
	prompt := fmt.Sprintf(`请为 %s 岁（%s）小朋友创作 %d 道「%s」难度的三选一趣味闯关题。
出题主题：%s

重要规则：
1. 每道题严格 3 个选项，第 1 个选项（index 0）必须是唯一正确答案（后端会自动打乱），其余 2 个是合理干扰项。
2. 严禁超纲（如 6~7 岁不能考乘除法）。
3. 严格输出如下 JSON：
{"questions":[{"category":"数学/语文/科学百科/英语/趣味思维","question":"题干","options":["正确答案","干扰项1","干扰项2"],"explain":"一句话解析"}]}`,
		fmt.Sprintf("%d", age), ageLabel, count, DifficultyLabelZh(diff), topicHint)

	raw, _, err := c.complete(
		ctx,
		cfg,
		"你是熟悉中国小学课程标准（苏教/人教/译林）的少儿教育出题专家。请只输出纯 JSON，不要包含 Markdown 代码块或任何解释。",
		prompt,
		"",
		2400,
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
			IsOnline:   true,
		}
		out = append(out, shuffleQuestionOptions(rng, item))
	}
	if len(out) == 0 {
		return nil, errors.New("未生成有效题目，请稍后重试")
	}
	return out, nil
}
