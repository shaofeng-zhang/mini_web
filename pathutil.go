package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
)

var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true,
	"COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true,
	"LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func formatBytes(n int64) string {
	if n < 0 {
		return "0 B"
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	val := float64(n) / 1024.0
	unitIdx := 0
	for val >= 1024.0 && unitIdx < len(units)-1 {
		val /= 1024.0
		unitIdx++
	}
	return fmt.Sprintf("%.2f %s", val, units[unitIdx])
}

func isValidWindowsName(name string) error {
	if name == "" {
		return errors.New("名称不能为空")
	}
	if name == "." || name == ".." {
		return errors.New("名称不能为 . 或 ..")
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return errors.New("Windows 文件名或文件夹名不能以句点或空格结尾")
	}
	for _, r := range name {
		if r < 0x20 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return errors.New(`名称包含 Windows 不允许的字符 (< > : " / \ | ? * 或控制字符)`)
		}
	}
	if len(utf16.Encode([]rune(name))) > 255 {
		return errors.New("文件名过长，超出 Windows 单级名称 255 个 UTF-16 字符限制")
	}
	base := name
	if dot := strings.IndexByte(name, '.'); dot >= 0 {
		base = name[:dot]
	}
	if windowsReservedNames[strings.ToUpper(base)] {
		return fmt.Errorf("名称 %q 为 Windows 系统保留设备名，无法使用", name)
	}
	return nil
}

func cleanRelPath(raw string) (string, error) {
	if strings.ContainsRune(raw, '\x00') {
		return "", errors.New("路径包含非法字符")
	}
	s := strings.ReplaceAll(raw, "\\", "/")
	s = strings.TrimLeft(s, "/")
	if s == "" || s == "." {
		return "", nil
	}
	parts := strings.Split(s, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, p := range parts {
		if p == "" {
			continue
		}
		if p == "." || p == ".." {
			return "", errors.New("不允许使用相对路径跳转 (. 或 ..)")
		}
		cleanParts = append(cleanParts, p)
	}
	return strings.Join(cleanParts, "/"), nil
}

func isWithinRoot(rootAbs, targetAbs string) bool {
	v1 := filepath.VolumeName(rootAbs)
	v2 := filepath.VolumeName(targetAbs)
	if !strings.EqualFold(v1, v2) {
		return false
	}
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func resolveSafePath(rootAbs, relRaw string, mustExist bool) (string, string, error) {
	relSlash, err := cleanRelPath(relRaw)
	if err != nil {
		return "", "", err
	}
	var fullPath string
	if relSlash == "" {
		fullPath = rootAbs
	} else {
		fullPath = filepath.Join(rootAbs, filepath.FromSlash(relSlash))
	}
	if !isWithinRoot(rootAbs, fullPath) {
		return "", "", errors.New("路径越界，禁止访问共享目录之外的内容")
	}

	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		rootReal = rootAbs
	}

	if mustExist {
		resolved, err := filepath.EvalSymlinks(fullPath)
		if err != nil {
			return "", "", err
		}
		if !isWithinRoot(rootReal, resolved) {
			return "", "", errors.New("目标符号链接或联接点指向共享目录之外，已阻止")
		}
		return fullPath, relSlash, nil
	}

	probe := fullPath
	for {
		if _, statErr := os.Lstat(probe); statErr == nil {
			resolved, evalErr := filepath.EvalSymlinks(probe)
			if evalErr != nil {
				return "", "", evalErr
			}
			if !isWithinRoot(rootReal, resolved) {
				return "", "", errors.New("目标父级符号链接指向共享目录之外，已阻止")
			}
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	return fullPath, relSlash, nil
}

func isSameOrInsideTemp(tempAbs, targetAbs string) bool {
	if tempAbs == "" {
		return false
	}
	return isWithinRoot(tempAbs, targetAbs)
}

func encodeRFC5987(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func buildContentDisposition(disposition, filename string) string {
	var fallback strings.Builder
	hasUseful := false
	for _, r := range filename {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != ';' {
			fallback.WriteRune(r)
			if r != '_' && r != ' ' {
				hasUseful = true
			}
		} else {
			fallback.WriteByte('_')
		}
	}
	asciiName := strings.TrimSpace(fallback.String())
	if asciiName == "" || !hasUseful {
		asciiName = "download"
	}
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, asciiName, encodeRFC5987(filename))
}

func truncateUTF16(s string, maxUnits int) string {
	if maxUnits <= 0 {
		return ""
	}
	var out strings.Builder
	used := 0
	for _, r := range s {
		n := len(utf16.Encode([]rune{r}))
		if used+n > maxUnits {
			break
		}
		out.WriteRune(r)
		used += n
	}
	return out.String()
}

func makeUniquePath(dirAbs, filename string) (string, string, error) {
	candidate := filepath.Join(dirAbs, filename)
	if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate, filename, nil
	} else if err != nil {
		return "", "", err
	}

	ext := filepath.Ext(filename)
	base := strings.TrimSuffix(filename, ext)
	extUnits := len(utf16.Encode([]rune(ext)))

	for i := 1; i < 10000; i++ {
		suffix := fmt.Sprintf(" (%d)", i)
		suffixUnits := len(utf16.Encode([]rune(suffix)))
		avail := 255 - extUnits - suffixUnits
		if avail < 1 {
			return "", "", errors.New("文件名过长，无法生成不冲突副本名")
		}
		newBase := truncateUTF16(base, avail)
		newBase = strings.TrimRight(newBase, ". ")
		if newBase == "" {
			newBase = "file"
		}
		newName := newBase + suffix + ext
		full := filepath.Join(dirAbs, newName)
		if _, err := os.Lstat(full); errors.Is(err, os.ErrNotExist) {
			return full, newName, nil
		} else if err != nil {
			return "", "", err
		}
	}
	return "", "", errors.New("同名文件过多，请手动重命名或选择覆盖模式")
}

func renameWithRetry(oldPath, newPath string) error {
	var lastErr error
	for i := 0; i < 5; i++ {
		err := os.Rename(oldPath, newPath)
		if err == nil {
			return nil
		}
		lastErr = err
		time.Sleep(time.Duration(i+1) * 100 * time.Millisecond)
	}
	return lastErr
}

func moveFileSafe(src, dst string) error {
	if strings.EqualFold(filepath.VolumeName(src), filepath.VolumeName(dst)) {
		if err := renameWithRetry(src, dst); err == nil {
			return nil
		}
	}
	return copyFileAndRemove(src, dst)
}

func copyFileAndRemove(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmpDst := dst + ".moving_tmp"
	out, err := os.OpenFile(tmpDst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmpDst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	_ = in.Close()

	if err := renameWithRetry(tmpDst, dst); err != nil {
		_ = os.Remove(tmpDst)
		return err
	}
	_ = os.Remove(src)
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
