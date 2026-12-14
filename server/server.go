package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed all:public
var embeddedPublicFS embed.FS

// SystemVersion 默认取编译注入时间（YYYY.MM.DD-HHMM），未注入时取程序文件最后修改时间。
var SystemVersion = ""

// ProtocolVersion 统一前后端通信协议代次（不保留旧版兼容接口）。
const ProtocolVersion = 2

func init() {
	if SystemVersion != "" {
		return
	}
	loc := time.FixedZone("CST", 8*3600)
	t := time.Now().In(loc)
	if exe, err := os.Executable(); err == nil {
		if info, err := os.Stat(exe); err == nil {
			t = info.ModTime().In(loc)
		}
	}
	SystemVersion = t.Format("2006.01.02-1504")
}

func versionCodeFromTime(t time.Time) int {
	loc := time.FixedZone("CST", 8*3600)
	lt := t.In(loc)
	return (lt.Year()-2020)*100_000_000 + int(lt.Month())*1_000_000 + lt.Day()*10_000 + lt.Hour()*100 + lt.Minute()
}

func autoVersionCodeFromName(vName string) int {
	loc := time.FixedZone("CST", 8*3600)
	for _, layout := range []string{"2006.01.02-1504", "2006-01-02 15:04", "200601021504"} {
		if t, err := time.ParseInLocation(layout, strings.TrimSpace(vName), loc); err == nil {
			return versionCodeFromTime(t)
		}
	}
	return versionCodeFromTime(time.Now())
}

func parseChatLimitParam(raw string) int {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" {
		return 120
	}
	if v == "all" || v == "0" || v == "-1" || v == "unlimited" {
		return -1
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 120
	}
	if n > 5000 {
		return 5000
	}
	return n
}

var dateRegexp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

type AppServer struct {
	store       *Store
	publicFS    fs.FS
	publicDir   string
	gamesDir    string
	syncDinoDir string
	dinoSyncMu  sync.Mutex
	gemini      *GeminiClient
	aiBgWg      sync.WaitGroup
}

func NewAppServer(store *Store, publicDir string) *AppServer {
	sub, _ := fs.Sub(embeddedPublicFS, "public")
	return &AppServer{
		store:     store,
		publicFS:  sub,
		publicDir: publicDir,
		gemini:    NewGeminiClient(),
	}
}

func (a *AppServer) WaitAIBackground() {
	a.aiBgWg.Wait()
}

func writeAIError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrAINotConfigured) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":      err.Error(),
			"ai_enabled": false,
		})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{
		"error": err.Error(),
	})
}

func (a *AppServer) launchCheckinPhotoAutoReview(familyID, logID string) {
	if a.gemini == nil || !a.store.IsGeminiReady() || strings.TrimSpace(logID) == "" {
		return
	}
	a.aiBgWg.Add(1)
	go func() {
		defer a.aiBgWg.Done()
		cfg, err := a.store.GetAISettings()
		if err != nil || !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
			return
		}
		detail, err := a.store.GetCheckinLogDetailForFamily(familyID, logID)
		if err != nil || strings.TrimSpace(detail.PhotoData) == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		rev, err := a.gemini.ReviewCheckinPhoto(ctx, cfg, detail.ChildName, detail.ChildAge, detail.TaskLabel, detail.PhotoData)
		if err != nil || rev == nil {
			return
		}
		_ = a.store.SaveCheckinAIReview(logID, rev)
	}()
}

func (a *AppServer) launchPolaroidAICaption(familyID, childID, polaroidID, photoDate, note string, st *ChildStateDTO) {
	if a.gemini == nil || !a.store.IsGeminiReady() || strings.TrimSpace(polaroidID) == "" || st == nil {
		return
	}
	a.aiBgWg.Add(1)
	go func() {
		defer a.aiBgWg.Done()
		cfg, err := a.store.GetAISettings()
		if err != nil || !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
			return
		}
		doneMap := make(map[string]bool)
		for _, id := range st.TodayDoneIDs {
			doneMap[id] = true
		}
		doneLabels := make([]string, 0, len(st.Tasks))
		for _, t := range st.Tasks {
			if doneMap[t.ID] && strings.TrimSpace(t.Label) != "" {
				doneLabels = append(doneLabels, t.Label)
			}
		}
		speciesName := "小宠物"
		if st.Child.ActiveCompanion != nil {
			for _, sp := range st.Catalog {
				if sp.ID == *st.Child.ActiveCompanion {
					speciesName = sp.Name
					break
				}
			}
		}
		lvIdx := st.Child.Level
		lvName := "成长中"
		if lvIdx >= 0 && lvIdx < len(Levels) {
			lvName = Levels[lvIdx].Name
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		capText, err := a.gemini.GeneratePolaroidCaption(ctx, cfg, st.Child.Name, st.Child.PetName, speciesName, lvName, photoDate, doneLabels, note)
		if err != nil || strings.TrimSpace(capText) == "" {
			return
		}
		_ = a.store.UpdatePolaroidAICaption(familyID, childID, polaroidID, capText)
	}()
}

type changelogEntry struct {
	Date        string   `json:"date"`
	Title       string   `json:"title"`
	AppTitle    string   `json:"app_title,omitempty"`
	AppItems    []string `json:"app_items,omitempty"`
	FishTitle   string   `json:"fish_title,omitempty"`
	FishItems   []string `json:"fish_items,omitempty"`
	ServerTitle string   `json:"server_title,omitempty"`
	ServerItems []string `json:"server_items,omitempty"`
	Items       []string `json:"items,omitempty"`
}

func (a *AppServer) loadChangelogEntries() []changelogEntry {
	var raw []byte
	var err error
	if a.publicDir != "" {
		raw, err = os.ReadFile(filepath.Join(a.publicDir, "shared", "changelog.json"))
	}
	if err != nil || len(raw) == 0 {
		raw, err = fs.ReadFile(embeddedPublicFS, "public/shared/changelog.json")
	}
	if err != nil || len(raw) == 0 {
		return nil
	}
	var list []changelogEntry
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil
	}
	return list
}

var verDateRegexp = regexp.MustCompile(`(\d{4})[.\-](\d{2})[.\-](\d{2})`)

func entryFieldsForPlatform(e changelogEntry, platform string) (string, []string) {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "fish":
		if len(e.FishItems) > 0 {
			return strings.TrimSpace(e.FishTitle), e.FishItems
		}
	case "server":
		if len(e.ServerItems) > 0 {
			return strings.TrimSpace(e.ServerTitle), e.ServerItems
		}
	default:
		if len(e.AppItems) > 0 {
			return strings.TrimSpace(e.AppTitle), e.AppItems
		}
	}
	return "", nil
}

func (a *AppServer) defaultReleaseNotesForPlatform(platform, vName string) string {
	entries := a.loadChangelogEntries()
	if len(entries) == 0 {
		return ""
	}
	var picked *changelogEntry
	if m := verDateRegexp.FindStringSubmatch(strings.TrimSpace(vName)); len(m) == 4 {
		targetDate := m[1] + "-" + m[2] + "-" + m[3]
		for i := range entries {
			if strings.TrimSpace(entries[i].Date) == targetDate {
				if _, items := entryFieldsForPlatform(entries[i], platform); len(items) > 0 {
					picked = &entries[i]
					break
				}
			}
		}
	}
	if picked == nil {
		for i := range entries {
			if _, items := entryFieldsForPlatform(entries[i], platform); len(items) > 0 {
				picked = &entries[i]
				break
			}
		}
	}
	if picked == nil {
		picked = &entries[0]
	}

	title, items := entryFieldsForPlatform(*picked, platform)
	if len(items) == 0 {
		title = strings.TrimSpace(picked.Title)
		items = picked.Items
	}
	if title == "" {
		title = strings.TrimSpace(picked.Title)
	}
	var lines []string
	if title != "" {
		lines = append(lines, title)
	}
	limit := len(items)
	if limit > 5 {
		limit = 5
	}
	for _, it := range items[:limit] {
		s := strings.TrimSpace(it)
		if s != "" {
			lines = append(lines, "• "+s)
		}
	}
	return strings.Join(lines, "\n")
}

func (a *AppServer) defaultReleaseNotesForVersion(vName string) string {
	return a.defaultReleaseNotesForPlatform("android", vName)
}

func serverToday() string {
	loc := time.FixedZone("CST", 8*3600)
	return time.Now().In(loc).Format("2006-01-02")
}

func sanitizeDate(in string) string {
	if dateRegexp.MatchString(in) {
		return in
	}
	return serverToday()
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func readBodyLimit(r *http.Request, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = 512 * 1024
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return nil, errors.New("读取请求体失败")
	}
	if int64(len(body)) > maxBytes {
		return nil, errors.New("请求体过大")
	}
	return body, nil
}

func readJSONMap(r *http.Request, maxBytes int64) (map[string]any, error) {
	body, err := readBodyLimit(r, maxBytes)
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return map[string]any{}, nil
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, errors.New("无效的 JSON 请求体")
	}
	return m, nil
}

func mapStr(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		return fmt.Sprint(t)
	}
}

func mapOptStr(m map[string]any, key string) *string {
	v, ok := m[key]
	if !ok {
		return nil
	}
	if v == nil {
		empty := ""
		return &empty
	}
	s := mapStr(m, key)
	return &s
}

func mapInt(m map[string]any, key string, def int) int {
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err == nil {
			return n
		}
		return def
	default:
		return def
	}
}

func mapOptInt(m map[string]any, key string) *int {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	n := mapInt(m, key, 0)
	return &n
}

func mapBool(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "true" || s == "1" || s == "yes" || s == "on"
	default:
		return false
	}
}

func mapOptBool(m map[string]any, key string) *bool {
	_, ok := m[key]
	if !ok {
		return nil
	}
	b := mapBool(m, key)
	return &b
}

func mapStrSlice(m map[string]any, key string) ([]string, bool) {
	v, ok := m[key]
	if !ok {
		return nil, false
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out, true
}

func getAuth(r *http.Request) *TokenClaims {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return nil
	}
	return VerifyToken(strings.TrimSpace(h[7:]))
}

func (a *AppServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	p := r.URL.Path
	if strings.HasPrefix(p, "/games/dino-word") {
		a.serveDinoGame(w, r)
		return
	}
	if !strings.HasPrefix(p, "/api/") {
		a.serveStatic(w, r)
		return
	}

	a.handleAPI(w, r)
}

func (a *AppServer) readPublicFile(clean string) ([]byte, error) {
	if a.publicDir != "" {
		full := filepath.Join(a.publicDir, filepath.FromSlash(clean))
		absPub, _ := filepath.Abs(a.publicDir)
		absFull, _ := filepath.Abs(full)
		if !strings.HasPrefix(absFull, absPub) {
			return nil, os.ErrPermission
		}
		return os.ReadFile(absFull)
	}
	return fs.ReadFile(a.publicFS, clean)
}

