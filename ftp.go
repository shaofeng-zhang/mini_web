package main

import (
	"bufio"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FTPServer implements a lightweight, pure-stdlib RFC 959/2389/2428/3659 FTP server
// sharing the same live root directory and security checks as the HTTP file server.
type FTPServer struct {
	mu          sync.Mutex
	addr        string
	auth        string // optional "user:pass"; empty allows anonymous login
	publicIP    string // optional advertised PASV IPv4
	pasvMinPort int
	pasvMaxPort int
	readOnly    bool
	allowDelete bool
	tempAbs     string
	getRootDir  func() string

	ln      net.Listener
	running bool
	conns   map[net.Conn]struct{}
	wg      sync.WaitGroup
}

type FTPOptions struct {
	Auth        string
	PublicIP    string
	PasvMinPort int
	PasvMaxPort int
	ReadOnly    bool
	AllowDelete bool
	TempAbs     string
	GetRootDir  func() string
}

func NewFTPServer(opts FTPOptions) *FTPServer {
	return &FTPServer{
		auth:        strings.TrimSpace(opts.Auth),
		publicIP:    strings.TrimSpace(opts.PublicIP),
		pasvMinPort: opts.PasvMinPort,
		pasvMaxPort: opts.PasvMaxPort,
		readOnly:    opts.ReadOnly,
		allowDelete: opts.AllowDelete,
		tempAbs:     opts.TempAbs,
		getRootDir:  opts.GetRootDir,
		conns:       make(map[net.Conn]struct{}),
	}
}

func parsePortRange(spec string) (int, int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return 0, 0, nil
	}
	parts := strings.Split(spec, "-")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("端口范围格式无效 (%s)，请使用如 50000-50100", spec)
	}
	minP, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	maxP, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || minP < 1 || maxP > 65535 || minP > maxP {
		return 0, 0, fmt.Errorf("端口范围无效 (%s)，必须在 1-65535 且起始端口不大于结束端口", spec)
	}
	return minP, maxP, nil
}

func (s *FTPServer) Start(listenAddr string) error {
	listenAddr = normalizeListenAddr(listenAddr, ":21")
	if _, _, err := net.SplitHostPort(listenAddr); err != nil {
		return fmt.Errorf("FTP 监听地址格式无效 (%s): %w", listenAddr, err)
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("FTP 无法监听 %s: %w", listenAddr, err)
	}
	s.ln = ln
	s.addr = listenAddr
	s.running = true
	s.mu.Unlock()

	s.wg.Add(1)
	go s.acceptLoop(ln)
	return nil
}

func (s *FTPServer) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	ln := s.ln
	s.ln = nil
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	s.wg.Wait()
}

func (s *FTPServer) Status() (running bool, addr string, boundAddr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln != nil {
		boundAddr = s.ln.Addr().String()
	}
	return s.running, s.addr, boundAddr
}

func (s *FTPServer) acceptLoop(ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			stillRunning := s.running
			s.mu.Unlock()
			if !stillRunning {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		s.mu.Lock()
		if !s.running {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.conns, c)
				s.mu.Unlock()
				_ = c.Close()
			}()
			sess := &ftpSession{
				srv:  s,
				conn: c,
				r:    bufio.NewReaderSize(c, 8192),
				w:    bufio.NewWriterSize(c, 8192),
				cwd:  "/",
			}
			sess.serve()
		}(conn)
	}
}

func (s *FTPServer) checkAuth(user, pass string) bool {
	if s.auth == "" {
		return true
	}
	parts := strings.SplitN(s.auth, ":", 2)
	if len(parts) != 2 {
		return false
	}
	uOK := subtle.ConstantTimeCompare([]byte(user), []byte(parts[0])) == 1
	pOK := subtle.ConstantTimeCompare([]byte(pass), []byte(parts[1])) == 1
	return uOK && pOK
}

type ftpSession struct {
	srv        *FTPServer
	conn       net.Conn
	r          *bufio.Reader
	w          *bufio.Writer
	user       string
	authed     bool
	cwd        string // always starts with "/"
	restOffset int64
	renameFrom string

	// Passive or active data connection state
	pasvLn   net.Listener
	portAddr string
}

func (c *ftpSession) closeDataState() {
	if c.pasvLn != nil {
		_ = c.pasvLn.Close()
		c.pasvLn = nil
	}
	c.portAddr = ""
}

