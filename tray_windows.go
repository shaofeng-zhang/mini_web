//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	wmNull           = 0x0000
	wmDestroy        = 0x0002
	wmCommand        = 0x0111
	wmUser           = 0x0400
	wmTrayCallback   = wmUser + 1
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmContextMenu    = 0x007B

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	imageIcon      = 1
	lrDefaultSize  = 0x00000040
	lrLoadFromFile = 0x00000010

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfChecked   = 0x00000008
	mfUnchecked = 0x00000000

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	swShowNormal = 1

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	menuIDOpenWeb   = 1001
	menuIDOpenDir   = 1002
	menuIDCopyURL   = 1003
	menuIDAutoStart = 1004
	menuIDExit      = 1005
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type point struct {
	X int32
	Y int32
}

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconDataW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

var (
	modKernel32   = syscall.NewLazyDLL("kernel32.dll")
	modUser32     = syscall.NewLazyDLL("user32.dll")
	modShell32    = syscall.NewLazyDLL("shell32.dll")

	procGetModuleHandleW       = modKernel32.NewProc("GetModuleHandleW")
	procGlobalAlloc            = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock             = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock           = modKernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory          = modKernel32.NewProc("RtlMoveMemory")

	procRegisterClassExW       = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW        = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow          = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW         = modUser32.NewProc("DefWindowProcW")
	procGetMessageW            = modUser32.NewProc("GetMessageW")
	procTranslateMessage       = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW       = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage        = modUser32.NewProc("PostQuitMessage")
	procPostMessageW           = modUser32.NewProc("PostMessageW")
	procRegisterWindowMessageW = modUser32.NewProc("RegisterWindowMessageW")
	procLoadImageW             = modUser32.NewProc("LoadImageW")
	procDestroyIcon            = modUser32.NewProc("DestroyIcon")
	procCreatePopupMenu        = modUser32.NewProc("CreatePopupMenu")
	procDestroyMenu            = modUser32.NewProc("DestroyMenu")
	procAppendMenuW            = modUser32.NewProc("AppendMenuW")
	procGetCursorPos           = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow    = modUser32.NewProc("SetForegroundWindow")
	procTrackPopupMenu         = modUser32.NewProc("TrackPopupMenu")
	procOpenClipboard          = modUser32.NewProc("OpenClipboard")
	procEmptyClipboard         = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData       = modUser32.NewProc("SetClipboardData")
	procCloseClipboard         = modUser32.NewProc("CloseClipboard")

	procShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW    = modShell32.NewProc("ShellExecuteW")
)

type trayState struct {
	hwnd             uintptr
	nid              notifyIconDataW
	hIcon            uintptr
	tempIconPath     string
	wmTaskbarCreated uint32
	accessURL        string
	rootDir          string
	onQuit           func()
}

var activeTray *trayState

func (t *trayState) addIcon() {
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&t.nid)))
}

func (t *trayState) removeIcon() {
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&t.nid)))
}

func loadTrayIcon(hInstance uintptr, iconData []byte) (hIcon uintptr, tempPath string) {
	// 1. Try loading embedded resource ID 1 (compiled from rsrc_windows_amd64.syso).
	h, _, _ := procLoadImageW.Call(
		hInstance,
		uintptr(1),
		imageIcon,
		0,
		0,
		lrDefaultSize,
	)
	if h != 0 {
		return h, ""
	}

	// 2. Fallback: write embedded appicon.ico to a temp file and load it from disk.
	if len(iconData) > 0 {
		tmpFile := filepath.Join(os.TempDir(), fmt.Sprintf("win-web-fileserver-%d.ico", os.Getpid()))
		if err := os.WriteFile(tmpFile, iconData, 0600); err == nil {
			if p, err := syscall.UTF16PtrFromString(tmpFile); err == nil {
				h, _, _ := procLoadImageW.Call(
					0,
					uintptr(unsafe.Pointer(p)),
					imageIcon,
					0,
					0,
					lrLoadFromFile|lrDefaultSize,
				)
				if h != 0 {
					return h, tmpFile
				}
			}
			_ = os.Remove(tmpFile)
		}
	}
	return 0, ""
}

func openShellTarget(target string) {
	verbPtr, _ := syscall.UTF16PtrFromString("open")
	targetPtr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return
	}
	procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(targetPtr)),
		0,
		0,
		swShowNormal,
	)
}

func copyToClipboard(text string) error {
	utf16Data, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	size := uintptr(len(utf16Data) * 2)

	r, _, err := procOpenClipboard.Call(0)
	if r == 0 {
		return fmt.Errorf("打开剪贴板失败: %v", err)
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	hMem, _, err := procGlobalAlloc.Call(gmemMoveable, size)
	if hMem == 0 {
		return fmt.Errorf("分配剪贴板内存失败: %v", err)
	}
	pMem, _, err := procGlobalLock.Call(hMem)
	if pMem == 0 {
		return fmt.Errorf("锁定剪贴板内存失败: %v", err)
	}
	procRtlMoveMemory.Call(pMem, uintptr(unsafe.Pointer(&utf16Data[0])), size)
	procGlobalUnlock.Call(hMem)

	r, _, err = procSetClipboardData.Call(cfUnicodeText, hMem)
	if r == 0 {
		return fmt.Errorf("写入剪贴板失败: %v", err)
	}
	return nil
}

func appendMenuItem(menu uintptr, flags uint32, id uintptr, label string) {
	if flags&mfSeparator != 0 {
		procAppendMenuW.Call(menu, uintptr(mfSeparator), 0, 0)
		return
	}
	labelPtr, err := syscall.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	procAppendMenuW.Call(menu, uintptr(flags), id, uintptr(unsafe.Pointer(labelPtr)))
}

func (t *trayState) showContextMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	appendMenuItem(menu, mfString, menuIDOpenWeb, "打开网页管理界面")
	appendMenuItem(menu, mfString, menuIDOpenDir, "打开共享目录")
	appendMenuItem(menu, mfString, menuIDCopyURL, "复制本机地址 ("+t.accessURL+")")
	appendMenuItem(menu, mfSeparator, 0, "")

	autoFlags := uint32(mfString | mfUnchecked)
	if isAutoStartEnabled() {
		autoFlags = uint32(mfString | mfChecked)
	}
	appendMenuItem(menu, autoFlags, menuIDAutoStart, "开机自启动")
	appendMenuItem(menu, mfSeparator, 0, "")
	appendMenuItem(menu, mfString, menuIDExit, "退出服务器")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(t.hwnd)
	procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, t.hwnd, 0)
	procPostMessageW.Call(t.hwnd, wmNull, 0, 0)
}

func trayWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	t := activeTray
	if t != nil && t.wmTaskbarCreated != 0 && uMsg == t.wmTaskbarCreated {
		t.addIcon()
		return 0
	}

	switch uMsg {
	case wmTrayCallback:
		if t == nil {
			return 0
		}
		switch uint32(lParam) {
		case wmLButtonDblClk:
			openShellTarget(t.accessURL)
		case wmRButtonUp, wmContextMenu:
			t.showContextMenu()
		}
		return 0

	case wmCommand:
		if t == nil {
			return 0
		}
		switch int(wParam & 0xFFFF) {
		case menuIDOpenWeb:
			openShellTarget(t.accessURL)
		case menuIDOpenDir:
			openShellTarget(t.rootDir)
		case menuIDCopyURL:
			if err := copyToClipboard(t.accessURL); err != nil {
				log.Printf("复制地址到剪贴板失败: %v", err)
			} else {
				log.Printf("已复制访问地址到剪贴板: %s", t.accessURL)
			}
		case menuIDAutoStart:
			next := !isAutoStartEnabled()
			if err := setAutoStartEnabled(next); err != nil {
				log.Printf("切换开机自启动失败: %v", err)
			} else if next {
				log.Printf("已开启开机自启动")
			} else {
				log.Printf("已关闭开机自启动")
			}
		case menuIDExit:
			if t.onQuit != nil {
				t.onQuit()
			}
			procDestroyWindow.Call(hwnd)
		}
		return 0

	case wmDestroy:
		if t != nil {
			t.removeIcon()
		}
		procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return ret
}

func runSystemTray(accessURL, rootDir string, iconData []byte, onQuit func()) (closeFn func(), err error) {
	readyCh := make(chan error, 1)
	hwndCh := make(chan uintptr, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hInstance, _, _ := procGetModuleHandleW.Call(0)
		className, _ := syscall.UTF16PtrFromString("WinWebFileServerTrayClass")
		windowTitle, _ := syscall.UTF16PtrFromString("WinWebFileServerTray")

		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   syscall.NewCallback(trayWndProc),
			HInstance:     hInstance,
			LpszClassName: className,
		}
		ret, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if ret == 0 {
			readyCh <- fmt.Errorf("注册托盘窗口类失败: %v", callErr)
			return
		}

		hwnd, _, callErr := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(windowTitle)),
			0,
			0, 0, 0, 0,
			0, 0, hInstance, 0,
		)
		if hwnd == 0 {
			readyCh <- fmt.Errorf("创建托盘隐藏窗口失败: %v", callErr)
			return
		}

		hIcon, tempIconPath := loadTrayIcon(hInstance, iconData)
		taskbarMsgPtr, _ := syscall.UTF16PtrFromString("TaskbarCreated")
		wmTaskbarCreated, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(taskbarMsgPtr)))

		t := &trayState{
			hwnd:             hwnd,
			hIcon:            hIcon,
			tempIconPath:     tempIconPath,
			wmTaskbarCreated: uint32(wmTaskbarCreated),
			accessURL:        accessURL,
			rootDir:          rootDir,
			onQuit:           onQuit,
		}
		t.nid = notifyIconDataW{
			CbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
			HWnd:             hwnd,
			UID:              1,
			UFlags:           nifMessage | nifIcon | nifTip,
			UCallbackMessage: wmTrayCallback,
			HIcon:            hIcon,
		}
		tip := fmt.Sprintf("Win Web 文件服务器 (%s)", accessURL)
		tipUTF16, _ := syscall.UTF16FromString(tip)
		copy(t.nid.SzTip[:len(t.nid.SzTip)-1], tipUTF16)

		activeTray = t
		t.addIcon()
		hwndCh <- hwnd
		readyCh <- nil

		var m msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if r == 0 || int32(r) == -1 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}

		t.removeIcon()
		if t.hIcon != 0 {
			procDestroyIcon.Call(t.hIcon)
		}
		if t.tempIconPath != "" {
			_ = os.Remove(t.tempIconPath)
		}
		activeTray = nil
	}()

	if err := <-readyCh; err != nil {
		return func() {}, err
	}
	hwnd := <-hwndCh
	return func() {
		procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}, nil
}

func isConsoleAttached() bool {
	procGetConsoleWindow := modKernel32.NewProc("GetConsoleWindow")
	hwnd, _, _ := procGetConsoleWindow.Call()
	return hwnd != 0
}