func (a *AppServer) serveStatic(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Path
	if rel == "/" || rel == "" {
		rel = "/index.html"
	}
	clean := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if strings.Contains(clean, "..") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Forbidden"})
		return
	}

	if clean == "shared/pet-spec.js" {
		specBytes, specErr := a.readPublicFile("shared/pet-spec.json")
		if specErr != nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not Found"})
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("window.__GB_PET_SPEC = "))
		_, _ = w.Write(bytes.TrimSpace(specBytes))
		_, _ = w.Write([]byte(";\n"))
		return
	}

	data, err := a.readPublicFile(clean)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not Found"})
		return
	}
	ext := strings.ToLower(path.Ext(clean))
	ct := mime.TypeByExtension(ext)
	switch ext {
	case ".html":
		ct = "text/html; charset=utf-8"
	case ".js":
		ct = "application/javascript; charset=utf-8"
	case ".css":
		ct = "text/css; charset=utf-8"
	case ".json":
		ct = "application/json; charset=utf-8"
	case ".svg":
		ct = "image/svg+xml"
	case ".exe":
		ct = "application/octet-stream"
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, path.Base(clean)))
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (a *AppServer) handleAPI(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	m := r.Method

	if m == http.MethodGet && p == "/api/health" {
		writeJSON(w, 200, map[string]any{
			"ok":              true,
			"engine":          "go-sqlite",
			"version":         SystemVersion,
			"protocolVersion": ProtocolVersion,
			"ai_enabled":      a.store.IsGeminiReady(),
			"time":            nowMs(),
		})
		return
	}

	if m == http.MethodGet && p == "/api/changelog" {
		w.Header().Set("Cache-Control", "no-store")
		entries := a.loadChangelogEntries()
		if entries == nil {
			entries = []changelogEntry{}
		}
		writeJSON(w, 200, map[string]any{
			"version":   SystemVersion,
			"changelog": entries,
			"latest_notes": map[string]string{
				"android": a.defaultReleaseNotesForPlatform("android", ""),
				"fish":    a.defaultReleaseNotesForPlatform("fish", ""),
				"server":  a.defaultReleaseNotesForPlatform("server", ""),
			},
		})
		return
	}

	if m == http.MethodGet && p == "/api/games/dino-word/manifest" {
		a.handleDinoManifest(w, r)
		return
	}

	/* ===== 0. 公开 App 远程升级接口 ===== */
	if m == http.MethodGet && p == "/api/app/version" {
		w.Header().Set("Cache-Control", "no-store")
		platform := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("platform")))
		if platform == "" {
			platform = "android"
		}
		curCode, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("currentVersionCode")))
		rel, err := a.store.GetLatestRelease(platform)
		if err != nil {
			writeJSON(w, 200, map[string]any{
				"protocolVersion":         ProtocolVersion,
				"hasRelease":              false,
				"hasUpdate":               false,
				"forceUpdate":             false,
				"minSupportedVersionCode": 0,
				"release":                 nil,
			})
			return
		}
		if strings.TrimSpace(rel.ReleaseNotes) == "" || strings.HasPrefix(strings.TrimSpace(rel.ReleaseNotes), "🐟 桌面端 fish 更新") {
			if unified := a.defaultReleaseNotesForPlatform(platform, rel.VersionName); unified != "" {
				rel.ReleaseNotes = unified
			}
		}
		minForced := a.store.GetMinForcedVersionCode(platform)
		hasUpdate := curCode > 0 && rel.VersionCode > curCode
		forceUpdate := hasUpdate && (rel.ForceUpdate || (minForced > 0 && curCode < minForced))
		writeJSON(w, 200, map[string]any{
			"protocolVersion":         ProtocolVersion,
			"hasRelease":              true,
			"hasUpdate":               hasUpdate,
			"forceUpdate":             forceUpdate,
			"minSupportedVersionCode": minForced,
			"release":                 rel,
		})
		return
	}

	if (m == http.MethodGet || m == http.MethodHead) && p == "/api/app/latest.apk" {
		rel, err := a.store.GetLatestRelease("android")
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "暂未发布安卓安装包"})
			return
		}
		a.serveReleaseFile(w, r, rel)
		return
	}

	if (m == http.MethodGet || m == http.MethodHead) && p == "/api/app/latest.exe" {
		rel, err := a.store.GetLatestRelease("fish")
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "暂未发布 fish 安装包"})
			return
		}
		a.serveReleaseFile(w, r, rel)
		return
	}

	if (m == http.MethodGet || m == http.MethodHead) && strings.HasPrefix(p, "/api/app/download/") {
		id := strings.TrimPrefix(p, "/api/app/download/")
		id = strings.TrimSuffix(id, ".apk")
		id = strings.TrimSuffix(id, ".exe")
		if id == "" || strings.Contains(id, "/") {
			writeJSON(w, 404, map[string]string{"error": "版本不存在"})
			return
		}
		rel, err := a.store.GetReleaseByID(id)
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "版本不存在"})
			return
		}
		a.serveReleaseFile(w, r, rel)
		return
	}

	if m == http.MethodGet && strings.HasPrefix(p, "/api/avatar/") {
		rest := strings.TrimPrefix(p, "/api/avatar/")
		parts := strings.Split(rest, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			writeJSON(w, 404, map[string]string{"error": "头像不存在"})
			return
		}
		mimeType, raw, err := a.store.GetAvatarImage(parts[0], parts[1])
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "头像不存在"})
			return
		}
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Cache-Control", "public, max-age=31536000")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}

	if m == http.MethodGet && strings.HasPrefix(p, "/api/task-icon/") {
		iconID := strings.TrimPrefix(p, "/api/task-icon/")
		if iconID != "" && !strings.Contains(iconID, "/") {
			mimeType, raw, err := a.store.GetTaskIconData(iconID)
			if err != nil {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", mimeType)
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			_, _ = w.Write(raw)
			return
		}
	}

	if m == http.MethodGet && strings.HasPrefix(p, "/api/checkin-photo/") {
		logID := strings.TrimPrefix(p, "/api/checkin-photo/")
		if logID == "" || strings.Contains(logID, "/") {
			writeJSON(w, 404, map[string]string{"error": "打卡照片不存在"})
			return
		}
		mimeType, raw, err := a.store.GetCheckinPhoto(logID)
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "打卡照片不存在"})
			return
		}
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}

	if m == http.MethodGet && strings.HasPrefix(p, "/api/health-photo/") {
		recID := strings.TrimPrefix(p, "/api/health-photo/")
		if recID == "" || strings.Contains(recID, "/") {
			writeJSON(w, 404, map[string]string{"error": "健康照片不存在"})
			return
		}
		auth := getAuth(r)
		if auth == nil {
			if qTok := strings.TrimSpace(r.URL.Query().Get("token")); qTok != "" {
				auth = VerifyToken(qTok)
			}
		}
		if auth == nil || auth.FamilyID == "" {
			writeJSON(w, 401, map[string]string{"error": "请先登录后查看健康照片"})
			return
		}
		actorID := auth.ParentID
		if auth.Role == "child" {
			actorID = auth.ChildID
		}
		mimeType, raw, err := a.store.GetHealthPhoto(auth.FamilyID, auth.Role, actorID, recID)
		if errors.Is(err, ErrForbidden) {
			writeJSON(w, 403, map[string]string{"error": "无权限查看该健康照片"})
			return
		}
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "健康照片不存在"})
			return
		}
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}

	if m == http.MethodGet && strings.HasPrefix(p, "/api/chat/media/") {
		mediaID := strings.TrimPrefix(p, "/api/chat/media/")
		if mediaID == "" || strings.Contains(mediaID, "/") {
			writeJSON(w, 404, map[string]string{"error": "媒体不存在"})
			return
		}
		auth := getAuth(r)
		if auth == nil {
			if qTok := strings.TrimSpace(r.URL.Query().Get("token")); qTok != "" {
				auth = VerifyToken(qTok)
			}
		}
		if auth == nil {
			writeJSON(w, 401, map[string]string{"error": "请先登录后查看媒体"})
			return
		}
		viewerType, viewerID := "", ""
		switch auth.Role {
		case "child":
			viewerType, viewerID = "child", auth.ChildID
		case "parent":
			viewerType, viewerID = "parent", auth.ParentID
		}
		mimeType, raw, err := a.store.GetChatMedia(viewerType, viewerID, mediaID)
		if err != nil {
			status := 404
			if strings.Contains(err.Error(), "无权") {
				status = 403
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Header().Set("Cache-Control", "private, max-age=604800")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}

	/* ===== 1. 认证与家庭绑定 ===== */
	if m == http.MethodPost && p == "/api/auth/register-family" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		created, err := a.store.RegisterFamily(RegisterFamilyInput{
			FamilyName:    mapStr(body, "familyName"),
			Username:      mapStr(body, "username"),
			DisplayName:   mapStr(body, "displayName"),
			Password:      mapStr(body, "password"),
			ChildName:     mapStr(body, "childName"),
			ChildUsername: mapStr(body, "childUsername"),
			ChildPassword: mapStr(body, "childPassword"),
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		tok := SignToken(TokenClaims{Role: "parent", ParentID: created.Parent.ID, FamilyID: created.Family.ID}, 0)
		writeJSON(w, 201, map[string]any{
			"token":        tok,
			"family":       created.Family,
			"parent":       created.Parent,
			"firstChildId": created.FirstChildID,
		})
		return
	}

	if m == http.MethodPost && p == "/api/auth/admin-login" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		adm := a.store.VerifyAdminLogin(mapStr(body, "username"), mapStr(body, "password"))
		if adm == nil {
			writeJSON(w, 401, map[string]string{"error": "管理员账号或密码不正确"})
			return
		}
		tok := SignToken(TokenClaims{Role: "admin", AdminID: adm.ID}, 0)
		writeJSON(w, 200, map[string]any{"token": tok, "admin": adm})
		return
	}

	if m == http.MethodPost && p == "/api/auth/login" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		u := strings.TrimSpace(mapStr(body, "username"))
		pw := mapStr(body, "password")
		if u == "" || pw == "" {
			writeJSON(w, 400, map[string]string{"error": "请输入账号和密码"})
			return
		}
		if parent, fam, err := a.store.VerifyParentLogin(u, pw); err == nil {
			a.store.TouchActorPresence("parent", parent.ID)
			tok := SignToken(TokenClaims{Role: "parent", ParentID: parent.ID, FamilyID: fam.ID}, 0)
			writeJSON(w, 200, map[string]any{
				"role":   "parent",
				"token":  tok,
				"parent": parent,
				"family": fam,
			})
			return
		}
		if cid, fid, fcode, err := a.store.LoginChildByAccount(u, pw); err == nil {
			a.store.TouchActorPresence("child", cid)
			tok := SignToken(TokenClaims{Role: "child", ChildID: cid, FamilyID: fid}, 0)
			cname, avIdx, avURL := a.store.GetChildBasicProfile(cid)
			writeJSON(w, 200, map[string]any{
				"role":       "child",
				"token":      tok,
				"childId":    cid,
				"familyId":   fid,
				"familyCode": fcode,
				"name":       cname,
				"avatar_idx": avIdx,
				"avatar_url": avURL,
			})
			return
		}
		writeJSON(w, 401, map[string]string{"error": "账号或密码不正确"})
		return
	}

	if m == http.MethodPost && p == "/api/auth/ping" {
		auth := getAuth(r)
		if auth != nil {
			switch auth.Role {
			case "child":
				a.store.TouchActorPresence("child", auth.ChildID)
			case "parent":
				a.store.TouchActorPresence("parent", auth.ParentID)
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodPost && p == "/api/auth/logout" {
		auth := getAuth(r)
		if auth != nil {
			switch auth.Role {
			case "child":
				a.store.ClearActorPresence("child", auth.ChildID)
			case "parent":
				a.store.ClearActorPresence("parent", auth.ParentID)
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	/* ===== 2. 孩子端接口 ===== */
	if strings.HasPrefix(p, "/api/child/") {
		a.handleChildAPI(w, r)
		return
	}

	/* ===== 3. 家长端接口 ===== */
	if strings.HasPrefix(p, "/api/parent/") {
		a.handleParentAPI(w, r)
		return
	}

	/* ===== 4. 管理端接口 ===== */
	if strings.HasPrefix(p, "/api/admin/") {
		a.handleAdminAPI(w, r)
		return
	}

	writeJSON(w, 404, map[string]string{"error": "接口不存在"})
}

func releaseExtAndMime(platform string) (ext string, contentType string, defaultPrefix string) {
	if strings.EqualFold(platform, "fish") {
		return ".exe", "application/octet-stream", "fish-"
	}
	return ".apk", "application/vnd.android.package-archive", "GrowthBuddyChild-"
}

func (a *AppServer) serveReleaseFile(w http.ResponseWriter, r *http.Request, rel *AppReleaseDTO) {
	ext, ct, prefix := releaseExtAndMime(rel.Platform)
	if rel.FileName != "" && a.store.releasesDir != "" {
		localPath := filepath.Join(a.store.releasesDir, rel.ID+ext)
		if _, err := os.Stat(localPath); err != nil {
			altExt := ".apk"
			if ext == ".apk" {
				altExt = ".exe"
			}
			altPath := filepath.Join(a.store.releasesDir, rel.ID+altExt)
			if _, altErr := os.Stat(altPath); altErr == nil {
				localPath = altPath
			}
		}
		if _, err := os.Stat(localPath); err == nil {
			dlName := rel.FileName
			if !strings.HasSuffix(strings.ToLower(dlName), ext) {
				dlName = prefix + rel.VersionName + ext
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, dlName))
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFile(w, r, localPath)
			return
		}
	}
	if strings.HasPrefix(rel.DownloadURL, "http://") || strings.HasPrefix(rel.DownloadURL, "https://") {
		http.Redirect(w, r, rel.DownloadURL, http.StatusFound)
		return
	}
	writeJSON(w, 404, map[string]string{"error": "安装包文件不存在"})
}

func (a *AppServer) handleChildAPI(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r)
	if auth == nil {
		writeJSON(w, 401, map[string]string{"error": "请先登录孩子账号"})
		return
	}
	if auth.Role != "child" || auth.ChildID == "" {
		writeJSON(w, 403, map[string]string{"error": "请使用孩子账号访问儿童端接口"})
		return
	}
	targetChildID := auth.ChildID
	a.store.TouchActorPresence("child", targetChildID)

	p := r.URL.Path
	m := r.Method

	if m == http.MethodGet && p == "/api/child/questions" {
		age, diff := a.store.GetChildQuizProfile(auth.FamilyID, targetChildID)
		if rawAge := strings.TrimSpace(r.URL.Query().Get("age")); rawAge != "" {
			if parsedAge, err := strconv.Atoi(rawAge); err == nil {
				age = NormalizeAge(parsedAge)
			}
		}
		if rawDiff := strings.TrimSpace(r.URL.Query().Get("difficulty")); rawDiff != "" {
			diff = NormalizeDifficulty(rawDiff)
		}
		limit := 40
		if rawLim := strings.TrimSpace(r.URL.Query().Get("limit")); rawLim != "" {
			if parsedLim, err := strconv.Atoi(rawLim); err == nil && parsedLim > 0 {
				limit = parsedLim
			}
		}
		var excludeIDs map[string]bool
		if rawEx := strings.TrimSpace(r.URL.Query().Get("exclude")); rawEx != "" {
			excludeIDs = make(map[string]bool)
			for _, id := range strings.Split(rawEx, ",") {
				id = strings.TrimSpace(id)
				if id != "" {
					excludeIDs[id] = true
				}
			}
		}
		customList := a.store.QueryCustomQuizForChild(auth.FamilyID, diff, excludeIDs, 6)
		baseList := QueryOnlineQuestionsWithExclude(age, diff, limit, excludeIDs)
		list := make([]QuizQuestion, 0, limit)
		seenQ := make(map[string]bool)
		for _, q := range customList {
			qt := strings.TrimSpace(q.Question)
			if qt == "" || seenQ[qt] {
				continue
			}
			seenQ[qt] = true
			list = append(list, q)
			if len(list) >= limit {
				break
			}
		}
		for _, q := range baseList {
			if len(list) >= limit {
				break
			}
			qt := strings.TrimSpace(q.Question)
			if qt == "" || seenQ[qt] {
				continue
			}
			seenQ[qt] = true
			list = append(list, q)
		}
		ageGroup, ageLabel := AgeGroupForAge(age)
		writeJSON(w, 200, map[string]any{
			"age":              age,
			"age_group":        ageGroup,
			"age_label":        ageLabel,
			"difficulty":       diff,
			"difficulty_label": DifficultyLabelZh(diff),
			"total_curated":    len(onlineCuratedBank),
			"custom_count":     len(customList),
			"ai_enabled":       a.store.IsGeminiReady(),
			"questions":        list,
		})
		return
	}

	if m == http.MethodGet && p == "/api/child/state" {
		todayStr := sanitizeDate(r.URL.Query().Get("date"))
		st, err := a.store.GetChildState(auth.FamilyID, targetChildID, todayStr)
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
			return
		}
		writeJSON(w, 200, st)
		return
	}

	if m == http.MethodGet && p == "/api/child/letters" {
		list, unread := a.store.ListLettersForChild(auth.FamilyID, targetChildID)
		writeJSON(w, 200, map[string]any{"letters": list, "unread_count": unread})
		return
	}

	if m == http.MethodPost && p == "/api/child/letters" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		dto, err := a.store.SendChildLetter(
			auth.FamilyID,
			targetChildID,
			mapStr(body, "stamp"),
			mapStr(body, "title"),
			mapStr(body, "content"),
		)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"letter": dto})
		return
	}

	if m == http.MethodPost && p == "/api/child/letters/read" {
		body, _ := readJSONMap(r, 0)
		claimedXP, newXP, err := a.store.MarkChildLetterReadAndClaim(auth.FamilyID, targetChildID, mapStr(body, "letterId"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "claimed_xp": claimedXP, "new_xp": newXP})
		return
	}

	if m == http.MethodPost && p == "/api/child/adventure-win" {
		body, _ := readJSONMap(r, 0)
		todayStr := sanitizeDate(mapStr(body, "date"))
		diff := mapStr(body, "difficulty")
		res, err := a.store.RecordAdventureWin(auth.FamilyID, targetChildID, todayStr, diff)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, res)
		return
	}

	if m == http.MethodGet && p == "/api/child/checkin-logs" {
		q := r.URL.Query()
		period := strings.TrimSpace(q.Get("period"))
		if period == "" {
			period = "day"
		}
		res, err := a.store.GetParentCheckinLogs(
			auth.FamilyID,
			targetChildID,
			period,
			sanitizeDate(q.Get("date")),
		)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, res)
		return
	}

	if m == http.MethodGet && p == "/api/child/timetable" {
		entries, err := a.store.GetChildTimetable(auth.FamilyID, targetChildID)
		if err != nil {
			status := 400
			if errors.Is(err, ErrNotFound) {
				status = 404
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"child_id": targetChildID, "entries": entries})
		return
	}

	if m == http.MethodPut && p == "/api/child/timetable" {
		a.handleSaveTimetable(w, r, auth.FamilyID, targetChildID)
		return
	}

	if m == http.MethodGet && p == "/api/child/challenges" {
		todayStr := sanitizeDate(r.URL.Query().Get("date"))
		res, err := a.store.GetChildChallenges(auth.FamilyID, targetChildID, todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, res)
		return
	}

	if m == http.MethodPost && p == "/api/child/challenges/claim" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		chID := mapStr(body, "challengeId")
		if chID == "" {
			chID = mapStr(body, "challenge_id")
		}
		claimed, st, err := a.store.ClaimChildChallenge(auth.FamilyID, targetChildID, chID, todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"challenge": claimed, "state": st})
		return
	}

	if m == http.MethodPost && p == "/api/child/badge/equip" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		badgeID := mapStr(body, "badgeId")
		if badgeID == "" {
			badgeID = mapStr(body, "badge_id")
		}
		st, err := a.store.EquipChildBadge(auth.FamilyID, targetChildID, badgeID, todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"state": st})
		return
	}

	if m == http.MethodPost && p == "/api/child/checkin" {
		body, err := readJSONMap(r, 4*1024*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		rawPhoto := mapStr(body, "photoData")
		res, err := a.store.CheckinTask(auth.FamilyID, targetChildID, mapStr(body, "taskId"), todayStr, mapOptInt(body, "actualCount"), mapOptInt(body, "actualDuration"), rawPhoto)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if res.HasPhoto {
			a.launchCheckinPhotoAutoReview(auth.FamilyID, res.LogID)
		}
		writeJSON(w, 200, res)
		return
	}

	if m == http.MethodPost && p == "/api/child/checkin-photo" {
		body, err := readJSONMap(r, 4*1024*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		rawPhoto := mapStr(body, "photoData")
		res, err := a.store.UploadTaskPhoto(auth.FamilyID, targetChildID, mapStr(body, "taskId"), todayStr, rawPhoto)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if res.HasPhoto {
			a.launchCheckinPhotoAutoReview(auth.FamilyID, res.LogID)
		}
		writeJSON(w, 200, res)
		return
	}

	if m == http.MethodPost && p == "/api/child/undo" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		undone, st, err := a.store.UndoLastCheckin(auth.FamilyID, targetChildID, todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"undone": undone, "state": st})
		return
	}

	if m == http.MethodPatch && p == "/api/child/profile" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		_, compSet := body["active_companion"]
		var compVal *string
		if compSet && body["active_companion"] != nil {
			s := mapStr(body, "active_companion")
			compVal = &s
		}
		activePetID := mapStr(body, "active_pet_id")
		if activePetID != "" {
			if err := a.store.SetActiveChildPet(auth.FamilyID, targetChildID, activePetID, ""); err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			compSet = false
		} else if compSet && compVal != nil && *compVal != "" {
			if err := a.store.SetActiveChildPet(auth.FamilyID, targetChildID, "", *compVal); err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
		}
		if pn := mapOptStr(body, "pet_name"); pn != nil {
			if _, err := a.store.UpdateChildPetName(auth.FamilyID, targetChildID, mapStr(body, "pet_id"), *pn); err != nil {
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "孩子档案或宠物不存在"})
					return
				}
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
		}
		if muted := mapOptBool(body, "muted"); muted != nil {
			if err := a.store.UpdateChildProfile(auth.FamilyID, targetChildID, nil, false, nil, muted); err != nil {
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
					return
				}
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	// 纯原生安卓客户端便捷接口：静音 / 改宠名 / 切换伴宠
	if m == http.MethodPatch && p == "/api/child/mute" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		muted := mapBool(body, "muted")
		if err := a.store.UpdateChildProfile(auth.FamilyID, targetChildID, nil, false, nil, &muted); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodPatch && p == "/api/child/pet-name" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		petID := mapStr(body, "petId")
		name := mapStr(body, "petName")
		finalName, err := a.store.UpdateChildPetName(auth.FamilyID, targetChildID, petID, name)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		st, _ := a.store.GetChildState(auth.FamilyID, targetChildID, serverToday())
		writeJSON(w, 200, map[string]any{"ok": true, "pet_name": finalName, "state": st})
		return
	}

	if m == http.MethodPost && p == "/api/child/companion" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		petID := mapStr(body, "petId")
		spID := mapStr(body, "speciesId")
		if err := a.store.SetActiveChildPet(auth.FamilyID, targetChildID, petID, spID); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		st, _ := a.store.GetChildState(auth.FamilyID, targetChildID, serverToday())
		writeJSON(w, 200, map[string]any{"ok": true, "state": st})
		return
	}

	if m == http.MethodPost && p == "/api/child/starter-pet" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		sp, pet, st, err := a.store.ChooseStarterPet(auth.FamilyID, targetChildID, mapStr(body, "speciesId"), mapBool(body, "mystery"), mapStr(body, "petName"), todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"adopted": sp, "adopted_pet": pet, "state": st})
		return
	}

	if m == http.MethodPost && p == "/api/child/adopt" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		sp, pet, st, err := a.store.AdoptSpecies(auth.FamilyID, targetChildID, mapStr(body, "speciesId"), mapBool(body, "mystery"), mapStr(body, "petName"), todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"adopted": sp, "adopted_pet": pet, "state": st})
		return
	}

	if m == http.MethodPost && p == "/api/child/avatar" {
		body, err := readJSONMap(r, 2*1024*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		st, err := a.store.UpdateChildAvatar(auth.FamilyID, targetChildID, mapOptInt(body, "avatarIdx"), mapOptStr(body, "avatarData"), serverToday())
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
			return
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "state": st})
		return
	}

	if m == http.MethodPost && p == "/api/child/polaroid" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		noteStr := mapStr(body, "note")
		photo, st, err := a.store.TakePolaroid(auth.FamilyID, targetChildID, mapInt(body, "avatarIdx", 0), noteStr, todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if pid, _ := photo["id"].(string); pid != "" {
			a.launchPolaroidAICaption(auth.FamilyID, targetChildID, pid, todayStr, noteStr, st)
		}
		writeJSON(w, 200, map[string]any{"photo": photo, "state": st})
		return
	}

	if m == http.MethodGet && p == "/api/child/friends" {
		ov, err := a.store.GetChildSocialOverview(auth.FamilyID, targetChildID)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, ov)
		return
	}

	if m == http.MethodPost && p == "/api/child/friends/code/reset" {
		code, qrPayload, err := a.store.ResetChildFriendCode(auth.FamilyID, targetChildID)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"friend_code": code, "qr_payload": qrPayload})
		return
	}

	if m == http.MethodGet && p == "/api/child/friends/lookup" {
		res, err := a.store.LookupFriendTarget(auth.FamilyID, targetChildID, r.URL.Query().Get("q"))
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"candidate": res})
		return
	}

	if m == http.MethodPost && p == "/api/child/friends/request" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		st, msg, err := a.store.SendFriendRequest(auth.FamilyID, targetChildID, mapStr(body, "target"), mapStr(body, "message"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "status": st, "message": msg})
		return
	}

	if m == http.MethodPost && p == "/api/child/friends/requests/respond" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		msg, err := a.store.RespondFriendRequest(targetChildID, mapStr(body, "requestId"), mapStr(body, "action"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
		return
	}

	if m == http.MethodDelete && strings.HasPrefix(p, "/api/child/friends/") {
		peerID := strings.TrimPrefix(p, "/api/child/friends/")
		if err := a.store.RemoveFriend(targetChildID, peerID); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodGet && p == "/api/child/chat/messages" {
		peerType := strings.TrimSpace(r.URL.Query().Get("peerType"))
		if peerType == "" {
			peerType = "child"
		}
		peerID := strings.TrimSpace(r.URL.Query().Get("peerId"))
		afterMs, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("after")), 10, 64)
		msgLimit := parseChatLimitParam(r.URL.Query().Get("limit"))
		msgs, err := a.store.ListChatMessages("child", targetChildID, peerType, peerID, afterMs, msgLimit)
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, 404, map[string]string{"error": "该群聊已被群主解散"})
			return
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"messages": msgs})
		return
	}

	if m == http.MethodPost && p == "/api/child/chat/messages" {
		body, err := readJSONMap(r, 6*1024*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		peerType := mapStr(body, "peerType")
		if peerType == "" {
			peerType = "child"
		}
		msgDTO, err := a.store.SendChatMessage(
			"child", targetChildID,
			peerType, mapStr(body, "peerId"),
			mapStr(body, "msgType"),
			mapStr(body, "text"),
			mapStr(body, "mediaData"),
			mapStr(body, "mimeType"),
			mapInt(body, "durationSec", 0),
		)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"message": msgDTO})
		return
	}

	if m == http.MethodPost && p == "/api/child/groups" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		grp, err := a.store.CreateFriendGroup(auth.FamilyID, targetChildID, mapStr(body, "name"), parseGroupMembersFromBody(body))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"group": grp})
		return
	}

	if strings.HasPrefix(p, "/api/child/groups/") {
		rest := strings.TrimPrefix(p, "/api/child/groups/")
		if m == http.MethodPost && strings.HasSuffix(rest, "/members") {
			gid := strings.TrimSuffix(rest, "/members")
			body, err := readJSONMap(r, 0)
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			grp, err := a.store.InviteGroupMembers(gid, "child", targetChildID, parseGroupMembersFromBody(body))
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"group": grp})
			return
		}
		if m == http.MethodPost && strings.HasSuffix(rest, "/leave") {
			gid := strings.TrimSuffix(rest, "/leave")
			if err := a.store.LeaveGroup(gid, "child", targetChildID); err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
		if m == http.MethodGet && rest != "" && !strings.Contains(rest, "/") {
			grp, err := a.store.GetGroupDetail(rest, "child", targetChildID)
			if errors.Is(err, ErrNotFound) {
				writeJSON(w, 404, map[string]string{"error": "群聊不存在"})
				return
			}
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"group": grp})
			return
		}
		if m == http.MethodDelete && rest != "" && !strings.Contains(rest, "/") {
			err := a.store.DeleteGroup(rest, "child", targetChildID)
			if errors.Is(err, ErrNotFound) {
				writeJSON(w, 404, map[string]string{"error": "群聊不存在"})
				return
			}
			if errors.Is(err, ErrGroupDeleteForbidden) {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
	}

	if strings.HasPrefix(p, "/api/child/health") {
		if a.handleHealthRoutes(w, r, auth.FamilyID, "child", targetChildID, "/api/child/health") {
			return
		}
	}

	if strings.HasPrefix(p, "/api/child/ai/") {
		a.handleChildAI(w, r, auth.FamilyID, targetChildID)
		return
	}

	writeJSON(w, 404, map[string]string{"error": "接口不存在"})
}

