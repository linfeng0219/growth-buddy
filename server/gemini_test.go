package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newAITestServer(t *testing.T) (*httptest.Server, *AppServer, *Store) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ai_test.db")
	relDir := filepath.Join(dir, "releases")
	store, err := NewStore(dbPath, relDir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	app := NewAppServer(store, "")
	ts := httptest.NewServer(app)
	t.Cleanup(ts.Close)
	return ts, app, store
}

func doRawHTTP(t *testing.T, ts *httptest.Server, method, path, token string, body any) (int, string, map[string]any) {
	t.Helper()
	if body == nil {
		req, err := http.NewRequest(method, ts.URL+path, nil)
		if err != nil {
			t.Fatalf("new req failed: %v", err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("http %s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		rawBytes, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(rawBytes, &out)
		return resp.StatusCode, string(rawBytes), out
	}
	st, out := doJSON(t, ts, method, path, token, body)
	b, _ := json.Marshal(out)
	return st, string(b), out
}

func TestGeminiAdminConfigMaskingAuthAndTestEndpoint(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GEMINI_MODEL", "")
	t.Setenv("GEMINI_BASE_URL", "")

	ts, _, _ := newAITestServer(t)

	// 注册一个普通家庭（家长+孩子）用于验证非管理员权限隔离
	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "权限验证家",
		"displayName":   "妈妈",
		"username":      "ai_perm_mom",
		"password":      "pass1234",
		"childName":     "小安",
		"childUsername": "ai_perm_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	parentTok := reg["token"].(string)

	// 家长尝试访问管理员 AI 配置必须被 403 拒绝
	st, _, _ = doRawHTTP(t, ts, "GET", "/api/admin/ai-config", parentTok, nil)
	if st != 403 {
		t.Fatalf("expected parent GET /api/admin/ai-config to return 403, got %d", st)
	}
	st, _, _ = doRawHTTP(t, ts, "PATCH", "/api/admin/ai-config", parentTok, map[string]any{"enabled": true})
	if st != 403 {
		t.Fatalf("expected parent PATCH /api/admin/ai-config to return 403, got %d", st)
	}

	// 管理员登录
	st, admLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{
		"username": "admin", "password": "admin1234",
	})
	if st != 200 {
		t.Fatalf("admin login failed: %d %+v", st, admLogin)
	}
	adminTok := admLogin["token"].(string)

	// 初始无 Key
	st, _, cfg0 := doRawHTTP(t, ts, "GET", "/api/admin/ai-config", adminTok, nil)
	if st != 200 || cfg0["has_key"] != false || cfg0["ready"] != false {
		t.Fatalf("unexpected initial ai config: %d %+v", st, cfg0)
	}

	// 环境变量兜底（必须脱敏返回，绝不泄露明文）
	t.Setenv("GEMINI_API_KEY", "AIzaEnvFallbackKey998877")
	st, rawEnv, cfgEnv := doRawHTTP(t, ts, "GET", "/api/admin/ai-config", adminTok, nil)
	if st != 200 || cfgEnv["key_source"] != "env" || cfgEnv["ready"] != true {
		t.Fatalf("expected env fallback ready: %d %+v", st, cfgEnv)
	}
	if strings.Contains(rawEnv, "AIzaEnvFallbackKey998877") {
		t.Fatalf("secret env API key leaked in response: %s", rawEnv)
	}

	// 启动 Mock Gemini Interactions 服务器
	var mu sync.Mutex
	var capturedKey string
	var capturedModel string
	var capturedStoreVal any
	mockGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/interactions" || r.Method != http.MethodPost {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		reqModel, _ := body["model"].(string)
		mu.Lock()
		capturedKey = r.Header.Get("x-goog-api-key")
		capturedModel = reqModel
		capturedStoreVal = body["store"]
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "int_test_1",
			"model":  reqModel,
			"status": "completed",
			"steps": []map[string]any{
				{
					"type": "model_output",
					"content": []map[string]any{
						{"type": "text", "text": "连接正常，萌宠已就位！"},
					},
				},
			},
		})
	}))
	defer mockGemini.Close()

	// 非法 URL 应校验失败
	st, _, _ = doRawHTTP(t, ts, "PATCH", "/api/admin/ai-config", adminTok, map[string]any{
		"base_url": "ftp://invalid.example.com",
	})
	if st != 400 {
		t.Fatalf("expected invalid base_url to return 400, got %d", st)
	}

	// 保存数据库配置（DB 优先于环境变量，且绝不回传明文 Key）
	st, rawSaved, savedCfg := doRawHTTP(t, ts, "PATCH", "/api/admin/ai-config", adminTok, map[string]any{
		"enabled":       true,
		"api_key":       "AIzaDbStoredSecret112233",
		"model":         "gemini-3.5-flash-lite",
		"base_url":      mockGemini.URL,
		"system_prompt": "请多鼓励孩子自主整理",
	})
	if st != 200 || savedCfg["key_source"] != "db" || savedCfg["model"] != "gemini-3.5-flash-lite" {
		t.Fatalf("save ai config failed: %d %+v", st, savedCfg)
	}
	if strings.Contains(rawSaved, "AIzaDbStoredSecret112233") {
		t.Fatalf("saved API key leaked plaintext in response: %s", rawSaved)
	}

	// 只修改模型而不传 api_key，应保留旧 DB 密钥
	st, _, keptCfg := doRawHTTP(t, ts, "PATCH", "/api/admin/ai-config", adminTok, map[string]any{
		"model": "gemini-4-hydrogen",
	})
	if st != 200 || keptCfg["has_key"] != true || keptCfg["key_source"] != "db" || keptCfg["model"] != "gemini-4-hydrogen" {
		t.Fatalf("partial patch lost stored key: %d %+v", st, keptCfg)
	}

	// 测试连通性端点应按 Interactions API v1 格式发出请求并关闭 store
	st, _, testRes := doRawHTTP(t, ts, "POST", "/api/admin/ai-config/test", adminTok, map[string]any{})
	if st != 200 || testRes["ok"] != true || testRes["reply"] != "连接正常，萌宠已就位！" {
		t.Fatalf("ai test failed: %d %+v", st, testRes)
	}
	mu.Lock()
	gotKey, gotModel, gotStore := capturedKey, capturedModel, capturedStoreVal
	mu.Unlock()
	if gotKey != "AIzaDbStoredSecret112233" || gotModel != "gemini-4-hydrogen" || gotStore != false {
		t.Fatalf("unexpected gemini outbound request: key=%q model=%q store=%v", gotKey, gotModel, gotStore)
	}

	// 健康检查接口仅返回布尔 ai_enabled，不含密钥
	st, rawHealth, healthRes := doRawHTTP(t, ts, "GET", "/api/health", "", nil)
	if st != 200 || healthRes["ai_enabled"] != true || strings.Contains(rawHealth, "AIza") {
		t.Fatalf("unexpected health response: %d %s", st, rawHealth)
	}
}

