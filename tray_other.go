//go:build !windows

package main

import "fmt"

func isAutoStartEnabled() bool {
	return false
}

func setAutoStartEnabled(enable bool) error {
	return fmt.Errorf("开机自启动仅在 Windows 上支持")
}

func runSystemTray(accessURL, rootDir string, iconData []byte, onQuit func()) (closeFn func(), err error) {
	return func() {}, nil
}

func isConsoleAttached() bool {
	return true
}