func (c *ftpSession) writeReply(code int, msg string) {
	lines := strings.Split(msg, "\n")
	if len(lines) == 1 {
		_, _ = fmt.Fprintf(c.w, "%03d %s\r\n", code, lines[0])
	} else {
		for i, line := range lines {
			if i == 0 {
				_, _ = fmt.Fprintf(c.w, "%03d-%s\r\n", code, line)
			} else if i == len(lines)-1 {
				_, _ = fmt.Fprintf(c.w, "%03d %s\r\n", code, line)
			} else {
				_, _ = fmt.Fprintf(c.w, " %s\r\n", line)
			}
		}
	}
	_ = c.w.Flush()
}

func (c *ftpSession) serve() {
	defer c.closeDataState()
	c.writeReply(220, "mini_web FTP Server ready")

	for {
		_ = c.conn.SetReadDeadline(time.Now().Add(5 * time.Minute))
		line, err := c.r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}

		cmd, arg := splitFTPCommand(line)
		if cmd == "" {
			continue
		}

		// Commands allowed prior to authentication
		switch cmd {
		case "QUIT":
			c.writeReply(221, "Goodbye.")
			return
		case "USER":
			c.user = arg
			if c.srv.auth == "" {
				c.authed = true
				c.writeReply(230, "Anonymous login ok.")
			} else {
				c.authed = false
				c.writeReply(331, "Password required for "+arg)
			}
			continue
		case "PASS":
			if c.srv.checkAuth(c.user, arg) {
				c.authed = true
				log.Printf("[FTP] 用户登录成功: %s (%s)", c.user, c.conn.RemoteAddr())
				c.writeReply(230, "User logged in.")
			} else {
				c.authed = false
				log.Printf("[FTP] 登录认证失败: %s (%s)", c.user, c.conn.RemoteAddr())
				c.writeReply(530, "Login incorrect.")
			}
			continue
		case "FEAT":
			c.handleFeat()
			continue
		case "OPTS":
			c.handleOpts(arg)
			continue
		case "NOOP":
			c.writeReply(200, "NOOP ok.")
			continue
		case "SYST":
			c.writeReply(215, "UNIX Type: L8")
			continue
		}

		if !c.authed {
			c.writeReply(530, "Please login with USER and PASS.")
			continue
		}

		// Reset RNFR state if next command is not RNTO
		if cmd != "RNTO" {
			c.renameFrom = ""
		}
		// Preserve REST offset across data-connection setup commands commonly sent between REST and RETR/STOR.
		switch cmd {
		case "RETR", "STOR", "APPE", "REST", "PASV", "EPSV", "PORT", "EPRT", "TYPE", "NOOP":
		default:
			c.restOffset = 0
		}

		switch cmd {
		case "PWD", "XPWD":
			quoted := strings.ReplaceAll(c.cwd, `"`, `""`)
			c.writeReply(257, fmt.Sprintf(`"%s" is current directory.`, quoted))
		case "CWD", "XCWD":
			c.handleCWD(arg)
		case "CDUP", "XCUP":
			c.handleCWD("..")
		case "TYPE":
			c.handleType(arg)
		case "MODE":
			if strings.EqualFold(strings.TrimSpace(arg), "S") {
				c.writeReply(200, "Mode set to S.")
			} else {
				c.writeReply(504, "Only Stream mode is supported.")
			}
		case "STRU":
			if strings.EqualFold(strings.TrimSpace(arg), "F") {
				c.writeReply(200, "Structure set to F.")
			} else {
				c.writeReply(504, "Only File structure is supported.")
			}
		case "PASV":
			c.handlePASV()
		case "EPSV":
			c.handleEPSV(arg)
		case "PORT":
			c.handlePORT(arg)
		case "EPRT":
			c.handleEPRT(arg)
		case "LIST":
			c.handleList(arg, false)
		case "NLST":
			c.handleList(arg, true)
		case "MLSD":
			c.handleMLSD(arg)
		case "MLST":
			c.handleMLST(arg)
		case "SIZE":
			c.handleSize(arg)
		case "MDTM":
			c.handleMDTM(arg)
		case "REST":
			c.handleRest(arg)
		case "RETR":
			c.handleRetr(arg)
		case "STOR":
			c.handleStor(arg, false)
		case "APPE":
			c.handleStor(arg, true)
		case "MKD", "XMKD":
			c.handleMKD(arg)
		case "RMD", "XRMD":
			c.handleRMD(arg)
		case "DELE":
			c.handleDele(arg)
		case "RNFR":
			c.handleRNFR(arg)
		case "RNTO":
			c.handleRNTO(arg)
		case "ABOR":
			c.closeDataState()
			c.writeReply(226, "Abort successful.")
		case "STAT":
			c.writeReply(211, "mini_web FTP Server active.")
		default:
			c.writeReply(502, "Command not implemented: "+cmd)
		}
	}
}