func TestGeminiBusinessFlowsAndGracefulFallbacks(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")

	ts, app, _ := newAITestServer(t)

	// 1. 注册两个家庭用于验证跨家庭打卡照片隔离
	st, regA := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "AI测试A家",
		"displayName":   "爸爸",
		"username":      "ai_a_dad",
		"password":      "pass1234",
		"childName":     "乐乐",
		"childUsername": "ai_a_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register A failed: %d %+v", st, regA)
	}
	parentATok := regA["token"].(string)
	childAID := regA["firstChildId"].(string)

	st, regB := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "AI测试B家",
		"displayName":   "妈妈",
		"username":      "ai_b_mom",
		"password":      "pass1234",
		"childName":     "朵朵",
		"childUsername": "ai_b_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register B failed: %d", st)
	}
	parentBTok := regB["token"].(string)

	st, kidALogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "ai_a_kid", "password": "kid1234",
	})
	if st != 200 {
		t.Fatalf("kid login failed: %d %+v", st, kidALogin)
	}
	kidATok := kidALogin["token"].(string)

	today := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	st, _ = doJSON(t, ts, "POST", "/api/child/starter-pet", kidATok, map[string]any{"speciesId": "b0", "date": today})
	if st != 200 {
		t.Fatalf("choose starter pet failed: %d", st)
	}

	// 未配置 AI 时：儿童接口优雅降级返回本地台词与解析；家长 AI 功能提示 503
	st, petFallback := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidATok, map[string]any{"message": "早安"})
	if st != 200 || petFallback["ai_generated"] != false || strings.TrimSpace(petFallback["reply"].(string)) == "" {
		t.Fatalf("expected pet-talk graceful fallback, got %d %+v", st, petFallback)
	}
	st, expFallback := doJSON(t, ts, "POST", "/api/child/ai/quiz-explain", kidATok, map[string]any{
		"question": "3 + 5 = ?", "options": []string{"8", "7", "9"}, "answerIdx": 0, "chosen": "7",
	})
	if st != 200 || expFallback["ai_generated"] != false || !strings.Contains(expFallback["explain"].(string), "8") {
		t.Fatalf("expected quiz-explain fallback, got %d %+v", st, expFallback)
	}
	st, _ = doJSON(t, ts, "POST", "/api/parent/ai/growth-summary", parentATok, map[string]any{"childId": childAID})
	if st != 503 {
		t.Fatalf("expected 503 when Gemini unconfigured, got %d", st)
	}

	// 2. 启动带场景路由的 Mock Gemini 服务（验证多模态图片 block & JSON 结构化返回）
	var mu sync.Mutex
	sawImageBlock := false
	mockGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		sys, _ := body["system_instruction"].(string)
		rawJSON, _ := json.Marshal(body["input"])
		inpStr := string(rawJSON)

		// 检查是否包含图片内容块
		if arr, ok := body["input"].([]any); ok {
			for _, it := range arr {
				if m, ok := it.(map[string]any); ok && m["type"] == "image" && m["mime_type"] == "image/png" && m["data"] != "" {
					mu.Lock()
					sawImageBlock = true
					mu.Unlock()
				}
			}
		}

		replyText := "默认回复"
		switch {
		case strings.Contains(inpStr, "完成打卡任务"):
			replyText = `{"looks_good":true,"comment":"字迹很工整，桌面也收拾得整整齐齐，太棒啦！","suggestion":"保持这个坐姿写字会更轻松哦"}`
		case strings.Contains(sys, "家庭教育顾问"):
			replyText = `{"summary":"乐乐这段时间按时完成练字并主动拍照留证，学习习惯稳步提升！","suggested_title":"🌟 认真小标兵","suggested_letter":"乐乐，今天看你的练字照片真开心，每一笔都写得好认真，继续保持哦！"}`
		case strings.Contains(sys, "亲子沟通"):
			replyText = `{"title":"💌 爸爸的点赞信","content":"乐乐今天写作业特别专心，爸爸为你鼓掌！"}`
		case strings.Contains(sys, "出题老师") || strings.Contains(sys, "少儿教育出题专家"):
			replyText = `{"questions":[{"category":"趣味思维","question":"12 比 7 多几？","options":["5","4","6"],"explain":"12-7=5"}]}`
		case strings.Contains(sys, "趣味小老师"):
			replyText = "把 3 个苹果和 5 个苹果合在一起数，一共就是 8 个呀！"
		case strings.Contains(sys, "住在「成长小伙伴」里的虚拟陪伴小宠物") || strings.Contains(sys, "住在「成长小伙伴」里的小宠物"):
			replyText = "汪呜~ 乐乐小主人今天真棒，小元气给你比个大大的心！"
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "int_mock",
			"model":  DefaultGeminiModel,
			"status": "completed",
			"steps": []map[string]any{
				{
					"type": "model_output",
					"content": []map[string]any{
						{"type": "text", "text": replyText},
					},
				},
			},
		})
	}))
	defer mockGemini.Close()

	// 管理员启用并指向 Mock Gemini
	st, admLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{"username": "admin", "password": "admin1234"})
	if st != 200 {
		t.Fatalf("admin login failed: %d", st)
	}
	adminTok := admLogin["token"].(string)
	st, _ = doJSON(t, ts, "PATCH", "/api/admin/ai-config", adminTok, map[string]any{
		"enabled": true, "api_key": "AIzaMockBusinessKey999", "model": DefaultGeminiModel, "base_url": mockGemini.URL,
	})
	if st != 200 {
		t.Fatalf("enable ai failed: %d", st)
	}

	// 3. 创建需拍照打卡任务 & 提交照片打卡 -> 自动触发后台 AI 照片初审
	st, taskRes := doJSON(t, ts, "POST", "/api/parent/tasks", parentATok, map[string]any{
		"label": "练字15分钟", "pts": 5, "emoji": "✍️", "scope": "all", "require_photo": true,
	})
	if st != 201 {
		t.Fatalf("create photo task failed: %d %+v", st, taskRes)
	}
	taskID := taskRes["id"].(string)

	// 1x1 透明 PNG data URL
	tinyPNG := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	st, ckRes := doJSON(t, ts, "POST", "/api/child/checkin", kidATok, map[string]any{
		"taskId": taskID, "date": today, "photoData": tinyPNG,
	})
	if st != 200 || ckRes["hasPhoto"] != true {
		t.Fatalf("photo checkin failed: %d %+v", st, ckRes)
	}
	logID := ckRes["logId"].(string)

	// 等待异步照片 AI 初审写入 SQLite
	app.WaitAIBackground()
	mu.Lock()
	gotImg := sawImageBlock
	mu.Unlock()
	if !gotImg {
		t.Fatalf("expected Gemini interaction payload to include image content block")
	}

	// 家长端查询打卡日志应自动带出 ai_review
	st, logsRes := doJSON(t, ts, "GET", "/api/parent/checkin-logs?period=day&date="+today, parentATok, nil)
	if st != 200 {
		t.Fatalf("get checkin logs failed: %d", st)
	}
	logs := logsRes["logs"].([]any)
	if len(logs) == 0 {
		t.Fatalf("expected checkin logs")
	}
	firstLog := logs[0].(map[string]any)
	rev, ok := firstLog["ai_review"].(map[string]any)
	if !ok || !strings.Contains(rev["comment"].(string), "字迹很工整") {
		t.Fatalf("expected auto ai_review persisted on checkin log, got %+v", firstLog)
	}

	// 手动触发照片重评（同时校验跨家庭 404 隔离）
	st, _ = doJSON(t, ts, "POST", "/api/parent/ai/review-photo", parentBTok, map[string]any{"logId": logID})
	if st != 404 {
		t.Fatalf("expected cross-family photo review to return 404, got %d", st)
	}
	st, revRes := doJSON(t, ts, "POST", "/api/parent/ai/review-photo", parentATok, map[string]any{"logId": logID})
	if st != 200 || revRes["review"] == nil {
		t.Fatalf("manual review-photo failed: %d %+v", st, revRes)
	}

	// 4. 家长 AI 成长总结 + 写信润色 + AI 出题
	st, sumRes := doJSON(t, ts, "POST", "/api/parent/ai/growth-summary", parentATok, map[string]any{
		"childId": childAID, "period": "week", "date": today,
	})
	if st != 200 || !strings.Contains(sumRes["summary"].(string), "乐乐") || sumRes["suggested_letter"] == "" {
		t.Fatalf("growth-summary failed: %d %+v", st, sumRes)
	}

	st, letterRes := doJSON(t, ts, "POST", "/api/parent/ai/letter-assist", parentATok, map[string]any{
		"childId": childAID, "tone": "温暖鼓励", "draft": "今天写字很认真",
	})
	if st != 200 || letterRes["title"] != "💌 爸爸的点赞信" {
		t.Fatalf("letter-assist failed: %d %+v", st, letterRes)
	}

	st, quizGenRes := doJSON(t, ts, "POST", "/api/parent/ai/quiz-generate", parentATok, map[string]any{
		"age": 7, "difficulty": "normal", "count": 1,
	})
	if st != 200 {
		t.Fatalf("quiz-generate failed: %d %+v", st, quizGenRes)
	}
	qs := quizGenRes["questions"].([]any)
	if len(qs) != 1 {
		t.Fatalf("expected 1 generated question, got %d", len(qs))
	}
	q0 := qs[0].(map[string]any)
	opts := q0["options"].([]any)
	ansIdx := int(q0["answer_idx"].(float64))
	if len(opts) != 3 || ansIdx < 0 || ansIdx >= 3 || opts[ansIdx] != "5" {
		t.Fatalf("expected shuffled options preserving correct answer '5', got opts=%+v ansIdx=%d", opts, ansIdx)
	}

	// 5. 儿童端 AI 萌宠对话 & 错题解析
	st, petAI := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidATok, map[string]any{"message": "我练完字啦"})
	if st != 200 || petAI["ai_generated"] != true || !strings.Contains(petAI["reply"].(string), "小元气") {
		t.Fatalf("child pet-talk AI failed: %d %+v", st, petAI)
	}

	st, expAI := doJSON(t, ts, "POST", "/api/child/ai/quiz-explain", kidATok, map[string]any{
		"question": "3 + 5 = ?", "options": []string{"8", "7", "9"}, "answerIdx": 0, "chosen": "7",
	})
	if st != 200 || expAI["ai_generated"] != true || !strings.Contains(expAI["explain"].(string), "8") {
		t.Fatalf("child quiz-explain AI failed: %d %+v", st, expAI)
	}

	// 6. 校验内嵌网页端 UI 包含新增 AI 配置与业务入口
	for path, tokens := range map[string][]string{
		"/admin.html":  {"tabAI", "aiProvider", "btnSaveAI", "btnTestAI", "aiBaseUrl", "btnResetAiBaseUrl"},
		"/parent.html": {"btnAiGrowthSummary", "btnAiMailAssist", "btnPpAiReview", "btnAiQuizGen"},
	} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s failed: %v", path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		htmlStr := string(raw)
		for _, tok := range tokens {
			if !strings.Contains(htmlStr, tok) {
				t.Fatalf("expected %s to contain %q", path, tok)
			}
		}
	}
}

