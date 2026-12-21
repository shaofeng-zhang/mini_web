//go:build windows

package main

import (
	"os"
	"syscall"
	"time"
)

func getFileCreationTime(info os.FileInfo) time.Time {
	if sys := info.Sys(); sys != nil {
		if data, ok := sys.(*syscall.Win32FileAttributeData); ok {
			if data.CreationTime.HighDateTime != 0 || data.CreationTime.LowDateTime != 0 {
				return time.Unix(0, data.CreationTime.Nanoseconds())
			}
		}
	}
	return info.ModTime()
}
