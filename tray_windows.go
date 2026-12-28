//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	mainWindowClassName = "WinWebFileServerMainClass"
	mainWindowTitle     = "mini_web文件服务器"

	wmNull           = 0x0000
	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmSetFont        = 0x0030
	wmSetIcon        = 0x0080
	wmCommand        = 0x0111
	wmCtlColorStatic = 0x0138
	wmUser           = 0x0400
	wmTrayCallback   = wmUser + 1
	wmShowExisting   = wmUser + 2
	wmRefreshLogs    = wmUser + 3
	wmLButtonUp      = 0x0202
	wmLButtonDblClk  = 0x0203
	wmRButtonUp      = 0x0205
	wmContextMenu    = 0x007B

	iconSmall = 0
	iconBig   = 1

	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsVisible     = 0x10000000
	wsChild       = 0x40000000
	wsTabStop     = 0x00010000
	wsVScroll     = 0x00200000
	wsBorder      = 0x00800000
	wsExClientEdge = 0x00000200

	bsPushButton    = 0x00000000
	bsDefPushButton = 0x00000001
	bsAutoCheckBox  = 0x00000003
	bsGroupBox      = 0x00000007
	bmGetCheck      = 0x00F0
	bmSetCheck      = 0x00F1
	bstUnchecked    = 0
	bstChecked      = 1

	esMultiline   = 0x0004
	esAutoVScroll = 0x0040
	esAutoHScroll = 0x0080
	esReadOnly    = 0x0800
	emSetSel      = 0x00B1
	emScrollCaret = 0x00B7

	ssLeft = 0x00000000

	smCxScreen = 0
	smCyScreen = 1

	swHide       = 0
	swShowNormal = 1
	swRestore    = 9

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010
	niifInfo   = 0x00000001

	imageIcon      = 1
	lrDefaultSize  = 0x00000040
	lrLoadFromFile = 0x00000010

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfSeparator = 0x00000800
	mfChecked   = 0x00000008
	mfUnchecked = 0x00000000

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	mbOK        = 0x00000000
	mbIconError = 0x00000010
	mbIconInfo  = 0x00000040

	transparentBkMode = 1
	fwNormal          = 400
	fwSemibold        = 600
	defaultCharset    = 1
	outDefaultPrecis  = 0
	clipDefaultPrecis = 0
	clearTypeQuality  = 5
	defaultPitch      = 0

	iccWin95Classes    = 0x000000FF
	iccStandardClasses = 0x00004000

	ofnPathMustExist = 0x00000800
	ofnFileMustExist = 0x00001000
	ofnNoChangeDir   = 0x00000008
	ofnExplorer      = 0x00080000

	coinitApartmentThreaded = 0x2
	coinitDisableOle1Dde    = 0x4
	clsctxInprocServer      = 0x1
	fosPickFolders          = 0x00000020
	fosForceFileSystem      = 0x00000040
	fosPathMustExist        = 0x00000800
	sigdnFileSysPath        = 0x80058000

	// Tray & Window Command IDs
	cmdShowMain       = 1001
	cmdOpenHomepage   = 1002
	cmdOpenFiles      = 1003
	cmdCopyURL        = 1004
	cmdSetDataDir     = 1005
	cmdOpenDataDir    = 1006
	cmdSetHomepage    = 1007
	cmdResetHomepage  = 1008
	cmdToggleAutoRun  = 1009
	cmdToggleStartMin = 1010
	cmdHideToTray     = 1011
	cmdOpenLogFile    = 1012
	cmdExitApp        = 1013
	cmdToggleFTP      = 1014
	cmdCopyFTPURL     = 1015
	cmdToggleTFTP     = 1016
	cmdCopyTFTPURL    = 1017
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	clsidFileOpenDialog = guid{0xDC1C5A9C, 0xE88A, 0x4DDE, [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iidIFileOpenDialog  = guid{0xD57C7288, 0xD4AD, 0x4768, [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	iidIShellItem       = guid{0x43826D1E, 0xE718, 0x42EE, [8]byte{0xBC, 0x55, 0xA1, 0xE2, 0x61, 0xC3, 0x7B, 0xFE}}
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

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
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

type initCommonControlsExStruct struct {
	DwSize uint32
	DwICC  uint32
}

type openFileNameW struct {
	LStructSize       uint32
	_                 uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	_                 uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	_                 uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LCustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        uintptr
	DwReserved        uint32
	FlagsEx           uint32
}

var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modComctl32 = syscall.NewLazyDLL("comctl32.dll")
	modComdlg32 = syscall.NewLazyDLL("comdlg32.dll")
	modOle32    = syscall.NewLazyDLL("ole32.dll")

	procGetModuleHandleW = modKernel32.NewProc("GetModuleHandleW")
	procGlobalAlloc      = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock       = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock     = modKernel32.NewProc("GlobalUnlock")
	procRtlMoveMemory    = modKernel32.NewProc("RtlMoveMemory")
	procGetConsoleWindow = modKernel32.NewProc("GetConsoleWindow")

	procRegisterClassExW          = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW           = modUser32.NewProc("CreateWindowExW")
	procDestroyWindow             = modUser32.NewProc("DestroyWindow")
	procDefWindowProcW            = modUser32.NewProc("DefWindowProcW")
	procGetMessageW               = modUser32.NewProc("GetMessageW")
	procTranslateMessage          = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW          = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage           = modUser32.NewProc("PostQuitMessage")
	procPostMessageW              = modUser32.NewProc("PostMessageW")
	procSendMessageW              = modUser32.NewProc("SendMessageW")
	procRegisterWindowMessageW    = modUser32.NewProc("RegisterWindowMessageW")
	procLoadImageW                = modUser32.NewProc("LoadImageW")
	procLoadCursorW               = modUser32.NewProc("LoadCursorW")
	procDestroyIcon               = modUser32.NewProc("DestroyIcon")
	procCreatePopupMenu           = modUser32.NewProc("CreatePopupMenu")
	procDestroyMenu               = modUser32.NewProc("DestroyMenu")
	procAppendMenuW               = modUser32.NewProc("AppendMenuW")
	procSetMenuDefaultItem        = modUser32.NewProc("SetMenuDefaultItem")
	procGetCursorPos              = modUser32.NewProc("GetCursorPos")
	procSetForegroundWindow       = modUser32.NewProc("SetForegroundWindow")
	procTrackPopupMenu            = modUser32.NewProc("TrackPopupMenu")
	procOpenClipboard             = modUser32.NewProc("OpenClipboard")
	procEmptyClipboard            = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData          = modUser32.NewProc("SetClipboardData")
	procCloseClipboard            = modUser32.NewProc("CloseClipboard")
	procShowWindow                = modUser32.NewProc("ShowWindow")
	procUpdateWindow              = modUser32.NewProc("UpdateWindow")
	procSetWindowTextW            = modUser32.NewProc("SetWindowTextW")
	procGetWindowTextW            = modUser32.NewProc("GetWindowTextW")
	procEnableWindow              = modUser32.NewProc("EnableWindow")
	procGetSystemMetrics          = modUser32.NewProc("GetSystemMetrics")
	procAdjustWindowRectEx        = modUser32.NewProc("AdjustWindowRectEx")
	procAdjustWindowRectExForDpi  = modUser32.NewProc("AdjustWindowRectExForDpi")
	procFindWindowW               = modUser32.NewProc("FindWindowW")
	procMessageBoxW               = modUser32.NewProc("MessageBoxW")
	procGetDpiForWindow           = modUser32.NewProc("GetDpiForWindow")
	procSetProcessDPIAware        = modUser32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwarenessCtx = modUser32.NewProc("SetProcessDpiAwarenessContext")

	procCreateFontW       = modGdi32.NewProc("CreateFontW")
	procCreateSolidBrush  = modGdi32.NewProc("CreateSolidBrush")
	procDeleteObject      = modGdi32.NewProc("DeleteObject")
	procSetBkMode         = modGdi32.NewProc("SetBkMode")
	procSetTextColor      = modGdi32.NewProc("SetTextColor")

	procShellNotifyIconW           = modShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW              = modShell32.NewProc("ShellExecuteW")
	procSHCreateItemFromParsingName = modShell32.NewProc("SHCreateItemFromParsingName")

	procInitCommonControlsEx = modComctl32.NewProc("InitCommonControlsEx")
	procGetOpenFileNameW     = modComdlg32.NewProc("GetOpenFileNameW")

	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = modOle32.NewProc("CoTaskMemFree")
)

type desktopAppState struct {
	hwnd             uintptr
	nid              notifyIconDataW
	hIcon            uintptr
	tempIconPath     string
	wmTaskbarCreated uint32
	ctrl             *DesktopController
	logHub           *uiLogHub

	bgBrush      uintptr
	fontNormal   uintptr
	fontTitle    uintptr
	fontMono     uintptr

	edAccessURL     uintptr
	edDataDir       uintptr
	edHomepage      uintptr
	btnResetHome    uintptr
	chkFTP          uintptr
	edFTPPort       uintptr
	lblFTPStatus    uintptr
	btnCopyFTP      uintptr
	chkTFTP         uintptr
	edTFTPPort      uintptr
	lblTFTPStatus   uintptr
	btnCopyTFTP     uintptr
	chkAutoStart    uintptr
	chkStartMin     uintptr
	edLogs          uintptr

	shownMinimizeTip bool
	quitting         bool
}

var activeDesktop *desktopAppState

func isConsoleAttached() bool {
	hwnd, _, _ := procGetConsoleWindow.Call()
	return hwnd != 0
}

func focusExistingInstance() bool {
	classPtr, err := syscall.UTF16PtrFromString(mainWindowClassName)
	if err != nil {
		return false
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(classPtr)), 0)
	if hwnd == 0 {
		return false
	}
	procPostMessageW.Call(hwnd, wmShowExisting, 0, 0)
	return true
}

func showFatalErrorDialog(title, message string) {
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	msgPtr, _ := syscall.UTF16PtrFromString(message)
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(msgPtr)), uintptr(unsafe.Pointer(titlePtr)), mbOK|mbIconError)
}