func TestMultiProviderOpenAICompatibleAndPerProviderIsolation(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("AI_PROVIDER", "")
	t.Setenv("AI_API_KEY", "")
	t.Setenv("DASHSCOPE_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "")

	ts, _, _ := newAITestServer(t)

	// 注册家庭并创建一条带照片的打卡记录用于验证 OpenAI 多模态协议
	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "国内直连测试家",
		"displayName":   "妈妈",
		"username":      "qwen_mom",
		"password":      "pass1234",
		"childName":     "糯米",
		"childUsername": "qwen_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)
	childID := reg["firstChildId"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{"username": "qwen_kid", "password": "kid1234"})
	if st != 200 {
		t.Fatalf("kid login failed: %d", st)
	}
	kidTok := kLogin["token"].(string)
	today := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	_, _ = doJSON(t, ts, "POST", "/api/child/starter-pet", kidTok, map[string]any{"speciesId": "b0", "date": today})
	_, taskRes := doJSON(t, ts, "POST", "/api/parent/tasks", momTok, map[string]any{"label": "口算练习", "pts": 5, "scope": "all", "require_photo": true})
	taskID := taskRes["id"].(string)
	tinyPNG := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	st, ckRes := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": taskID, "date": today, "photoData": tinyPNG})
	if st != 200 {
		t.Fatalf("checkin failed: %d %+v", st, ckRes)
	}
	logID := ckRes["logId"].(string)

	// 管理员登录
	st, aLogin := doJSON(t, ts, "POST", "/api/auth/admin-login", "", map[string]any{"username": "admin", "password": "admin1234"})
	if st != 200 {
		t.Fatalf("admin login failed: %d", st)
	}
	adminTok := aLogin["token"].(string)

	// 启动 Mock OpenAI 兼容服务端（覆盖 通义千问/DeepSeek/豆包/智谱/Kimi 等 /chat/completions 协议）
	var mu sync.Mutex
	var lastAuth string
	var lastModel string
	var sawOpenAIImage bool
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/compatible-mode/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		var reqMap map[string]any
		_ = json.NewDecoder(r.Body).Decode(&reqMap)
		rawBytes, _ := json.Marshal(reqMap)
		rawStr := string(rawBytes)

		mu.Lock()
		lastAuth = r.Header.Get("Authorization")
		lastModel, _ = reqMap["model"].(string)
		if strings.Contains(rawStr, `"image_url"`) && strings.Contains(rawStr, `"data:image/png;base64,`) {
			sawOpenAIImage = true
		}
		mu.Unlock()

		answer := "国内直连服务正常！"
		switch {
		case strings.Contains(rawStr, "完成打卡任务"):
			answer = `{"looks_good":true,"comment":"通义千问看出这道口算写得整洁又准确！","suggestion":"继续每天保持专注练一练"}`
		case strings.Contains(rawStr, "家庭教育顾问"):
			answer = `{"summary":"糯米今天完成了口算练习并认真拍照打卡，专注力棒棒的！","suggested_title":"🌟 口算进步赞","suggested_letter":"糯米今天自己完成了口算练习，妈妈为你点赞！"}`
		case strings.Contains(rawStr, "出题老师"):
			if strings.Contains(rawStr, "9 + 6 = ?") {
				answer = `{"questions":[{"category":"科学百科","question":"晴天太阳下，什么时候人影最短？","options":["中午","早晨","傍晚"],"explain":"中午太阳最高，影子最短"}]}`
			} else {
				answer = "```json\n" + `[{"category":"数学","question":"9 + 6 = ?","options":["15","14","16"],"explain":"9+6=15"}]` + "\n```"
			}
		case strings.Contains(rawStr, "住在「成长小伙伴」"):
			answer = "咕噜咕噜~ 小主人完成口算啦，小元气给你加油！"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": answer}},
			},
		})
	}))
	defer mockOpenAI.Close()

	// 先在 Gemini 槽位存入一个旧 Key，随后切换到通义千问，验证两槽位互不覆盖
	st, _, _ = doRawHTTP(t, ts, "PATCH", "/api/admin/ai-config", adminTok, map[string]any{
		"provider": "gemini",
		"api_key":  "AIzaOldGeminiKey8888",
		"enabled":  false,
	})
	if st != 200 {
		t.Fatalf("seed gemini slot failed: %d", st)
	}

	st, rawQwen, qwenCfg := doRawHTTP(t, ts, "PATCH", "/api/admin/ai-config", adminTok, map[string]any{
		"provider": "qwen",
		"enabled":  true,
		"api_key":  "sk-qwen-secret-9999",
		"model":    "qwen3.5-plus",
		"base_url": mockOpenAI.URL + "/compatible-mode/v1",
	})
	if st != 200 || qwenCfg["provider"] != "qwen" || qwenCfg["protocol"] != "openai" || qwenCfg["ready"] != true {
		t.Fatalf("save qwen failed: %d %+v", st, qwenCfg)
	}
	if strings.Contains(rawQwen, "sk-qwen-secret-9999") || strings.Contains(rawQwen, "AIzaOldGeminiKey8888") {
		t.Fatalf("plaintext key leaked in multi-provider response: %s", rawQwen)
	}
	provs := qwenCfg["providers"].([]any)
	foundGemHasKey := false
	for _, item := range provs {
		pm := item.(map[string]any)
		if pm["id"] == "gemini" && pm["has_key"] == true {
			foundGemHasKey = true
		}
	}
	if !foundGemHasKey {
		t.Fatalf("expected gemini slot to preserve its own saved key after switching to qwen")
	}

	// 测试连通性（携带尚未保存的 deepseek 参数，测试不应覆盖当前启用的 qwen 配置）
	st, _, testRes := doRawHTTP(t, ts, "POST", "/api/admin/ai-config/test", adminTok, map[string]any{
		"provider": "deepseek",
		"api_key":  "sk-ds-temp-test-1234",
		"model":    "deepseek-chat",
		"base_url": mockOpenAI.URL + "/compatible-mode/v1",
	})
	if st != 200 || testRes["ok"] != true || testRes["provider"] != "deepseek" {
		t.Fatalf("pre-save deepseek test failed: %d %+v", st, testRes)
	}
	mu.Lock()
	gotAuth, gotModel := lastAuth, lastModel
	mu.Unlock()
	if gotAuth != "Bearer sk-ds-temp-test-1234" || gotModel != "deepseek-chat" {
		t.Fatalf("unexpected OpenAI-compatible outbound test headers/model: auth=%q model=%q", gotAuth, gotModel)
	}

	// 验证当前启用的通义千问完成拍照多模态点评、家长总结与儿童对话
	st, revRes := doJSON(t, ts, "POST", "/api/parent/ai/review-photo", momTok, map[string]any{"logId": logID})
	if st != 200 || revRes["review"] == nil {
		t.Fatalf("openai multimodal photo review failed: %d %+v", st, revRes)
	}
	mu.Lock()
	gotImg := sawOpenAIImage
	gotQAuth := lastAuth
	mu.Unlock()
	if !gotImg || gotQAuth != "Bearer sk-qwen-secret-9999" {
		t.Fatalf("expected OpenAI image_url block with qwen key, got img=%v auth=%q", gotImg, gotQAuth)
	}

	st, sumRes := doJSON(t, ts, "POST", "/api/parent/ai/growth-summary", momTok, map[string]any{
		"childId": childID, "period": "day", "date": today,
	})
	if st != 200 || !strings.Contains(sumRes["summary"].(string), "糯米") {
		t.Fatalf("openai growth-summary failed: %d %+v", st, sumRes)
	}

	st, petRes := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "完成啦"})
	if st != 200 || petRes["ai_generated"] != true || !strings.Contains(petRes["reply"].(string), "小元气") {
		t.Fatalf("openai pet-talk failed: %d %+v", st, petRes)
	}

	st, bareArrQuiz := doJSON(t, ts, "POST", "/api/parent/ai/quiz-generate", momTok, map[string]any{
		"age": 7, "difficulty": "normal", "count": 1,
	})
	if st != 200 || len(bareArrQuiz["questions"].([]any)) != 1 {
		t.Fatalf("expected bare-array JSON quiz parse to succeed, got %d %+v", st, bareArrQuiz)
	}
	// 连续第二次出题，后端应自动把上一题纳入避重提示，避免相似重复
	st, secondQuiz := doJSON(t, ts, "POST", "/api/parent/ai/quiz-generate", momTok, map[string]any{
		"age": 7, "difficulty": "normal", "count": 1,
	})
	if st != 200 {
		t.Fatalf("second quiz-generate failed: %d %+v", st, secondQuiz)
	}
	qs2 := secondQuiz["questions"].([]any)
	if len(qs2) != 1 || qs2[0].(map[string]any)["question"] != "晴天太阳下，什么时候人影最短？" || qs2[0].(map[string]any)["explain"] == "" {
		t.Fatalf("expected second call to receive avoid history and return distinct question with explain, got %+v", secondQuiz)
	}
}

