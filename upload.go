package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	minChunkSize int64 = 1 * 1024 * 1024
	maxChunkSize int64 = 64 * 1024 * 1024
)

var (
	validUploadIDRe = regexp.MustCompile(`^[a-f0-9]{32}$`)
	errChunkTooLarge = errors.New("分片数据超出预期长度")
)

type UploadMeta struct {
	UploadID       string `json:"upload_id"`
	Dir            string `json:"dir"`
	Filename       string `json:"filename"`
	Size           int64  `json:"size"`
	LastModified   int64  `json:"last_modified"`
	Fingerprint    string `json:"fingerprint"`
	ChunkSize      int64  `json:"chunk_size"`
	TotalChunks    int    `json:"total_chunks"`
	UploadedChunks []int  `json:"uploaded_chunks"`
	UploadedBytes  int64  `json:"uploaded_bytes"`
	OnConflict     string `json:"on_conflict"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

type uploadLock struct {
	mu   sync.Mutex
	refs int
}

type UploadManager struct {
	rootMu           sync.RWMutex
	rootAbs          string
	tempAbs          string
	defaultChunkSize int64
	ttl              time.Duration
	readOnly         bool

	globalMu sync.Mutex
	locks    map[string]*uploadLock
}

func NewUploadManager(rootAbs, tempAbs string, defaultChunkSize int64, ttl time.Duration, readOnly bool) *UploadManager {
	return &UploadManager{
		rootAbs:          rootAbs,
		tempAbs:          tempAbs,
		defaultChunkSize: defaultChunkSize,
		ttl:              ttl,
		readOnly:         readOnly,
		locks:            make(map[string]*uploadLock),
	}
}

func (m *UploadManager) getRootAbs() string {
	m.rootMu.RLock()
	defer m.rootMu.RUnlock()
	return m.rootAbs
}

func (m *UploadManager) setRootAbs(newRoot string) {
	m.rootMu.Lock()
	m.rootAbs = newRoot
	m.rootMu.Unlock()
}

func (m *UploadManager) acquireLock(id string) func() {
	m.globalMu.Lock()
	entry, ok := m.locks[id]
	if !ok {
		entry = &uploadLock{}
		m.locks[id] = entry
	}
	entry.refs++
	m.globalMu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		m.globalMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(m.locks, id)
		}
		m.globalMu.Unlock()
	}
}

func (m *UploadManager) tryAcquireLock(id string) (func(), bool) {
	m.globalMu.Lock()
	entry, ok := m.locks[id]
	if !ok {
		entry = &uploadLock{}
		m.locks[id] = entry
	}
	entry.refs++
	m.globalMu.Unlock()

	if !entry.mu.TryLock() {
		m.globalMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(m.locks, id)
		}
		m.globalMu.Unlock()
		return nil, false
	}
	return func() {
		entry.mu.Unlock()
		m.globalMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(m.locks, id)
		}
		m.globalMu.Unlock()
	}, true
}

func (m *UploadManager) metaPath(id string) string {
	return filepath.Join(m.tempAbs, id+".json")
}

func (m *UploadManager) partPath(id string) string {
	return filepath.Join(m.tempAbs, id+".part")
}

func computeUploadID(dir, filename string, size, lastModified int64, fingerprint string) string {
	raw := fmt.Sprintf("%s\x00%s\x00%d\x00%d\x00%s", dir, filename, size, lastModified, fingerprint)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

func expectedChunkLen(size, chunkSize int64, index int) int64 {
	offset := int64(index) * chunkSize
	if offset >= size {
		return 0
	}
	rem := size - offset
	if rem > chunkSize {
		return chunkSize
	}
	return rem
}

func calcTotalChunks(size, chunkSize int64) int {
	if size <= 0 {
		return 0
	}
	return int((size + chunkSize - 1) / chunkSize)
}

func normalizeChunks(chunks []int, totalChunks int) []int {
	if len(chunks) == 0 || totalChunks <= 0 {
		return []int{}
	}
	sorted := make([]int, 0, len(chunks))
	seen := make([]bool, totalChunks)
	for _, idx := range chunks {
		if idx >= 0 && idx < totalChunks && !seen[idx] {
			seen[idx] = true
			sorted = append(sorted, idx)
		}
	}
	sort.Ints(sorted)
	return sorted
}

func calcUploadedBytes(meta *UploadMeta) int64 {
	var total int64
	for _, idx := range meta.UploadedChunks {
		total += expectedChunkLen(meta.Size, meta.ChunkSize, idx)
	}
	return total
}

func (m *UploadManager) loadMeta(id string) (*UploadMeta, error) {
	data, err := os.ReadFile(m.metaPath(id))
	if err != nil {
		return nil, err
	}
	var meta UploadMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func (m *UploadManager) saveMeta(meta *UploadMeta) error {
	if err := os.MkdirAll(m.tempAbs, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	tmpPath := m.metaPath(meta.UploadID) + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return renameWithRetry(tmpPath, m.metaPath(meta.UploadID))
}

func (m *UploadManager) reconcileWithPartFile(meta *UploadMeta) bool {
	info, err := os.Stat(m.partPath(meta.UploadID))
	meta.UploadedChunks = normalizeChunks(meta.UploadedChunks, meta.TotalChunks)
	changed := false
	if errors.Is(err, os.ErrNotExist) {
		if len(meta.UploadedChunks) > 0 || meta.UploadedBytes != 0 {
			meta.UploadedChunks = []int{}
			meta.UploadedBytes = 0
			changed = true
		}
		return changed
	}
	if err != nil {
		return false
	}
	partSize := info.Size()
	valid := make([]int, 0, len(meta.UploadedChunks))
	for _, idx := range meta.UploadedChunks {
		endOffset := int64(idx)*meta.ChunkSize + expectedChunkLen(meta.Size, meta.ChunkSize, idx)
		if endOffset <= partSize {
			valid = append(valid, idx)
		} else {
			changed = true
		}
	}
	meta.UploadedChunks = valid
	recalc := calcUploadedBytes(meta)
	if recalc != meta.UploadedBytes {
		meta.UploadedBytes = recalc
		changed = true
	}
	return changed
}

func (m *UploadManager) removeSessionFiles(id string) {
	_ = os.Remove(m.partPath(id))
	_ = os.Remove(m.metaPath(id))
	_ = os.Remove(m.metaPath(id) + ".tmp")
}

func (m *UploadManager) StartCleanupLoop(ctx context.Context) {
	if m.ttl <= 0 {
		return
	}
	m.cleanupExpired()
	go func() {
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.cleanupExpired()
			}
		}
	}()
}

func (m *UploadManager) cleanupExpired() {
	entries, err := os.ReadDir(m.tempAbs)
	if err != nil {
		return
	}
	now := time.Now()
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !validUploadIDRe.MatchString(id) {
			continue
		}
		unlock, ok := m.tryAcquireLock(id)
		if !ok {
			continue
		}
		meta, loadErr := m.loadMeta(id)
		if loadErr != nil {
			m.removeSessionFiles(id)
			unlock()
			continue
		}
		updated := time.Unix(meta.UpdatedAt, 0)
		if now.Sub(updated) > m.ttl {
			log.Printf("清理过期未完成上传: %s (ID=%s)", meta.Filename, id)
			m.removeSessionFiles(id)
		}
		unlock()
	}
}

func normalizeConflictMode(mode string) string {
	if mode == "overwrite" {
		return "overwrite"
	}
	return "rename"
}

func (m *UploadManager) handleInit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}
	if m.readOnly {
		writeJSONError(w, http.StatusForbidden, "当前服务器为只读模式，禁止上传")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var req struct {
		Dir          string `json:"dir"`
		Filename     string `json:"filename"`
		Size         int64  `json:"size"`
		LastModified int64  `json:"last_modified"`
		Fingerprint  string `json:"fingerprint"`
		ChunkSize    int64  `json:"chunk_size"`
		OnConflict   string `json:"on_conflict"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "初始化请求 JSON 格式错误")
		return
	}
	if err := isValidWindowsName(req.Filename); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Size < 0 {
		writeJSONError(w, http.StatusBadRequest, "文件大小无效")
		return
	}
	dirAbs, dirRel, err := resolveSafePath(m.getRootAbs(), req.Dir, true)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if isSameOrInsideTemp(m.tempAbs, dirAbs) {
		writeJSONError(w, http.StatusForbidden, "禁止上传到临时目录")
		return
	}
	stat, err := os.Stat(dirAbs)
	if err != nil || !stat.IsDir() {
		writeJSONError(w, http.StatusBadRequest, "目标目录不存在或不是文件夹")
		return
	}
	fp := strings.TrimSpace(req.Fingerprint)
	if len(fp) > 128 {
		writeJSONError(w, http.StatusBadRequest, "指纹参数过长")
		return
	}
	onConflict := normalizeConflictMode(req.OnConflict)
	uploadID := computeUploadID(dirRel, req.Filename, req.Size, req.LastModified, fp)

	unlock := m.acquireLock(uploadID)
	defer unlock()

	existing, loadErr := m.loadMeta(uploadID)
	if loadErr == nil &&
		existing.Dir == dirRel &&
		existing.Filename == req.Filename &&
		existing.Size == req.Size &&
		existing.LastModified == req.LastModified {
		m.reconcileWithPartFile(existing)
		existing.OnConflict = onConflict
		existing.UpdatedAt = time.Now().Unix()
		if err := m.saveMeta(existing); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "更新上传会话失败: "+err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"upload_id":       existing.UploadID,
			"resumed":         len(existing.UploadedChunks) > 0,
			"dir":             existing.Dir,
			"filename":        existing.Filename,
			"size":            existing.Size,
			"chunk_size":      existing.ChunkSize,
			"total_chunks":    existing.TotalChunks,
			"uploaded_chunks": existing.UploadedChunks,
			"uploaded_bytes":  existing.UploadedBytes,
			"on_conflict":     existing.OnConflict,
		})
		return
	}

	chunkSize := m.defaultChunkSize
	if req.ChunkSize >= minChunkSize && req.ChunkSize <= maxChunkSize {
		chunkSize = req.ChunkSize
	}
	now := time.Now().Unix()
	meta := &UploadMeta{
		UploadID:       uploadID,
		Dir:            dirRel,
		Filename:       req.Filename,
		Size:           req.Size,
		LastModified:   req.LastModified,
		Fingerprint:    fp,
		ChunkSize:      chunkSize,
		TotalChunks:    calcTotalChunks(req.Size, chunkSize),
		UploadedChunks: []int{},
		UploadedBytes:  0,
		OnConflict:     onConflict,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if err := os.MkdirAll(m.tempAbs, 0755); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "无法创建临时目录: "+err.Error())
		return
	}
	f, err := os.OpenFile(m.partPath(uploadID), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "无法创建临时上传文件: "+err.Error())
		return
	}
	if err := f.Close(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "无法初始化临时上传文件: "+err.Error())
		return
	}
	if err := m.saveMeta(meta); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "保存上传元数据失败: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"upload_id":       meta.UploadID,
		"resumed":         false,
		"dir":             meta.Dir,
		"filename":        meta.Filename,
		"size":            meta.Size,
		"chunk_size":      meta.ChunkSize,
		"total_chunks":    meta.TotalChunks,
		"uploaded_chunks": meta.UploadedChunks,
		"uploaded_bytes":  meta.UploadedBytes,
		"on_conflict":     meta.OnConflict,
	})
}