func showMessageBox(hwnd uintptr, title, message string, flags uintptr) {
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	msgPtr, _ := syscall.UTF16PtrFromString(message)
	procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(msgPtr)), uintptr(unsafe.Pointer(titlePtr)), flags)
}

func enableDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		r, _, _ := procSetProcessDpiAwarenessCtx.Call(^uintptr(3))
		if r != 0 {
			return
		}
	}
	if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}
}

func getWindowDPI(hwnd uintptr) int32 {
	if procGetDpiForWindow.Find() == nil && hwnd != 0 {
		dpi, _, _ := procGetDpiForWindow.Call(hwnd)
		if dpi >= 96 {
			return int32(dpi)
		}
	}
	return 96
}

func dpiScale(px int32, dpi int32) int32 {
	return (px*dpi + 48) / 96
}

func createUIFont(faceName string, ptSize int32, weight int32, dpi int32) uintptr {
	height := -((ptSize * dpi) / 72)
	facePtr, _ := syscall.UTF16PtrFromString(faceName)
	hFont, _, _ := procCreateFontW.Call(
		uintptr(height),
		0, 0, 0,
		uintptr(weight),
		0, 0, 0,
		defaultCharset,
		outDefaultPrecis,
		clipDefaultPrecis,
		clearTypeQuality,
		defaultPitch,
		uintptr(unsafe.Pointer(facePtr)),
	)
	return hFont
}

func setControlText(hwnd uintptr, text string) {
	if hwnd == 0 {
		return
	}
	p, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
}

func getControlText(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}
	buf := make([]uint16, 256)
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func setControlFont(hwnd, hFont uintptr) {
	if hwnd != 0 && hFont != 0 {
		procSendMessageW.Call(hwnd, wmSetFont, hFont, 1)
	}
}

func createControl(exStyle uint32, className, text string, style uint32, x, y, w, h int32, parent, id, hInstance, hFont uintptr) uintptr {
	clsPtr, _ := syscall.UTF16PtrFromString(className)
	txtPtr, _ := syscall.UTF16PtrFromString(text)
	ctrl, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(txtPtr)),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		parent,
		id,
		hInstance,
		0,
	)
	setControlFont(ctrl, hFont)
	return ctrl
}

func (a *desktopAppState) addTrayIcon() {
	a.nid.UFlags = nifMessage | nifIcon | nifTip
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&a.nid)))
}

func (a *desktopAppState) removeTrayIcon() {
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&a.nid)))
}

