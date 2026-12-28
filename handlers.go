package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type Server struct {
	mu          sync.RWMutex
	rootAbs     string
	homepage    string
	indexHTML   []byte
	appIcon     []byte
	tempAbs     string
	chunkSize   int64
	readOnly    bool
	allowDelete bool
	basicAuth   string
	uploads     *UploadManager
}

func (s *Server) GetRootAbs() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rootAbs
}

func (s *Server) SetRootAbs(newRoot string) error {
	abs, err := filepath.Abs(strings.TrimSpace(newRoot))
	if err != nil {
		return fmt.Errorf("解析数据目录失败: %w", err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("数据目录不存在或无法访问: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("所选路径不是有效目录: %s", abs)
	}
	if isWithinRoot(s.tempAbs, abs) {
		return fmt.Errorf("数据目录不能与断点临时目录 (%s) 相同或位于其内部", s.tempAbs)
	}

	s.mu.Lock()
	s.rootAbs = abs
	s.mu.Unlock()
	if s.uploads != nil {
		s.uploads.setRootAbs(abs)
	}
	return nil
}

func (s *Server) GetHomepage() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.homepage
}

func (s *Server) SetHomepage(hp string) error {
	hp = strings.TrimSpace(hp)
	if hp == "" {
		s.mu.Lock()
		s.homepage = ""
		s.mu.Unlock()
		return nil
	}
	lower := strings.ToLower(hp)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		if _, err := url.ParseRequestURI(hp); err != nil {
			return fmt.Errorf("主页 URL 格式无效: %w", err)
		}
		s.mu.Lock()
		s.homepage = hp
		s.mu.Unlock()
		return nil
	}

	abs, err := filepath.Abs(hp)
	if err != nil {
		return fmt.Errorf("解析主页文件路径失败: %w", err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("主页文件不存在或无法访问: %w", err)
	}
	if info.IsDir() {
		// If a folder was somehow passed, try index.html inside it.
		cand := filepath.Join(abs, "index.html")
		if cInfo, cErr := os.Stat(cand); cErr == nil && !cInfo.IsDir() {
			abs = cand
		} else {
			return fmt.Errorf("请选择具体的网页文件（如 index.html），而不是文件夹")
		}
	}

	s.mu.Lock()
	s.homepage = abs
	s.mu.Unlock()
	return nil
}

func (s *Server) serveBuiltinIndex(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(s.indexHTML)
}

func (s *Server) serveFavicon(w http.ResponseWriter, r *http.Request) {
	if len(s.appIcon) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/x-icon")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(s.appIcon)
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/files" || r.URL.Path == "/files/" {
		s.serveBuiltinIndex(w)
		return
	}

	hp := s.GetHomepage()
	if hp == "" {
		if r.URL.Path == "/favicon.ico" {
			s.serveFavicon(w, r)
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		s.serveBuiltinIndex(w)
		return
	}

	lower := strings.ToLower(hp)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		if r.URL.Path == "/favicon.ico" {
			s.serveFavicon(w, r)
			return
		}
		if r.URL.Path == "/" {
			http.Redirect(w, r, hp, http.StatusFound)
			return
		}
		http.NotFound(w, r)
		return
	}

	if r.URL.Path == "/" {
		if info, err := os.Stat(hp); err == nil && !info.IsDir() {
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeFile(w, r, hp)
			return
		}
		// Fallback to built-in file manager if custom homepage file was removed.
		s.serveBuiltinIndex(w)
		return
	}

	// Serve relative static assets (CSS/JS/images) alongside custom homepage file.
	hpDir := filepath.Dir(hp)
	rel := strings.TrimPrefix(r.URL.Path, "/")
	if assetPath, _, err := resolveSafePath(hpDir, rel, true); err == nil {
		if info, statErr := os.Stat(assetPath); statErr == nil && !info.IsDir() {
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeFile(w, r, assetPath)
			return
		}
	}
	if r.URL.Path == "/favicon.ico" {
		s.serveFavicon(w, r)
		return
	}
	http.NotFound(w, r)
}