func (m *UploadManager) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 GET 请求")
		return
	}
	id := r.URL.Query().Get("upload_id")
	if !validUploadIDRe.MatchString(id) {
		writeJSONError(w, http.StatusBadRequest, "无效的 upload_id")
		return
	}
	unlock := m.acquireLock(id)
	defer unlock()

	meta, err := m.loadMeta(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "上传任务不存在或已完成")
		return
	}
	if m.reconcileWithPartFile(meta) {
		_ = m.saveMeta(meta)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"upload_id":       meta.UploadID,
		"dir":             meta.Dir,
		"filename":        meta.Filename,
		"size":            meta.Size,
		"chunk_size":      meta.ChunkSize,
		"total_chunks":    meta.TotalChunks,
		"uploaded_chunks": meta.UploadedChunks,
		"uploaded_bytes":  meta.UploadedBytes,
	})
}

func (m *UploadManager) handleChunk(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 PUT/POST 请求")
		return
	}
	if m.readOnly {
		writeJSONError(w, http.StatusForbidden, "当前服务器为只读模式")
		return
	}
	q := r.URL.Query()
	id := q.Get("upload_id")
	if !validUploadIDRe.MatchString(id) {
		writeJSONError(w, http.StatusBadRequest, "无效的 upload_id")
		return
	}
	index, err := strconv.Atoi(q.Get("index"))
	if err != nil || index < 0 {
		writeJSONError(w, http.StatusBadRequest, "无效的分片索引 index")
		return
	}

	unlock := m.acquireLock(id)
	defer unlock()

	meta, err := m.loadMeta(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "上传任务不存在或已过期")
		return
	}
	if index >= meta.TotalChunks {
		writeJSONError(w, http.StatusBadRequest, "分片索引超出总分片数")
		return
	}

	expectedOffset := int64(index) * meta.ChunkSize
	if offStr := q.Get("offset"); offStr != "" {
		off, parseErr := strconv.ParseInt(offStr, 10, 64)
		if parseErr != nil || off != expectedOffset {
			writeJSONError(w, http.StatusBadRequest, "分片偏移量 offset 与索引不匹配")
			return
		}
	}
	expectedLen := expectedChunkLen(meta.Size, meta.ChunkSize, index)
	if expectedLen <= 0 {
		writeJSONError(w, http.StatusBadRequest, "预期分片长度为 0")
		return
	}
	if r.ContentLength >= 0 && r.ContentLength != expectedLen {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("分片长度不符: 预期 %d 字节，收到 Content-Length %d", expectedLen, r.ContentLength))
		return
	}

	f, err := os.OpenFile(m.partPath(id), os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "打开临时文件失败: "+err.Error())
		return
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()

	buf := make([]byte, 256*1024)
	limited := io.LimitReader(r.Body, expectedLen+1)
	var written int64
	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			if written+int64(n) > expectedLen {
				writeJSONError(w, http.StatusBadRequest, errChunkTooLarge.Error())
				return
			}
			wn, writeErr := f.WriteAt(buf[:n], expectedOffset+written)
			written += int64(wn)
			if writeErr != nil {
				writeJSONError(w, http.StatusInternalServerError, "写入磁盘失败（请检查磁盘空间）: "+writeErr.Error())
				return
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			writeJSONError(w, http.StatusBadRequest, "读取上传数据中断: "+readErr.Error())
			return
		}
	}
	if written != expectedLen {
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("分片数据不完整: 预期 %d 字节，实际写入 %d 字节", expectedLen, written))
		return
	}
	if err := f.Sync(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "刷盘失败: "+err.Error())
		return
	}
	closed = true
	if err := f.Close(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "关闭临时文件失败: "+err.Error())
		return
	}

	meta.UploadedChunks = normalizeChunks(append(meta.UploadedChunks, index), meta.TotalChunks)
	meta.UploadedBytes = calcUploadedBytes(meta)
	meta.UpdatedAt = time.Now().Unix()
	if err := m.saveMeta(meta); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "保存分片进度失败: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"upload_id":      meta.UploadID,
		"index":          index,
		"uploaded_bytes": meta.UploadedBytes,
		"total_bytes":    meta.Size,
		"done_chunks":    len(meta.UploadedChunks),
		"total_chunks":   meta.TotalChunks,
	})
}