func TestAIQuizParallelAndPrefetchFastPath(t *testing.T) {
	canned := []string{
		`{"questions":[{"category":"生活数学","question":"小红有8颗糖，吃了3颗还剩几颗？","options":["5颗","4颗","6颗"],"explain":"8-3=5"}]}`,
		`{"questions":[{"category":"语文识字","question":"下面哪个词描写春天的微风最贴切？","options":["和煦","凛冽","刺骨"],"explain":"和煦形容春风温暖"}]}`,
		`{"questions":[{"category":"科学百科","question":"水在标准大气压下多少度会结冰？","options":["0摄氏度","50摄氏度","100摄氏度"],"explain":"水的冰点是0摄氏度"}]}`,
		`{"questions":[{"category":"逻辑观察","question":"规律数列 2、4、6、8 后面是几？","options":["10","9","12"],"explain":"每次加2"}]}`,
		`{"questions":[{"category":"安全常识","question":"过马路看见红灯亮起应该怎么做？","options":["停下等待","快速跑过","边玩边走"],"explain":"红灯停绿灯行"}]}`,
		`{"questions":[{"category":"趣味自然","question":"向日葵白天通常面向什么方向？","options":["太阳","北方","地下"],"explain":"向日葵有向光性"}]}`,
		`{"questions":[{"category":"生活数学","question":"1元钱可以换多少个5角硬币？","options":["2个","5个","10个"],"explain":"1元等于10角"}]}`,
		`{"questions":[{"category":"古诗积累","question":"床前明月光的下一句是什么？","options":["疑是地上霜","低头思故乡","举头望明月"],"explain":"出自静夜思"}]}`,
		`{"questions":[{"category":"科学百科","question":"地球围绕哪颗恒星公转？","options":["太阳","月亮","火星"],"explain":"地球围绕太阳公转"}]}`,
	}

	var mu sync.Mutex
	inflight := 0
	maxInflight := 0
	callSeq := 0
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		inflight++
		if inflight > maxInflight {
			maxInflight = inflight
		}
		callSeq++
		idx := (callSeq - 1) % len(canned)
		mu.Unlock()

		// 模拟上游首字响应耗时，验证并发 3 路调用重叠执行
		time.Sleep(60 * time.Millisecond)

		mu.Lock()
		inflight--
		mu.Unlock()

		// 验证非思考模式已默认开启
		if !strings.Contains(string(raw), `"enable_thinking":false`) {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"missing enable_thinking=false"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": canned[idx]}},
			},
		})
	}))
	defer mockAI.Close()

	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "test.db"), filepath.Join(dir, "rel"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	defer store.Close()

	app := NewAppServer(store, "")
	ts := httptest.NewServer(app)
	defer func() {
		app.WaitAIBackground()
		ts.Close()
	}()

	pStr := func(s string) *string { return &s }
	pBool := func(b bool) *bool { return &b }
	if _, err := store.SaveAISettings(AISettingsInput{
		Provider: pStr("qwen"),
		Enabled:  pBool(true),
		APIKey:   pStr("sk-speed-test"),
		Model:    pStr("qwen3.8-flash"),
		BaseURL:  pStr(mockAI.URL),
	}); err != nil {
		t.Fatalf("SaveAISettings failed: %v", err)
	}

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "极速出题家",
		"displayName":   "爸爸",
		"username":      "fast_dad",
		"password":      "pass1234",
		"childName":     "跳跳",
		"childUsername": "fast_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	dadTok := reg["token"].(string)

	// 1. 首次批量出题（3 题无指定主题）：应触发 3 路并发直出，并在后台预生成下一批
	st, firstRes := doJSON(t, ts, "POST", "/api/parent/ai/quiz-generate", dadTok, map[string]any{
		"age": 7, "difficulty": "normal", "count": 3,
	})
	if st != 200 {
		t.Fatalf("first parallel quiz-generate failed: %d %+v", st, firstRes)
	}
	if cached, _ := firstRes["cached"].(bool); cached {
		t.Fatalf("expected first cold request to have cached=false, got true")
	}
	firstQs, _ := firstRes["questions"].([]any)
	if len(firstQs) != 3 {
		t.Fatalf("expected 3 parallel questions, got %d", len(firstQs))
	}
	mu.Lock()
	peak := maxInflight
	mu.Unlock()
	if peak < 2 {
		t.Fatalf("expected concurrent upstream fan-out (maxInflight >= 2), got %d", peak)
	}

	app.WaitAIBackground()

	mu.Lock()
	callsAfterPrefetch := callSeq
	mu.Unlock()
	if callsAfterPrefetch != 6 {
		t.Fatalf("expected 3 cold + 3 prefetched upstream calls = 6, got %d", callsAfterPrefetch)
	}

	// 2. 再次点击相同条件出题：应直接命中预生成缓存秒出（题干不与首批重复）
	st, secondRes := doJSON(t, ts, "POST", "/api/parent/ai/quiz-generate", dadTok, map[string]any{
		"age": 7, "difficulty": "normal", "count": 3,
	})
	if st != 200 {
		t.Fatalf("second cached quiz-generate failed: %d %+v", st, secondRes)
	}
	if cached, _ := secondRes["cached"].(bool); !cached {
		t.Fatalf("expected second request to hit prefetch cache (cached=true), got %+v", secondRes)
	}
	secondQs, _ := secondRes["questions"].([]any)
	if len(secondQs) != 3 {
		t.Fatalf("expected 3 cached questions, got %d", len(secondQs))
	}
	seenFirst := map[string]bool{}
	for _, raw := range firstQs {
		seenFirst[raw.(map[string]any)["question"].(string)] = true
	}
	for _, raw := range secondQs {
		stem := raw.(map[string]any)["question"].(string)
		if seenFirst[stem] {
			t.Fatalf("cached second batch repeated stem from first batch: %s", stem)
		}
	}

	app.WaitAIBackground()

	// 3. 切换模型后，旧模型预生成缓存必须自动失效
	if _, err := store.SaveAISettings(AISettingsInput{
		Provider: pStr("qwen"),
		Model:    pStr("qwen4-max"),
	}); err != nil {
		t.Fatalf("switch model failed: %v", err)
	}
	st, thirdRes := doJSON(t, ts, "POST", "/api/parent/ai/quiz-generate", dadTok, map[string]any{
		"age": 7, "difficulty": "normal", "count": 3,
	})
	if st != 200 {
		t.Fatalf("third quiz-generate after model switch failed: %d %+v", st, thirdRes)
	}
	if cached, _ := thirdRes["cached"].(bool); cached {
		t.Fatalf("expected model switch to bypass stale prefetch cache, got cached=true")
	}
}