type Breadcrumb struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type FileItem struct {
	Name          string `json:"name"`
	RelPath       string `json:"rel_path"`
	IsDir         bool   `json:"is_dir"`
	Size          int64  `json:"size"`
	SizeFormatted string `json:"size_formatted"`
	CreatedAt     string `json:"created_at"`
	CreatedUnix   int64  `json:"created_unix"`
	ModifiedAt    string `json:"modified_at"`
	ModifiedUnix  int64  `json:"modified_unix"`
	DownloadURL   string `json:"download_url,omitempty"`
}

func buildBreadcrumbs(relSlash string) []Breadcrumb {
	crumbs := []Breadcrumb{{Name: "根目录", Path: ""}}
	if relSlash == "" {
		return crumbs
	}
	parts := strings.Split(relSlash, "/")
	cur := ""
	for _, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur = cur + "/" + p
		}
		crumbs = append(crumbs, Breadcrumb{Name: p, Path: cur})
	}
	return crumbs
}

func joinRel(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func buildFileItem(dirRel, name string, info os.FileInfo) FileItem {
	rel := joinRel(dirRel, name)
	created := getFileCreationTime(info)
	modified := info.ModTime()
	item := FileItem{
		Name:         name,
		RelPath:      rel,
		IsDir:        info.IsDir(),
		Size:         info.Size(),
		CreatedAt:    created.Format("2006-01-02 15:04:05"),
		CreatedUnix:  created.Unix(),
		ModifiedAt:   modified.Format("2006-01-02 15:04:05"),
		ModifiedUnix: modified.Unix(),
	}
	if info.IsDir() {
		item.Size = 0
		item.SizeFormatted = "-"
	} else {
		item.SizeFormatted = formatBytes(info.Size())
		item.DownloadURL = "/api/download?path=" + url.QueryEscape(rel)
	}
	return item
}

func (s *Server) withAuth(next http.Handler) http.Handler {
	if s.basicAuth == "" {
		return next
	}
	parts := strings.SplitN(s.basicAuth, ":", 2)
	wantUser := []byte(parts[0])
	wantPass := []byte(parts[1])
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok ||
			subtle.ConstantTimeCompare([]byte(user), wantUser) != 1 ||
			subtle.ConstantTimeCompare([]byte(pass), wantPass) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Win11 File Server", charset="UTF-8"`)
			http.Error(w, "需要身份验证", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 GET 请求")
		return
	}
	rootAbs := s.GetRootAbs()
	dirParam := r.URL.Query().Get("dir")
	fullPath, relSlash, err := resolveSafePath(rootAbs, dirParam, true)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if isSameOrInsideTemp(s.tempAbs, fullPath) {
		writeJSONError(w, http.StatusForbidden, "禁止访问上传临时目录")
		return
	}
	stat, err := os.Stat(fullPath)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "目录不存在或无法访问")
		return
	}
	if !stat.IsDir() {
		writeJSONError(w, http.StatusBadRequest, "目标路径不是目录")
		return
	}

	entries, err := os.ReadDir(fullPath)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "读取目录失败: "+err.Error())
		return
	}

	items := make([]FileItem, 0, len(entries))
	var totalFiles, totalDirs int
	var totalSize int64

	for _, entry := range entries {
		entryAbs := filepath.Join(fullPath, entry.Name())
		if isSameOrInsideTemp(s.tempAbs, entryAbs) {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		// Skip symlinks pointing outside root
		if info.Mode()&os.ModeSymlink != 0 {
			if _, _, checkErr := resolveSafePath(rootAbs, joinRel(relSlash, entry.Name()), true); checkErr != nil {
				continue
			}
			if targetInfo, statErr := os.Stat(entryAbs); statErr == nil {
				info = targetInfo
			} else {
				continue
			}
		}
		item := buildFileItem(relSlash, entry.Name(), info)
		if item.IsDir {
			totalDirs++
		} else {
			totalFiles++
			totalSize += item.Size
		}
		items = append(items, item)
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		li := strings.ToLower(items[i].Name)
		lj := strings.ToLower(items[j].Name)
		if li != lj {
			return li < lj
		}
		return items[i].Name < items[j].Name
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"dir":                  relSlash,
		"breadcrumbs":          buildBreadcrumbs(relSlash),
		"items":                items,
		"total_files":          totalFiles,
		"total_dirs":           totalDirs,
		"total_size":           totalSize,
		"total_size_formatted": formatBytes(totalSize),
		"read_only":            s.readOnly,
		"allow_delete":         s.allowDelete && !s.readOnly,
		"chunk_size":           s.chunkSize,
		"server_root":          rootAbs,
	})
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 GET/HEAD 请求")
		return
	}
	rootAbs := s.GetRootAbs()
	pathParam := r.URL.Query().Get("path")
	if pathParam == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 path 参数")
		return
	}
	fullPath, _, err := resolveSafePath(rootAbs, pathParam, true)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}
	if isSameOrInsideTemp(s.tempAbs, fullPath) {
		writeJSONError(w, http.StatusForbidden, "禁止下载上传临时文件")
		return
	}
	f, err := os.Open(fullPath)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "文件不存在或无法打开")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "无法读取文件信息")
		return
	}
	if info.IsDir() {
		writeJSONError(w, http.StatusBadRequest, "不支持直接下载文件夹")
		return
	}

	etag := fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UnixNano())
	w.Header().Set("ETag", etag)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", buildContentDisposition("attachment", info.Name()))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-transform")

	// http.ServeContent natively handles Range / If-Range / 206 Partial Content / 416 / HEAD.
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (s *Server) handleMkdir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}
	if s.readOnly {
		writeJSONError(w, http.StatusForbidden, "当前服务器为只读模式")
		return
	}
	rootAbs := s.GetRootAbs()
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	var req struct {
		Dir  string `json:"dir"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求 JSON 格式无效")
		return
	}
	name := strings.TrimSpace(req.Name)
	if err := isValidWindowsName(name); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	parentAbs, parentRel, err := resolveSafePath(rootAbs, req.Dir, true)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if isSameOrInsideTemp(s.tempAbs, parentAbs) {
		writeJSONError(w, http.StatusForbidden, "禁止在临时目录中新建文件夹")
		return
	}
	targetAbs := filepath.Join(parentAbs, name)
	if !isWithinRoot(rootAbs, targetAbs) || isSameOrInsideTemp(s.tempAbs, targetAbs) {
		writeJSONError(w, http.StatusForbidden, "目标文件夹名称不可用")
		return
	}
	if err := os.Mkdir(targetAbs, 0755); err != nil {
		if errors.Is(err, os.ErrExist) {
			writeJSONError(w, http.StatusConflict, "同名文件或文件夹已存在")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "创建文件夹失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"status":   "created",
		"rel_path": joinRel(parentRel, name),
		"name":     name,
	})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 DELETE 请求")
		return
	}
	if s.readOnly || !s.allowDelete {
		writeJSONError(w, http.StatusForbidden, "未开启删除权限（启动时可加 -allow-delete 启用）")
		return
	}
	rootAbs := s.GetRootAbs()
	pathParam := r.URL.Query().Get("path")
	fullPath, relSlash, err := resolveSafePath(rootAbs, pathParam, true)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if relSlash == "" {
		writeJSONError(w, http.StatusForbidden, "禁止删除根目录")
		return
	}
	if isSameOrInsideTemp(s.tempAbs, fullPath) {
		writeJSONError(w, http.StatusForbidden, "禁止直接删除上传临时目录")
		return
	}
	if err := os.Remove(fullPath); err != nil {
		writeJSONError(w, http.StatusConflict, "删除失败（如果是文件夹请先清空内容）: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}