func (a *desktopAppState) showTrayBalloon(title, text string) {
	nid := a.nid
	nid.UFlags = nifInfo
	nid.DwInfoFlags = niifInfo
	titleUTF16, _ := syscall.UTF16FromString(title)
	infoUTF16, _ := syscall.UTF16FromString(text)
	copy(nid.SzInfoTitle[:len(nid.SzInfoTitle)-1], titleUTF16)
	copy(nid.SzInfo[:len(nid.SzInfo)-1], infoUTF16)
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (a *desktopAppState) showMainWindow() {
	procShowWindow.Call(a.hwnd, swRestore)
	procSetForegroundWindow.Call(a.hwnd)
	procUpdateWindow.Call(a.hwnd)
	a.syncControls()
}

func (a *desktopAppState) hideMainWindow(withHint bool) {
	procShowWindow.Call(a.hwnd, swHide)
	if withHint && !a.shownMinimizeTip {
		a.shownMinimizeTip = true
		a.showTrayBalloon("mini_web文件服务器", "程序已最小化到系统托盘，文件服务仍在后台运行。点击托盘图标可重新打开主界面。")
	}
}

func (a *desktopAppState) syncControls() {
	if a.ctrl == nil {
		return
	}
	setControlText(a.edDataDir, a.ctrl.GetRootDir())

	hp := a.ctrl.GetHomepage()
	if hp == "" {
		setControlText(a.edHomepage, "默认内置文件管理页面")
		procEnableWindow.Call(a.btnResetHome, 0)
	} else {
		setControlText(a.edHomepage, hp)
		procEnableWindow.Call(a.btnResetHome, 1)
	}

	if a.ctrl.GetFTPStatus != nil {
		running, addr, accessURL := a.ctrl.GetFTPStatus()
		portStr := extractPortString(addr, "21")
		if running {
			procSendMessageW.Call(a.chkFTP, bmSetCheck, bstChecked, 0)
			setControlText(a.edFTPPort, portStr)
			procEnableWindow.Call(a.edFTPPort, 0)
			procEnableWindow.Call(a.btnCopyFTP, 1)
			authTag := "匿名"
			if a.ctrl.FTPAuthEnabled {
				authTag = "认证"
			}
			setControlText(a.lblFTPStatus, fmt.Sprintf("● 运行中 %s (%s)", accessURL, authTag))
		} else {
			procSendMessageW.Call(a.chkFTP, bmSetCheck, bstUnchecked, 0)
			if strings.TrimSpace(getControlText(a.edFTPPort)) == "" {
				setControlText(a.edFTPPort, portStr)
			}
			procEnableWindow.Call(a.edFTPPort, 1)
			procEnableWindow.Call(a.btnCopyFTP, 0)
			setControlText(a.lblFTPStatus, "未启动（勾选开启后共享当前数据目录）")
		}
	}

	if a.ctrl.GetTFTPStatus != nil {
		running, addr, accessURL := a.ctrl.GetTFTPStatus()
		portStr := extractPortString(addr, "69")
		if running {
			procSendMessageW.Call(a.chkTFTP, bmSetCheck, bstChecked, 0)
			setControlText(a.edTFTPPort, portStr)
			procEnableWindow.Call(a.edTFTPPort, 0)
			procEnableWindow.Call(a.btnCopyTFTP, 1)
			setControlText(a.lblTFTPStatus, fmt.Sprintf("● 运行中 %s (UDP)", accessURL))
		} else {
			procSendMessageW.Call(a.chkTFTP, bmSetCheck, bstUnchecked, 0)
			if strings.TrimSpace(getControlText(a.edTFTPPort)) == "" {
				setControlText(a.edTFTPPort, portStr)
			}
			procEnableWindow.Call(a.edTFTPPort, 1)
			procEnableWindow.Call(a.btnCopyTFTP, 0)
			setControlText(a.lblTFTPStatus, "未启动（勾选开启 UDP TFTP 文件传输）")
		}
	}

	if isAutoStartEnabled() {
		procSendMessageW.Call(a.chkAutoStart, bmSetCheck, bstChecked, 0)
	} else {
		procSendMessageW.Call(a.chkAutoStart, bmSetCheck, bstUnchecked, 0)
	}

	if a.ctrl.GetStartMinimized != nil && a.ctrl.GetStartMinimized() {
		procSendMessageW.Call(a.chkStartMin, bmSetCheck, bstChecked, 0)
	} else {
		procSendMessageW.Call(a.chkStartMin, bmSetCheck, bstUnchecked, 0)
	}
}

func (a *desktopAppState) refreshLogView() {
	if a.edLogs == 0 || a.logHub == nil {
		return
	}
	text := a.logHub.SnapshotCRLF()
	setControlText(a.edLogs, text)
	// Scroll to bottom
	n := uintptr(len(text))
	procSendMessageW.Call(a.edLogs, emSetSel, n, n)
	procSendMessageW.Call(a.edLogs, emScrollCaret, 0, 0)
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

type comObject struct {
	vtbl *[28]uintptr
}

// pickFolderDialog opens the modern Windows Vista/10/11 IFileOpenDialog in folder-picker mode.
func pickFolderDialog(owner uintptr, title, initialDir string) (string, bool, error) {
	var dialog *comObject
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidFileOpenDialog)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIFileOpenDialog)),
		uintptr(unsafe.Pointer(&dialog)),
	)
	if hr != 0 || dialog == nil {
		return "", false, fmt.Errorf("初始化系统文件夹选择器失败 (HRESULT=0x%X)", hr)
	}
	pDialog := uintptr(unsafe.Pointer(dialog))
	vtbl := dialog.vtbl
	defer syscall.SyscallN(vtbl[2], pDialog) // IUnknown::Release

	// GetOptions (index 10) & SetOptions (index 9)
	var opts uint32
	syscall.SyscallN(vtbl[10], pDialog, uintptr(unsafe.Pointer(&opts)))
	opts |= fosPickFolders | fosForceFileSystem | fosPathMustExist
	syscall.SyscallN(vtbl[9], pDialog, uintptr(opts))

	// SetTitle (index 17)
	if titlePtr, err := syscall.UTF16PtrFromString(title); err == nil {
		syscall.SyscallN(vtbl[17], pDialog, uintptr(unsafe.Pointer(titlePtr)))
	}

	// SetFolder (index 12) to current data dir if available
	if initialDir != "" && procSHCreateItemFromParsingName.Find() == nil {
		if dirPtr, err := syscall.UTF16PtrFromString(initialDir); err == nil {
			var initItem *comObject
			r, _, _ := procSHCreateItemFromParsingName.Call(
				uintptr(unsafe.Pointer(dirPtr)),
				0,
				uintptr(unsafe.Pointer(&iidIShellItem)),
				uintptr(unsafe.Pointer(&initItem)),
			)
			if r == 0 && initItem != nil {
				pInitItem := uintptr(unsafe.Pointer(initItem))
				syscall.SyscallN(vtbl[12], pDialog, pInitItem)
				syscall.SyscallN(initItem.vtbl[2], pInitItem) // Release
			}
		}
	}

	// Show (index 3)
	hr, _, _ = syscall.SyscallN(vtbl[3], pDialog, owner)
	if hr != 0 {
		// User cancelled (ERROR_CANCELLED = 0x800704C7) or closed dialog.
		return "", false, nil
	}

	// GetResult (index 20)
	var resultItem *comObject
	hr, _, _ = syscall.SyscallN(vtbl[20], pDialog, uintptr(unsafe.Pointer(&resultItem)))
	if hr != 0 || resultItem == nil {
		return "", false, fmt.Errorf("读取所选文件夹失败 (HRESULT=0x%X)", hr)
	}
	pResult := uintptr(unsafe.Pointer(resultItem))
	defer syscall.SyscallN(resultItem.vtbl[2], pResult) // Release

	// IShellItem::GetDisplayName (index 5)
	var pathPtr *uint16
	hr, _, _ = syscall.SyscallN(resultItem.vtbl[5], pResult, sigdnFileSysPath, uintptr(unsafe.Pointer(&pathPtr)))
	if hr != 0 || pathPtr == nil {
		return "", false, fmt.Errorf("获取文件夹路径失败 (HRESULT=0x%X)", hr)
	}
	defer procCoTaskMemFree.Call(uintptr(unsafe.Pointer(pathPtr)))

	selected := utf16PtrToString(pathPtr)
	return selected, selected != "", nil
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	s := unsafe.Slice(p, 32768)
	n := 0
	for n < len(s) && s[n] != 0 {
		n++
	}
	return syscall.UTF16ToString(s[:n])
}

