package core

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"
)

const MaxJSONBodyBytes = 32768

func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, map[string]any{
		"message": message,
		"detail":  message,
	})
}

func ReadJSONBody(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("请求内容不能为空。")
	}
	defer r.Body.Close()
	limited := io.LimitReader(r.Body, MaxJSONBodyBytes+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return errors.New("读取请求内容失败。")
	}
	if len(raw) > MaxJSONBodyBytes {
		return errors.New("请求内容超过大小限制。")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(dst); err != nil {
		return errors.New("请求数据格式不正确。")
	}
	return nil
}

// NewSPAHandler 托管内嵌在单一二进制中的 Vue 3 dist 静态目录，干掉外部 Nginx 容器。
func NewSPAHandler(distFS fs.FS) http.Handler {
	indexBytes, _ := fs.ReadFile(distFS, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
			WriteError(w, http.StatusNotFound, "接口不存在。")
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")

		cleanPath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if cleanPath == "" || cleanPath == "." {
			cleanPath = "index.html"
		}

		if f, err := distFS.Open(cleanPath); err == nil {
			defer f.Close()
			if stat, sErr := f.Stat(); sErr == nil && !stat.IsDir() {
				data, _ := io.ReadAll(f)
				ext := filepath.Ext(cleanPath)
				ct := mime.TypeByExtension(ext)
				if ct == "" {
					switch ext {
					case ".js", ".mjs":
						ct = "application/javascript; charset=utf-8"
					case ".css":
						ct = "text/css; charset=utf-8"
					case ".json":
						ct = "application/json; charset=utf-8"
					case ".svg":
						ct = "image/svg+xml"
					default:
						ct = http.DetectContentType(data)
					}
				}
				w.Header().Set("Content-Type", ct)
				if strings.HasPrefix(cleanPath, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(data)
				return
			}
		}

		// /assets/* 缺失不回退 HTML，直接 404
		if strings.HasPrefix(cleanPath, "assets/") {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexBytes)
	})
}