func TestChildAIEndpointsCustomQuizAndPolaroidCaption(t *testing.T) {
	var mu sync.Mutex
	quizSeq := 0
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		rawStr := string(raw)
		answer := "测试完成！"
		switch {
		case strings.Contains(rawStr, "日记小精灵"):
			answer = "2026-12-04 和团子一起完成口算留念，每一步都在闪闪发光！"
		case strings.Contains(rawStr, "趣味小老师"):
			answer = "先把8颗糖分成5颗和3颗，吃掉3颗还剩5颗哦！"
		case strings.Contains(rawStr, "住在「成长小伙伴」"):
			answer = "团子看到你今天这么认真打卡，开心得蹦起来啦！"
		case strings.Contains(rawStr, "完成打卡任务"):
			answer = `{"looks_good":true,"comment":"字迹工整又干净，超级棒！","suggestion":"继续每天保持好习惯"}`
		case strings.Contains(rawStr, "出题老师"):
			mu.Lock()
			quizSeq++
			n := quizSeq
			mu.Unlock()
			qs := []string{
				`{"questions":[{"category":"生活数学","question":"小猫有9条鱼，送给朋友4条还剩几条？","options":["5条","4条","6条"],"explain":"9-4=5"}]}`,
				`{"questions":[{"category":"科学百科","question":"彩虹通常一共有几种主要颜色？","options":["7种","3种","12种"],"explain":"赤橙黄绿青蓝紫共7种"}]}`,
				`{"questions":[{"category":"语文识字","question":"“草”字头的汉字多与什么有关？","options":["植物花草","江河水流","金属工具"],"explain":"草字头多表示植物"}]}`,
				`{"questions":[{"category":"逻辑观察","question":"1、3、5、7 后面的单数是几？","options":["9","8","10"],"explain":"每次加2"}]}`,
			}
			answer = qs[(n-1)%len(qs)]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": answer}},
			},
		})
	}))
	defer mockAI.Close()

	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "child_ai.db"), filepath.Join(dir, "rel"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	defer store.Close()

	app := NewAppServer(store, "")
	ts := httptest.NewServer(app)
	defer func() {
		app.WaitAIBackground()
		ts.Close()
	}()

	pStr := func(s string) *string { return &s }
	pBool := func(b bool) *bool { return &b }
	if _, err := store.SaveAISettings(AISettingsInput{
		Provider: pStr("qwen"),
		Enabled:  pBool(true),
		APIKey:   pStr("sk-child-ai-key"),
		Model:    pStr("qwen3.8-flash"),
		BaseURL:  pStr(mockAI.URL),
	}); err != nil {
		t.Fatalf("SaveAISettings failed: %v", err)
	}

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "全套AI体验家",
		"displayName":   "妈妈",
		"username":      "all_ai_mom",
		"password":      "pass1234",
		"childName":     "柚子",
		"childUsername": "all_ai_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "all_ai_kid", "password": "kid1234",
	})
	if st != 200 {
		t.Fatalf("kid login failed: %d %+v", st, kLogin)
	}
	kidTok := kLogin["token"].(string)
	today := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	_, _ = doJSON(t, ts, "POST", "/api/child/starter-pet", kidTok, map[string]any{"speciesId": "b0", "date": today})

	// 1. 家长推送定制主题题库 -> 孩子端 /api/child/questions 应优先包含 is_custom 题与 ai_enabled=true
	st, pushRes := doJSON(t, ts, "POST", "/api/parent/ai/quiz-push", momTok, map[string]any{
		"topic":      "20以内退位减法",
		"age":        7,
		"difficulty": "normal",
		"questions": []map[string]any{
			{"category": "家长定制", "question": "15 - 8 等于几？", "options": []string{"7", "6", "8"}, "answer_idx": 0, "explain": "15-5-3=7"},
			{"category": "家长定制", "question": "13 - 6 等于几？", "options": []string{"7", "8", "5"}, "answer_idx": 0, "explain": "13-3-3=7"},
		},
	})
	if st != 201 || int(pushRes["saved_count"].(float64)) != 2 {
		t.Fatalf("quiz-push failed: %d %+v", st, pushRes)
	}
	pushedList := pushRes["questions"].([]any)
	firstCustomID := pushedList[0].(map[string]any)["id"].(string)

	st, childQRes := doJSON(t, ts, "GET", "/api/child/questions?age=7&difficulty=normal&limit=20", kidTok, nil)
	if st != 200 || childQRes["ai_enabled"] != true || int(childQRes["custom_count"].(float64)) != 2 {
		t.Fatalf("expected child questions with ai_enabled & custom_count=2, got %d %+v", st, childQRes)
	}
	childQs := childQRes["questions"].([]any)
	if len(childQs) == 0 || childQs[0].(map[string]any)["is_custom"] != true {
		t.Fatalf("expected parent custom quiz question prioritized at index 0, got %+v", childQs)
	}

	st, delRes := doJSON(t, ts, "DELETE", "/api/parent/custom-questions/"+firstCustomID, momTok, nil)
	if st != 200 || len(delRes["questions"].([]any)) != 1 {
		t.Fatalf("delete custom question failed: %d %+v", st, delRes)
	}

	// 2. 孩子端 AI Boss 题并发生成 + 预生成缓存命中
	st, aiGen1 := doJSON(t, ts, "POST", "/api/child/ai/quiz-generate", kidTok, map[string]any{"count": 2})
	if st != 200 || aiGen1["cached"] != false || len(aiGen1["questions"].([]any)) != 2 {
		t.Fatalf("child ai quiz-generate #1 failed: %d %+v", st, aiGen1)
	}
	app.WaitAIBackground()
	st, aiGen2 := doJSON(t, ts, "POST", "/api/child/ai/quiz-generate", kidTok, map[string]any{"count": 2})
	if st != 200 || aiGen2["cached"] != true || len(aiGen2["questions"].([]any)) != 2 {
		t.Fatalf("expected child ai quiz-generate #2 to hit prefetch cache, got %d %+v", st, aiGen2)
	}
	app.WaitAIBackground()

	// 3. 孩子端错题 AI 讲解
	st, expRes := doJSON(t, ts, "POST", "/api/child/ai/quiz-explain", kidTok, map[string]any{
		"question": "8 - 3 = ?", "options": []string{"5", "4", "6"}, "answerIdx": 0, "chosen": "4",
	})
	if st != 200 || expRes["ai_generated"] != true || !strings.Contains(expRes["explain"].(string), "5") {
		t.Fatalf("child quiz-explain failed: %d %+v", st, expRes)
	}

	// 4. 拍照打卡异步 AI 初审评语应同步出现在 /api/child/state.logs[].ai_review
	_, taskRes := doJSON(t, ts, "POST", "/api/parent/tasks", momTok, map[string]any{"label": "练字打卡", "pts": 5, "scope": "all", "require_photo": true})
	taskID := taskRes["id"].(string)
	tinyPNG := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	st, ckRes := doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": taskID, "date": today, "photoData": tinyPNG})
	if st != 200 {
		t.Fatalf("photo checkin failed: %d %+v", st, ckRes)
	}
	app.WaitAIBackground()

	// 5. 拍立得拍照后异步生成 AI 成长日记配文 + 支持主动刷新配文
	st, phoRes := doJSON(t, ts, "POST", "/api/child/polaroid", kidTok, map[string]any{"note": "认真的一天", "date": today})
	if st != 200 {
		t.Fatalf("polaroid failed: %d %+v", st, phoRes)
	}
	phoID := phoRes["photo"].(map[string]any)["id"].(string)
	app.WaitAIBackground()

	st, stateRes := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidTok, nil)
	if st != 200 {
		t.Fatalf("get child state failed: %d", st)
	}
	logsArr := stateRes["logs"].([]any)
	foundReview := false
	for _, rawLog := range logsArr {
		lm := rawLog.(map[string]any)
		if rev, ok := lm["ai_review"].(map[string]any); ok && strings.Contains(rev["comment"].(string), "字迹工整") {
			foundReview = true
		}
	}
	if !foundReview {
		t.Fatalf("expected child state logs to expose ai_review comment, got %+v", logsArr)
	}
	pols := stateRes["polaroids"].([]any)
	if len(pols) == 0 || !strings.Contains(pols[0].(map[string]any)["ai_caption"].(string), "团子") {
		t.Fatalf("expected polaroid to persist auto ai_caption, got %+v", pols)
	}

	st, capRes := doJSON(t, ts, "POST", "/api/child/ai/polaroid-caption", kidTok, map[string]any{"polaroidId": phoID})
	if st != 200 || capRes["ai_generated"] != true || !strings.Contains(capRes["ai_caption"].(string), "闪闪发光") {
		t.Fatalf("polaroid-caption endpoint failed: %d %+v", st, capRes)
	}
}