func pickHomepageFileDialog(owner uintptr, initialDir string) (string, bool) {
	fileBuf := make([]uint16, 4096)
	filter := []uint16{}
	appendFilter := func(s string) {
		u, _ := syscall.UTF16FromString(s)
		filter = append(filter, u...)
	}
	appendFilter("网页文件 (*.html;*.htm)")
	appendFilter("*.html;*.htm")
	appendFilter("所有文件 (*.*)")
	appendFilter("*.*")
	filter = append(filter, 0)

	titlePtr, _ := syscall.UTF16PtrFromString("选择自定义主页 HTML 文件")
	var initDirPtr *uint16
	if initialDir != "" {
		initDirPtr, _ = syscall.UTF16PtrFromString(initialDir)
	}

	ofn := openFileNameW{
		LStructSize:     uint32(unsafe.Sizeof(openFileNameW{})),
		HwndOwner:       owner,
		LpstrFilter:     &filter[0],
		NFilterIndex:    1,
		LpstrFile:       &fileBuf[0],
		NMaxFile:        uint32(len(fileBuf)),
		LpstrInitialDir: initDirPtr,
		LpstrTitle:      titlePtr,
		Flags:           ofnPathMustExist | ofnFileMustExist | ofnNoChangeDir | ofnExplorer,
	}

	ret, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return "", false
	}
	return syscall.UTF16ToString(fileBuf), true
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

func (a *desktopAppState) showContextMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	appendMenuItem(menu, mfString, cmdShowMain, "显示主界面")
	procSetMenuDefaultItem.Call(menu, cmdShowMain, 0)
	appendMenuItem(menu, mfSeparator, 0, "")

	appendMenuItem(menu, mfString, cmdOpenHomepage, "打开主页 ("+a.ctrl.AccessURL+")")
	appendMenuItem(menu, mfString, cmdSetHomepage, "设置主页...")
	resetFlags := uint32(mfString)
	if a.ctrl.GetHomepage() == "" {
		resetFlags |= mfGrayed
	}
	appendMenuItem(menu, resetFlags, cmdResetHomepage, "恢复默认主页")
	appendMenuItem(menu, mfSeparator, 0, "")

	appendMenuItem(menu, mfString, cmdSetDataDir, "设置数据目录...")
	appendMenuItem(menu, mfString, cmdOpenDataDir, "打开数据目录")
	appendMenuItem(menu, mfString, cmdCopyURL, "复制访问地址")
	appendMenuItem(menu, mfSeparator, 0, "")

	if a.ctrl.GetFTPStatus != nil {
		ftpRun, ftpAddr, _ := a.ctrl.GetFTPStatus()
		ftpFlags := uint32(mfString | mfUnchecked)
		if ftpRun {
			ftpFlags = uint32(mfString | mfChecked)
		}
		appendMenuItem(menu, ftpFlags, cmdToggleFTP, fmt.Sprintf("启用 FTP 服务 (:%s)", extractPortString(ftpAddr, "21")))
	}
	if a.ctrl.GetTFTPStatus != nil {
		tftpRun, tftpAddr, _ := a.ctrl.GetTFTPStatus()
		tftpFlags := uint32(mfString | mfUnchecked)
		if tftpRun {
			tftpFlags = uint32(mfString | mfChecked)
		}
		appendMenuItem(menu, tftpFlags, cmdToggleTFTP, fmt.Sprintf("启用 TFTP 服务 (UDP :%s)", extractPortString(tftpAddr, "69")))
	}
	appendMenuItem(menu, mfSeparator, 0, "")

	autoFlags := uint32(mfString | mfUnchecked)
	if isAutoStartEnabled() {
		autoFlags = uint32(mfString | mfChecked)
	}
	appendMenuItem(menu, autoFlags, cmdToggleAutoRun, "开机自动启动")
	appendMenuItem(menu, mfSeparator, 0, "")
	appendMenuItem(menu, mfString, cmdExitApp, "退出服务器")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(a.hwnd)
	procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, a.hwnd, 0)
	procPostMessageW.Call(a.hwnd, wmNull, 0, 0)
}

