package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed web/index.html
var webFS embed.FS

//go:embed appicon.ico
var appIconData []byte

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
	fmt.Println("============================================================")
	if host == "" || host == "0.0.0.0" || host == "::" {
		if host == "0.0.0.0" {
			fmt.Printf("  监听范围:       所有 IPv4 网卡 (0.0.0.0:%s)\n", port)
		} else {
			fmt.Printf("  监听范围:       所有网卡 IP (IPv4/IPv6，端口 %s)\n", port)
		}
		fmt.Printf("  本机访问地址:   http://127.0.0.1:%s\n", port)
		ifaces, err := net.Interfaces()
		if err == nil {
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
						fmt.Printf("  局域网访问地址: http://%s:%s (%s)\n", ip4.String(), port, iface.Name)
					}
				}
			}
		}
	} else {
		fmt.Printf("  访问地址: http://%s:%s\n", host, port)
	}
	fmt.Println("============================================================")
}

func main() {
	baseDir := resolveAppBaseDir()
	defaultDir := filepath.Join(baseDir, "www")
	defaultTempDir := filepath.Join(baseDir, "uploads_tmp")

	dirFlag := flag.String("dir", defaultDir, "共享数据根目录路径（默认：<软件目录>/www）")
	addrFlag := flag.String("addr", ":8080", "HTTP 监听地址（默认 :8080 监听所有网卡 IP 的 8080 端口）")
	tempDirFlag := flag.String("temp-dir", defaultTempDir, "断点续传临时目录（默认：<软件目录>/uploads_tmp）")
	chunkMBFlag := flag.Int("chunk-mb", 8, "默认上传分片大小 (MB，默认 8，范围 1-64)")
	ttlFlag := flag.Duration("upload-ttl", 168*time.Hour, "未完成上传临时文件保留时长 (如 168h=7天，0=不自动清理)")
	readOnlyFlag := flag.Bool("read-only", false, "只读模式（仅允许浏览与断点续传下载）")
	allowDeleteFlag := flag.Bool("allow-delete", false, "允许通过网页删除文件或空文件夹")
	authFlag := flag.String("auth", "", "可选 HTTP Basic 认证 (格式: 用户名:密码)")
	noTrayFlag := flag.Bool("no-tray", false, "禁用系统托盘图标（纯命令行运行）")
	autoStartFlag := flag.String("autostart", "", "管理 Windows 开机自启动：on / off / status")
	logFileFlag := flag.String("log-file", "", "日志文件路径（无黑框后台运行时默认写入 <软件目录>/server.log）")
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

	logPath := strings.TrimSpace(*logFileFlag)
	if logPath == "" && !isConsoleAttached() {
		logPath = filepath.Join(baseDir, "server.log")
	}
	if logPath != "" {
		if lf, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			defer lf.Close()
			log.SetOutput(lf)
		}
	}

	dirExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "dir" {
			dirExplicit = true
		}
	})

	if _, _, err := net.SplitHostPort(*addrFlag); err != nil {
		log.Fatalf("监听地址格式无效 (%s)，请使用如 :8080 或 0.0.0.0:8080 的格式", *addrFlag)
	}

	if *authFlag != "" {
		parts := strings.SplitN(*authFlag, ":", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			log.Fatal("-auth 参数格式错误，请使用 用户名:密码")
		}
	}

	rootAbs, err := filepath.Abs(*dirFlag)
	if err != nil {
		log.Fatalf("解析共享目录失败: %v", err)
	}
	rootAbs = filepath.Clean(rootAbs)

	info, err := os.Stat(rootAbs)
	if err != nil {
		if !dirExplicit && os.IsNotExist(err) {
			if mkErr := os.MkdirAll(rootAbs, 0755); mkErr != nil {
				log.Fatalf("自动创建默认数据目录失败 (%s): %v", rootAbs, mkErr)
			}
			log.Printf("已自动创建默认数据目录: %s", rootAbs)
		} else {
			log.Fatalf("共享目录不存在或无法访问: %s (%v)", rootAbs, err)
		}
	} else if !info.IsDir() {
		log.Fatalf("共享路径不是有效目录: %s", rootAbs)
	}

	tempAbs, err := filepath.Abs(*tempDirFlag)
	if err != nil {
		log.Fatalf("解析临时目录失败: %v", err)
	}
	tempAbs = filepath.Clean(tempAbs)

	if isWithinRoot(tempAbs, rootAbs) {
		log.Fatalf("共享数据目录 (%s) 不能与断点临时目录 (%s) 相同或位于其内部", rootAbs, tempAbs)
	}

	if !*readOnlyFlag {
		if tInfo, statErr := os.Stat(tempAbs); os.IsNotExist(statErr) {
			if mkErr := os.MkdirAll(tempAbs, 0755); mkErr != nil {
				log.Fatalf("自动创建断点临时目录失败 (%s): %v", tempAbs, mkErr)
			}
			log.Printf("已自动创建断点临时目录: %s", tempAbs)
		} else if statErr != nil {
			log.Fatalf("无法访问断点临时目录 (%s): %v", tempAbs, statErr)
		} else if !tInfo.IsDir() {
			log.Fatalf("断点临时路径不是有效目录: %s", tempAbs)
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
		log.Fatalf("读取内置前端页面失败: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	uploadMgr := NewUploadManager(rootAbs, tempAbs, chunkSize, *ttlFlag, *readOnlyFlag)
	if !*readOnlyFlag {
		uploadMgr.StartCleanupLoop(ctx)
	}

	srv := &Server{
		rootAbs:     rootAbs,
		tempAbs:     tempAbs,
		chunkSize:   chunkSize,
		readOnly:    *readOnlyFlag,
		allowDelete: *allowDeleteFlag,
		basicAuth:   *authFlag,
		uploads:     uploadMgr,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(indexHTML)
	})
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

	httpSrv := &http.Server{
		Addr:              *addrFlag,
		Handler:           srv.withAuth(mux),
		ReadHeaderTimeout: 30 * time.Second,
		// Must remain 0 so multi-GB resumable uploads/downloads are never killed mid-transfer.
		ReadTimeout:  0,
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}

	log.Printf("共享数据目录: %s", rootAbs)
	log.Printf("断点临时目录: %s", tempAbs)
	log.Printf("上传分片大小: %d MB | 只读模式: %v | 允许删除: %v", chunkMB, *readOnlyFlag, *allowDeleteFlag)
	if *authFlag != "" {
		log.Printf("已启用 HTTP Basic 认证")
	}
	printAccessURLs(*addrFlag)
	log.Printf("按 Ctrl+C 可安全退出服务器")

	if !*noTrayFlag {
		closeTray, trayErr := runSystemTray(localAccessURL(*addrFlag), rootAbs, appIconData, stop)
		if trayErr != nil {
			log.Printf("启动系统托盘失败（服务将继续后台运行）: %v", trayErr)
		} else {
			defer closeTray()
			log.Printf("已启动系统托盘图标")
		}
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		log.Fatalf("服务器启动失败: %v", err)
	case <-ctx.Done():
		log.Println("正在安全关闭服务器...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			log.Printf("关闭时出现异常: %v", err)
		}
		log.Println("服务器已退出")
	}
}