func splitFTPCommand(line string) (string, string) {
	line = strings.TrimLeft(line, " \t")
	if line == "" {
		return "", ""
	}
	idx := strings.IndexAny(line, " \t")
	if idx < 0 {
		return strings.ToUpper(line), ""
	}
	return strings.ToUpper(line[:idx]), strings.TrimLeft(line[idx+1:], " \t")
}

func (c *ftpSession) handleFeat() {
	var b strings.Builder
	b.WriteString("211-Features:\r\n")
	b.WriteString(" UTF8\r\n")
	b.WriteString(" SIZE\r\n")
	b.WriteString(" MDTM\r\n")
	b.WriteString(" REST STREAM\r\n")
	b.WriteString(" PASV\r\n")
	b.WriteString(" EPSV\r\n")
	b.WriteString(" TVFS\r\n")
	b.WriteString(" MLST type*;size*;modify*;\r\n")
	b.WriteString(" MLSD\r\n")
	b.WriteString("211 End\r\n")
	_, _ = c.w.WriteString(b.String())
	_ = c.w.Flush()
}

func (c *ftpSession) handleOpts(arg string) {
	upper := strings.ToUpper(strings.TrimSpace(arg))
	if upper == "UTF8 ON" || upper == "UTF-8 ON" || upper == "UTF8" {
		c.writeReply(200, "UTF8 mode enabled.")
		return
	}
	if strings.HasPrefix(upper, "MLST") {
		c.writeReply(200, "MLST options accepted.")
		return
	}
	c.writeReply(501, "Option not understood.")
}

func (c *ftpSession) handleType(arg string) {
	fields := strings.Fields(strings.ToUpper(arg))
	if len(fields) == 0 {
		c.writeReply(501, "Missing TYPE parameter.")
		return
	}
	switch fields[0] {
	case "I", "A":
		c.writeReply(200, "Type set to "+fields[0]+".")
	default:
		c.writeReply(504, "Unsupported TYPE: "+fields[0])
	}
}

// resolveFTPPath maps an FTP virtual path (relative to session cwd or absolute from "/")
// onto a safe filesystem path inside the current shared root directory.
func (c *ftpSession) resolveFTPPath(arg string, mustExist bool) (fullPath string, virtPath string, err error) {
	rootAbs := c.srv.getRootDir()
	raw := strings.ReplaceAll(strings.TrimSpace(arg), "\\", "/")
	var combined string
	if raw == "" || raw == "." {
		combined = c.cwd
	} else if strings.HasPrefix(raw, "/") {
		combined = path.Clean(raw)
	} else {
		combined = path.Clean(path.Join(c.cwd, raw))
	}
	if !strings.HasPrefix(combined, "/") {
		combined = "/" + combined
	}

	rel := strings.TrimPrefix(combined, "/")
	full, relSlash, err := resolveSafePath(rootAbs, rel, mustExist)
	if err != nil {
		return "", "", err
	}
	if isSameOrInsideTemp(c.srv.tempAbs, full) {
		return "", "", errors.New("禁止访问断点上传临时目录")
	}
	if relSlash == "" {
		virtPath = "/"
	} else {
		virtPath = "/" + relSlash
	}
	return full, virtPath, nil
}

func (c *ftpSession) handleCWD(arg string) {
	full, virt, err := c.resolveFTPPath(arg, true)
	if err != nil {
		c.writeReply(550, "Failed to change directory.")
		return
	}
	info, err := os.Stat(full)
	if err != nil || !info.IsDir() {
		c.writeReply(550, "Not a directory.")
		return
	}
	c.cwd = virt
	c.writeReply(250, "Directory successfully changed.")
}

