package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultDinoSourceURL      = "https://dino-word-game.app.workbuddy.host/?sharecode=I554KQ5WFU"
	sysKeyDinoSourceURL       = "dino_word_source_url"
	sysKeyDinoLastSyncAt      = "dino_word_last_sync_at"
	maxDinoRemoteDownloadSize = 256 << 20 // 256 MiB 上限防异常大响应打爆内存
)

type dinoGameManifest struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Version   string   `json:"version"`
	RawBytes  int64    `json:"raw_bytes"`
	RawSHA256 string   `json:"raw_sha256"`
	GzBytes   int64    `json:"gz_bytes"`
	GzSHA256  string   `json:"gz_sha256"`
	Parts     []string `json:"parts"`
}

func (a *AppServer) runtimeDinoWordDir() string {
	if a.syncDinoDir != "" {
		return a.syncDinoDir
	}
	if a.store != nil && a.store.releasesDir != "" {
		return filepath.Join(filepath.Dir(a.store.releasesDir), "games", "dino-word")
	}
	return filepath.Join(".", "data", "games", "dino-word")
}

func (a *AppServer) resolveDinoWordDirWithMode() (string, bool) {
	rtDir := a.runtimeDinoWordDir()
	if rtDir != "" {
		if info, err := os.Stat(filepath.Join(rtDir, "manifest.json")); err == nil && !info.IsDir() {
			return rtDir, true
		}
	}
	var candidates []string
	if a.gamesDir != "" {
		candidates = append(candidates, a.gamesDir)
	} else {
		if envDir := strings.TrimSpace(os.Getenv("GAMES_DIR")); envDir != "" {
			candidates = append(candidates, envDir)
		}
		candidates = append(candidates, "./games", "/app/host/games", "/app/games", "../server/games")
	}
	for _, base := range candidates {
		dir := filepath.Join(base, "dino-word")
		if info, err := os.Stat(filepath.Join(dir, "manifest.json")); err == nil && !info.IsDir() {
			return dir, false
		}
	}
	return "", false
}

func (a *AppServer) loadDinoWordBundle() (string, bool, *dinoGameManifest, []string, int64, error) {
	dir, isRuntime := a.resolveDinoWordDirWithMode()
	if dir == "" {
		return "", false, nil, nil, 0, os.ErrNotExist
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", isRuntime, nil, nil, 0, err
	}
	var mf dinoGameManifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		return "", isRuntime, nil, nil, 0, err
	}
	if len(mf.Parts) == 0 {
		return "", isRuntime, nil, nil, 0, fmt.Errorf("dino-word manifest has no parts")
	}
	partPaths := make([]string, 0, len(mf.Parts))
	var totalSize int64
	for _, p := range mf.Parts {
		clean := filepath.Base(strings.TrimSpace(p))
		if clean == "" || clean == "." || clean == ".." {
			return "", isRuntime, nil, nil, 0, fmt.Errorf("invalid manifest part: %q", p)
		}
		full := filepath.Join(dir, clean)
		st, err := os.Stat(full)
		if err != nil || st.IsDir() {
			return "", isRuntime, nil, nil, 0, fmt.Errorf("missing bundle part %s", clean)
		}
		totalSize += st.Size()
		partPaths = append(partPaths, full)
	}
	if mf.GzBytes <= 0 {
		mf.GzBytes = totalSize
	}
	return dir, isRuntime, &mf, partPaths, totalSize, nil
}

func (a *AppServer) handleDinoManifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, isRuntime, mf, _, totalGz, err := a.loadDinoWordBundle()
	if err != nil || mf == nil {
		writeJSON(w, 200, map[string]any{
			"available": false,
			"id":        "dino_word",
			"title":     "恐龙岛救援队 · 识字大冒险",
		})
		return
	}
	sourceMode := "bundled"
	if isRuntime {
		sourceMode = "synced"
	}
	writeJSON(w, 200, map[string]any{
		"available":   true,
		"id":          mf.ID,
		"title":       mf.Title,
		"version":     mf.Version,
		"source_mode": sourceMode,
		"raw_bytes":   mf.RawBytes,
		"raw_sha256":  mf.RawSHA256,
		"gz_bytes":    totalGz,
		"gz_sha256":   mf.GzSHA256,
		"bundle_url":  "/games/dino-word/bundle.gz",
	})
}