func (a *desktopAppState) handleSelectDataDir() {
	curDir := a.ctrl.GetRootDir()
	selected, ok, err := pickFolderDialog(a.hwnd, "选择共享数据目录", curDir)
	if err != nil {
		log.Printf("打开文件夹选择器失败: %v", err)
		showMessageBox(a.hwnd, "设置数据目录", err.Error(), mbOK|mbIconError)
		return
	}
	if !ok || selected == "" {
		return
	}
	if err := a.ctrl.SetRootDir(selected); err != nil {
		log.Printf("切换数据目录失败: %v", err)
		showMessageBox(a.hwnd, "设置数据目录失败", err.Error(), mbOK|mbIconError)
		return
	}
	a.syncControls()
}

func (a *desktopAppState) handleSelectHomepage() {
	initDir := a.ctrl.GetRootDir()
	if cur := a.ctrl.GetHomepage(); cur != "" && !strings.HasPrefix(strings.ToLower(cur), "http") {
		initDir = filepath.Dir(cur)
	}
	selected, ok := pickHomepageFileDialog(a.hwnd, initDir)
	if !ok || selected == "" {
		return
	}
	if err := a.ctrl.SetHomepage(selected); err != nil {
		log.Printf("设置主页失败: %v", err)
		showMessageBox(a.hwnd, "设置主页失败", err.Error(), mbOK|mbIconError)
		return
	}
	a.syncControls()
}

func (a *desktopAppState) handleResetHomepage() {
	if err := a.ctrl.SetHomepage(""); err != nil {
		log.Printf("恢复默认主页失败: %v", err)
		showMessageBox(a.hwnd, "恢复默认主页失败", err.Error(), mbOK|mbIconError)
		return
	}
	a.syncControls()
}

func (a *desktopAppState) handleToggleAutoStart(fromCheckbox bool) {
	var target bool
	if fromCheckbox {
		chk, _, _ := procSendMessageW.Call(a.chkAutoStart, bmGetCheck, 0, 0)
		target = chk == bstChecked
	} else {
		target = !isAutoStartEnabled()
	}
	if err := setAutoStartEnabled(target); err != nil {
		log.Printf("切换开机自动启动失败: %v", err)
		showMessageBox(a.hwnd, "开机自动启动", err.Error(), mbOK|mbIconError)
	} else if target {
		log.Printf("已开启开机自动启动")
	} else {
		log.Printf("已关闭开机自动启动")
	}
	a.syncControls()
}

func (a *desktopAppState) handleToggleStartMinimized() {
	if a.ctrl.SetStartMinimized == nil {
		return
	}
	chk, _, _ := procSendMessageW.Call(a.chkStartMin, bmGetCheck, 0, 0)
	if err := a.ctrl.SetStartMinimized(chk == bstChecked); err != nil {
		log.Printf("保存启动选项失败: %v", err)
	}
	a.syncControls()
}

func (a *desktopAppState) handleToggleFTP(fromCheckbox bool) {
	if a.ctrl.SetFTPEnabled == nil || a.ctrl.GetFTPStatus == nil {
		return
	}
	running, curAddr, _ := a.ctrl.GetFTPStatus()
	var target bool
	if fromCheckbox {
		chk, _, _ := procSendMessageW.Call(a.chkFTP, bmGetCheck, 0, 0)
		target = chk == bstChecked
	} else {
		target = !running
	}
	portInput := strings.TrimSpace(getControlText(a.edFTPPort))
	if portInput == "" {
		portInput = curAddr
	}
	if err := a.ctrl.SetFTPEnabled(target, portInput); err != nil {
		log.Printf("切换 FTP 服务状态失败: %v", err)
		showMessageBox(a.hwnd, "FTP 服务", err.Error(), mbOK|mbIconError)
	}
	a.syncControls()
}

func (a *desktopAppState) handleToggleTFTP(fromCheckbox bool) {
	if a.ctrl.SetTFTPEnabled == nil || a.ctrl.GetTFTPStatus == nil {
		return
	}
	running, curAddr, _ := a.ctrl.GetTFTPStatus()
	var target bool
	if fromCheckbox {
		chk, _, _ := procSendMessageW.Call(a.chkTFTP, bmGetCheck, 0, 0)
		target = chk == bstChecked
	} else {
		target = !running
	}
	portInput := strings.TrimSpace(getControlText(a.edTFTPPort))
	if portInput == "" {
		portInput = curAddr
	}
	if err := a.ctrl.SetTFTPEnabled(target, portInput); err != nil {
		log.Printf("切换 TFTP 服务状态失败: %v", err)
		showMessageBox(a.hwnd, "TFTP 服务", err.Error(), mbOK|mbIconError)
	}
	a.syncControls()
}

