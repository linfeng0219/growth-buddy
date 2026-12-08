package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

func (a *AppServer) resolveDinoWordDir() string {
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
			return dir
		}
	}
	return ""
}

func (a *AppServer) loadDinoWordBundle() (string, *dinoGameManifest, []string, int64, error) {
	dir := a.resolveDinoWordDir()
	if dir == "" {
		return "", nil, nil, 0, os.ErrNotExist
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", nil, nil, 0, err
	}
	var mf dinoGameManifest
	if err := json.Unmarshal(raw, &mf); err != nil {
		return "", nil, nil, 0, err
	}
	if len(mf.Parts) == 0 {
		return "", nil, nil, 0, fmt.Errorf("dino-word manifest has no parts")
	}
	partPaths := make([]string, 0, len(mf.Parts))
	var totalSize int64
	for _, p := range mf.Parts {
		clean := filepath.Base(strings.TrimSpace(p))
		if clean == "" || clean == "." || clean == ".." {
			return "", nil, nil, 0, fmt.Errorf("invalid manifest part: %q", p)
		}
		full := filepath.Join(dir, clean)
		st, err := os.Stat(full)
		if err != nil || st.IsDir() {
			return "", nil, nil, 0, fmt.Errorf("missing bundle part %s", clean)
		}
		totalSize += st.Size()
		partPaths = append(partPaths, full)
	}
	if mf.GzBytes <= 0 {
		mf.GzBytes = totalSize
	}
	return dir, &mf, partPaths, totalSize, nil
}

func (a *AppServer) handleDinoManifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_, mf, _, totalGz, err := a.loadDinoWordBundle()
	if err != nil || mf == nil {
		writeJSON(w, 200, map[string]any{
			"available": false,
			"id":        "dino_word",
			"title":     "恐龙岛救援队 · 识字大冒险",
		})
		return
	}
	writeJSON(w, 200, map[string]any{
		"available":  true,
		"id":         mf.ID,
		"title":      mf.Title,
		"version":    mf.Version,
		"raw_bytes":  mf.RawBytes,
		"raw_sha256": mf.RawSHA256,
		"gz_bytes":   totalGz,
		"gz_sha256":  mf.GzSHA256,
		"bundle_url": "/games/dino-word/bundle.gz",
	})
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
	_, mf, partPaths, totalGz, err := a.loadDinoWordBundle()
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

		// 不支持 gzip 的客户端：流式解压输出原始 HTML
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