func (a *AppServer) buildAdminDinoStatusPayload() map[string]any {
	srcURL := strings.TrimSpace(a.store.GetSystemSetting(sysKeyDinoSourceURL))
	if srcURL == "" {
		srcURL = DefaultDinoSourceURL
	}
	lastSyncStr := strings.TrimSpace(a.store.GetSystemSetting(sysKeyDinoLastSyncAt))
	lastSyncMs, _ := strconv.ParseInt(lastSyncStr, 10, 64)

	_, isRuntime, mf, _, totalGz, err := a.loadDinoWordBundle()
	available := err == nil && mf != nil
	mode := "none"
	var manifestMap map[string]any
	if available {
		if isRuntime {
			mode = "synced"
		} else {
			mode = "bundled"
		}
		manifestMap = map[string]any{
			"id":         mf.ID,
			"title":      mf.Title,
			"version":    mf.Version,
			"raw_bytes":  mf.RawBytes,
			"raw_sha256": mf.RawSHA256,
			"gz_bytes":   totalGz,
			"gz_sha256":  mf.GzSHA256,
		}
	}
	return map[string]any{
		"available":            available,
		"source_mode":          mode,
		"has_runtime_override": isRuntime,
		"source_url":           srcURL,
		"default_source_url":   DefaultDinoSourceURL,
		"last_sync_at":         lastSyncMs,
		"manifest":             manifestMap,
	}
}

func (a *AppServer) handleAdminDinoStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, a.buildAdminDinoStatusPayload())
}