func (a *desktopAppState) buildMainWindowControls(hInstance uintptr) {
	dpi := getWindowDPI(a.hwnd)
	s := func(px int32) int32 { return dpiScale(px, dpi) }

	a.fontTitle = createUIFont("Microsoft YaHei UI", 12, fwSemibold, dpi)
	a.fontNormal = createUIFont("Microsoft YaHei UI", 9, fwNormal, dpi)
	a.fontMono = createUIFont("Consolas", 9, fwNormal, dpi)

	pad := s(16)
	winW := s(640)
	innerW := winW - pad*2
	y := s(14)

	// Header title & status line
	createControl(0, "STATIC", "mini_web文件服务器", wsChild|wsVisible|ssLeft, pad, y, innerW, s(26), a.hwnd, 0, hInstance, a.fontTitle)
	y += s(26)

	modeText := "读写模式"
	if a.ctrl.ReadOnly {
		modeText = "只读模式"
	} else if a.ctrl.AllowDelete {
		modeText = "读写 + 允许删除"
	}
	statusText := fmt.Sprintf("● 服务运行中  |  HTTP: %s  |  分片: %d MB  |  %s", a.ctrl.ListenAddr, a.ctrl.ChunkMB, modeText)
	createControl(0, "STATIC", statusText, wsChild|wsVisible|ssLeft, pad, y, innerW, s(20), a.hwnd, 0, hInstance, a.fontNormal)
	y += s(28)

	// Group 1: 访问地址
	grp1H := s(66)
	createControl(0, "BUTTON", "访问地址", wsChild|wsVisible|bsGroupBox, pad, y, innerW, grp1H, a.hwnd, 0, hInstance, a.fontNormal)
	urlDisplay := a.ctrl.AccessURL
	if len(a.ctrl.LANURLs) > 0 {
		urlDisplay = fmt.Sprintf("%s  |  局域网: %s", a.ctrl.AccessURL, a.ctrl.LANURLs[0])
	}
	btnW := s(82)
	gap := s(8)
	ed1W := innerW - s(24) - btnW*3 - gap*3
	a.edAccessURL = createControl(wsExClientEdge, "EDIT", urlDisplay, wsChild|wsVisible|esReadOnly|esAutoHScroll,
		pad+s(12), y+s(26), ed1W, s(26), a.hwnd, 0, hInstance, a.fontNormal)
	bx := pad + s(12) + ed1W + gap
	createControl(0, "BUTTON", "打开主页", wsChild|wsVisible|wsTabStop|bsDefPushButton, bx, y+s(25), btnW, s(28), a.hwnd, cmdOpenHomepage, hInstance, a.fontNormal)
	bx += btnW + gap
	createControl(0, "BUTTON", "文件管理", wsChild|wsVisible|wsTabStop|bsPushButton, bx, y+s(25), btnW, s(28), a.hwnd, cmdOpenFiles, hInstance, a.fontNormal)
	bx += btnW + gap
	createControl(0, "BUTTON", "复制地址", wsChild|wsVisible|wsTabStop|bsPushButton, bx, y+s(25), btnW, s(28), a.hwnd, cmdCopyURL, hInstance, a.fontNormal)
	y += grp1H + s(10)

	// Group 2: 数据目录
	grp2H := s(66)
	createControl(0, "BUTTON", "数据目录", wsChild|wsVisible|bsGroupBox, pad, y, innerW, grp2H, a.hwnd, 0, hInstance, a.fontNormal)
	btn2W := s(92)
	ed2W := innerW - s(24) - btn2W*2 - gap*2
	a.edDataDir = createControl(wsExClientEdge, "EDIT", a.ctrl.GetRootDir(), wsChild|wsVisible|esReadOnly|esAutoHScroll,
		pad+s(12), y+s(26), ed2W, s(26), a.hwnd, 0, hInstance, a.fontNormal)
	bx = pad + s(12) + ed2W + gap
	createControl(0, "BUTTON", "选择目录...", wsChild|wsVisible|wsTabStop|bsPushButton, bx, y+s(25), btn2W, s(28), a.hwnd, cmdSetDataDir, hInstance, a.fontNormal)
	bx += btn2W + gap
	createControl(0, "BUTTON", "打开目录", wsChild|wsVisible|wsTabStop|bsPushButton, bx, y+s(25), btn2W, s(28), a.hwnd, cmdOpenDataDir, hInstance, a.fontNormal)
	y += grp2H + s(10)

	// Group 3: 主页设置
	grp3H := s(66)
	createControl(0, "BUTTON", "主页设置（支持自定义 HTML 主页或默认文件管理）", wsChild|wsVisible|bsGroupBox, pad, y, innerW, grp3H, a.hwnd, 0, hInstance, a.fontNormal)
	a.edHomepage = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|esReadOnly|esAutoHScroll,
		pad+s(12), y+s(26), ed2W, s(26), a.hwnd, 0, hInstance, a.fontNormal)
	bx = pad + s(12) + ed2W + gap
	createControl(0, "BUTTON", "选择主页...", wsChild|wsVisible|wsTabStop|bsPushButton, bx, y+s(25), btn2W, s(28), a.hwnd, cmdSetHomepage, hInstance, a.fontNormal)
	bx += btn2W + gap
	a.btnResetHome = createControl(0, "BUTTON", "恢复默认", wsChild|wsVisible|wsTabStop|bsPushButton, bx, y+s(25), btn2W, s(28), a.hwnd, cmdResetHomepage, hInstance, a.fontNormal)
	y += grp3H + s(10)

	// Group 4: FTP / TFTP 文件服务
	grpFTPH := s(88)
	createControl(0, "BUTTON", "FTP / TFTP 文件服务（共享当前数据目录）", wsChild|wsVisible|bsGroupBox, pad, y, innerW, grpFTPH, a.hwnd, 0, hInstance, a.fontNormal)
	chkW := s(112)
	lblPortW := s(36)
	edPortW := s(56)
	copyBtnW := s(82)
	copyBtnX := pad + innerW - s(12) - copyBtnW
	statusX := pad + s(12) + chkW + s(4) + lblPortW + s(2) + edPortW + s(10)
	statusW := copyBtnX - statusX - gap

	// Row 1: FTP
	a.chkFTP = createControl(0, "BUTTON", "启用 FTP 服务", wsChild|wsVisible|wsTabStop|bsAutoCheckBox,
		pad+s(12), y+s(24), chkW, s(22), a.hwnd, cmdToggleFTP, hInstance, a.fontNormal)
	createControl(0, "STATIC", "端口:", wsChild|wsVisible|ssLeft,
		pad+s(12)+chkW+s(4), y+s(26), lblPortW, s(20), a.hwnd, 0, hInstance, a.fontNormal)
	a.edFTPPort = createControl(wsExClientEdge, "EDIT", "21", wsChild|wsVisible|wsTabStop|esAutoHScroll,
		pad+s(12)+chkW+s(4)+lblPortW+s(2), y+s(23), edPortW, s(24), a.hwnd, 0, hInstance, a.fontNormal)
	a.lblFTPStatus = createControl(0, "STATIC", "未启动", wsChild|wsVisible|ssLeft,
		statusX, y+s(26), statusW, s(20), a.hwnd, 0, hInstance, a.fontNormal)
	a.btnCopyFTP = createControl(0, "BUTTON", "复制地址", wsChild|wsVisible|wsTabStop|bsPushButton,
		copyBtnX, y+s(22), copyBtnW, s(26), a.hwnd, cmdCopyFTPURL, hInstance, a.fontNormal)

	// Row 2: TFTP
	a.chkTFTP = createControl(0, "BUTTON", "启用 TFTP 服务", wsChild|wsVisible|wsTabStop|bsAutoCheckBox,
		pad+s(12), y+s(56), chkW, s(22), a.hwnd, cmdToggleTFTP, hInstance, a.fontNormal)
	createControl(0, "STATIC", "端口:", wsChild|wsVisible|ssLeft,
		pad+s(12)+chkW+s(4), y+s(58), lblPortW, s(20), a.hwnd, 0, hInstance, a.fontNormal)
	a.edTFTPPort = createControl(wsExClientEdge, "EDIT", "69", wsChild|wsVisible|wsTabStop|esAutoHScroll,
		pad+s(12)+chkW+s(4)+lblPortW+s(2), y+s(55), edPortW, s(24), a.hwnd, 0, hInstance, a.fontNormal)
	a.lblTFTPStatus = createControl(0, "STATIC", "未启动", wsChild|wsVisible|ssLeft,
		statusX, y+s(58), statusW, s(20), a.hwnd, 0, hInstance, a.fontNormal)
	a.btnCopyTFTP = createControl(0, "BUTTON", "复制地址", wsChild|wsVisible|wsTabStop|bsPushButton,
		copyBtnX, y+s(54), copyBtnW, s(26), a.hwnd, cmdCopyTFTPURL, hInstance, a.fontNormal)
	y += grpFTPH + s(10)

	// Group 5: 启动与托盘选项
	grp4H := s(68)
	createControl(0, "BUTTON", "启动与托盘选项", wsChild|wsVisible|bsGroupBox, pad, y, innerW, grp4H, a.hwnd, 0, hInstance, a.fontNormal)
	a.chkAutoStart = createControl(0, "BUTTON", "开机自动启动（随 Windows 启动并驻留系统托盘）", wsChild|wsVisible|wsTabStop|bsAutoCheckBox,
		pad+s(14), y+s(22), innerW-s(28), s(20), a.hwnd, cmdToggleAutoRun, hInstance, a.fontNormal)
	a.chkStartMin = createControl(0, "BUTTON", "启动时隐藏主界面，直接最小化到系统托盘", wsChild|wsVisible|wsTabStop|bsAutoCheckBox,
		pad+s(14), y+s(44), innerW-s(28), s(20), a.hwnd, cmdToggleStartMin, hInstance, a.fontNormal)
	y += grp4H + s(10)

	// Group 6: 运行日志
	grp5H := s(116)
	createControl(0, "BUTTON", "运行日志", wsChild|wsVisible|bsGroupBox, pad, y, innerW, grp5H, a.hwnd, 0, hInstance, a.fontNormal)
	a.edLogs = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsVScroll|esMultiline|esReadOnly|esAutoVScroll,
		pad+s(12), y+s(22), innerW-s(24), grp5H-s(32), a.hwnd, 0, hInstance, a.fontMono)
	y += grp5H + s(12)

	// Bottom bar
	btmBtnW := s(108)
	createControl(0, "BUTTON", "最小化到托盘", wsChild|wsVisible|wsTabStop|bsPushButton, pad, y, btmBtnW, s(30), a.hwnd, cmdHideToTray, hInstance, a.fontNormal)
	createControl(0, "BUTTON", "打开日志文件", wsChild|wsVisible|wsTabStop|bsPushButton, pad+btmBtnW+gap, y, btmBtnW, s(30), a.hwnd, cmdOpenLogFile, hInstance, a.fontNormal)
	createControl(0, "BUTTON", "退出服务器", wsChild|wsVisible|wsTabStop|bsPushButton, pad+innerW-btmBtnW, y, btmBtnW, s(30), a.hwnd, cmdExitApp, hInstance, a.fontNormal)

	a.syncControls()
	a.refreshLogView()
}

func desktopWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	a := activeDesktop
	if a != nil && a.wmTaskbarCreated != 0 && uMsg == a.wmTaskbarCreated {
		a.addTrayIcon()
		return 0
	}

	switch uMsg {
	case wmCtlColorStatic:
		if a != nil && a.bgBrush != 0 {
			procSetBkMode.Call(wParam, transparentBkMode)
			procSetTextColor.Call(wParam, 0x00222222)
			return a.bgBrush
		}

	case wmShowExisting:
		if a != nil {
			a.showMainWindow()
		}
		return 0

	case wmRefreshLogs:
		if a != nil {
			a.refreshLogView()
		}
		return 0

	case wmTrayCallback:
		if a == nil {
			return 0
		}
		switch uint32(lParam) {
		case wmLButtonUp, wmLButtonDblClk:
			a.showMainWindow()
		case wmRButtonUp, wmContextMenu:
			a.showContextMenu()
		}
		return 0

	case wmCommand:
		if a == nil {
			return 0
		}
		id := int(wParam & 0xFFFF)
		fromCtrl := lParam != 0
		switch id {
		case cmdShowMain:
			a.showMainWindow()
		case cmdOpenHomepage:
			openShellTarget(a.ctrl.AccessURL)
		case cmdOpenFiles:
			openShellTarget(strings.TrimRight(a.ctrl.AccessURL, "/") + "/files")
		case cmdCopyURL:
			if err := copyToClipboard(a.ctrl.AccessURL); err != nil {
				log.Printf("复制地址到剪贴板失败: %v", err)
			} else {
				log.Printf("已复制访问地址到剪贴板: %s", a.ctrl.AccessURL)
				a.showTrayBalloon("已复制访问地址", a.ctrl.AccessURL)
			}
		case cmdSetDataDir:
			a.handleSelectDataDir()
		case cmdOpenDataDir:
			openShellTarget(a.ctrl.GetRootDir())
		case cmdSetHomepage:
			a.handleSelectHomepage()
		case cmdResetHomepage:
			a.handleResetHomepage()
		case cmdToggleFTP:
			a.handleToggleFTP(fromCtrl)
		case cmdCopyFTPURL:
			if a.ctrl.GetFTPStatus != nil {
				_, _, ftpURL := a.ctrl.GetFTPStatus()
				if err := copyToClipboard(ftpURL); err != nil {
					log.Printf("复制 FTP 地址失败: %v", err)
				} else {
					log.Printf("已复制 FTP 访问地址: %s", ftpURL)
					a.showTrayBalloon("已复制 FTP 地址", ftpURL)
				}
			}
		case cmdToggleTFTP:
			a.handleToggleTFTP(fromCtrl)
		case cmdCopyTFTPURL:
			if a.ctrl.GetTFTPStatus != nil {
				_, _, tftpURL := a.ctrl.GetTFTPStatus()
				if err := copyToClipboard(tftpURL); err != nil {
					log.Printf("复制 TFTP 地址失败: %v", err)
				} else {
					log.Printf("已复制 TFTP 地址: %s", tftpURL)
					a.showTrayBalloon("已复制 TFTP 地址", tftpURL)
				}
			}
		case cmdToggleAutoRun:
			a.handleToggleAutoStart(fromCtrl)
		case cmdToggleStartMin:
			a.handleToggleStartMinimized()
		case cmdHideToTray:
			a.hideMainWindow(true)
		case cmdOpenLogFile:
			if a.ctrl.LogPath != "" {
				openShellTarget(a.ctrl.LogPath)
			}
		case cmdExitApp:
			a.quitting = true
			if a.ctrl.OnQuit != nil {
				a.ctrl.OnQuit()
			}
			procDestroyWindow.Call(hwnd)
		}
		return 0

	case wmClose:
		if a != nil && !a.quitting {
			a.hideMainWindow(true)
			return 0
		}
		procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		if a != nil {
			a.removeTrayIcon()
		}
		procPostQuitMessage.Call(0)
		return 0
	}

	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return ret
}