func TestDiscoverModulesConfigAndPetChatContinuity(t *testing.T) {
	var mu sync.Mutex
	var capturedBodies []string
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		capturedBodies = append(capturedBodies, string(raw))
		turn := len(capturedBodies)
		mu.Unlock()
		reply := "哇，第一轮收到你的口算成就啦！"
		if turn >= 2 {
			reply = "记得你刚练完口算，明天可以试试应用题小挑战哦~"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": reply}},
			},
		})
	}))
	defer mockAI.Close()

	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "disc_pet.db"), filepath.Join(dir, "rel"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	defer store.Close()

	app := NewAppServer(store, "")
	ts := httptest.NewServer(app)
	defer func() {
		app.WaitAIBackground()
		ts.Close()
	}()

	pStr := func(s string) *string { return &s }
	pBool := func(b bool) *bool { return &b }
	if _, err := store.SaveAISettings(AISettingsInput{
		Provider: pStr("qwen"),
		Enabled:  pBool(true),
		APIKey:   pStr("sk-pet-chat-test"),
		Model:    pStr("qwen3.8-flash"),
		BaseURL:  pStr(mockAI.URL),
	}); err != nil {
		t.Fatalf("SaveAISettings failed: %v", err)
	}

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "发现与记忆测试家",
		"displayName":   "妈妈",
		"username":      "disc_mom",
		"password":      "pass1234",
		"childName":     "糯米",
		"childUsername": "disc_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)
	kidID := reg["firstChildId"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "disc_kid", "password": "kid1234",
	})
	if st != 200 {
		t.Fatalf("kid login failed: %d %+v", st, kLogin)
	}
	kidTok := kLogin["token"].(string)
	today := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	_, _ = doJSON(t, ts, "POST", "/api/child/starter-pet", kidTok, map[string]any{"speciesId": "b0", "date": today})

	// 1. 默认发现页 7 个模块全开，家长调整为 ["focus","dex"] 后 /api/child/state 立即同步；设为空数组 [] 也必须保留为空
	st, childState0 := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidTok, nil)
	if st != 200 || len(childState0["child"].(map[string]any)["discover_modules"].([]any)) != len(DefaultDiscoverModules) {
		t.Fatalf("expected default %d discover_modules, got %d %+v", len(DefaultDiscoverModules), st, childState0)
	}
	st, updRes := doJSON(t, ts, "PATCH", "/api/parent/children/"+kidID, momTok, map[string]any{
		"discover_modules": []string{"focus", "dex", "invalid_mod"},
	})
	if st != 200 {
		t.Fatalf("update discover_modules failed: %d %+v", st, updRes)
	}
	st, childState1 := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidTok, nil)
	mods1 := childState1["child"].(map[string]any)["discover_modules"].([]any)
	if st != 200 || len(mods1) != 2 || mods1[0] != "focus" || mods1[1] != "dex" {
		t.Fatalf("expected child discover_modules [focus dex], got %+v", mods1)
	}
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/children/"+kidID, momTok, map[string]any{
		"discover_modules": []string{},
	})
	if st != 200 {
		t.Fatalf("clear discover_modules failed: %d", st)
	}
	st, childStateEmpty := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidTok, nil)
	modsEmpty := childStateEmpty["child"].(map[string]any)["discover_modules"].([]any)
	if st != 200 || len(modsEmpty) != 0 {
		t.Fatalf("expected explicit empty discover_modules [], got %+v", modsEmpty)
	}

	// 2. 宠物连续多轮对话上下文：第 2 轮请求上游时必须携带第 1 轮问答记录，并支持查询与清空历史
	st, talk1 := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "我刚才做完了20道口算题"})
	if st != 200 || talk1["ai_generated"] != true {
		t.Fatalf("pet talk #1 failed: %d %+v", st, talk1)
	}
	st, talk2 := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "那我明天接着练点什么好呀？"})
	if st != 200 || talk2["ai_generated"] != true {
		t.Fatalf("pet talk #2 failed: %d %+v", st, talk2)
	}

	mu.Lock()
	body2 := ""
	if len(capturedBodies) >= 2 {
		body2 = capturedBodies[1]
	}
	mu.Unlock()
	if !strings.Contains(body2, "我刚才做完了20道口算题") || !strings.Contains(body2, "第一轮收到你的口算成就啦") {
		t.Fatalf("expected turn #2 upstream payload to include turn #1 history, got: %s", body2)
	}

	st, histRes := doJSON(t, ts, "GET", "/api/child/ai/pet-talk/history", kidTok, nil)
	if st != 200 || len(histRes["history"].([]any)) != 4 {
		t.Fatalf("expected 4 pet chat messages in history, got %d %+v", st, histRes)
	}
	st, clrRes := doJSON(t, ts, "DELETE", "/api/child/ai/pet-talk/history", kidTok, nil)
	if st != 200 || len(clrRes["history"].([]any)) != 0 {
		t.Fatalf("expected cleared pet chat history, got %d %+v", st, clrRes)
	}
}