func extractHTMLTitle(raw string) string {
	low := strings.ToLower(raw)
	start := strings.Index(low, "<title>")
	if start < 0 {
		return ""
	}
	start += len("<title>")
	end := strings.Index(low[start:], "</title>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(raw[start : start+end])
}

func (a *AppServer) handleAdminDinoSync(w http.ResponseWriter, r *http.Request) {
	body, _ := readJSONMap(r, 1<<20)
	srcURL := strings.TrimSpace(mapStr(body, "source_url"))
	if srcURL == "" {
		srcURL = strings.TrimSpace(a.store.GetSystemSetting(sysKeyDinoSourceURL))
	}
	if srcURL == "" {
		srcURL = DefaultDinoSourceURL
	}
	parsed, err := url.Parse(srcURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		writeJSON(w, 400, map[string]string{"error": "请输入有效的 http:// 或 https:// 源网址"})
		return
	}

	client := &http.Client{Timeout: 120 * time.Second}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, srcURL, nil)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "源网址格式错误：" + err.Error()})
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": "拉取源网址失败：" + err.Error()})
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeJSON(w, 502, map[string]string{"error": fmt.Sprintf("源网址返回异常状态 HTTP %d", resp.StatusCode)})
		return
	}

	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxDinoRemoteDownloadSize+1))
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": "读取源网页内容失败：" + err.Error()})
		return
	}
	if int64(len(rawBytes)) > maxDinoRemoteDownloadSize {
		writeJSON(w, 413, map[string]string{"error": "源网页体积超过 256 MB 上限"})
		return
	}
	if len(rawBytes) < 128 {
		writeJSON(w, 400, map[string]string{"error": "源网页返回内容过短，无法作为有效识字游戏包"})
		return
	}
	headStr := strings.ToLower(string(rawBytes[:minInt(len(rawBytes), 2048)]))
	if !strings.Contains(headStr, "<html") && !strings.Contains(headStr, "<!doctype") {
		writeJSON(w, 400, map[string]string{"error": "源网址返回的不是 HTML 游戏页面"})
		return
	}

	rawSum := sha256.Sum256(rawBytes)
	rawSHA := fmt.Sprintf("%x", rawSum)

	a.dinoSyncMu.Lock()
	defer a.dinoSyncMu.Unlock()

	_, _, curMf, _, _, curErr := a.loadDinoWordBundle()
	if curErr == nil && curMf != nil && strings.EqualFold(curMf.RawSHA256, rawSHA) {
		now := nowMs()
		_ = a.store.SetSystemSetting(sysKeyDinoSourceURL, srcURL)
		_ = a.store.SetSystemSetting(sysKeyDinoLastSyncAt, strconv.FormatInt(now, 10))
		payload := a.buildAdminDinoStatusPayload()
		payload["ok"] = true
		payload["changed"] = false
		payload["message"] = "源网址内容与当前线上版本完全一致（SHA-256 相同），无需重复更新"
		writeJSON(w, 200, payload)
		return
	}

	var gzBuf bytes.Buffer
	gzw, err := gzip.NewWriterLevel(&gzBuf, gzip.DefaultCompression)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "初始化 gzip 压缩失败：" + err.Error()})
		return
	}
	if _, err := gzw.Write(rawBytes); err != nil {
		_ = gzw.Close()
		writeJSON(w, 500, map[string]string{"error": "压缩游戏资源失败：" + err.Error()})
		return
	}
	if err := gzw.Close(); err != nil {
		writeJSON(w, 500, map[string]string{"error": "完成 gzip 压缩失败：" + err.Error()})
		return
	}
	gzBytes := gzBuf.Bytes()
	gzSum := sha256.Sum256(gzBytes)
	gzSHA := fmt.Sprintf("%x", gzSum)

	title := extractHTMLTitle(string(rawBytes[:minInt(len(rawBytes), 4096)]))
	if title == "" {
		title = "恐龙岛救援队 · 识字大冒险"
	}
	cst := time.FixedZone("CST", 8*3600)
	version := time.Now().In(cst).Format("2006.01.02-150405")

	rtDir := a.runtimeDinoWordDir()
	parentDir := filepath.Dir(rtDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		writeJSON(w, 500, map[string]string{"error": "创建持久化存储目录失败：" + err.Error()})
		return
	}
	stageDir := filepath.Join(parentDir, ".dino-word-stage-"+GenID(""))
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		writeJSON(w, 500, map[string]string{"error": "创建临时同步目录失败：" + err.Error()})
		return
	}
	defer os.RemoveAll(stageDir)

	const bundleName = "dino-word.html.gz"
	if err := os.WriteFile(filepath.Join(stageDir, bundleName), gzBytes, 0o644); err != nil {
		writeJSON(w, 500, map[string]string{"error": "写入游戏压缩包失败：" + err.Error()})
		return
	}
	mf := dinoGameManifest{
		ID:        "dino_word",
		Title:     title,
		Version:   version,
		RawBytes:  int64(len(rawBytes)),
		RawSHA256: rawSHA,
		GzBytes:   int64(len(gzBytes)),
		GzSHA256:  gzSHA,
		Parts:     []string{bundleName},
	}
	mfBytes, _ := json.MarshalIndent(mf, "", "  ")
	mfBytes = append(mfBytes, '\n')
	if err := os.WriteFile(filepath.Join(stageDir, "manifest.json"), mfBytes, 0o644); err != nil {
		writeJSON(w, 500, map[string]string{"error": "写入资源清单失败：" + err.Error()})
		return
	}

	backupDir := filepath.Join(parentDir, ".dino-word-old-"+GenID(""))
	hadOld := false
	if _, statErr := os.Stat(rtDir); statErr == nil {
		if err := os.Rename(rtDir, backupDir); err != nil {
			writeJSON(w, 500, map[string]string{"error": "替换旧版同步目录失败：" + err.Error()})
			return
		}
		hadOld = true
	}
	if err := os.Rename(stageDir, rtDir); err != nil {
		if hadOld {
			_ = os.Rename(backupDir, rtDir)
		}
		writeJSON(w, 500, map[string]string{"error": "发布新版同步目录失败：" + err.Error()})
		return
	}
	if hadOld {
		_ = os.RemoveAll(backupDir)
	}

	now := nowMs()
	_ = a.store.SetSystemSetting(sysKeyDinoSourceURL, srcURL)
	_ = a.store.SetSystemSetting(sysKeyDinoLastSyncAt, strconv.FormatInt(now, 10))

	payload := a.buildAdminDinoStatusPayload()
	payload["ok"] = true
	payload["changed"] = true
	payload["message"] = "🎉 已从源网址同步最新版《" + title + "》，儿童端下次打开时将自动同步更新"
	writeJSON(w, 200, payload)
}

