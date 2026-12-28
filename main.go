package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

//go:embed appicon.ico
var appIconData []byte

type DesktopController struct {
	ListenAddr        string
	AccessURL         string
	LANURLs           []string
	LogPath           string
	ChunkMB           int
	ReadOnly          bool
	AllowDelete       bool
	StartMinimized    bool
	FTPAuthEnabled    bool
	GetRootDir        func() string
	SetRootDir        func(string) error
	GetHomepage       func() string
	SetHomepage       func(string) error
	GetStartMinimized func() bool
	SetStartMinimized func(bool) error
	GetFTPStatus      func() (running bool, addr string, accessURL string)
	SetFTPEnabled     func(enable bool, addr string) error
	GetTFTPStatus     func() (running bool, addr string, accessURL string)
	SetTFTPEnabled    func(enable bool, addr string) error
	OnQuit            func()
}

type uiLogHub struct {
	mu       sync.Mutex
	lines    []string
	maxLines int
	onAppend func()
}

func newUILogHub(maxLines int) *uiLogHub {
	return &uiLogHub{
		lines:    make([]string, 0, maxLines),
		maxLines: maxLines,
	}
}

func (h *uiLogHub) Write(p []byte) (int, error) {
	text := strings.ReplaceAll(string(p), "\r\n", "\n")
	parts := strings.Split(strings.TrimRight(text, "\n"), "\n")

	h.mu.Lock()
	for _, line := range parts {
		if line == "" {
			continue
		}
		h.lines = append(h.lines, line)
	}
	if len(h.lines) > h.maxLines {
		h.lines = append([]string(nil), h.lines[len(h.lines)-h.maxLines:]...)
	}
	cb := h.onAppend
	h.mu.Unlock()

	if cb != nil {
		cb()
	}
	return len(p), nil
}

func (h *uiLogHub) SetListener(cb func()) {
	h.mu.Lock()
	h.onAppend = cb
	h.mu.Unlock()
}

func (h *uiLogHub) SnapshotCRLF() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.lines, "\r\n")
}

func localAccessURL(listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "http://" + listenAddr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return "http://127.0.0.1:" + port
	}
	if strings.Contains(host, ":") {
		return fmt.Sprintf("http://[%s]:%s", host, port)
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}

func collectLANURLs(listenAddr string) []string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return nil
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		return nil
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var urls []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				urls = append(urls, fmt.Sprintf("http://%s:%s", ip4.String(), port))
			}
		}
	}
	return urls
}

func resolveAppBaseDir() string {
	if exePath, err := os.Executable(); err == nil {
		exeDir := filepath.Clean(filepath.Dir(exePath))
		// When launched via "go run", the binary lives under a go-build temp directory;
		// fall back to working directory in that case.
		sep := string(os.PathSeparator)
		if !strings.Contains(strings.ToLower(exeDir), sep+"go-build") {
			return exeDir
		}
	}
	if wd, err := os.Getwd(); err == nil {
		return filepath.Clean(wd)
	}
	return "."
}

func printAccessURLs(listenAddr string) {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		log.Printf("监听地址: http://%s", listenAddr)
		return
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		log.Printf("本机访问地址: http://127.0.0.1:%s", port)
		for _, u := range collectLANURLs(listenAddr) {
			log.Printf("局域网访问地址: %s", u)
		}
	} else {
		log.Printf("访问地址: http://%s:%s", host, port)
	}
}