func (m *UploadManager) handleComplete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}
	if m.readOnly {
		writeJSONError(w, http.StatusForbidden, "当前服务器为只读模式")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	var req struct {
		UploadID   string `json:"upload_id"`
		OnConflict string `json:"on_conflict"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求 JSON 格式无效")
		return
	}
	if !validUploadIDRe.MatchString(req.UploadID) {
		writeJSONError(w, http.StatusBadRequest, "无效的 upload_id")
		return
	}

	unlock := m.acquireLock(req.UploadID)
	defer unlock()

	meta, err := m.loadMeta(req.UploadID)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "上传任务不存在或已完成")
		return
	}
	if req.OnConflict != "" {
		meta.OnConflict = normalizeConflictMode(req.OnConflict)
	}
	if err := isValidWindowsName(meta.Filename); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	dirAbs, dirRel, err := resolveSafePath(m.getRootAbs(), meta.Dir, true)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if isSameOrInsideTemp(m.tempAbs, dirAbs) {
		writeJSONError(w, http.StatusForbidden, "禁止保存到临时目录")
		return
	}

	m.reconcileWithPartFile(meta)
	if len(meta.UploadedChunks) != meta.TotalChunks {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":           fmt.Sprintf("尚有 %d 个分片未完成上传", meta.TotalChunks-len(meta.UploadedChunks)),
			"uploaded_chunks": meta.UploadedChunks,
			"total_chunks":    meta.TotalChunks,
		})
		return
	}

	pPath := m.partPath(req.UploadID)
	if meta.Size == 0 {
		f, cErr := os.OpenFile(pPath, os.O_CREATE|os.O_WRONLY, 0644)
		if cErr == nil {
			_ = f.Close()
		}
	}
	partInfo, err := os.Stat(pPath)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "未找到已上传的临时文件")
		return
	}
	if partInfo.Size() != meta.Size {
		writeJSONError(w, http.StatusConflict, fmt.Sprintf("临时文件大小校验失败: 预期 %d 字节，实际 %d 字节", meta.Size, partInfo.Size()))
		return
	}

	var finalPath, finalName string
	if meta.OnConflict == "overwrite" {
		finalPath = filepath.Join(dirAbs, meta.Filename)
		finalName = meta.Filename
	} else {
		finalPath, finalName, err = makeUniquePath(dirAbs, meta.Filename)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	if err := moveFileSafe(pPath, finalPath); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "移动文件到目标位置失败（请确认目标文件未被占用）: "+err.Error())
		return
	}
	_ = os.Remove(m.metaPath(req.UploadID))
	_ = os.Remove(m.metaPath(req.UploadID) + ".tmp")

	finalInfo, statErr := os.Stat(finalPath)
	var item FileItem
	if statErr == nil {
		item = buildFileItem(dirRel, finalName, finalInfo)
	} else {
		item = FileItem{
			Name:          finalName,
			RelPath:       joinRel(dirRel, finalName),
			Size:          meta.Size,
			SizeFormatted: formatBytes(meta.Size),
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "completed",
		"file":   item,
	})
}

func (m *UploadManager) handleCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete && r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 DELETE/POST 请求")
		return
	}
	id := r.URL.Query().Get("upload_id")
	if !validUploadIDRe.MatchString(id) {
		writeJSONError(w, http.StatusBadRequest, "无效的 upload_id")
		return
	}
	unlock := m.acquireLock(id)
	defer unlock()

	m.removeSessionFiles(id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

func (m *UploadManager) handlePending(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "仅支持 GET 请求")
		return
	}
	type pendingItem struct {
		UploadID               string  `json:"upload_id"`
		Dir                    string  `json:"dir"`
		Filename               string  `json:"filename"`
		Size                   int64   `json:"size"`
		SizeFormatted          string  `json:"size_formatted"`
		UploadedBytes          int64   `json:"uploaded_bytes"`
		UploadedBytesFormatted string  `json:"uploaded_bytes_formatted"`
		DoneChunks             int     `json:"done_chunks"`
		TotalChunks            int     `json:"total_chunks"`
		Progress               float64 `json:"progress"`
		UpdatedAt              string  `json:"updated_at"`
		UpdatedUnix            int64   `json:"updated_unix"`
	}

	result := make([]pendingItem, 0)
	entries, err := os.ReadDir(m.tempAbs)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": result})
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !validUploadIDRe.MatchString(id) {
			continue
		}
		unlock, ok := m.tryAcquireLock(id)
		if !ok {
			continue
		}
		meta, loadErr := m.loadMeta(id)
		if loadErr != nil {
			m.removeSessionFiles(id)
			unlock()
			continue
		}
		if _, statErr := os.Stat(m.partPath(id)); errors.Is(statErr, os.ErrNotExist) {
			_ = os.Remove(m.metaPath(id))
			unlock()
			continue
		}
		if m.reconcileWithPartFile(meta) {
			_ = m.saveMeta(meta)
		}
		var pct float64
		if meta.Size > 0 {
			pct = float64(meta.UploadedBytes) / float64(meta.Size) * 100.0
			if pct > 100 {
				pct = 100
			}
		}
		result = append(result, pendingItem{
			UploadID:               meta.UploadID,
			Dir:                    meta.Dir,
			Filename:               meta.Filename,
			Size:                   meta.Size,
			SizeFormatted:          formatBytes(meta.Size),
			UploadedBytes:          meta.UploadedBytes,
			UploadedBytesFormatted: formatBytes(meta.UploadedBytes),
			DoneChunks:             len(meta.UploadedChunks),
			TotalChunks:            meta.TotalChunks,
			Progress:               pct,
			UpdatedAt:              time.Unix(meta.UpdatedAt, 0).Format("2006-01-02 15:04:05"),
			UpdatedUnix:            meta.UpdatedAt,
		})
		unlock()
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].UpdatedUnix > result[j].UpdatedUnix
	})
	writeJSON(w, http.StatusOK, map[string]any{"items": result})
}