func localFallbackPetTalk(st *ChildStateDTO, streak, nudgeAfter int) string {
	petName := "小伙伴"
	if st != nil && strings.TrimSpace(st.Child.PetName) != "" {
		petName = st.Child.PetName
	}
	if st != nil && st.Child.PetHealth == "sick" {
		return petName + "有点没精神，快去完成一件小任务帮我补充元气吧！"
	}
	if st != nil && st.Child.PetHealth == "hungry" {
		return petName + "肚子咕咕叫啦，完成任务就能给我喂饱饱哦~"
	}
	if st != nil && len(st.Tasks) > 0 {
		doneSet := make(map[string]bool, len(st.TodayDoneIDs))
		for _, id := range st.TodayDoneIDs {
			doneSet[id] = true
		}
		if len(doneSet) >= len(st.Tasks) {
			return "今天全部任务都通关啦！快把这个好消息告诉爸爸妈妈，我们再拍张合影吧~"
		}
		for _, t := range st.Tasks {
			if !doneSet[t.ID] && strings.TrimSpace(t.Label) != "" {
				if nudgeAfter > 0 && streak >= nudgeAfter {
					return fmt.Sprintf("我们聊了好一会儿啦~ %s提醒你先去完成「%s」打卡赚成长值吧，做好了再来告诉我，有开心事也可以顺便跟爸爸妈妈说说！", petName, t.Label)
				}
				return fmt.Sprintf("%s在为你加油！先去完成「%s」，有好玩的事也记得跟爸爸妈妈分享哦~", petName, t.Label)
			}
		}
	}
	lvIdx := 0
	if st != nil {
		lvIdx = st.Child.Level
	}
	if lvIdx >= 0 && lvIdx < len(Levels) {
		return Levels[lvIdx].Talk + " 遇到开心或烦心的事都可以跟爸爸妈妈说哦~"
	}
	return "今天也要元气满满哦，完成小任务我就会长大一点点！"
}

func localSafeParentBridgeReply(petName string) string {
	if strings.TrimSpace(petName) == "" {
		petName = "小伙伴"
	}
	return petName + "听到你现在很不好受，很心疼你 💛 我是虚拟小宠物，遇到这么重要的事，一定要马上告诉爸爸妈妈或身边信赖的大人，让他们抱抱你、陪你一起解决，好吗？"
}