func main() {
	baseDir := resolveAppBaseDir()
	configPath := filepath.Join(baseDir, "config.json")
	cfg := loadAppConfig(configPath)

	defaultDir := filepath.Join(baseDir, "www")
	if strings.TrimSpace(cfg.DataDir) != "" {
		defaultDir = cfg.DataDir
	}
	defaultAddr := ":8080"
	if strings.TrimSpace(cfg.ListenAddr) != "" {
		defaultAddr = cfg.ListenAddr
	}
	defaultHomepage := strings.TrimSpace(cfg.Homepage)
	defaultTempDir := filepath.Join(baseDir, "uploads_tmp")
	defaultFTPAddr := ":21"
	if strings.TrimSpace(cfg.FTPAddr) != "" {
		defaultFTPAddr = cfg.FTPAddr
	}
	defaultTFTPAddr := ":69"
	if strings.TrimSpace(cfg.TFTPAddr) != "" {
		defaultTFTPAddr = cfg.TFTPAddr
	}

	dirFlag := flag.String("dir", defaultDir, "共享数据根目录路径（默认：<软件目录>/www）")
	addrFlag := flag.String("addr", defaultAddr, "HTTP 监听地址（默认 :8080 监听所有网卡 IP 的 8080 端口）")
	homepageFlag := flag.String("homepage", defaultHomepage, "自定义主页 HTML 文件路径或 URL（留空使用默认内置文件管理页面）")
	tempDirFlag := flag.String("temp-dir", defaultTempDir, "断点续传临时目录（默认：<软件目录>/uploads_tmp）")
	chunkMBFlag := flag.Int("chunk-mb", 8, "默认上传分片大小 (MB，默认 8，范围 1-64)")
	ttlFlag := flag.Duration("upload-ttl", 168*time.Hour, "未完成上传临时文件保留时长 (如 168h=7天，0=不自动清理)")
	readOnlyFlag := flag.Bool("read-only", false, "只读模式（仅允许浏览与断点续传下载）")
	allowDeleteFlag := flag.Bool("allow-delete", false, "允许通过网页/FTP 删除文件或空文件夹")
	authFlag := flag.String("auth", "", "可选 HTTP Basic 认证 (格式: 用户名:密码)")
	ftpFlag := flag.Bool("ftp", cfg.FTPEnabled, "启用 FTP 文件服务（共享当前数据目录）")
	ftpAddrFlag := flag.String("ftp-addr", defaultFTPAddr, "FTP 监听地址（默认 :21）")
	ftpAuthFlag := flag.String("ftp-auth", cfg.FTPAuth, "可选 FTP 登录认证 (格式: 用户名:密码，留空允许匿名登录)")
	ftpPasvPortsFlag := flag.String("ftp-pasv-ports", "", "可选 FTP 被动模式端口范围 (如 50000-50100，留空自动分配)")
	ftpPublicIPFlag := flag.String("ftp-public-ip", "", "可选 FTP 被动模式对外宣告 IPv4 地址 (NAT 场景使用)")
	tftpFlag := flag.Bool("tftp", cfg.TFTPEnabled, "启用 TFTP 文件服务（共享当前数据目录）")
	tftpAddrFlag := flag.String("tftp-addr", defaultTFTPAddr, "TFTP UDP 监听地址（默认 :69）")
	noTrayFlag := flag.Bool("no-tray", false, "禁用桌面窗口与系统托盘（纯命令行运行）")
	minimizedFlag := flag.Bool("minimized", cfg.StartMinimized, "启动时隐藏主界面，直接最小化到系统托盘")
	autoStartFlag := flag.String("autostart", "", "管理 Windows 开机自启动：on / off / status")
	logFileFlag := flag.String("log-file", "", "日志文件路径（默认写入 <软件目录>/server.log）")
	flag.Parse()

	if *autoStartFlag != "" {
		switch strings.ToLower(strings.TrimSpace(*autoStartFlag)) {
		case "on", "enable", "true", "1":
			if err := setAutoStartEnabled(true); err != nil {
				log.Fatalf("开启开机自启动失败: %v", err)
			}
			log.Println("已开启开机自启动")
		case "off", "disable", "false", "0":
			if err := setAutoStartEnabled(false); err != nil {
				log.Fatalf("关闭开机自启动失败: %v", err)
			}
			log.Println("已关闭开机自启动")
		case "status":
			if isAutoStartEnabled() {
				fmt.Println("开机自启动状态: 已开启")
			} else {
				fmt.Println("开机自启动状态: 未开启")
			}
		default:
			log.Fatalf("无效的 -autostart 参数: %s（可选: on / off / status）", *autoStartFlag)
		}
		return
	}

	// If another desktop instance is already running, focus its main window and exit.
	if !*noTrayFlag && focusExistingInstance() {
		return
	}

	logPath := strings.TrimSpace(*logFileFlag)
	if logPath == "" {
		logPath = filepath.Join(baseDir, "server.log")
	}
	logHub := newUILogHub(200)
	var writers []io.Writer
	writers = append(writers, logHub)
	if isConsoleAttached() {
		writers = append(writers, os.Stderr)
	}
	if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
		defer lf.Close()
		writers = append(writers, lf)
	}
	log.SetOutput(io.MultiWriter(writers...))
	log.SetFlags(log.Ldate | log.Ltime)

	fatalExit := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		log.Println(msg)
		if !*noTrayFlag && !isConsoleAttached() {
			showFatalErrorDialog("mini_web文件服务器 - 启动失败", msg)
		}
		os.Exit(1)
	}

	dirExplicit := false
	ftpExplicit := false
	tftpExplicit := false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "dir":
			dirExplicit = true
		case "ftp":
			ftpExplicit = true
		case "tftp":
			tftpExplicit = true
		}
	})

	if _, _, err := net.SplitHostPort(*addrFlag); err != nil {
		fatalExit("监听地址格式无效 (%s)，请使用如 :8080 或 0.0.0.0:8080 的格式", *addrFlag)
	}

	if *authFlag != "" {
		parts := strings.SplitN(*authFlag, ":", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			fatalExit("-auth 参数格式错误，请使用 用户名:密码")
		}
	}

	if strings.TrimSpace(*ftpAuthFlag) != "" {
		parts := strings.SplitN(strings.TrimSpace(*ftpAuthFlag), ":", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			fatalExit("-ftp-auth 参数格式错误，请使用 用户名:密码")
		}
	}

	pasvMinPort, pasvMaxPort, err := parsePortRange(*ftpPasvPortsFlag)
	if err != nil {
		fatalExit("-ftp-pasv-ports 参数无效: %v", err)
	}

	ftpAddrNorm := normalizeListenAddr(*ftpAddrFlag, ":21")
	if _, _, err := net.SplitHostPort(ftpAddrNorm); err != nil {
		fatalExit("FTP 监听地址格式无效 (%s)，请使用如 :21 或 0.0.0.0:2121 的格式", *ftpAddrFlag)
	}
	tftpAddrNorm := normalizeListenAddr(*tftpAddrFlag, ":69")
	if _, _, err := net.SplitHostPort(tftpAddrNorm); err != nil {
		fatalExit("TFTP 监听地址格式无效 (%s)，请使用如 :69 或 0.0.0.0:6969 的格式", *tftpAddrFlag)
	}

	rootAbs, err := filepath.Abs(*dirFlag)
	if err != nil {
		fatalExit("解析共享目录失败: %v", err)
	}
	rootAbs = filepath.Clean(rootAbs)

	info, err := os.Stat(rootAbs)
	if err != nil {
		if !dirExplicit && os.IsNotExist(err) {
			if mkErr := os.MkdirAll(rootAbs, 0755); mkErr != nil {
				// Fall back to default <baseDir>/www if saved config directory no longer exists.
				fallback := filepath.Join(baseDir, "www")
				if fbErr := os.MkdirAll(fallback, 0755); fbErr != nil {
					fatalExit("自动创建默认数据目录失败 (%s): %v", fallback, fbErr)
				}
				log.Printf("原配置目录不可用 (%s)，已回退到默认目录: %s", rootAbs, fallback)
				rootAbs = fallback
			} else {
				log.Printf("已自动创建数据目录: %s", rootAbs)
			}
		} else {
			fatalExit("共享目录不存在或无法访问: %s (%v)", rootAbs, err)
		}
	} else if !info.IsDir() {
		fatalExit("共享路径不是有效目录: %s", rootAbs)
	}

	tempAbs, err := filepath.Abs(*tempDirFlag)
	if err != nil {
		fatalExit("解析临时目录失败: %v", err)
	}
	tempAbs = filepath.Clean(tempAbs)

	if isWithinRoot(tempAbs, rootAbs) {
		fatalExit("共享数据目录 (%s) 不能与断点临时目录 (%s) 相同或位于其内部", rootAbs, tempAbs)
	}

	if !*readOnlyFlag {
		if tInfo, statErr := os.Stat(tempAbs); os.IsNotExist(statErr) {
			if mkErr := os.MkdirAll(tempAbs, 0755); mkErr != nil {
				fatalExit("自动创建断点临时目录失败 (%s): %v", tempAbs, mkErr)
			}
			log.Printf("已自动创建断点临时目录: %s", tempAbs)
		} else if statErr != nil {
			fatalExit("无法访问断点临时目录 (%s): %v", tempAbs, statErr)
		} else if !tInfo.IsDir() {
			fatalExit("断点临时路径不是有效目录: %s", tempAbs)
		}
	}

	chunkMB := *chunkMBFlag
	if chunkMB < 1 {
		chunkMB = 1
	} else if chunkMB > 64 {
		chunkMB = 64
	}
	chunkSize := int64(chunkMB) * 1024 * 1024

	indexHTML, err := webFS.ReadFile("web/index.html")
	if err != nil {
		fatalExit("读取内置前端页面失败: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	uploadMgr := NewUploadManager(rootAbs, tempAbs, chunkSize, *ttlFlag, *readOnlyFlag)
	if !*readOnlyFlag {
		uploadMgr.StartCleanupLoop(ctx)
	}

	srv := &Server{
		rootAbs:     rootAbs,
		indexHTML:   indexHTML,
		appIcon:     appIconData,
		tempAbs:     tempAbs,
		chunkSize:   chunkSize,
		readOnly:    *readOnlyFlag,
		allowDelete: *allowDeleteFlag,
		basicAuth:   *authFlag,
		uploads:     uploadMgr,
	}

	if strings.TrimSpace(*homepageFlag) != "" {
		if err := srv.SetHomepage(*homepageFlag); err != nil {
			log.Printf("加载自定义主页失败，已回退到默认主页: %v", err)
		}
	}

	ftpSrv := NewFTPServer(FTPOptions{
		Auth:        strings.TrimSpace(*ftpAuthFlag),
		PublicIP:    strings.TrimSpace(*ftpPublicIPFlag),
		PasvMinPort: pasvMinPort,
		PasvMaxPort: pasvMaxPort,
		ReadOnly:    *readOnlyFlag,
		AllowDelete: *allowDeleteFlag,
		TempAbs:     tempAbs,
		GetRootDir:  srv.GetRootAbs,
	})
	tftpSrv := NewTFTPServer(TFTPOptions{
		ReadOnly:   *readOnlyFlag,
		TempAbs:    tempAbs,
		GetRootDir: srv.GetRootAbs,
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/", srv.handleRoot)
	mux.HandleFunc("/api/list", srv.handleList)
	mux.HandleFunc("/api/download", srv.handleDownload)
	mux.HandleFunc("/api/mkdir", srv.handleMkdir)
	mux.HandleFunc("/api/delete", srv.handleDelete)
	mux.HandleFunc("/api/upload/init", srv.uploads.handleInit)
	mux.HandleFunc("/api/upload/status", srv.uploads.handleStatus)
	mux.HandleFunc("/api/upload/chunk", srv.uploads.handleChunk)
	mux.HandleFunc("/api/upload/complete", srv.uploads.handleComplete)
	mux.HandleFunc("/api/upload/cancel", srv.uploads.handleCancel)
	mux.HandleFunc("/api/upload/pending", srv.uploads.handlePending)

	ln, err := net.Listen("tcp", *addrFlag)
	if err != nil {
		fatalExit("无法监听 %s：%v\n请检查端口是否已被其他程序占用。", *addrFlag, err)
	}

	httpSrv := &http.Server{
		Addr:              *addrFlag,
		Handler:           srv.withAuth(mux),
		ReadHeaderTimeout: 30 * time.Second,
		// Must remain 0 so multi-GB resumable uploads/downloads are never killed mid-transfer.
		ReadTimeout:  0,
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}

	var cfgMu sync.Mutex
	cfg.DataDir = srv.GetRootAbs()
	cfg.Homepage = srv.GetHomepage()
	cfg.ListenAddr = *addrFlag
	cfg.FTPAddr = ftpAddrNorm
	cfg.FTPAuth = strings.TrimSpace(*ftpAuthFlag)
	cfg.TFTPAddr = tftpAddrNorm

	persistConfig := func() error {
		cfgMu.Lock()
		snapshot := cfg
		cfgMu.Unlock()
		return saveAppConfig(configPath, snapshot)
	}

	setFTPEnabled := func(enable bool, addr string, save bool) error {
		targetAddr := normalizeListenAddr(addr, ftpAddrNorm)
		if !enable {
			ftpSrv.Stop()
			cfgMu.Lock()
			cfg.FTPEnabled = false
			if strings.TrimSpace(addr) != "" {
				cfg.FTPAddr = targetAddr
			}
			cfgMu.Unlock()
			if save {
				if err := persistConfig(); err != nil {
					log.Printf("保存 FTP 配置失败: %v", err)
				}
			}
			log.Printf("[FTP] 服务已停止")
			return nil
		}

		// Restart if already running on a different address.
		if running, curAddr, _ := ftpSrv.Status(); running {
			if curAddr == targetAddr {
				return nil
			}
			ftpSrv.Stop()
		}
		if err := ftpSrv.Start(targetAddr); err != nil {
			return err
		}
		cfgMu.Lock()
		cfg.FTPEnabled = true
		cfg.FTPAddr = targetAddr
		cfgMu.Unlock()
		if save {
			if err := persistConfig(); err != nil {
				log.Printf("保存 FTP 配置失败: %v", err)
			}
		}
		authDesc := "匿名登录"
		if strings.TrimSpace(*ftpAuthFlag) != "" {
			authDesc = "账号密码认证"
		}
		log.Printf("[FTP] 服务已启动 | 监听: %s | 认证: %s | 访问: %s", targetAddr, authDesc, localSchemeURL("ftp", targetAddr))
		for _, u := range collectLANSchemeURLs("ftp", targetAddr) {
			log.Printf("[FTP] 局域网访问地址: %s", u)
		}
		return nil
	}

	setTFTPEnabled := func(enable bool, addr string, save bool) error {
		targetAddr := normalizeListenAddr(addr, tftpAddrNorm)
		if !enable {
			tftpSrv.Stop()
			cfgMu.Lock()
			cfg.TFTPEnabled = false
			if strings.TrimSpace(addr) != "" {
				cfg.TFTPAddr = targetAddr
			}
			cfgMu.Unlock()
			if save {
				if err := persistConfig(); err != nil {
					log.Printf("保存 TFTP 配置失败: %v", err)
				}
			}
			log.Printf("[TFTP] 服务已停止")
			return nil
		}

		if running, curAddr, _ := tftpSrv.Status(); running {
			if curAddr == targetAddr {
				return nil
			}
			tftpSrv.Stop()
		}
		if err := tftpSrv.Start(targetAddr); err != nil {
			return err
		}
		cfgMu.Lock()
		cfg.TFTPEnabled = true
		cfg.TFTPAddr = targetAddr
		cfgMu.Unlock()
		if save {
			if err := persistConfig(); err != nil {
				log.Printf("保存 TFTP 配置失败: %v", err)
			}
		}
		log.Printf("[TFTP] 服务已启动 | 监听 UDP: %s | 访问: %s", targetAddr, localSchemeURL("tftp", targetAddr))
		for _, u := range collectLANSchemeURLs("tftp", targetAddr) {
			log.Printf("[TFTP] 局域网地址: %s", u)
		}
		return nil
	}

	log.Printf("服务已启动 | 监听: %s | 分片: %d MB", *addrFlag, chunkMB)
	log.Printf("共享数据目录: %s", srv.GetRootAbs())
	if hp := srv.GetHomepage(); hp != "" {
		log.Printf("当前主页: %s", hp)
	} else {
		log.Printf("当前主页: 默认内置文件管理页面")
	}
	printAccessURLs(*addrFlag)

	if *ftpFlag {
		if err := setFTPEnabled(true, ftpAddrNorm, false); err != nil {
			if ftpExplicit {
				_ = ln.Close()
				fatalExit("启动 FTP 服务失败：%v", err)
			}
			log.Printf("[FTP] 自动启动失败（可在主界面修改端口后重新开启）: %v", err)
		}
	}
	if *tftpFlag {
		if err := setTFTPEnabled(true, tftpAddrNorm, false); err != nil {
			if tftpExplicit {
				ftpSrv.Stop()
				_ = ln.Close()
				fatalExit("启动 TFTP 服务失败：%v", err)
			}
			log.Printf("[TFTP] 自动启动失败（可在主界面修改端口后重新开启）: %v", err)
		}
	}

	if !*noTrayFlag {
		ctrl := &DesktopController{
			ListenAddr:     *addrFlag,
			AccessURL:      localAccessURL(*addrFlag),
			LANURLs:        collectLANURLs(*addrFlag),
			LogPath:        logPath,
			ChunkMB:        chunkMB,
			ReadOnly:       *readOnlyFlag,
			AllowDelete:    *allowDeleteFlag,
			StartMinimized: *minimizedFlag,
			FTPAuthEnabled: strings.TrimSpace(*ftpAuthFlag) != "",
			GetRootDir:     srv.GetRootAbs,
			SetRootDir: func(newDir string) error {
				if err := srv.SetRootAbs(newDir); err != nil {
					return err
				}
				cfgMu.Lock()
				cfg.DataDir = srv.GetRootAbs()
				cfgMu.Unlock()
				if err := persistConfig(); err != nil {
					log.Printf("保存数据目录配置失败: %v", err)
				}
				log.Printf("已切换共享数据目录: %s", srv.GetRootAbs())
				return nil
			},
			GetHomepage: srv.GetHomepage,
			SetHomepage: func(hp string) error {
				if err := srv.SetHomepage(hp); err != nil {
					return err
				}
				cfgMu.Lock()
				cfg.Homepage = srv.GetHomepage()
				cfgMu.Unlock()
				if err := persistConfig(); err != nil {
					log.Printf("保存主页配置失败: %v", err)
				}
				if cur := srv.GetHomepage(); cur == "" {
					log.Printf("已恢复默认内置文件管理主页")
				} else {
					log.Printf("已设置自定义主页: %s", cur)
				}
				return nil
			},
			GetStartMinimized: func() bool {
				cfgMu.Lock()
				defer cfgMu.Unlock()
				return cfg.StartMinimized
			},
			SetStartMinimized: func(v bool) error {
				cfgMu.Lock()
				cfg.StartMinimized = v
				cfgMu.Unlock()
				if err := persistConfig(); err != nil {
					return err
				}
				if v {
					log.Printf("已开启：启动时直接最小化到系统托盘")
				} else {
					log.Printf("已关闭：启动时显示主界面窗口")
				}
				return nil
			},
			GetFTPStatus: func() (bool, string, string) {
				running, curAddr, _ := ftpSrv.Status()
				if curAddr == "" {
					cfgMu.Lock()
					curAddr = cfg.FTPAddr
					cfgMu.Unlock()
				}
				if curAddr == "" {
					curAddr = ftpAddrNorm
				}
				url := localSchemeURL("ftp", curAddr)
				if lans := collectLANSchemeURLs("ftp", curAddr); len(lans) > 0 {
					url = lans[0]
				}
				return running, curAddr, url
			},
			SetFTPEnabled: func(enable bool, addr string) error {
				return setFTPEnabled(enable, addr, true)
			},
			GetTFTPStatus: func() (bool, string, string) {
				running, curAddr, _ := tftpSrv.Status()
				if curAddr == "" {
					cfgMu.Lock()
					curAddr = cfg.TFTPAddr
					cfgMu.Unlock()
				}
				if curAddr == "" {
					curAddr = tftpAddrNorm
				}
				url := localSchemeURL("tftp", curAddr)
				if lans := collectLANSchemeURLs("tftp", curAddr); len(lans) > 0 {
					url = lans[0]
				}
				return running, curAddr, url
			},
			SetTFTPEnabled: func(enable bool, addr string) error {
				return setTFTPEnabled(enable, addr, true)
			},
			OnQuit: stop,
		}

		closeUI, uiErr := runDesktopUI(ctrl, appIconData, logHub)
		if uiErr != nil {
			log.Printf("启动桌面窗口/系统托盘失败（服务将继续后台运行）: %v", uiErr)
		} else {
			defer closeUI()
		}
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		ftpSrv.Stop()
		tftpSrv.Stop()
		fatalExit("服务器运行异常退出: %v", err)
	case <-ctx.Done():
		log.Println("正在安全关闭服务器...")
		ftpSrv.Stop()
		tftpSrv.Stop()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			log.Printf("关闭时出现异常: %v", err)
		}
		log.Println("服务器已退出")
	}
}