func (c *ftpSession) listenPassive(network string, bindIP net.IP) (net.Listener, error) {
	ipStr := ""
	if bindIP != nil && !bindIP.IsUnspecified() {
		ipStr = bindIP.String()
	}
	if c.srv.pasvMinPort > 0 && c.srv.pasvMaxPort >= c.srv.pasvMinPort {
		for port := c.srv.pasvMinPort; port <= c.srv.pasvMaxPort; port++ {
			addr := net.JoinHostPort(ipStr, strconv.Itoa(port))
			ln, err := net.Listen(network, addr)
			if err == nil {
				return ln, nil
			}
		}
		return nil, errors.New("被动模式端口范围内无可用端口")
	}
	return net.Listen(network, net.JoinHostPort(ipStr, "0"))
}

func (c *ftpSession) advertisedIPv4() net.IP {
	if c.srv.publicIP != "" {
		if ip := net.ParseIP(c.srv.publicIP); ip != nil {
			if ip4 := ip.To4(); ip4 != nil {
				return ip4
			}
		}
	}
	if tcpAddr, ok := c.conn.LocalAddr().(*net.TCPAddr); ok {
		if ip4 := tcpAddr.IP.To4(); ip4 != nil && !ip4.IsUnspecified() {
			return ip4
		}
	}
	return net.IPv4(127, 0, 0, 1)
}

func (c *ftpSession) handlePASV() {
	c.closeDataState()
	ip4 := c.advertisedIPv4()

	var bindIP net.IP
	if tcpAddr, ok := c.conn.LocalAddr().(*net.TCPAddr); ok {
		if local4 := tcpAddr.IP.To4(); local4 != nil {
			bindIP = local4
		}
	}
	ln, err := c.listenPassive("tcp4", bindIP)
	if err != nil {
		// Fallback to listening on all IPv4 interfaces
		ln, err = c.listenPassive("tcp4", nil)
		if err != nil {
			c.writeReply(425, "Cannot open passive listener.")
			return
		}
	}
	c.pasvLn = ln
	port := ln.Addr().(*net.TCPAddr).Port
	p1, p2 := port>>8, port&0xFF
	c.writeReply(227, fmt.Sprintf("Entering Passive Mode (%d,%d,%d,%d,%d,%d).", ip4[0], ip4[1], ip4[2], ip4[3], p1, p2))
}

func (c *ftpSession) handleEPSV(arg string) {
	if strings.EqualFold(strings.TrimSpace(arg), "ALL") {
		c.writeReply(200, "EPSV ALL ok.")
		return
	}
	c.closeDataState()
	var bindIP net.IP
	if tcpAddr, ok := c.conn.LocalAddr().(*net.TCPAddr); ok {
		bindIP = tcpAddr.IP
	}
	ln, err := c.listenPassive("tcp", bindIP)
	if err != nil {
		ln, err = c.listenPassive("tcp", nil)
		if err != nil {
			c.writeReply(425, "Cannot open extended passive listener.")
			return
		}
	}
	c.pasvLn = ln
	port := ln.Addr().(*net.TCPAddr).Port
	c.writeReply(229, fmt.Sprintf("Entering Extended Passive Mode (|||%d|)", port))
}

func (c *ftpSession) isPeerIPAllowed(targetIP net.IP) bool {
	if targetIP == nil {
		return false
	}
	remoteTCP, ok := c.conn.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return false
	}
	if remoteTCP.IP.Equal(targetIP) {
		return true
	}
	// Allow loopback equivalence (127.0.0.1 vs ::1)
	if remoteTCP.IP.IsLoopback() && targetIP.IsLoopback() {
		return true
	}
	return false
}

func (c *ftpSession) handlePORT(arg string) {
	parts := strings.Split(strings.TrimSpace(arg), ",")
	if len(parts) != 6 {
		c.writeReply(501, "Invalid PORT arguments.")
		return
	}
	nums := make([]int, 6)
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || v < 0 || v > 255 {
			c.writeReply(501, "Invalid PORT arguments.")
			return
		}
		nums[i] = v
	}
	ip := net.IPv4(byte(nums[0]), byte(nums[1]), byte(nums[2]), byte(nums[3]))
	if !c.isPeerIPAllowed(ip) {
		c.writeReply(504, "PORT address does not match client address.")
		return
	}
	port := nums[4]*256 + nums[5]
	if port < 1 || port > 65535 {
		c.writeReply(501, "Invalid PORT port number.")
		return
	}
	c.closeDataState()
	c.portAddr = net.JoinHostPort(ip.String(), strconv.Itoa(port))
	c.writeReply(200, "PORT command successful.")
}