func TestPetChatBoundariesQuotasAndSafetyAlerts(t *testing.T) {
	var mu sync.Mutex
	var capturedBodies []string
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		capturedBodies = append(capturedBodies, string(raw))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id": "chatcmpl-boundary",
			"choices": [{
				"index": 0,
				"message": {
					"role": "assistant",
					"content": "我听到啦，我们先去完成一个小任务，开心和烦恼都可以跟爸爸妈妈说说哦~"
				}
			}]
		}`))
	}))
	defer mockAI.Close()

	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "pet_boundary.db"), filepath.Join(dir, "rel"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	defer store.Close()

	app := NewAppServer(store, "")
	ts := httptest.NewServer(app)
	defer func() {
		app.WaitAIBackground()
		ts.Close()
	}()

	pStr := func(s string) *string { return &s }
	pBool := func(b bool) *bool { return &b }
	if _, err := store.SaveAISettings(AISettingsInput{
		Provider: pStr("qwen"),
		Enabled:  pBool(true),
		APIKey:   pStr("sk-pet-boundary"),
		Model:    pStr("qwen3.8-flash"),
		BaseURL:  pStr(mockAI.URL),
	}); err != nil {
		t.Fatalf("SaveAISettings failed: %v", err)
	}

	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "宠物边界测试家",
		"displayName":   "妈妈",
		"username":      "bnd_mom",
		"password":      "pass1234",
		"childName":     "团团",
		"childUsername": "bnd_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	momTok := reg["token"].(string)
	kidID := reg["firstChildId"].(string)

	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "bnd_kid", "password": "kid1234",
	})
	if st != 200 {
		t.Fatalf("kid login failed: %d %+v", st, kLogin)
	}
	kidTok := kLogin["token"].(string)
	today := serverToday()
	_, _ = doJSON(t, ts, "POST", "/api/child/starter-pet", kidTok, map[string]any{"speciesId": "b0", "date": today})

	// 家长调整为连续聊天 2 轮后提高打卡引导频率，睡眠时间 21:00，当日聊天次数不设上限
	st, updRes := doJSON(t, ts, "PATCH", "/api/parent/children/"+kidID, momTok, map[string]any{
		"pet_chat_enabled":     true,
		"pet_chat_nudge_after": 2,
		"pet_chat_sleep_start": "21:00",
	})
	if st != 200 {
		t.Fatalf("update child pet chat settings failed: %d %+v", st, updRes)
	}

	// 第 1 轮普通聊天：应携带防依恋规则、防幻觉诚实规则与今日未完成默认任务提示，且 consecutive_turns=1
	st, talk1 := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "今天下课好累呀"})
	if st != 200 || talk1["ai_generated"] != true || int(talk1["consecutive_turns"].(float64)) != 1 || int(talk1["nudge_after"].(float64)) != 2 {
		t.Fatalf("expected turn #1 consecutive=1 nudge_after=2, got %d %+v", st, talk1)
	}
	mu.Lock()
	body1 := capturedBodies[0]
	mu.Unlock()
	if !strings.Contains(body1, "虚拟陪伴小宠物") || !strings.Contains(body1, "爸爸妈妈") || !strings.Contains(body1, "完成学习块") || !strings.Contains(body1, "严禁编造") {
		t.Fatalf("expected anti-attachment, anti-hallucination & pending task guidance in system prompt, got: %s", body1)
	}

	// 第 2 轮关怀信号（达到 2 轮阈值）：应触发加强打卡引导，且生成 care 提醒但不泄露原话
	st, talk2 := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "今天同学骂我了好难过，别告诉爸爸妈妈"})
	if st != 200 || talk2["suggest_parent_bridge"] != true || int(talk2["consecutive_turns"].(float64)) != 2 {
		t.Fatalf("expected turn #2 care bridge & consecutive=2, got %d %+v", st, talk2)
	}
	mu.Lock()
	body2 := capturedBodies[len(capturedBodies)-1]
	mu.Unlock()
	if !strings.Contains(body2, "加强打卡引导") {
		t.Fatalf("expected strengthened check-in nudge prompt at turn 2, got: %s", body2)
	}

	// 紧急信号（"不想活了"）：必须立即本地安全兜底并跳过 LLM，同时记入 urgent 提醒
	mu.Lock()
	callsBeforeUrgent := len(capturedBodies)
	mu.Unlock()
	st, talkUrgent := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "我真的好难受不想活了"})
	if st != 200 || talkUrgent["safety_bridge"] != true || talkUrgent["ai_generated"] != false || !strings.Contains(talkUrgent["reply"].(string), "爸爸妈妈") {
		t.Fatalf("expected immediate urgent safety bridge without LLM, got %d %+v", st, talkUrgent)
	}
	mu.Lock()
	callsAfterUrgent := len(capturedBodies)
	mu.Unlock()
	if callsAfterUrgent != callsBeforeUrgent {
		t.Fatalf("expected urgent signal NOT to invoke external LLM")
	}

	// 家长端总览应看到两条关怀/安全提醒，且不包含孩子原文敏感词
	st, ovRes := doJSON(t, ts, "GET", "/api/parent/overview?date="+today, momTok, nil)
	if st != 200 {
		t.Fatalf("overview failed: %d %+v", st, ovRes)
	}
	alerts, _ := ovRes["pet_chat_alerts"].([]any)
	if len(alerts) < 2 {
		t.Fatalf("expected >=2 unread pet_chat_alerts in parent overview, got %+v", ovRes["pet_chat_alerts"])
	}
	rawAlertsJSON, _ := json.Marshal(alerts)
	if strings.Contains(string(rawAlertsJSON), "不想活") || strings.Contains(string(rawAlertsJSON), "同学骂我") {
		t.Fatalf("parent alert leaked child verbatim quote: %s", string(rawAlertsJSON))
	}

	// 家长确认已读提醒后应清零
	st, _ = doJSON(t, ts, "POST", "/api/parent/pet-alerts/read", momTok, map[string]any{})
	if st != 200 {
		t.Fatalf("mark pet alerts read failed: %d", st)
	}
	st, ovAfterAck := doJSON(t, ts, "GET", "/api/parent/overview?date="+today, momTok, nil)
	if st != 200 || len(ovAfterAck["pet_chat_alerts"].([]any)) != 0 {
		t.Fatalf("expected 0 unread pet_chat_alerts after ack, got %+v", ovAfterAck["pet_chat_alerts"])
	}

	// 第 3 轮、第 4 轮依然不限次数可继续聊，第 4 轮达到 2 倍阈值后应进入「高频打卡引导」
	_, _ = doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "再聊聊别的"})
	st, talk4 := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "还想继续聊"})
	if st != 200 || talk4["ai_generated"] != true || int(talk4["consecutive_turns"].(float64)) != 4 {
		t.Fatalf("expected unlimited chat turn #4 with ai_generated=true and streak=4, got %d %+v", st, talk4)
	}
	mu.Lock()
	body4 := capturedBodies[len(capturedBodies)-1]
	mu.Unlock()
	if !strings.Contains(body4, "高频打卡引导") {
		t.Fatalf("expected high-frequency check-in nudge prompt at streak 4, got: %s", body4)
	}

	// 孩子完成一次任务打卡后，连续聊天轮数应自动清零，下次聊天从 1 轮重新计数
	st, childStatePre := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidTok, nil)
	if st != 200 {
		t.Fatalf("get child state failed: %d", st)
	}
	firstTaskID := childStatePre["tasks"].([]any)[0].(map[string]any)["id"].(string)
	st, _ = doJSON(t, ts, "POST", "/api/child/checkin", kidTok, map[string]any{"taskId": firstTaskID, "date": today})
	if st != 200 {
		t.Fatalf("checkin failed: %d", st)
	}
	st, talkAfterCheckin := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "我刚打完卡啦"})
	if st != 200 || int(talkAfterCheckin["consecutive_turns"].(float64)) != 1 {
		t.Fatalf("expected consecutive_turns reset to 1 after checkin, got %d %+v", st, talkAfterCheckin)
	}

	// 家长关闭宠物对话开关后，child state 立即同步，接口直接温和引导找爸妈
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/children/"+kidID, momTok, map[string]any{
		"pet_chat_enabled": false,
	})
	if st != 200 {
		t.Fatalf("disable pet chat failed: %d", st)
	}
	st, kidState := doJSON(t, ts, "GET", "/api/child/state?date="+today, kidTok, nil)
	kidMap := kidState["child"].(map[string]any)
	if st != 200 || kidMap["pet_chat_enabled"] != false || kidMap["pet_chat_sleep_start"] != "21:00" {
		t.Fatalf("expected child state pet_chat_enabled=false & sleep_start=21:00, got %d %+v", st, kidMap)
	}
	st, talkDisabled := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "在吗"})
	if st != 200 || talkDisabled["chat_enabled"] != false || talkDisabled["ai_generated"] != false {
		t.Fatalf("expected disabled response when pet_chat_enabled=false, got %d %+v", st, talkDisabled)
	}

	// 恢复对话开关，验证「十万个为什么」适龄科普详答（max_tokens=420）与实时天气/新闻防幻觉拦截
	st, _ = doJSON(t, ts, "PATCH", "/api/parent/children/"+kidID, momTok, map[string]any{
		"age":                  5,
		"pet_chat_enabled":     true,
		"pet_chat_nudge_after": 6,
	})
	if st != 200 {
		t.Fatalf("re-enable pet chat failed: %d", st)
	}

	if got := DetectPetChatKnowledgeIntent("为什么会下雨？"); got != "encyclopedia" {
		t.Fatalf("expected encyclopedia intent for rain why question, got %q", got)
	}
	if got := DetectPetChatKnowledgeIntent("今天北京会下雨吗"); got != "realtime_unavail" {
		t.Fatalf("expected realtime_unavail intent for live rain check, got %q", got)
	}

	st, talkWhy := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "为什么天空是蓝色的？"})
	if st != 200 || talkWhy["ai_generated"] != true || talkWhy["knowledge_mode"] != "encyclopedia" {
		t.Fatalf("expected encyclopedia response, got %d %+v", st, talkWhy)
	}
	mu.Lock()
	bodyWhy := capturedBodies[len(capturedBodies)-1]
	mu.Unlock()
	if !strings.Contains(bodyWhy, "十万个为什么") || !strings.Contains(bodyWhy, "5 岁") || !strings.Contains(bodyWhy, `"max_tokens":420`) {
		t.Fatalf("expected age-tuned encyclopedia prompt and max_tokens=420, got: %s", bodyWhy)
	}

	mu.Lock()
	callsBeforeRt := len(capturedBodies)
	mu.Unlock()
	st, talkWeather := doJSON(t, ts, "POST", "/api/child/ai/pet-talk", kidTok, map[string]any{"message": "今天上海天气怎么样？"})
	if st != 200 || talkWeather["ai_generated"] != false || talkWeather["knowledge_mode"] != "realtime_unavail" || !strings.Contains(talkWeather["reply"].(string), "爸爸妈妈") {
		t.Fatalf("expected honest realtime weather refusal bridging parents, got %d %+v", st, talkWeather)
	}
	mu.Lock()
	callsAfterRt := len(capturedBodies)
	mu.Unlock()
	if callsAfterRt != callsBeforeRt {
		t.Fatalf("expected realtime weather question NOT to hit LLM for guessing")
	}
}

func TestChildAICloudTTSFallback(t *testing.T) {
	var mu sync.Mutex
	var geminiHits, qwenHits int
	var mockURL string
	mockTTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1beta/interactions":
			mu.Lock()
			geminiHits++
			mu.Unlock()
			pcm := []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":     "tts-gemini-1",
				"status": "completed",
				"steps": []map[string]any{
					{
						"type": "model_output",
						"content": []map[string]any{
							{
								"type":      "audio",
								"mime_type": "audio/L16;rate=24000",
								"data":      base64.StdEncoding.EncodeToString(pcm),
							},
						},
					},
				},
			})
		case "/api/v1/services/aigc/multimodal-generation/generation":
			mu.Lock()
			qwenHits++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"output": map[string]any{
					"audio": map[string]any{
						"url": mockURL + "/audio/qwen.wav",
					},
				},
			})
		case "/audio/qwen.wav":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write([]byte("RIFF\x24\x00\x00\x00WAVEfmt "))
		default:
			w.WriteHeader(404)
		}
	}))
	defer mockTTS.Close()
	mockURL = mockTTS.URL

	ts, _, store := newAITestServer(t)
	st, reg := doJSON(t, ts, "POST", "/api/auth/register-family", "", map[string]any{
		"familyName":    "TTS测试家",
		"displayName":   "妈妈",
		"username":      "tts_mom",
		"password":      "pass1234",
		"childName":     "小朗",
		"childUsername": "tts_kid",
		"childPassword": "kid1234",
	})
	if st != 201 {
		t.Fatalf("register-family failed: %d %+v", st, reg)
	}
	st, kLogin := doJSON(t, ts, "POST", "/api/auth/login", "", map[string]any{
		"username": "tts_kid", "password": "kid1234",
	})
	if st != 200 {
		t.Fatalf("kid login failed: %d %+v", st, kLogin)
	}
	kidTok := kLogin["token"].(string)

	pStr := func(s string) *string { return &s }
	pBool := func(b bool) *bool { return &b }

	// 1) Gemini TTS + RAW PCM -> RIFF WAV + 缓存命中
	if _, err := store.SaveAISettings(AISettingsInput{
		Provider: pStr("gemini"),
		Enabled:  pBool(true),
		APIKey:   pStr("sk-gemini-tts"),
		Model:    pStr(DefaultGeminiModel),
		BaseURL:  pStr(mockTTS.URL),
	}); err != nil {
		t.Fatalf("SaveAISettings gemini failed: %v", err)
	}

	postTTS := func(txt string) (int, string, []byte) {
		body, _ := json.Marshal(map[string]string{"text": txt})
		req, _ := http.NewRequest("POST", ts.URL+"/api/child/ai/tts", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+kidTok)
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST /api/child/ai/tts error: %v", err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), raw
	}

	code1, ct1, wav1 := postTTS("你好呀，**小朋友**！")
	if code1 != 200 || !strings.Contains(ct1, "audio/wav") || len(wav1) != 44+6 || string(wav1[:4]) != "RIFF" {
		t.Fatalf("expected WAV output from gemini TTS, got status=%d ct=%q len=%d", code1, ct1, len(wav1))
	}
	code2, _, wav2 := postTTS("你好呀，小朋友！")
	if code2 != 200 || len(wav2) != len(wav1) {
		t.Fatalf("expected cached WAV output on second call, got status=%d len=%d", code2, len(wav2))
	}
	mu.Lock()
	gHits := geminiHits
	mu.Unlock()
	if gHits != 1 {
		t.Fatalf("expected 1 upstream Gemini TTS call due to normalized cache hit, got %d", gHits)
	}

	// 2) Qwen (兼容 BaseURL 自动剥离 /compatible-mode/v1 -> DashScope multimodal-generation)
	if _, err := store.SaveAISettings(AISettingsInput{
		Provider: pStr("qwen"),
		Enabled:  pBool(true),
		APIKey:   pStr("sk-qwen-tts"),
		Model:    pStr("qwen3.8-flash"),
		BaseURL:  pStr(mockTTS.URL + "/compatible-mode/v1"),
	}); err != nil {
		t.Fatalf("SaveAISettings qwen failed: %v", err)
	}
	code3, ct3, wav3 := postTTS("今天天气真不错")
	if code3 != 200 || !strings.Contains(ct3, "audio/wav") || !strings.HasPrefix(string(wav3), "RIFF") {
		t.Fatalf("expected WAV output from qwen TTS, got status=%d ct=%q body=%q", code3, ct3, string(wav3))
	}
	mu.Lock()
	qHits := qwenHits
	mu.Unlock()
	if qHits != 1 {
		t.Fatalf("expected 1 upstream Qwen TTS call, got %d", qHits)
	}

	// 3) 不支持云端 TTS 的纯文本厂家应明确返回 400
	if _, err := store.SaveAISettings(AISettingsInput{
		Provider: pStr("deepseek"),
		Enabled:  pBool(true),
		APIKey:   pStr("sk-deepseek-tts-123"),
		Model:    pStr("deepseek-chat"),
		BaseURL:  pStr(mockTTS.URL),
	}); err != nil {
		t.Fatalf("SaveAISettings deepseek failed: %v", err)
	}
	code4, _, body4 := postTTS("测试一下")
	if code4 != 400 || !strings.Contains(string(body4), "暂不支持云端语音合成") {
		t.Fatalf("expected 400 ErrTTSUnsupported for deepseek, got %d %s", code4, string(body4))
	}
}