func localRealtimeHonestReply(petName string) string {
	if strings.TrimSpace(petName) == "" {
		petName = "小伙伴"
	}
	return petName + "现在还没连上实时天气和最新新闻哦 🌤️，不敢随便猜给你听~ 想知道准确天气或今天的新鲜事，快去问问爸爸妈妈一起查查吧！"
}

func collectPendingTaskLabels(st *ChildStateDTO) []string {
	if st == nil || len(st.Tasks) == 0 {
		return nil
	}
	doneSet := make(map[string]bool, len(st.TodayDoneIDs))
	for _, id := range st.TodayDoneIDs {
		doneSet[id] = true
	}
	out := make([]string, 0, len(st.Tasks))
	for _, t := range st.Tasks {
		if !doneSet[t.ID] && strings.TrimSpace(t.Label) != "" {
			out = append(out, t.Label)
		}
	}
	return out
}

func (a *AppServer) handleChildAI(w http.ResponseWriter, r *http.Request, familyID, childID string) {
	p := r.URL.Path
	m := r.Method

	if m == http.MethodGet && p == "/api/child/ai/status" {
		writeJSON(w, 200, map[string]any{"ai_enabled": a.store.IsGeminiReady()})
		return
	}

	if m == http.MethodGet && p == "/api/child/ai/pet-talk/history" {
		quota, _ := a.store.GetPetChatQuotaStatus(familyID, childID, serverToday())
		writeJSON(w, 200, map[string]any{
			"history":           a.store.ListRecentPetChatTurns(familyID, childID, 20),
			"chat_enabled":      quota.Enabled,
			"nudge_after":       quota.NudgeAfter,
			"sleep_start":       quota.SleepStart,
			"consecutive_turns": quota.ConsecutiveTurns,
		})
		return
	}

	if m == http.MethodDelete && p == "/api/child/ai/pet-talk/history" {
		if err := a.store.ClearPetChatHistory(familyID, childID); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		quota, _ := a.store.GetPetChatQuotaStatus(familyID, childID, serverToday())
		writeJSON(w, 200, map[string]any{
			"ok":                true,
			"history":           []PetChatTurn{},
			"chat_enabled":      quota.Enabled,
			"nudge_after":       quota.NudgeAfter,
			"sleep_start":       quota.SleepStart,
			"consecutive_turns": quota.ConsecutiveTurns,
		})
		return
	}

	if m == http.MethodPost && p == "/api/child/ai/tts" {
		body, _ := readJSONMap(r, 0)
		text := strings.TrimSpace(mapStr(body, "text"))
		if text == "" {
			writeJSON(w, 400, map[string]string{"error": "请传入需要朗读的文字内容"})
			return
		}
		cfg, _ := a.store.GetAISettings()
		if !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
			writeJSON(w, 503, map[string]string{"error": ErrAINotConfigured.Error()})
			return
		}
		audio, mimeType, err := a.gemini.SynthesizeChildSpeech(r.Context(), cfg, text)
		if err != nil {
			status := 502
			if errors.Is(err, ErrTTSUnsupported) {
				status = 400
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("Content-Type", mimeType)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.WriteHeader(200)
		_, _ = w.Write(audio)
		return
	}

	if m == http.MethodPost && p == "/api/child/ai/pet-talk" {
		body, _ := readJSONMap(r, 0)
		msg := strings.TrimSpace(mapStr(body, "message"))
		today := serverToday()
		st, err := a.store.GetChildState(familyID, childID, today)
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
			return
		}
		petName := strings.TrimSpace(st.Child.PetName)
		if petName == "" {
			petName = "小伙伴"
		}
		sev, reason, suggestion := DetectPetChatSafetySignal(msg)
		if sev != "" {
			_ = a.store.CreatePetChatCareAlert(familyID, childID, sev, reason, suggestion)
		}
		if sev == "urgent" {
			quota, _ := a.store.GetPetChatQuotaStatus(familyID, childID, today)
			safeReply := localSafeParentBridgeReply(petName)
			_ = a.store.AppendPetChatTurn(familyID, childID, msg, safeReply)
			writeJSON(w, 200, map[string]any{
				"reply":                 safeReply,
				"ai_generated":          false,
				"chat_enabled":          quota.Enabled,
				"nudge_after":           quota.NudgeAfter,
				"sleep_start":           quota.SleepStart,
				"consecutive_turns":     quota.ConsecutiveTurns,
				"suggest_parent_bridge": true,
				"safety_bridge":         true,
				"history":               a.store.ListRecentPetChatTurns(familyID, childID, 20),
			})
			return
		}

		quota, qErr := a.store.CheckAndConsumePetChatQuota(familyID, childID, today, msg != "")
		if qErr != nil {
			writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
			return
		}
		if !quota.Enabled {
			disabledReply := petName + "现在先和爸爸妈妈一起开启“多跟家人聊天”模式啦，想分享的心情可以直接去找爸爸妈妈说说哦~"
			writeJSON(w, 200, map[string]any{
				"reply":                 disabledReply,
				"ai_generated":          false,
				"chat_enabled":          false,
				"nudge_after":           quota.NudgeAfter,
				"sleep_start":           quota.SleepStart,
				"consecutive_turns":     quota.ConsecutiveTurns,
				"suggest_parent_bridge": true,
				"history":               a.store.ListRecentPetChatTurns(familyID, childID, 20),
			})
			return
		}

		knowledgeMode := DetectPetChatKnowledgeIntent(msg)
		if knowledgeMode == "realtime_unavail" {
			honestReply := localRealtimeHonestReply(petName)
			_ = a.store.AppendPetChatTurn(familyID, childID, msg, honestReply)
			writeJSON(w, 200, map[string]any{
				"reply":                 honestReply,
				"ai_generated":          false,
				"chat_enabled":          quota.Enabled,
				"nudge_after":           quota.NudgeAfter,
				"sleep_start":           quota.SleepStart,
				"consecutive_turns":     quota.ConsecutiveTurns,
				"suggest_parent_bridge": true,
				"knowledge_mode":        "realtime_unavail",
				"history":               a.store.ListRecentPetChatTurns(familyID, childID, 20),
			})
			return
		}
		suggestParent := sev == "care" || (quota.ConsecutiveTurns >= quota.NudgeAfter)
		fallback := localFallbackPetTalk(st, quota.ConsecutiveTurns, quota.NudgeAfter)
		cfg, cfgErr := a.store.GetAISettings()
		if cfgErr != nil || !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
			if msg != "" {
				_ = a.store.AppendPetChatTurn(familyID, childID, msg, fallback)
			}
			writeJSON(w, 200, map[string]any{
				"reply":                 fallback,
				"ai_generated":          false,
				"chat_enabled":          quota.Enabled,
				"nudge_after":           quota.NudgeAfter,
				"sleep_start":           quota.SleepStart,
				"consecutive_turns":     quota.ConsecutiveTurns,
				"suggest_parent_bridge": suggestParent,
				"history":               a.store.ListRecentPetChatTurns(familyID, childID, 20),
			})
			return
		}
		activeCompID := ""
		if st.Child.ActiveCompanion != nil {
			activeCompID = *st.Child.ActiveCompanion
		}
		speciesName := "小宠物"
		for _, sp := range st.Catalog {
			if sp.ID == activeCompID {
				speciesName = sp.Name
				break
			}
		}
		lvIdx := st.Child.Level
		lvName := "成长中"
		if lvIdx >= 0 && lvIdx < len(Levels) {
			lvName = Levels[lvIdx].Name
		}
		history := a.store.ListRecentPetChatTurns(familyID, childID, 12)
		reply, aiErr := a.gemini.GeneratePetReplyGuided(
			r.Context(),
			cfg,
			st.Child.Name,
			st.Child.PetName,
			speciesName,
			lvName,
			len(st.TodayDoneIDs),
			len(st.Tasks),
			st.Child.PetHealth,
			history,
			msg,
			PetChatGuideHints{
				PendingTasks:     collectPendingTaskLabels(st),
				ConsecutiveTurns: quota.ConsecutiveTurns,
				NudgeAfter:       quota.NudgeAfter,
				ChildAge:         st.Child.Age,
			},
		)
		if aiErr != nil || strings.TrimSpace(reply) == "" {
			if msg != "" {
				_ = a.store.AppendPetChatTurn(familyID, childID, msg, fallback)
			}
			writeJSON(w, 200, map[string]any{
				"reply":                 fallback,
				"ai_generated":          false,
				"chat_enabled":          quota.Enabled,
				"nudge_after":           quota.NudgeAfter,
				"sleep_start":           quota.SleepStart,
				"consecutive_turns":     quota.ConsecutiveTurns,
				"suggest_parent_bridge": suggestParent,
				"history":               a.store.ListRecentPetChatTurns(familyID, childID, 20),
			})
			return
		}
		askToSave := msg
		if askToSave == "" {
			askToSave = "和我打个招呼"
		}
		_ = a.store.AppendPetChatTurn(familyID, childID, askToSave, reply)
		if strings.Contains(reply, "爸爸妈妈") {
			suggestParent = true
		}
		writeJSON(w, 200, map[string]any{
			"reply":                 reply,
			"ai_generated":          true,
			"model":                 cfg.Model,
			"chat_enabled":          quota.Enabled,
			"nudge_after":           quota.NudgeAfter,
			"sleep_start":           quota.SleepStart,
			"consecutive_turns":     quota.ConsecutiveTurns,
			"suggest_parent_bridge": suggestParent,
			"knowledge_mode":        knowledgeMode,
			"history":               a.store.ListRecentPetChatTurns(familyID, childID, 20),
		})
		return
	}

	if m == http.MethodPost && p == "/api/child/ai/quiz-explain" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		qText := strings.TrimSpace(mapStr(body, "question"))
		if qText == "" {
			writeJSON(w, 400, map[string]string{"error": "请提供题目内容"})
			return
		}
		correctAns := strings.TrimSpace(mapStr(body, "correctAnswer"))
		if correctAns == "" {
			if rawOpts, ok := body["options"].([]any); ok {
				idx := mapInt(body, "answerIdx", 0)
				if idx >= 0 && idx < len(rawOpts) {
					correctAns = strings.TrimSpace(fmt.Sprint(rawOpts[idx]))
				}
			}
		}
		wrongChoice := strings.TrimSpace(mapStr(body, "chosen"))
		age, _ := a.store.GetChildQuizProfile(familyID, childID)
		if aOpt := mapInt(body, "age", 0); aOpt > 0 {
			age = NormalizeAge(aOpt)
		}

		fallbackExplain := "答案是「" + nonEmpty(correctAns, "正确选项") + "」，再读一遍题目线索就能明白啦，下次继续加油！"
		cfg, cfgErr := a.store.GetAISettings()
		if cfgErr != nil || !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
			writeJSON(w, 200, map[string]any{
				"explain":      fallbackExplain,
				"ai_generated": false,
			})
			return
		}
		exp, aiErr := a.gemini.ExplainQuizQuestion(r.Context(), cfg, age, qText, correctAns, wrongChoice)
		if aiErr != nil || strings.TrimSpace(exp) == "" {
			writeJSON(w, 200, map[string]any{
				"explain":      fallbackExplain,
				"ai_generated": false,
			})
			return
		}
		writeJSON(w, 200, map[string]any{
			"explain":      exp,
			"ai_generated": true,
			"model":        cfg.Model,
		})
		return
	}

	if m == http.MethodPost && p == "/api/child/ai/quiz-generate" {
		started := time.Now()
		body, _ := readJSONMap(r, 0)
		age, diff := a.store.GetChildQuizProfile(familyID, childID)
		if aOpt := mapInt(body, "age", 0); aOpt > 0 {
			age = NormalizeAge(aOpt)
		}
		if dOpt := strings.TrimSpace(mapStr(body, "difficulty")); dOpt != "" {
			diff = NormalizeDifficulty(dOpt)
		}
		count := mapInt(body, "count", 3)
		topic := mapStr(body, "topic")
		exList, _ := mapStrSlice(body, "excludeQuestions")
		cfg, err := a.store.GetAISettings()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		scopeKey := "child:" + childID
		var qs []QuizQuestion
		cached := false
		if topic == "" && count >= 2 {
			if pre, ok := a.gemini.PopPrefetchedQuiz(scopeKey, age, diff, cfg); ok && len(pre) > 0 {
				qs = pre
				cached = true
			}
		}
		if !cached {
			qs, err = a.gemini.GenerateQuizQuestionsWithHistory(r.Context(), cfg, scopeKey, age, diff, topic, count, exList)
			if err != nil {
				writeAIError(w, err)
				return
			}
		}
		if topic == "" && count >= 2 {
			a.launchQuizPrefetch(scopeKey, age, diff, count, cfg)
		}
		writeJSON(w, 200, map[string]any{
			"questions":    qs,
			"model":        cfg.Model,
			"cached":       cached,
			"latency_ms":   time.Since(started).Milliseconds(),
			"ai_generated": true,
		})
		return
	}

	if m == http.MethodPost && p == "/api/child/ai/polaroid-caption" {
		body, _ := readJSONMap(r, 0)
		pid := strings.TrimSpace(mapStr(body, "polaroidId"))
		st, err := a.store.GetChildState(familyID, childID, serverToday())
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
			return
		}
		var target *PolaroidDTO
		for i := range st.Polaroids {
			if pid == "" || st.Polaroids[i].ID == pid {
				target = &st.Polaroids[i]
				break
			}
		}
		if target == nil {
			writeJSON(w, 404, map[string]string{"error": "未找到对应的拍立得合影"})
			return
		}
		fallbackCap := target.PhotoDate + " · 和" + nonEmpty(target.PetName, "小伙伴") + "一起留住闪闪发光的成长瞬间！"
		cfg, cfgErr := a.store.GetAISettings()
		if cfgErr != nil || !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
			writeJSON(w, 200, map[string]any{
				"polaroid_id":  target.ID,
				"ai_caption":   fallbackCap,
				"ai_generated": false,
			})
			return
		}
		doneMap := make(map[string]bool)
		for _, id := range st.TodayDoneIDs {
			doneMap[id] = true
		}
		var doneLabels []string
		for _, t := range st.Tasks {
			if doneMap[t.ID] && strings.TrimSpace(t.Label) != "" {
				doneLabels = append(doneLabels, t.Label)
			}
		}
		speciesName := "小宠物"
		for _, sp := range st.Catalog {
			if sp.ID == target.PetRef {
				speciesName = sp.Name
				break
			}
		}
		lvName := "成长中"
		if target.PetLv >= 0 && target.PetLv < len(Levels) {
			lvName = Levels[target.PetLv].Name
		}
		capText, aiErr := a.gemini.GeneratePolaroidCaption(
			r.Context(),
			cfg,
			st.Child.Name,
			nonEmpty(target.PetName, st.Child.PetName),
			speciesName,
			lvName,
			target.PhotoDate,
			doneLabels,
			target.Note,
		)
		if aiErr != nil || strings.TrimSpace(capText) == "" {
			writeJSON(w, 200, map[string]any{
				"polaroid_id":  target.ID,
				"ai_caption":   fallbackCap,
				"ai_generated": false,
			})
			return
		}
		_ = a.store.UpdatePolaroidAICaption(familyID, childID, target.ID, capText)
		writeJSON(w, 200, map[string]any{
			"polaroid_id":  target.ID,
			"ai_caption":   capText,
			"ai_generated": true,
			"model":        cfg.Model,
		})
		return
	}

	writeJSON(w, 404, map[string]string{"error": "接口不存在"})
}