func (c *ftpSession) handleEPRT(arg string) {
	arg = strings.TrimSpace(arg)
	if len(arg) < 7 {
		c.writeReply(501, "Invalid EPRT format.")
		return
	}
	delim := arg[:1]
	parts := strings.Split(arg, delim)
	// |proto|ip|port| -> ["", proto, ip, port, ""]
	if len(parts) != 5 {
		c.writeReply(501, "Invalid EPRT format.")
		return
	}
	proto := parts[1]
	if proto != "1" && proto != "2" {
		c.writeReply(522, "Network protocol not supported, use (1,2).")
		return
	}
	ip := net.ParseIP(parts[2])
	if !c.isPeerIPAllowed(ip) {
		c.writeReply(504, "EPRT address does not match client address.")
		return
	}
	port, err := strconv.Atoi(parts[3])
	if err != nil || port < 1 || port > 65535 {
		c.writeReply(501, "Invalid EPRT port.")
		return
	}
	c.closeDataState()
	c.portAddr = net.JoinHostPort(ip.String(), strconv.Itoa(port))
	c.writeReply(200, "EPRT command successful.")
}

func (c *ftpSession) openDataConn() (net.Conn, error) {
	if c.pasvLn != nil {
		ln := c.pasvLn
		c.pasvLn = nil
		defer ln.Close()
		if tl, ok := ln.(*net.TCPListener); ok {
			_ = tl.SetDeadline(time.Now().Add(30 * time.Second))
		}
		return ln.Accept()
	}
	if c.portAddr != "" {
		addr := c.portAddr
		c.portAddr = ""
		return net.DialTimeout("tcp", addr, 15*time.Second)
	}
	return nil, errors.New("请先使用 PASV / EPSV / PORT 建立数据连接")
}

func stripFTPListFlags(arg string) string {
	arg = strings.TrimSpace(arg)
	for strings.HasPrefix(arg, "-") {
		sp := strings.IndexAny(arg, " \t")
		if sp < 0 {
			return ""
		}
		arg = strings.TrimLeft(arg[sp+1:], " \t")
	}
	return arg
}

func formatUnixListEntry(name string, info os.FileInfo) string {
	mode := "-rw-r--r--"
	if info.IsDir() {
		mode = "drwxr-xr-x"
	}
	size := info.Size()
	if info.IsDir() {
		size = 0
	}
	mt := info.ModTime()
	var timeStr string
	if time.Since(mt) > 180*24*time.Hour || mt.After(time.Now().Add(24*time.Hour)) {
		timeStr = mt.Format("Jan _2  2006")
	} else {
		timeStr = mt.Format("Jan _2 15:04")
	}
	return fmt.Sprintf("%s 1 ftp ftp %12d %s %s\r\n", mode, size, timeStr, name)
}

func formatMLSEntry(name string, info os.FileInfo) string {
	typ := "file"
	if info.IsDir() {
		typ = "dir"
	}
	mod := info.ModTime().UTC().Format("20060102150405")
	if info.IsDir() {
		return fmt.Sprintf("type=%s;modify=%s; %s\r\n", typ, mod, name)
	}
	return fmt.Sprintf("type=%s;size=%d;modify=%s; %s\r\n", typ, info.Size(), mod, name)
}

func (c *ftpSession) collectDirEntries(targetFull string) ([]os.FileInfo, error) {
	info, err := os.Stat(targetFull)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []os.FileInfo{info}, nil
	}
	dirEntries, err := os.ReadDir(targetFull)
	if err != nil {
		return nil, err
	}
	rootAbs := c.srv.getRootDir()
	rootReal, rErr := filepath.EvalSymlinks(rootAbs)
	if rErr != nil {
		rootReal = rootAbs
	}

	var result []os.FileInfo
	for _, de := range dirEntries {
		childFull := filepath.Join(targetFull, de.Name())
		if isSameOrInsideTemp(c.srv.tempAbs, childFull) {
			continue
		}
		if resolved, sErr := filepath.EvalSymlinks(childFull); sErr != nil || !isWithinRoot(rootReal, resolved) {
			continue
		}
		fi, statErr := os.Stat(childFull)
		if statErr != nil {
			continue
		}
		result = append(result, fi)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].IsDir() != result[j].IsDir() {
			return result[i].IsDir()
		}
		return strings.ToLower(result[i].Name()) < strings.ToLower(result[j].Name())
	})
	return result, nil
}