func runDesktopUI(ctrl *DesktopController, iconData []byte, logHub *uiLogHub) (closeFn func(), err error) {
	readyCh := make(chan error, 1)
	hwndCh := make(chan uintptr, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		enableDPIAwareness()

		// Initialize COM for modern IFileOpenDialog folder picker.
		hrCo, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded|coinitDisableOle1Dde)
		if hrCo == 0 || hrCo == 1 {
			defer procCoUninitialize.Call()
		}

		icc := initCommonControlsExStruct{
			DwSize: uint32(unsafe.Sizeof(initCommonControlsExStruct{})),
			DwICC:  iccWin95Classes | iccStandardClasses,
		}
		procInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))

		hInstance, _, _ := procGetModuleHandleW.Call(0)
		hIcon, tempIconPath := loadTrayIcon(hInstance, iconData)
		hCursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
		bgBrush, _, _ := procCreateSolidBrush.Call(0x00FAF9F8)

		className, _ := syscall.UTF16PtrFromString(mainWindowClassName)
		windowTitle, _ := syscall.UTF16PtrFromString(mainWindowTitle)

		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   syscall.NewCallback(desktopWndProc),
			HInstance:     hInstance,
			HIcon:         hIcon,
			HIconSm:       hIcon,
			HCursor:       hCursor,
			HbrBackground: bgBrush,
			LpszClassName: className,
		}
		ret, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if ret == 0 {
			readyCh <- fmt.Errorf("注册主窗口类失败: %v", callErr)
			return
		}

		style := uint32(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox)
		// Initial creation with placeholder size; adjust to DPI once hwnd is created.
		hwnd, _, callErr := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(className)),
			uintptr(unsafe.Pointer(windowTitle)),
			uintptr(style),
			100, 100, 660, 680,
			0, 0, hInstance, 0,
		)
		if hwnd == 0 {
			readyCh <- fmt.Errorf("创建独立主窗口失败: %v", callErr)
			return
		}

		dpi := getWindowDPI(hwnd)
		clientRect := rect{Right: dpiScale(640, dpi), Bottom: dpiScale(648, dpi)}
		if procAdjustWindowRectExForDpi.Find() == nil {
			procAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&clientRect)), uintptr(style), 0, 0, uintptr(dpi))
		} else {
			procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&clientRect)), uintptr(style), 0, 0)
		}
		winW := clientRect.Right - clientRect.Left
		winH := clientRect.Bottom - clientRect.Top
		scrW, _, _ := procGetSystemMetrics.Call(smCxScreen)
		scrH, _, _ := procGetSystemMetrics.Call(smCyScreen)
		posX := (int32(scrW) - winW) / 2
		posY := (int32(scrH) - winH) / 2
		if posX < 0 {
			posX = 40
		}
		if posY < 0 {
			posY = 40
		}
		procMoveWindow := modUser32.NewProc("MoveWindow")
		procMoveWindow.Call(hwnd, uintptr(posX), uintptr(posY), uintptr(winW), uintptr(winH), 0)

		if hIcon != 0 {
			procSendMessageW.Call(hwnd, wmSetIcon, iconBig, hIcon)
			procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, hIcon)
		}

		taskbarMsgPtr, _ := syscall.UTF16PtrFromString("TaskbarCreated")
		wmTaskbarCreated, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(taskbarMsgPtr)))

		a := &desktopAppState{
			hwnd:             hwnd,
			hIcon:            hIcon,
			tempIconPath:     tempIconPath,
			wmTaskbarCreated: uint32(wmTaskbarCreated),
			ctrl:             ctrl,
			logHub:           logHub,
			bgBrush:          bgBrush,
		}
		a.nid = notifyIconDataW{
			CbSize:           uint32(unsafe.Sizeof(notifyIconDataW{})),
			HWnd:             hwnd,
			UID:              1,
			UFlags:           nifMessage | nifIcon | nifTip,
			UCallbackMessage: wmTrayCallback,
			HIcon:            hIcon,
		}
		tip := fmt.Sprintf("mini_web文件服务器 (%s)", ctrl.AccessURL)
		tipUTF16, _ := syscall.UTF16FromString(tip)
		copy(a.nid.SzTip[:len(a.nid.SzTip)-1], tipUTF16)

		activeDesktop = a
		a.buildMainWindowControls(hInstance)
		a.addTrayIcon()

		if logHub != nil {
			logHub.SetListener(func() {
				procPostMessageW.Call(hwnd, wmRefreshLogs, 0, 0)
			})
		}

		if !ctrl.StartMinimized {
			procShowWindow.Call(hwnd, swShowNormal)
			procUpdateWindow.Call(hwnd)
		}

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

		if logHub != nil {
			logHub.SetListener(nil)
		}
		a.removeTrayIcon()
		if a.fontTitle != 0 {
			procDeleteObject.Call(a.fontTitle)
		}
		if a.fontNormal != 0 {
			procDeleteObject.Call(a.fontNormal)
		}
		if a.fontMono != 0 {
			procDeleteObject.Call(a.fontMono)
		}
		if a.bgBrush != 0 {
			procDeleteObject.Call(a.bgBrush)
		}
		if a.hIcon != 0 {
			procDestroyIcon.Call(a.hIcon)
		}
		if a.tempIconPath != "" {
			_ = os.Remove(a.tempIconPath)
		}
		activeDesktop = nil
	}()

	if err := <-readyCh; err != nil {
		return func() {}, err
	}
	hwnd := <-hwndCh
	return func() {
		if activeDesktop != nil {
			activeDesktop.quitting = true
		}
		procPostMessageW.Call(hwnd, wmDestroy, 0, 0)
	}, nil
}