func parseGroupMembersFromBody(body map[string]any) []GroupMemberRef {
	rawList, _ := body["members"].([]any)
	out := make([]GroupMemberRef, 0, len(rawList))
	for _, item := range rawList {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		mt := mapStr(m, "memberType")
		if mt == "" {
			mt = mapStr(m, "member_type")
		}
		mi := mapStr(m, "memberId")
		if mi == "" {
			mi = mapStr(m, "member_id")
		}
		if mt == "" && mi != "" {
			mt = "child"
		}
		out = append(out, GroupMemberRef{
			MemberType: mt,
			MemberID:   mi,
		})
	}
	return out
}

func (a *AppServer) handleParentAI(w http.ResponseWriter, r *http.Request, auth *TokenClaims) {
	p := r.URL.Path
	m := r.Method
	fid := auth.FamilyID

	if m == http.MethodGet && p == "/api/parent/ai/status" {
		writeJSON(w, 200, map[string]any{"ai_enabled": a.store.IsGeminiReady()})
		return
	}

	if m == http.MethodPost && p == "/api/parent/ai/growth-summary" {
		body, _ := readJSONMap(r, 0)
		childID := strings.TrimSpace(mapStr(body, "childId"))
		period := strings.TrimSpace(mapStr(body, "period"))
		if period == "" {
			period = "week"
		}
		dateStr := sanitizeDate(mapStr(body, "date"))
		logsRes, err := a.store.GetParentCheckinLogs(fid, childID, period, dateStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		cfg, err := a.store.GetAISettings()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		_, childName, childAge := a.store.GetFamilyMemberNamesForAI(fid, auth.ParentID, childID)
		if childID == "" {
			childName = "全家的孩子们"
		}
		summaryRows, _ := logsRes["summary"].([]CheckinSummaryRow)
		lines := make([]string, 0, len(summaryRows))
		totalCount := 0
		totalXP := 0
		for _, row := range summaryRows {
			totalCount += row.Count
			totalXP += row.TotalPts
			extra := ""
			if row.TotalDuration > 0 {
				extra += fmt.Sprintf("，累计时长%d分钟", max(1, (row.TotalDuration+30)/60))
			}
			if row.TotalCount > 0 {
				extra += fmt.Sprintf("，累计数量%d", row.TotalCount)
			}
			lines = append(lines, fmt.Sprintf("- %s：完成 %d 次（+%d 成长值%s）", row.TaskLabel, row.Count, row.TotalPts, extra))
		}
		periodNames := map[string]string{"day": "单日", "week": "本周/按周", "month": "本月/按月", "year": "全年/按年"}
		pLabel := periodNames[period]
		if pLabel == "" {
			pLabel = period
		}
		startDate := fmt.Sprint(logsRes["start_date"])
		endDate := fmt.Sprint(logsRes["end_date"])

		res, err := a.gemini.GenerateGrowthSummary(r.Context(), cfg, childName, childAge, pLabel, startDate, endDate, lines, totalCount, totalXP)
		if err != nil {
			writeAIError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{
			"summary":          res.Summary,
			"suggested_title":  res.SuggestedTitle,
			"suggested_letter": res.SuggestedLetter,
			"model":            res.Model,
			"latency_ms":       res.LatencyMs,
			"total_checkins":   totalCount,
			"total_pts":        totalXP,
			"start_date":       startDate,
			"end_date":         endDate,
		})
		return
	}

	if m == http.MethodPost && p == "/api/parent/ai/letter-assist" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		cfg, err := a.store.GetAISettings()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		childID := strings.TrimSpace(mapStr(body, "childId"))
		parentName, childName, childAge := a.store.GetFamilyMemberNamesForAI(fid, auth.ParentID, childID)
		res, err := a.gemini.AssistParentLetter(r.Context(), cfg, parentName, childName, childAge, mapStr(body, "tone"), mapStr(body, "draft"))
		if err != nil {
			writeAIError(w, err)
			return
		}
		writeJSON(w, 200, res)
		return
	}

	if m == http.MethodPost && p == "/api/parent/ai/review-photo" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		logID := strings.TrimSpace(mapStr(body, "logId"))
		if logID == "" {
			writeJSON(w, 400, map[string]string{"error": "请指定要点评的打卡记录"})
			return
		}
		detail, err := a.store.GetCheckinLogDetailForFamily(fid, logID)
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": "打卡记录不存在或无权限查看"})
			return
		}
		if strings.TrimSpace(detail.PhotoData) == "" {
			writeJSON(w, 400, map[string]string{"error": "该打卡记录没有附带照片"})
			return
		}
		cfg, err := a.store.GetAISettings()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		rev, err := a.gemini.ReviewCheckinPhoto(r.Context(), cfg, detail.ChildName, detail.ChildAge, detail.TaskLabel, detail.PhotoData)
		if err != nil {
			writeAIError(w, err)
			return
		}
		_ = a.store.SaveCheckinAIReview(logID, rev)
		writeJSON(w, 200, map[string]any{
			"log_id": logID,
			"review": rev,
		})
		return
	}

	if m == http.MethodPost && p == "/api/parent/ai/quiz-generate" {
		started := time.Now()
		body, _ := readJSONMap(r, 0)
		age := NormalizeAge(mapInt(body, "age", 7))
		diff := NormalizeDifficulty(mapStr(body, "difficulty"))
		topic := mapStr(body, "topic")
		count := mapInt(body, "count", 3)
		exList, _ := mapStrSlice(body, "excludeQuestions")
		cfg, err := a.store.GetAISettings()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		scopeKey := "fam:" + fid
		var qs []QuizQuestion
		cached := false
		if topic == "" && count >= 2 {
			if pre, ok := a.gemini.PopPrefetchedQuiz(scopeKey, age, diff, cfg); ok && len(pre) > 0 {
				qs = pre
				cached = true
			}
		}
		if !cached {
			qs, err = a.gemini.GenerateQuizQuestionsWithHistory(r.Context(), cfg, scopeKey, age, diff, topic, count, exList)
			if err != nil {
				writeAIError(w, err)
				return
			}
		}
		if topic == "" && count >= 2 {
			a.launchQuizPrefetch(scopeKey, age, diff, count, cfg)
		}
		writeJSON(w, 200, map[string]any{
			"questions":  qs,
			"model":      cfg.Model,
			"cached":     cached,
			"latency_ms": time.Since(started).Milliseconds(),
		})
		return
	}

	if m == http.MethodPost && p == "/api/parent/ai/quiz-push" {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 512*1024))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "读取请求体失败"})
			return
		}
		var req struct {
			Topic      string         `json:"topic"`
			Age        int            `json:"age"`
			Difficulty string         `json:"difficulty"`
			Questions  []QuizQuestion `json:"questions"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			writeJSON(w, 400, map[string]string{"error": "无效的 JSON 请求体"})
			return
		}
		saved, err := a.store.SaveCustomQuizQuestions(fid, req.Topic, req.Age, req.Difficulty, req.Questions)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		all, _ := a.store.ListCustomQuizQuestions(fid)
		writeJSON(w, 201, map[string]any{
			"saved_count": len(saved),
			"saved":       saved,
			"questions":   all,
		})
		return
	}

	writeJSON(w, 404, map[string]string{"error": "接口不存在"})
}

// launchQuizPrefetch 异步预生成下一批 AI 题库缓存，让下一次点击直接秒出。
func (a *AppServer) launchQuizPrefetch(scopeKey string, age int, diff string, count int, cfg AISettings) {
	if a.gemini == nil || count < 2 || !cfg.Enabled || strings.TrimSpace(cfg.APIKey) == "" {
		return
	}
	a.aiBgWg.Add(1)
	go func() {
		defer a.aiBgWg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		qs, err := a.gemini.GenerateQuizQuestionsWithHistory(ctx, cfg, scopeKey, age, diff, "", count, nil)
		if err != nil || len(qs) == 0 {
			return
		}
		a.gemini.StorePrefetchedQuiz(scopeKey, age, diff, cfg, qs)
	}()
}

func (a *AppServer) handleParentAPI(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r)
	if auth == nil || auth.Role != "parent" {
		writeJSON(w, 403, map[string]string{"error": "需要家长账号登录才能操作"})
		return
	}
	a.store.TouchActorPresence("parent", auth.ParentID)
	fid := auth.FamilyID
	p := r.URL.Path
	m := r.Method

	if msg := a.checkParentTabPermission(fid, auth.ParentID, m, p); msg != "" {
		writeJSON(w, 403, map[string]string{"error": msg})
		return
	}

	if strings.HasPrefix(p, "/api/parent/ai/") {
		a.handleParentAI(w, r, auth)
		return
	}

	if m == http.MethodGet && p == "/api/parent/overview" {
		todayStr := sanitizeDate(r.URL.Query().Get("date"))
		ov, err := a.store.GetParentOverview(fid, auth.ParentID, todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, ov)
		return
	}

	if m == http.MethodPost && p == "/api/parent/pet-alerts/read" {
		body, _ := readJSONMap(r, 0)
		if err := a.store.MarkPetChatAlertsRead(fid, mapStr(body, "id")); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodPost && p == "/api/parent/avatar" {
		body, err := readJSONMap(r, 2*1024*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		parent, err := a.store.UpdateParentAvatar(fid, auth.ParentID, mapOptInt(body, "avatarIdx"), mapOptStr(body, "avatarData"))
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, 404, map[string]string{"error": "家长账号不存在"})
			return
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "parent": parent})
		return
	}

	if m == http.MethodPost && p == "/api/parent/children" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		created, err := a.store.CreateChild(fid, mapStr(body, "name"), mapInt(body, "avatar_idx", 0), mapStr(body, "pin"), mapStr(body, "username"), mapStr(body, "password"), mapInt(body, "age", 7), mapStr(body, "quiz_difficulty"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, created)
		return
	}

	if strings.HasPrefix(p, "/api/parent/children/") {
		rest := strings.TrimPrefix(p, "/api/parent/children/")
		if (m == http.MethodGet || m == http.MethodPut) && strings.HasSuffix(rest, "/timetable") {
			cid := strings.TrimSuffix(rest, "/timetable")
			if cid != "" && !strings.Contains(cid, "/") {
				if m == http.MethodGet {
					entries, err := a.store.GetChildTimetable(fid, cid)
					if err != nil {
						status := 400
						if errors.Is(err, ErrNotFound) {
							status = 404
						}
						writeJSON(w, status, map[string]string{"error": err.Error()})
						return
					}
					writeJSON(w, 200, map[string]any{"child_id": cid, "entries": entries})
					return
				}
				a.handleSaveTimetable(w, r, fid, cid)
				return
			}
		}
		if m == http.MethodGet && strings.HasSuffix(rest, "/social") {
			cid := strings.TrimSuffix(rest, "/social")
			if cid != "" && !strings.Contains(cid, "/") {
				ov, err := a.store.GetChildSocialForParent(fid, cid)
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, ov)
				return
			}
		}
		if m == http.MethodGet && strings.HasSuffix(rest, "/chat/messages") {
			cid := strings.TrimSuffix(rest, "/chat/messages")
			if cid != "" && !strings.Contains(cid, "/") {
				peerType := strings.TrimSpace(r.URL.Query().Get("peerType"))
				if peerType == "" {
					peerType = "child"
				}
				peerID := strings.TrimSpace(r.URL.Query().Get("peerId"))
				afterMs, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("after")), 10, 64)
				msgs, err := a.store.ListChildChatForParent(fid, cid, peerType, peerID, afterMs)
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"messages": msgs})
				return
			}
		}
		cid := rest
		if !strings.Contains(cid, "/") && cid != "" {
			if m == http.MethodPatch {
				body, err := readJSONMap(r, 2*1024*1024)
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				avIdx := mapOptInt(body, "avatar_idx")
				if avIdx == nil {
					avIdx = mapOptInt(body, "avatarIdx")
				}
				avData := mapOptStr(body, "avatar_data")
				if avData == nil {
					avData = mapOptStr(body, "avatarData")
				}
				var discoverMods *[]string
				if rawMods, ok := body["discover_modules"]; ok {
					if rawArr, ok2 := rawMods.([]any); ok2 {
						list := make([]string, 0, len(rawArr))
						for _, item := range rawArr {
							list = append(list, strings.TrimSpace(fmt.Sprint(item)))
						}
						discoverMods = &list
					}
				}
				var healthMetrics *[]string
				if rawHM, ok := body["health_metrics"]; ok {
					if rawArr, ok2 := rawHM.([]any); ok2 {
						list := make([]string, 0, len(rawArr))
						for _, item := range rawArr {
							list = append(list, strings.TrimSpace(fmt.Sprint(item)))
						}
						healthMetrics = &list
					}
				}
				maxGroups := mapOptInt(body, "max_owned_groups")
				if maxGroups == nil {
					maxGroups = mapOptInt(body, "maxOwnedGroups")
				}
				petChatEnabled := mapOptBool(body, "pet_chat_enabled")
				if petChatEnabled == nil {
					petChatEnabled = mapOptBool(body, "petChatEnabled")
				}
				petChatNudgeAfter := mapOptInt(body, "pet_chat_nudge_after")
				if petChatNudgeAfter == nil {
					petChatNudgeAfter = mapOptInt(body, "petChatNudgeAfter")
				}
				petChatSleepStart := mapOptStr(body, "pet_chat_sleep_start")
				if petChatSleepStart == nil {
					petChatSleepStart = mapOptStr(body, "petChatSleepStart")
				}
				updated, err := a.store.UpdateChild(fid, cid, UpdateChildInput{
					Name:              mapOptStr(body, "name"),
					AvatarIdx:         avIdx,
					AvatarData:        avData,
					Pin:               mapOptStr(body, "pin"),
					PetID:             mapOptStr(body, "pet_id"),
					PetName:           mapOptStr(body, "pet_name"),
					Username:          mapOptStr(body, "username"),
					Password:          mapOptStr(body, "password"),
					Age:               mapOptInt(body, "age"),
					QuizDifficulty:    mapOptStr(body, "quiz_difficulty"),
					DiscoverModules:   discoverMods,
					HealthMetrics:     healthMetrics,
					MaxOwnedGroups:    maxGroups,
					PetChatEnabled:    petChatEnabled,
					PetChatNudgeAfter: petChatNudgeAfter,
					PetChatSleepStart: petChatSleepStart,
				})
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true, "child": updated})
				return
			}
			if m == http.MethodDelete {
				err := a.store.DeleteChild(fid, cid)
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "孩子档案不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return
			}
		}
	}

	if m == http.MethodPost && p == "/api/parent/parents" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		hRole := mapStr(body, "health_role")
		if hRole == "" {
			hRole = mapStr(body, "healthRole")
		}
		canTasks := mapOptBool(body, "can_manage_tasks")
		if canTasks == nil {
			canTasks = mapOptBool(body, "canManageTasks")
		}
		canFamily := mapOptBool(body, "can_manage_family")
		if canFamily == nil {
			canFamily = mapOptBool(body, "canManageFamily")
		}
		created, err := a.store.AddParent(fid, auth.ParentID, mapStr(body, "username"), mapStr(body, "displayName"), mapStr(body, "password"), mapInt(body, "avatar_idx", 0), canTasks, canFamily, hRole)
		if errors.Is(err, ErrForbidden) {
			writeJSON(w, 403, map[string]string{"error": strings.TrimPrefix(err.Error(), "forbidden: ")})
			return
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, created)
		return
	}

	if strings.HasPrefix(p, "/api/parent/parents/") {
		pid := strings.TrimPrefix(p, "/api/parent/parents/")
		if pid != "" && !strings.Contains(pid, "/") {
			if m == http.MethodPatch {
				body, err := readJSONMap(r, 2*1024*1024)
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				avIdx := mapOptInt(body, "avatar_idx")
				if avIdx == nil {
					avIdx = mapOptInt(body, "avatarIdx")
				}
				avData := mapOptStr(body, "avatar_data")
				if avData == nil {
					avData = mapOptStr(body, "avatarData")
				}
				disp := mapOptStr(body, "displayName")
				if disp == nil {
					disp = mapOptStr(body, "display_name")
				}
				hRole := mapOptStr(body, "health_role")
				if hRole == nil {
					hRole = mapOptStr(body, "healthRole")
				}
				canTasks := mapOptBool(body, "can_manage_tasks")
				if canTasks == nil {
					canTasks = mapOptBool(body, "canManageTasks")
				}
				canFamily := mapOptBool(body, "can_manage_family")
				if canFamily == nil {
					canFamily = mapOptBool(body, "canManageFamily")
				}
				updated, err := a.store.UpdateParent(fid, auth.ParentID, pid, UpdateParentInput{
					Username:        mapOptStr(body, "username"),
					DisplayName:     disp,
					Password:        mapOptStr(body, "password"),
					AvatarIdx:       avIdx,
					AvatarData:      avData,
					CanManageTasks:  canTasks,
					CanManageFamily: canFamily,
					HealthRole:      hRole,
				})
				if errors.Is(err, ErrForbidden) {
					writeJSON(w, 403, map[string]string{"error": strings.TrimPrefix(err.Error(), "forbidden: ")})
					return
				}
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "家长档案不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true, "parent": updated})
				return
			}
			if m == http.MethodDelete {
				err := a.store.DeleteParent(fid, auth.ParentID, pid)
				if errors.Is(err, ErrForbidden) {
					writeJSON(w, 403, map[string]string{"error": strings.TrimPrefix(err.Error(), "forbidden: ")})
					return
				}
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "家长档案不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return
			}
		}
	}

	if m == http.MethodPost && p == "/api/parent/tasks/batch" {
		body, err := readJSONMap(r, 512*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		rawTasks, _ := body["tasks"].([]any)
		inputs := make([]TaskInput, 0, len(rawTasks))
		for _, item := range rawTasks {
			tm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			cids, hasCids := mapStrSlice(tm, "childIds")
			inputs = append(inputs, TaskInput{
				Emoji:        mapOptStr(tm, "emoji"),
				Label:        mapOptStr(tm, "label"),
				Pts:          mapOptInt(tm, "pts"),
				Scope:        mapOptStr(tm, "scope"),
				TaskType:     mapOptStr(tm, "task_type"),
				DurationSec:  mapOptInt(tm, "duration_sec"),
				TargetCount:  mapOptInt(tm, "target_count"),
				TimerMode:    mapOptStr(tm, "timer_mode"),
				RequirePhoto: mapOptBool(tm, "require_photo"),
				MaxPhotos:    mapOptInt(tm, "max_photos"),
				RepeatMode:   mapOptStr(tm, "repeat_mode"),
				RepeatDays:   mapOptStr(tm, "repeat_days"),
				DueDate:      mapOptStr(tm, "due_date"),
				ChildIDs:     cids,
				HasChildIDs:  hasCids,
			})
		}
		ids, err := a.store.BatchCreateTasks(fid, inputs)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"ids": ids, "count": len(ids)})
		return
	}

	if m == http.MethodPost && p == "/api/parent/tasks" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		cids, hasCids := mapStrSlice(body, "childIds")
		id, err := a.store.CreateTask(fid, TaskInput{
			Emoji:         mapOptStr(body, "emoji"),
			IconURL:       mapOptStr(body, "icon_url"),
			Label:         mapOptStr(body, "label"),
			Pts:           mapOptInt(body, "pts"),
			Scope:         mapOptStr(body, "scope"),
			TaskType:      mapOptStr(body, "task_type"),
			DurationSec:   mapOptInt(body, "duration_sec"),
			TargetCount:   mapOptInt(body, "target_count"),
			MinDifficulty: mapOptStr(body, "min_difficulty"),
			TimerMode:     mapOptStr(body, "timer_mode"),
			RequirePhoto:  mapOptBool(body, "require_photo"),
			MaxPhotos:     mapOptInt(body, "max_photos"),
			RepeatMode:    mapOptStr(body, "repeat_mode"),
			RepeatDays:    mapOptStr(body, "repeat_days"),
			DueDate:       mapOptStr(body, "due_date"),
			ChildIDs:      cids,
			HasChildIDs:   hasCids,
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"id": id})
		return
	}

	if strings.HasPrefix(p, "/api/parent/tasks/") {
		tid := strings.TrimPrefix(p, "/api/parent/tasks/")
		if !strings.Contains(tid, "/") && tid != "" {
			if m == http.MethodPatch {
				body, err := readJSONMap(r, 0)
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				cids, hasCids := mapStrSlice(body, "childIds")
				err = a.store.UpdateTask(fid, tid, TaskInput{
					Emoji:         mapOptStr(body, "emoji"),
					IconURL:       mapOptStr(body, "icon_url"),
					Label:         mapOptStr(body, "label"),
					Pts:           mapOptInt(body, "pts"),
					Scope:         mapOptStr(body, "scope"),
					TaskType:      mapOptStr(body, "task_type"),
					DurationSec:   mapOptInt(body, "duration_sec"),
					TargetCount:   mapOptInt(body, "target_count"),
					MinDifficulty: mapOptStr(body, "min_difficulty"),
					TimerMode:     mapOptStr(body, "timer_mode"),
					RequirePhoto:  mapOptBool(body, "require_photo"),
					MaxPhotos:     mapOptInt(body, "max_photos"),
					RepeatMode:    mapOptStr(body, "repeat_mode"),
					RepeatDays:    mapOptStr(body, "repeat_days"),
					DueDate:       mapOptStr(body, "due_date"),
					Enabled:       mapOptBool(body, "enabled"),
					ChildIDs:      cids,
					HasChildIDs:   hasCids,
				})
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return
			}
			if m == http.MethodDelete {
				if err := a.store.DeleteTask(fid, tid); err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return
			}
		}
	}

	if m == http.MethodPost && p == "/api/parent/grant-egg" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		res, err := a.store.GrantEgg(fid, auth.ParentID, mapStr(body, "childId"), mapInt(body, "amount", 1), mapStr(body, "reason"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, res)
		return
	}

	if m == http.MethodGet && p == "/api/parent/checkin-logs" {
		q := r.URL.Query()
		res, err := a.store.GetParentCheckinLogs(
			fid,
			strings.TrimSpace(q.Get("childId")),
			strings.TrimSpace(q.Get("period")),
			sanitizeDate(q.Get("date")),
		)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, res)
		return
	}

	if m == http.MethodPost && p == "/api/parent/checkin" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		todayStr := sanitizeDate(mapStr(body, "date"))
		if err := a.store.ParentCheckin(fid, mapStr(body, "childId"), mapStr(body, "taskId"), todayStr); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodPost && p == "/api/parent/undo-checkin" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		taskID := mapStr(body, "taskId")
		var undone *CheckinLogDTO
		if taskID != "" {
			undone, err = a.store.UndoTaskCheckin(fid, mapStr(body, "childId"), taskID, sanitizeDate(mapStr(body, "date")))
		} else {
			undone, _, err = a.store.UndoLastCheckin(fid, mapStr(body, "childId"), "")
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"undone": undone})
		return
	}

	if m == http.MethodGet && p == "/api/parent/challenges" {
		todayStr := sanitizeDate(r.URL.Query().Get("date"))
		list, err := a.store.ListFamilyChallenges(fid, todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"challenges": list})
		return
	}

	if m == http.MethodPost && p == "/api/parent/challenges" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		var targetIDs []string
		if rawList, ok := body["target_child_ids"].([]any); ok {
			for _, v := range rawList {
				if s, ok := v.(string); ok {
					targetIDs = append(targetIDs, s)
				}
			}
		}
		created, err := a.store.CreateCheckinChallenge(fid, CreateChallengeInput{
			TaskID:         mapStr(body, "task_id"),
			Title:          mapStr(body, "title"),
			TargetDays:     mapInt(body, "target_days", 7),
			BadgeName:      mapStr(body, "badge_name"),
			BadgeEmoji:     mapStr(body, "badge_emoji"),
			BadgeTier:      mapStr(body, "badge_tier"),
			BonusXP:        mapInt(body, "bonus_xp", 0),
			BonusCoupons:   mapInt(body, "bonus_coupons", 0),
			Scope:          mapStr(body, "scope"),
			TargetChildIDs: targetIDs,
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, created)
		return
	}

	if m == http.MethodPost && p == "/api/parent/challenges/suggest-badge" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		taskLabel := strings.TrimSpace(mapStr(body, "task_label"))
		taskType := strings.TrimSpace(mapStr(body, "task_type"))
		badgeTier := strings.TrimSpace(mapStr(body, "badge_tier"))
		minDiff := strings.TrimSpace(mapStr(body, "min_difficulty"))
		targetDays := mapInt(body, "target_days", 7)
		if a.gemini != nil && a.store.IsGeminiReady() {
			if cfg, cfgErr := a.store.GetAISettings(); cfgErr == nil && cfg.Enabled && strings.TrimSpace(cfg.APIKey) != "" {
				ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
				sugs, aiUsed := a.gemini.SuggestChallengeBadges(ctx, cfg, taskLabel, targetDays, taskType, badgeTier, minDiff)
				cancel()
				writeJSON(w, 200, map[string]any{"suggestions": sugs, "ai_generated": aiUsed})
				return
			}
		}
		sugs := SuggestBadgesFallback(taskLabel, targetDays, taskType, badgeTier, minDiff)
		writeJSON(w, 200, map[string]any{"suggestions": sugs, "ai_generated": false})
		return
	}

	if strings.HasPrefix(p, "/api/parent/challenges/") {
		chID := strings.TrimPrefix(p, "/api/parent/challenges/")
		if chID != "" && !strings.Contains(chID, "/") {
			if m == http.MethodPatch {
				body, err := readJSONMap(r, 0)
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				enabled := mapBool(body, "enabled")
				if err := a.store.UpdateCheckinChallengeEnabled(fid, chID, enabled); err != nil {
					status := 400
					if errors.Is(err, ErrNotFound) {
						status = 404
					}
					writeJSON(w, status, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true, "enabled": enabled})
				return
			}
			if m == http.MethodDelete {
				if err := a.store.DeleteCheckinChallenge(fid, chID); err != nil {
					status := 400
					if errors.Is(err, ErrNotFound) {
						status = 404
					}
					writeJSON(w, status, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return
			}
		}
	}

	if m == http.MethodPost && p == "/api/parent/species" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		var targetChild *string
		if s := strings.TrimSpace(mapStr(body, "target_child_id")); s != "" {
			targetChild = &s
		}
		res, err := a.store.CreateCustomSpecies(fid, Species{
			Name:          mapStr(body, "name"),
			Color:         mapStr(body, "color"),
			Ear:           mapStr(body, "ear"),
			Acc:           mapStr(body, "acc"),
			Tail:          mapStr(body, "tail"),
			Mouth:         mapStr(body, "mouth"),
			Base:          mapStr(body, "base"),
			Hint:          mapStr(body, "hint"),
			TargetChildID: targetChild,
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, res)
		return
	}

	if strings.HasPrefix(p, "/api/parent/species/") && m == http.MethodDelete {
		sid := strings.TrimPrefix(p, "/api/parent/species/")
		err := a.store.DeleteCustomSpecies(fid, sid)
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, 404, map[string]string{"error": "自定义伙伴不存在（内置伙伴不可下架）"})
			return
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodGet && p == "/api/parent/task-icons" {
		list, err := a.store.ListFamilyTaskIcons(fid)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"icons": list})
		return
	}

	if m == http.MethodPost && p == "/api/parent/task-icons" {
		body, err := readJSONMap(r, 2*1024*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		ico, err := a.store.AddFamilyTaskIcon(fid, mapStr(body, "label"), mapStr(body, "category"), mapStr(body, "image_data"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"icon": ico})
		return
	}

	if strings.HasPrefix(p, "/api/parent/task-icons/") && m == http.MethodDelete {
		iconID := strings.TrimPrefix(p, "/api/parent/task-icons/")
		if err := a.store.DeleteFamilyTaskIcon(fid, iconID); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodGet && p == "/api/parent/questions" {
		age := 7
		if rawAge := strings.TrimSpace(r.URL.Query().Get("age")); rawAge != "" {
			if parsedAge, err := strconv.Atoi(rawAge); err == nil {
				age = NormalizeAge(parsedAge)
			}
		}
		diff := NormalizeDifficulty(r.URL.Query().Get("difficulty"))
		list := QueryOnlineQuestions(age, diff, 18)
		ageGroup, ageLabel := AgeGroupForAge(age)
		writeJSON(w, 200, map[string]any{
			"age":              age,
			"age_group":        ageGroup,
			"age_label":        ageLabel,
			"difficulty":       diff,
			"difficulty_label": DifficultyLabelZh(diff),
			"total_curated":    len(onlineCuratedBank),
			"questions":        list,
		})
		return
	}

	if m == http.MethodGet && p == "/api/parent/custom-questions" {
		list, err := a.store.ListCustomQuizQuestions(fid)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"questions": list})
		return
	}

	if m == http.MethodDelete && strings.HasPrefix(p, "/api/parent/custom-questions/") {
		qid := strings.TrimPrefix(p, "/api/parent/custom-questions/")
		if err := a.store.DeleteCustomQuizQuestion(fid, qid); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		all, _ := a.store.ListCustomQuizQuestions(fid)
		writeJSON(w, 200, map[string]any{"ok": true, "questions": all})
		return
	}

	if m == http.MethodGet && p == "/api/parent/letters" {
		cid := strings.TrimSpace(r.URL.Query().Get("childId"))
		list, unread := a.store.ListLettersForParent(fid, cid)
		writeJSON(w, 200, map[string]any{"letters": list, "unread_from_child": unread})
		return
	}

	if m == http.MethodPost && p == "/api/parent/letters" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		created, err := a.store.SendParentLetter(
			fid,
			auth.ParentID,
			mapStr(body, "childId"),
			mapStr(body, "stamp"),
			mapStr(body, "title"),
			mapStr(body, "content"),
			mapInt(body, "bonus_xp", 0),
		)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"letters": created, "count": len(created)})
		return
	}

	if m == http.MethodPost && p == "/api/parent/letters/read" {
		body, _ := readJSONMap(r, 0)
		if err := a.store.MarkParentLettersRead(fid, mapStr(body, "letterId"), mapStr(body, "childId")); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if strings.HasPrefix(p, "/api/parent/letters/") && m == http.MethodDelete {
		lid := strings.TrimPrefix(p, "/api/parent/letters/")
		if err := a.store.DeleteFamilyLetter(fid, lid); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodGet && p == "/api/parent/friends" {
		ov, err := a.store.GetParentSocialOverview(fid, auth.ParentID)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, ov)
		return
	}

	if m == http.MethodPost && p == "/api/parent/friends/code/reset" {
		code, qrPayload, err := a.store.ResetParentFriendCode(fid, auth.ParentID)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{
			"friend_code": code,
			"qr_payload":  qrPayload,
			"qr_svg":      RenderQRSvg(qrPayload, 200),
		})
		return
	}

	if m == http.MethodGet && p == "/api/parent/friends/lookup" {
		res, err := a.store.LookupParentFriendTarget(fid, auth.ParentID, r.URL.Query().Get("q"))
		if err != nil {
			writeJSON(w, 404, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"candidate": res})
		return
	}

	if m == http.MethodPost && p == "/api/parent/friends/request" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		st, msg, err := a.store.SendParentFriendRequest(fid, auth.ParentID, mapStr(body, "target"), mapStr(body, "message"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "status": st, "message": msg})
		return
	}

	if m == http.MethodPost && p == "/api/parent/friends/requests/respond" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		msg, err := a.store.RespondParentFriendRequest(auth.ParentID, mapStr(body, "requestId"), mapStr(body, "action"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
		return
	}

	if m == http.MethodDelete && strings.HasPrefix(p, "/api/parent/friends/") {
		peerID := strings.TrimPrefix(p, "/api/parent/friends/")
		if err := a.store.RemoveParentFriend(auth.ParentID, peerID); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodPost && p == "/api/parent/groups" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		grp, err := a.store.CreateGroupForActor(fid, "parent", auth.ParentID, mapStr(body, "name"), parseGroupMembersFromBody(body))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"group": grp})
		return
	}

	if m == http.MethodGet && p == "/api/parent/chat/contacts" {
		contacts, groups, err := a.store.ListParentChatContacts(fid, auth.ParentID)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"contacts": contacts, "groups": groups})
		return
	}

	if strings.HasPrefix(p, "/api/parent/groups/") {
		rest := strings.TrimPrefix(p, "/api/parent/groups/")
		if m == http.MethodPost && strings.HasSuffix(rest, "/members") {
			gid := strings.TrimSuffix(rest, "/members")
			body, err := readJSONMap(r, 0)
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			grp, err := a.store.InviteGroupMembers(gid, "parent", auth.ParentID, parseGroupMembersFromBody(body))
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"group": grp})
			return
		}
		if m == http.MethodPost && strings.HasSuffix(rest, "/leave") {
			gid := strings.TrimSuffix(rest, "/leave")
			if err := a.store.LeaveGroup(gid, "parent", auth.ParentID); err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
		if m == http.MethodGet && rest != "" && !strings.Contains(rest, "/") {
			grp, err := a.store.GetGroupDetail(rest, "parent", auth.ParentID)
			if errors.Is(err, ErrNotFound) {
				writeJSON(w, 404, map[string]string{"error": "群聊不存在"})
				return
			}
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"group": grp})
			return
		}
		if m == http.MethodDelete && rest != "" && !strings.Contains(rest, "/") {
			err := a.store.DeleteGroup(rest, "parent", auth.ParentID)
			if errors.Is(err, ErrNotFound) {
				writeJSON(w, 404, map[string]string{"error": "群聊不存在"})
				return
			}
			if errors.Is(err, ErrGroupDeleteForbidden) {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true})
			return
		}
	}

	if m == http.MethodGet && p == "/api/parent/chat/messages" {
		peerType := strings.TrimSpace(r.URL.Query().Get("peerType"))
		if peerType == "" {
			peerType = "child"
		}
		peerID := strings.TrimSpace(r.URL.Query().Get("peerId"))
		if peerID == "" {
			peerID = strings.TrimSpace(r.URL.Query().Get("childId"))
		}
		afterMs, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("after")), 10, 64)
		msgLimit := parseChatLimitParam(r.URL.Query().Get("limit"))
		msgs, err := a.store.ListChatMessages("parent", auth.ParentID, peerType, peerID, afterMs, msgLimit)
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, 404, map[string]string{"error": "该群聊已被群主解散"})
			return
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"messages": msgs})
		return
	}

	if m == http.MethodPost && p == "/api/parent/chat/messages" {
		body, err := readJSONMap(r, 6*1024*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		peerType := mapStr(body, "peerType")
		if peerType == "" {
			peerType = "child"
		}
		peerID := mapStr(body, "peerId")
		if peerID == "" {
			peerID = mapStr(body, "childId")
		}
		msgDTO, err := a.store.SendChatMessage(
			"parent", auth.ParentID,
			peerType, peerID,
			mapStr(body, "msgType"),
			mapStr(body, "text"),
			mapStr(body, "mediaData"),
			mapStr(body, "mimeType"),
			mapInt(body, "durationSec", 0),
		)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"message": msgDTO})
		return
	}

	if m == http.MethodPost && p == "/api/parent/health/ai-summary" {
		body, _ := readJSONMap(r, 0)
		mType := strings.TrimSpace(mapStr(body, "memberType"))
		if mType == "" {
			mType = strings.TrimSpace(mapStr(body, "member_type"))
		}
		mID := strings.TrimSpace(mapStr(body, "memberId"))
		if mID == "" {
			mID = strings.TrimSpace(mapStr(body, "member_id"))
		}
		rng := strings.TrimSpace(mapStr(body, "range"))
		ov, err := a.store.GetHealthOverview(fid, "parent", auth.ParentID, mType, mID, "", rng)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		var sumLines []string
		for _, k := range AllHealthMetrics {
			if sItem := ov.Summary[k]; sItem != nil && sItem.Latest != nil {
				l := sItem.Latest
				valStr := fmt.Sprintf("%.1f", l.Val1)
				if l.Val2 != nil {
					valStr += fmt.Sprintf("/%.1f", *l.Val2)
				}
				spec := healthMetricSpecs[k]
				sumLines = append(sumLines, fmt.Sprintf("- %s：%s %s（%s %s）", spec.Label, valStr, l.Unit, l.MeasuredDate, l.ContextTag))
			}
		}
		if ov.BMI != nil {
			sumLines = append(sumLines, fmt.Sprintf("- BMI：%.1f（%s）", ov.BMI.BMI, ov.BMI.Category))
		}
		var recLines []string
		for i, rec := range ov.Records {
			if i >= 18 {
				break
			}
			valStr := fmt.Sprintf("%.1f", rec.Val1)
			if rec.Val2 != nil {
				valStr += fmt.Sprintf("/%.1f", *rec.Val2)
			}
			recLines = append(recLines, fmt.Sprintf("- %s %s %s：%s %s（%s）", rec.MeasuredDate, rec.MeasuredTime, healthMetricSpecs[rec.MetricType].Label, valStr, rec.Unit, rec.ContextTag))
		}
		roleDesc := "成人家庭成员"
		if ov.SelectedMember.MemberType == "child" {
			roleDesc = fmt.Sprintf("%d 岁儿童", ov.SelectedMember.Age)
		}
		rangeLabel := map[string]string{"30d": "近30天", "90d": "近90天", "365d": "近1年", "all": "全部"}[ov.RangeKey]
		cfg, _ := a.store.GetAISettings()
		res := a.gemini.SummarizeHealthTrends(
			r.Context(), cfg,
			ov.SelectedMember.Name, roleDesc, rangeLabel,
			strings.Join(sumLines, "\n"),
			strings.Join(recLines, "\n"),
		)
		writeJSON(w, 200, res)
		return
	}

	if strings.HasPrefix(p, "/api/parent/health") {
		if a.handleHealthRoutes(w, r, fid, "parent", auth.ParentID, "/api/parent/health") {
			return
		}
	}

	writeJSON(w, 404, map[string]string{"error": "接口不存在"})
}

func (a *AppServer) checkParentTabPermission(fid, parentID, m, p string) string {
	isTasksEndpoint := strings.HasPrefix(p, "/api/parent/tasks") ||
		p == "/api/parent/grant-egg" ||
		p == "/api/parent/checkin" ||
		p == "/api/parent/undo-checkin" ||
		strings.HasPrefix(p, "/api/parent/challenges") ||
		strings.HasPrefix(p, "/api/parent/custom-questions") ||
		p == "/api/parent/ai/quiz-push" ||
		strings.HasPrefix(p, "/api/parent/task-icons")

	isFamilyMutation := (m == http.MethodPost || m == http.MethodPatch || m == http.MethodPut || m == http.MethodDelete) &&
		(strings.HasPrefix(p, "/api/parent/children") || strings.HasPrefix(p, "/api/parent/species"))

	if !isTasksEndpoint && !isFamilyMutation {
		return ""
	}
	perms := a.store.GetParentPermissions(fid, parentID)
	if isTasksEndpoint && !perms.CanManageTasks {
		return "当前账号未开启「📋 任务」标签权限，请联系创建家庭的初始家长设置使能"
	}
	if isFamilyMutation && !perms.CanManageFamily {
		return "当前账号未开启「🏡 家庭」标签权限，请联系创建家庭的初始家长设置使能"
	}
	return ""
}

func writeStoreHealthErr(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrForbidden) {
		writeJSON(w, 403, map[string]string{"error": strings.TrimPrefix(err.Error(), "forbidden: ")})
		return
	}
	if errors.Is(err, ErrNotFound) {
		writeJSON(w, 404, map[string]string{"error": "记录或成员不存在"})
		return
	}
	writeJSON(w, 400, map[string]string{"error": err.Error()})
}

func (a *AppServer) handleHealthRoutes(w http.ResponseWriter, r *http.Request, fid, actorRole, actorID, basePrefix string) bool {
	p := r.URL.Path
	m := r.Method
	if p == basePrefix && m == http.MethodGet {
		q := r.URL.Query()
		mType := q.Get("memberType")
		if mType == "" {
			mType = q.Get("member_type")
		}
		mID := q.Get("memberId")
		if mID == "" {
			mID = q.Get("member_id")
		}
		ov, err := a.store.GetHealthOverview(fid, actorRole, actorID, mType, mID, q.Get("metric"), q.Get("range"))
		if err != nil {
			writeStoreHealthErr(w, err)
			return true
		}
		writeJSON(w, 200, ov)
		return true
	}
	if p == basePrefix+"/records" && m == http.MethodPost {
		var in HealthRecordInput
		raw, err := readBodyLimit(r, 4*1024*1024)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return true
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			writeJSON(w, 400, map[string]string{"error": "无效的 JSON 请求体"})
			return true
		}
		res, err := a.store.CreateHealthRecord(fid, actorRole, actorID, in)
		if err != nil {
			writeStoreHealthErr(w, err)
			return true
		}
		writeJSON(w, 201, res)
		return true
	}
	recPrefix := basePrefix + "/records/"
	if strings.HasPrefix(p, recPrefix) {
		recID := strings.TrimPrefix(p, recPrefix)
		if recID != "" && !strings.Contains(recID, "/") {
			if m == http.MethodPatch {
				var in HealthRecordInput
				raw, err := readBodyLimit(r, 4*1024*1024)
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return true
				}
				if err := json.Unmarshal(raw, &in); err != nil {
					writeJSON(w, 400, map[string]string{"error": "无效的 JSON 请求体"})
					return true
				}
				rec, err := a.store.UpdateHealthRecord(fid, actorRole, actorID, recID, in)
				if err != nil {
					writeStoreHealthErr(w, err)
					return true
				}
				writeJSON(w, 200, map[string]any{"ok": true, "record": rec})
				return true
			}
			if m == http.MethodDelete {
				if err := a.store.DeleteHealthRecord(fid, actorRole, actorID, recID); err != nil {
					writeStoreHealthErr(w, err)
					return true
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return true
			}
		}
	}
	return false
}

func (a *AppServer) handleAdminAI(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	m := r.Method

	if m == http.MethodGet && p == "/api/admin/ai-config" {
		dto, err := a.store.GetAISettingsView()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, dto)
		return
	}

	if m == http.MethodPatch && p == "/api/admin/ai-config" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		dto, err := a.store.SaveAISettings(AISettingsInput{
			Provider:     mapOptStr(body, "provider"),
			Enabled:      mapOptBool(body, "enabled"),
			APIKey:       mapOptStr(body, "api_key"),
			ClearKey:     mapBool(body, "clear_key"),
			Model:        mapOptStr(body, "model"),
			BaseURL:      mapOptStr(body, "base_url"),
			SystemPrompt: mapOptStr(body, "system_prompt"),
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, dto)
		return
	}

	if m == http.MethodPost && p == "/api/admin/ai-config/test" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		cfg, err := a.geminiCfgForTest(AISettingsInput{
			Provider: mapOptStr(body, "provider"),
			APIKey:   mapOptStr(body, "api_key"),
			Model:    mapOptStr(body, "model"),
			BaseURL:  mapOptStr(body, "base_url"),
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		reply, lat, err := a.gemini.TestConnection(r.Context(), cfg)
		if err != nil {
			writeJSON(w, 400, map[string]any{
				"ok":            false,
				"error":         err.Error(),
				"latency_ms":    lat,
				"provider":      cfg.Provider,
				"provider_name": cfg.ProviderName,
				"model":         cfg.Model,
				"base_url":      cfg.BaseURL,
			})
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok":            true,
			"reply":         reply,
			"latency_ms":    lat,
			"provider":      cfg.Provider,
			"provider_name": cfg.ProviderName,
			"model":         cfg.Model,
			"base_url":      cfg.BaseURL,
		})
		return
	}

	writeJSON(w, 404, map[string]string{"error": "接口不存在"})
}

func (a *AppServer) handleAdminAPI(w http.ResponseWriter, r *http.Request) {
	auth := getAuth(r)
	if auth == nil || auth.Role != "admin" {
		writeJSON(w, 403, map[string]string{"error": "需要系统管理员身份权限"})
		return
	}
	p := r.URL.Path
	m := r.Method

	if strings.HasPrefix(p, "/api/admin/ai-config") {
		a.handleAdminAI(w, r)
		return
	}

	if m == http.MethodGet && p == "/api/admin/overview" {
		todayStr := sanitizeDate(r.URL.Query().Get("date"))
		ov, err := a.store.GetAdminOverview(todayStr)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		ov["admin"] = a.store.GetAdminByID(auth.AdminID)
		writeJSON(w, 200, ov)
		return
	}

	if m == http.MethodPost && p == "/api/admin/change-password" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if err := a.store.ChangeAdminPassword(auth.AdminID, mapStr(body, "oldPassword"), mapStr(body, "newPassword")); err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodPost && p == "/api/admin/families" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		created, err := a.store.RegisterFamily(RegisterFamilyInput{
			FamilyName:    mapStr(body, "familyName"),
			Username:      mapStr(body, "username"),
			DisplayName:   mapStr(body, "displayName"),
			Password:      mapStr(body, "password"),
			ChildName:     mapStr(body, "childName"),
			ChildUsername: mapStr(body, "childUsername"),
			ChildPassword: mapStr(body, "childPassword"),
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, created)
		return
	}

	if strings.HasPrefix(p, "/api/admin/families/") {
		famID := strings.TrimPrefix(p, "/api/admin/families/")
		if !strings.Contains(famID, "/") && famID != "" {
			if m == http.MethodPatch {
				body, err := readJSONMap(r, 0)
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				updated, err := a.store.AdminUpdateFamily(famID, mapStr(body, "name"))
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "家庭不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, updated)
				return
			}
			if m == http.MethodDelete {
				err := a.store.AdminDeleteFamily(famID)
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "家庭不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return
			}
		}
	}

	if m == http.MethodPost && p == "/api/admin/parents" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		famID := strings.TrimSpace(mapStr(body, "familyId"))
		if !a.store.FamilyExists(famID) {
			writeJSON(w, 404, map[string]string{"error": "目标家庭不存在"})
			return
		}
		hRole := mapStr(body, "health_role")
		if hRole == "" {
			hRole = mapStr(body, "healthRole")
		}
		canTasks := mapOptBool(body, "can_manage_tasks")
		canFamily := mapOptBool(body, "can_manage_family")
		created, err := a.store.AddParent(famID, "", mapStr(body, "username"), mapStr(body, "displayName"), mapStr(body, "password"), mapInt(body, "avatar_idx", 0), canTasks, canFamily, hRole)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, created)
		return
	}

	if strings.HasPrefix(p, "/api/admin/parents/") {
		pid := strings.TrimPrefix(p, "/api/admin/parents/")
		if !strings.Contains(pid, "/") && pid != "" {
			if m == http.MethodPatch {
				body, err := readJSONMap(r, 0)
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				updated, err := a.store.AdminUpdateParent(pid, mapOptStr(body, "username"), mapOptStr(body, "displayName"), mapOptStr(body, "password"))
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "家长账号不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, updated)
				return
			}
			if m == http.MethodDelete {
				err := a.store.AdminDeleteParent(pid)
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "家长账号不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return
			}
		}
	}

	if m == http.MethodPost && p == "/api/admin/children" {
		body, err := readJSONMap(r, 0)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		famID := strings.TrimSpace(mapStr(body, "familyId"))
		if !a.store.FamilyExists(famID) {
			writeJSON(w, 404, map[string]string{"error": "目标家庭不存在"})
			return
		}
		created, err := a.store.CreateChild(famID, mapStr(body, "name"), mapInt(body, "avatar_idx", 0), mapStr(body, "pin"), mapStr(body, "username"), mapStr(body, "password"), mapInt(body, "age", 7), mapStr(body, "quiz_difficulty"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, created)
		return
	}

	if strings.HasPrefix(p, "/api/admin/children/") {
		cid := strings.TrimPrefix(p, "/api/admin/children/")
		if !strings.Contains(cid, "/") && cid != "" {
			if m == http.MethodPatch {
				body, err := readJSONMap(r, 0)
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				updated, err := a.store.AdminUpdateChild(cid, UpdateChildInput{
					Name:           mapOptStr(body, "name"),
					AvatarIdx:      mapOptInt(body, "avatar_idx"),
					Pin:            mapOptStr(body, "pin"),
					PetID:          mapOptStr(body, "pet_id"),
					PetName:        mapOptStr(body, "pet_name"),
					Username:       mapOptStr(body, "username"),
					Password:       mapOptStr(body, "password"),
					Age:            mapOptInt(body, "age"),
					QuizDifficulty: mapOptStr(body, "quiz_difficulty"),
					XP:             mapOptInt(body, "xp"),
					Coupons:        mapOptInt(body, "coupons"),
				})
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "儿童档案不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true, "child": updated})
				return
			}
			if m == http.MethodDelete {
				err := a.store.AdminDeleteChild(cid)
				if errors.Is(err, ErrNotFound) {
					writeJSON(w, 404, map[string]string{"error": "儿童档案不存在"})
					return
				}
				if err != nil {
					writeJSON(w, 400, map[string]string{"error": err.Error()})
					return
				}
				writeJSON(w, 200, map[string]any{"ok": true})
				return
			}
		}
	}

	/* ===== 5. 管理端：App 版本发布与 OTA 远程升级管理 ===== */
	if m == http.MethodGet && p == "/api/admin/releases" {
		platformFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("platform")))
		list, err := a.store.ListReleases(platformFilter)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"releases": list})
		return
	}

	if m == http.MethodPost && p == "/api/admin/releases" {
		a.handleAdminCreateRelease(w, r)
		return
	}

	if strings.HasPrefix(p, "/api/admin/releases/") && m == http.MethodDelete {
		id := strings.TrimPrefix(p, "/api/admin/releases/")
		err := a.store.DeleteRelease(id)
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, 404, map[string]string{"error": "版本记录不存在"})
			return
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}

	if m == http.MethodGet && p == "/api/admin/games/dino-word/status" {
		a.handleAdminDinoStatus(w, r)
		return
	}
	if m == http.MethodPost && p == "/api/admin/games/dino-word/sync" {
		a.handleAdminDinoSync(w, r)
		return
	}
	if m == http.MethodDelete && p == "/api/admin/games/dino-word/sync" {
		a.handleAdminDinoReset(w, r)
		return
	}

	writeJSON(w, 404, map[string]string{"error": "接口不存在"})
}

func normalizeReleasePlatform(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" {
		return "android", nil
	}
	if p == "android" || p == "fish" {
		return p, nil
	}
	return "", errors.New("不支持的发布平台：" + p)
}

func (a *AppServer) handleAdminCreateRelease(w http.ResponseWriter, r *http.Request) {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		const maxUpload = 150 << 20 // 150 MB
		r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			writeJSON(w, 400, map[string]string{"error": "上传包解析失败（单文件最大 150 MB）"})
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()

		platform, err := normalizeReleasePlatform(r.FormValue("platform"))
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		ext, _, prefix := releaseExtAndMime(platform)

		vCode, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("versionCode")))
		vName := strings.TrimSpace(r.FormValue("versionName"))
		notes := strings.TrimSpace(r.FormValue("releaseNotes"))
		force := strings.EqualFold(r.FormValue("forceUpdate"), "true") || r.FormValue("forceUpdate") == "1" || r.FormValue("forceUpdate") == "on"
		if vName == "" {
			loc := time.FixedZone("CST", 8*3600)
			vName = time.Now().In(loc).Format("2006.01.02-1504")
		}
		if notes == "" {
			notes = a.defaultReleaseNotesForPlatform(platform, vName)
		}
		if vCode <= 0 {
			vCode = autoVersionCodeFromName(vName)
		}

		file, header, err := r.FormFile("file")
		if err != nil {
			file, header, err = r.FormFile("apk")
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "请选择要上传的 " + ext + " 安装包文件"})
			return
		}
		defer file.Close()

		relID := GenID("rel_")
		if err := os.MkdirAll(a.store.releasesDir, 0o755); err != nil {
			writeJSON(w, 500, map[string]string{"error": "无法创建安装包存储目录"})
			return
		}
		destPath := filepath.Join(a.store.releasesDir, relID+ext)
		out, err := os.Create(destPath)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "无法保存安装包文件"})
			return
		}
		hasher := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(out, hasher), file)
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(destPath)
			writeJSON(w, 500, map[string]string{"error": "写入安装包失败"})
			return
		}

		origName := filepath.Base(header.Filename)
		if origName == "" || origName == "." || !strings.HasSuffix(strings.ToLower(origName), ext) {
			origName = prefix + vName + ext
		}

		created, err := a.store.CreateRelease(AppReleaseDTO{
			ID:           relID,
			Platform:     platform,
			VersionCode:  vCode,
			VersionName:  vName,
			ReleaseNotes: notes,
			ForceUpdate:  force,
			FileName:     origName,
			FileSize:     written,
			SHA256:       hex.EncodeToString(hasher.Sum(nil)),
			DownloadURL:  "/api/app/download/" + relID + ext,
		})
		if err != nil {
			_ = os.Remove(destPath)
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, created)
		return
	}

	// JSON 模式：支持外部链接发布（如 OSS / CDN / Google Drive 直链）
	body, err := readJSONMap(r, 0)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	platform, err := normalizeReleasePlatform(mapStr(body, "platform"))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	dlURL := strings.TrimSpace(mapStr(body, "downloadUrl"))
	if !strings.HasPrefix(dlURL, "http://") && !strings.HasPrefix(dlURL, "https://") {
		writeJSON(w, 400, map[string]string{"error": "请上传安装包文件，或填写以 http(s):// 开头的外部下载地址"})
		return
	}
	vName := strings.TrimSpace(mapStr(body, "versionName"))
	if vName == "" {
		loc := time.FixedZone("CST", 8*3600)
		vName = time.Now().In(loc).Format("2006.01.02-1504")
	}
	vCode := mapInt(body, "versionCode", 0)
	if vCode <= 0 {
		vCode = autoVersionCodeFromName(vName)
	}
	notes := strings.TrimSpace(mapStr(body, "releaseNotes"))
	if notes == "" {
		notes = a.defaultReleaseNotesForPlatform(platform, vName)
	}
	created, err := a.store.CreateRelease(AppReleaseDTO{
		Platform:     platform,
		VersionCode:  vCode,
		VersionName:  vName,
		ReleaseNotes: notes,
		ForceUpdate:  mapBool(body, "forceUpdate"),
		FileSize:     int64(mapInt(body, "fileSize", 0)),
		SHA256:       strings.ToLower(strings.TrimSpace(mapStr(body, "sha256"))),
		DownloadURL:  dlURL,
	})
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 201, created)
}

func (a *AppServer) handleSaveTimetable(w http.ResponseWriter, r *http.Request, familyID, childID string) {
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 256*1024+1))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "读取课表请求失败"})
		return
	}
	if int64(len(rawBody)) > 256*1024 {
		writeJSON(w, 400, map[string]string{"error": "课表数据过大"})
		return
	}
	var payload struct {
		Weekday int                 `json:"weekday"`
		Entries []TimetableEntryDTO `json:"entries"`
	}
	if len(strings.TrimSpace(string(rawBody))) > 0 {
		if err := json.Unmarshal(rawBody, &payload); err != nil {
			writeJSON(w, 400, map[string]string{"error": "无效的课表 JSON 格式"})
			return
		}
	}
	entries, err := a.store.SaveChildTimetable(familyID, childID, payload.Weekday, payload.Entries)
	if err != nil {
		status := 400
		if errors.Is(err, ErrNotFound) {
			status = 404
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"child_id": childID, "entries": entries})
}