func (c *ftpSession) handleList(arg string, namesOnly bool) {
	target := stripFTPListFlags(arg)
	full, _, err := c.resolveFTPPath(target, true)
	if err != nil {
		c.writeReply(550, "Path not found.")
		return
	}
	entries, err := c.collectDirEntries(full)
	if err != nil {
		c.writeReply(550, "Failed to list directory.")
		return
	}

	c.writeReply(150, "Opening data connection for directory list.")
	dataConn, err := c.openDataConn()
	if err != nil {
		c.writeReply(425, "Can't open data connection.")
		return
	}
	defer dataConn.Close()

	bw := bufio.NewWriter(dataConn)
	for _, fi := range entries {
		if namesOnly {
			_, _ = bw.WriteString(fi.Name() + "\r\n")
		} else {
			_, _ = bw.WriteString(formatUnixListEntry(fi.Name(), fi))
		}
	}
	if err := bw.Flush(); err != nil {
		c.writeReply(426, "Transfer aborted.")
		return
	}
	c.writeReply(226, "Directory send OK.")
}

func (c *ftpSession) handleMLSD(arg string) {
	full, _, err := c.resolveFTPPath(arg, true)
	if err != nil {
		c.writeReply(550, "Path not found.")
		return
	}
	info, err := os.Stat(full)
	if err != nil || !info.IsDir() {
		c.writeReply(550, "Not a directory.")
		return
	}
	entries, err := c.collectDirEntries(full)
	if err != nil {
		c.writeReply(550, "Failed to list directory.")
		return
	}

	c.writeReply(150, "Opening data connection for MLSD.")
	dataConn, err := c.openDataConn()
	if err != nil {
		c.writeReply(425, "Can't open data connection.")
		return
	}
	defer dataConn.Close()

	bw := bufio.NewWriter(dataConn)
	for _, fi := range entries {
		_, _ = bw.WriteString(formatMLSEntry(fi.Name(), fi))
	}
	if err := bw.Flush(); err != nil {
		c.writeReply(426, "Transfer aborted.")
		return
	}
	c.writeReply(226, "MLSD complete.")
}

func (c *ftpSession) handleMLST(arg string) {
	full, virt, err := c.resolveFTPPath(arg, true)
	if err != nil {
		c.writeReply(550, "Path not found.")
		return
	}
	info, err := os.Stat(full)
	if err != nil {
		c.writeReply(550, "Path not found.")
		return
	}
	entry := strings.TrimRight(formatMLSEntry(virt, info), "\r\n")
	_, _ = fmt.Fprintf(c.w, "250-Listing %s\r\n %s\r\n250 End\r\n", virt, entry)
	_ = c.w.Flush()
}

func (c *ftpSession) handleSize(arg string) {
	full, _, err := c.resolveFTPPath(arg, true)
	if err != nil {
		c.writeReply(550, "File not found.")
		return
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		c.writeReply(550, "Not a regular file.")
		return
	}
	c.writeReply(213, strconv.FormatInt(info.Size(), 10))
}

func (c *ftpSession) handleMDTM(arg string) {
	full, _, err := c.resolveFTPPath(arg, true)
	if err != nil {
		c.writeReply(550, "File not found.")
		return
	}
	info, err := os.Stat(full)
	if err != nil {
		c.writeReply(550, "File not found.")
		return
	}
	c.writeReply(213, info.ModTime().UTC().Format("20060102150405"))
}

func (c *ftpSession) handleRest(arg string) {
	off, err := strconv.ParseInt(strings.TrimSpace(arg), 10, 64)
	if err != nil || off < 0 {
		c.writeReply(501, "Invalid REST offset.")
		return
	}
	c.restOffset = off
	c.writeReply(350, fmt.Sprintf("Restarting at %d. Send STORE or RETRIEVE to initiate transfer.", off))
}