func (a *AppServer) handleAdminDinoReset(w http.ResponseWriter, r *http.Request) {
	a.dinoSyncMu.Lock()
	defer a.dinoSyncMu.Unlock()

	rtDir := a.runtimeDinoWordDir()
	if err := os.RemoveAll(rtDir); err != nil {
		writeJSON(w, 500, map[string]string{"error": "移除同步覆盖包失败：" + err.Error()})
		return
	}
	_ = a.store.SetSystemSetting(sysKeyDinoLastSyncAt, "")
	payload := a.buildAdminDinoStatusPayload()
	payload["ok"] = true
	payload["message"] = "已恢复使用服务端仓库内置版本"
	writeJSON(w, 200, payload)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func streamFiles(w io.Writer, paths []string) error {
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, f)
		_ = f.Close()
		if copyErr != nil {
			return copyErr
		}
	}
	return nil
}

func (a *AppServer) serveDinoGame(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "Method Not Allowed"})
		return
	}
	p := r.URL.Path
	if p == "/games/dino-word" {
		http.Redirect(w, r, "/games/dino-word/", http.StatusFound)
		return
	}
	_, _, mf, partPaths, totalGz, err := a.loadDinoWordBundle()
	if err != nil || mf == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "恐龙识字游戏资源暂未部署到服务端 games/dino-word 目录"})
		return
	}

	etag := ""
	if mf.GzSHA256 != "" {
		etag = `"` + mf.GzSHA256 + `"`
	}

	if p == "/games/dino-word/bundle.gz" {
		if etag != "" && strings.TrimSpace(r.Header.Get("If-None-Match")) == etag {
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Length", strconv.FormatInt(totalGz, 10))
		w.Header().Set("Cache-Control", "public, max-age=604800")
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_ = streamFiles(w, partPaths)
		return
	}

	if p == "/games/dino-word/" || p == "/games/dino-word/index.html" {
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Vary", "Accept-Encoding")
			w.Header().Set("Content-Length", strconv.FormatInt(totalGz, 10))
			w.Header().Set("Cache-Control", "public, max-age=86400")
			if etag != "" {
				w.Header().Set("ETag", etag)
			}
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodHead {
				return
			}
			_ = streamFiles(w, partPaths)
			return
		}

		readers := make([]io.Reader, 0, len(partPaths))
		files := make([]*os.File, 0, len(partPaths))
		for _, fp := range partPaths {
			f, openErr := os.Open(fp)
			if openErr != nil {
				for _, opened := range files {
					_ = opened.Close()
				}
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "读取游戏资源失败"})
				return
			}
			files = append(files, f)
			readers = append(readers, f)
		}
		defer func() {
			for _, f := range files {
				_ = f.Close()
			}
		}()

		gzr, gzErr := gzip.NewReader(io.MultiReader(readers...))
		if gzErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "解压游戏资源失败"})
			return
		}
		defer gzr.Close()

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if mf.RawBytes > 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(mf.RawBytes, 10))
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = io.Copy(w, gzr)
		return
	}

	writeJSON(w, http.StatusNotFound, map[string]string{"error": "Not Found"})
}
