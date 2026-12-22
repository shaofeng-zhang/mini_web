//go:build windows

package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

const (
	autoStartRegKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartAppName = "WinWebFileServer"

	hkeyCurrentUser = 0x80000001
	keyQueryValue   = 0x0001
	keySetValue     = 0x0002
	regSZ           = 1
)

var (
	modAdvapi32          = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW    = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW = modAdvapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW   = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW  = modAdvapi32.NewProc("RegDeleteValueW")
	procRegCloseKey      = modAdvapi32.NewProc("RegCloseKey")
)

func buildAutoStartCommand() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("获取可执行文件路径失败: %w", err)
	}
	parts := []string{quoteWinArg(exePath)}
	hasMinimized := false
	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		arg := args[i]
		lower := strings.ToLower(arg)
		// Skip one-shot management flags when registering startup command.
		if lower == "-autostart" || lower == "--autostart" {
			i++
			continue
		}
		if strings.HasPrefix(lower, "-autostart=") || strings.HasPrefix(lower, "--autostart=") {
			continue
		}
		if lower == "-minimized" || lower == "--minimized" || strings.HasPrefix(lower, "-minimized=") || strings.HasPrefix(lower, "--minimized=") {
			hasMinimized = true
		}
		parts = append(parts, quoteWinArg(arg))
	}
	if !hasMinimized {
		parts = append(parts, "-minimized")
	}
	return strings.Join(parts, " "), nil
}

func quoteWinArg(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\"") {
		return s
	}
	// Preserve trailing backslash safely for Windows command-line parsing.
	if strings.HasSuffix(s, `\`) {
		s += "."
	}
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func isAutoStartEnabled() bool {
	keyPtr, err := syscall.UTF16PtrFromString(autoStartRegKey)
	if err != nil {
		return false
	}
	namePtr, err := syscall.UTF16PtrFromString(autoStartAppName)
	if err != nil {
		return false
	}

	var hKey syscall.Handle
	ret, _, _ := procRegOpenKeyExW.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(keyPtr)),
		0,
		uintptr(keyQueryValue),
		uintptr(unsafe.Pointer(&hKey)),
	)
	if ret != 0 {
		return false
	}
	defer procRegCloseKey.Call(uintptr(hKey))

	var dataType uint32
	var dataLen uint32
	ret, _, _ = procRegQueryValueExW.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(unsafe.Pointer(&dataType)),
		0,
		uintptr(unsafe.Pointer(&dataLen)),
	)
	return ret == 0 && dataLen > 0
}

func setAutoStartEnabled(enable bool) error {
	keyPtr, err := syscall.UTF16PtrFromString(autoStartRegKey)
	if err != nil {
		return err
	}
	namePtr, err := syscall.UTF16PtrFromString(autoStartAppName)
	if err != nil {
		return err
	}

	var hKey syscall.Handle
	access := uintptr(keySetValue)
	if !enable {
		access = uintptr(keySetValue | keyQueryValue)
	}
	ret, _, _ := procRegOpenKeyExW.Call(
		uintptr(hkeyCurrentUser),
		uintptr(unsafe.Pointer(keyPtr)),
		0,
		access,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if ret != 0 {
		return fmt.Errorf("打开注册表启动项失败 (错误码 %d)", ret)
	}
	defer procRegCloseKey.Call(uintptr(hKey))

	if !enable {
		ret, _, _ = procRegDeleteValueW.Call(
			uintptr(hKey),
			uintptr(unsafe.Pointer(namePtr)),
		)
		// ERROR_FILE_NOT_FOUND (2) means already disabled.
		if ret != 0 && ret != 2 {
			return fmt.Errorf("移除开机自启动失败 (错误码 %d)", ret)
		}
		return nil
	}

	cmdLine, err := buildAutoStartCommand()
	if err != nil {
		return err
	}
	valUTF16, err := syscall.UTF16FromString(cmdLine)
	if err != nil {
		return err
	}
	byteLen := uint32(len(valUTF16) * 2)
	ret, _, _ = procRegSetValueExW.Call(
		uintptr(hKey),
		uintptr(unsafe.Pointer(namePtr)),
		0,
		uintptr(regSZ),
		uintptr(unsafe.Pointer(&valUTF16[0])),
		uintptr(byteLen),
	)
	if ret != 0 {
		return fmt.Errorf("写入开机自启动失败 (错误码 %d)", ret)
	}
	return nil
}