func (c *ftpSession) handleRetr(arg string) {
	offset := c.restOffset
	c.restOffset = 0

	full, virt, err := c.resolveFTPPath(arg, true)
	if err != nil {
		c.writeReply(550, "File not found.")
		return
	}
	f, err := os.Open(full)
	if err != nil {
		c.writeReply(550, "Failed to open file.")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		c.writeReply(550, "Not a regular file.")
		return
	}
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			c.writeReply(550, "Failed to seek file.")
			return
		}
	}

	c.writeReply(150, fmt.Sprintf("Opening data connection for %s (%d bytes).", virt, info.Size()))
	dataConn, err := c.openDataConn()
	if err != nil {
		c.writeReply(425, "Can't open data connection.")
		return
	}
	defer dataConn.Close()

	n, copyErr := io.Copy(dataConn, f)
	if copyErr != nil {
		c.writeReply(426, "Connection closed; transfer aborted.")
		return
	}
	log.Printf("[FTP] 下载完成: %s (%s) -> %s", virt, formatBytes(n), c.conn.RemoteAddr())
	c.writeReply(226, "Transfer complete.")
}

func validatePathSegments(virtPath string) error {
	trimmed := strings.Trim(virtPath, "/")
	if trimmed == "" {
		return errors.New("目标文件名不能为空")
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if err := isValidWindowsName(seg); err != nil {
			return err
		}
	}
	return nil
}

func (c *ftpSession) handleStor(arg string, appendMode bool) {
	offset := c.restOffset
	c.restOffset = 0

	if c.srv.readOnly {
		c.writeReply(550, "Permission denied: server is read-only.")
		return
	}
	full, virt, err := c.resolveFTPPath(arg, false)
	if err != nil {
		c.writeReply(550, "Invalid path: "+err.Error())
		return
	}
	if err := validatePathSegments(virt); err != nil {
		c.writeReply(553, "Invalid file name: "+err.Error())
		return
	}
	parent := filepath.Dir(full)
	if pInfo, err := os.Stat(parent); err != nil || !pInfo.IsDir() {
		c.writeReply(550, "Parent directory does not exist.")
		return
	}

	var flags int
	if appendMode {
		flags = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	} else if offset > 0 {
		flags = os.O_CREATE | os.O_WRONLY
	} else {
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	}

	f, err := os.OpenFile(full, flags, 0644)
	if err != nil {
		c.writeReply(550, "Cannot create or open file for writing.")
		return
	}
	if !appendMode && offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			_ = f.Close()
			c.writeReply(550, "Failed to seek file.")
			return
		}
	}

	c.writeReply(150, "Ok to send data.")
	dataConn, err := c.openDataConn()
	if err != nil {
		_ = f.Close()
		c.writeReply(425, "Can't open data connection.")
		return
	}
	defer dataConn.Close()

	n, copyErr := io.Copy(f, dataConn)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		c.writeReply(426, "Transfer aborted.")
		return
	}
	log.Printf("[FTP] 上传完成: %s (%s) <- %s", virt, formatBytes(n), c.conn.RemoteAddr())
	c.writeReply(226, "Transfer complete.")
}

func (c *ftpSession) handleMKD(arg string) {
	if c.srv.readOnly {
		c.writeReply(550, "Permission denied: server is read-only.")
		return
	}
	full, virt, err := c.resolveFTPPath(arg, false)
	if err != nil {
		c.writeReply(550, "Invalid path.")
		return
	}
	if err := validatePathSegments(virt); err != nil {
		c.writeReply(553, "Invalid directory name: "+err.Error())
		return
	}
	if err := os.Mkdir(full, 0755); err != nil {
		c.writeReply(550, "Create directory operation failed.")
		return
	}
	log.Printf("[FTP] 新建目录: %s (%s)", virt, c.conn.RemoteAddr())
	quoted := strings.ReplaceAll(virt, `"`, `""`)
	c.writeReply(257, fmt.Sprintf(`"%s" created.`, quoted))
}

func (c *ftpSession) handleRMD(arg string) {
	if c.srv.readOnly {
		c.writeReply(550, "Permission denied: server is read-only.")
		return
	}
	if !c.srv.allowDelete {
		c.writeReply(550, "Permission denied: delete is disabled (start with -allow-delete).")
		return
	}
	full, virt, err := c.resolveFTPPath(arg, true)
	if err != nil || virt == "/" {
		c.writeReply(550, "Remove directory operation failed.")
		return
	}
	info, err := os.Stat(full)
	if err != nil || !info.IsDir() {
		c.writeReply(550, "Not a directory.")
		return
	}
	if err := os.Remove(full); err != nil {
		c.writeReply(550, "Remove directory failed (must be empty).")
		return
	}
	log.Printf("[FTP] 删除目录: %s (%s)", virt, c.conn.RemoteAddr())
	c.writeReply(250, "Remove directory operation successful.")
}

func (c *ftpSession) handleDele(arg string) {
	if c.srv.readOnly {
		c.writeReply(550, "Permission denied: server is read-only.")
		return
	}
	if !c.srv.allowDelete {
		c.writeReply(550, "Permission denied: delete is disabled (start with -allow-delete).")
		return
	}
	full, virt, err := c.resolveFTPPath(arg, true)
	if err != nil || virt == "/" {
		c.writeReply(550, "Delete operation failed.")
		return
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		c.writeReply(550, "Not a regular file.")
		return
	}
	if err := os.Remove(full); err != nil {
		c.writeReply(550, "Delete operation failed.")
		return
	}
	log.Printf("[FTP] 删除文件: %s (%s)", virt, c.conn.RemoteAddr())
	c.writeReply(250, "Delete operation successful.")
}

func (c *ftpSession) handleRNFR(arg string) {
	if c.srv.readOnly {
		c.writeReply(550, "Permission denied: server is read-only.")
		return
	}
	full, virt, err := c.resolveFTPPath(arg, true)
	if err != nil || virt == "/" {
		c.writeReply(550, "Source path not found.")
		return
	}
	c.renameFrom = full
	c.writeReply(350, "Ready for RNTO.")
}

func (c *ftpSession) handleRNTO(arg string) {
	if c.srv.readOnly {
		c.writeReply(550, "Permission denied: server is read-only.")
		return
	}
	if c.renameFrom == "" {
		c.writeReply(503, "RNFR required first.")
		return
	}
	src := c.renameFrom
	c.renameFrom = ""

	dst, virt, err := c.resolveFTPPath(arg, false)
	if err != nil {
		c.writeReply(550, "Invalid destination path.")
		return
	}
	if err := validatePathSegments(virt); err != nil {
		c.writeReply(553, "Invalid destination name: "+err.Error())
		return
	}
	if err := renameWithRetry(src, dst); err != nil {
		c.writeReply(550, "Rename failed.")
		return
	}
	log.Printf("[FTP] 重命名 -> %s (%s)", virt, c.conn.RemoteAddr())
	c.writeReply(250, "Rename successful.")
}

// normalizeListenAddr accepts ":21", "21", or "0.0.0.0:21" and normalizes to a valid host:port string.
func normalizeListenAddr(raw, defaultAddr string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return defaultAddr
	}
	if port, err := strconv.Atoi(s); err == nil && port >= 1 && port <= 65535 {
		return ":" + strconv.Itoa(port)
	}
	return s
}

func extractPortString(addr, fallback string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return fallback
	}
	if _, port, err := net.SplitHostPort(addr); err == nil && port != "" {
		return port
	}
	if port, err := strconv.Atoi(addr); err == nil && port >= 1 && port <= 65535 {
		return strconv.Itoa(port)
	}
	return fallback
}

func localSchemeURL(scheme, listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return scheme + "://" + listenAddr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return fmt.Sprintf("%s://127.0.0.1:%s", scheme, port)
	}
	if strings.Contains(host, ":") {
		return fmt.Sprintf("%s://[%s]:%s", scheme, host, port)
	}
	return fmt.Sprintf("%s://%s:%s", scheme, host, port)
}

func collectLANSchemeURLs(scheme, listenAddr string) []string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return nil
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		return nil
	}
	httpURLs := collectLANURLs(":" + port)
	out := make([]string, 0, len(httpURLs))
	for _, u := range httpURLs {
		out = append(out, strings.Replace(u, "http://", scheme+"://", 1))
	}
	return out
}
