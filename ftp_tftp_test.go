package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type testFTPClient struct {
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
}

func dialTestFTP(t *testing.T, addr string) *testFTPClient {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial FTP %s: %v", addr, err)
	}
	c := &testFTPClient{
		conn: conn,
		r:    bufio.NewReader(conn),
		w:    bufio.NewWriter(conn),
	}
	code, _ := c.readReply(t)
	if code != 220 {
		t.Fatalf("expected 220 greeting, got %d", code)
	}
	return c
}

func (c *testFTPClient) Close() {
	_ = c.conn.Close()
}

func (c *testFTPClient) cmd(t *testing.T, line string) (int, string) {
	t.Helper()
	_, err := c.w.WriteString(line + "\r\n")
	if err != nil {
		t.Fatalf("write cmd %q: %v", line, err)
	}
	if err := c.w.Flush(); err != nil {
		t.Fatalf("flush cmd %q: %v", line, err)
	}
	return c.readReply(t)
}

func (c *testFTPClient) readReply(t *testing.T) (int, string) {
	t.Helper()
	_ = c.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	first, err := c.r.ReadString('\n')
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	if len(first) < 4 {
		t.Fatalf("short reply: %q", first)
	}
	code, err := strconv.Atoi(first[:3])
	if err != nil {
		t.Fatalf("bad reply code %q: %v", first, err)
	}
	var lines []string
	lines = append(lines, strings.TrimRight(first, "\r\n"))
	if first[3] == '-' {
		prefix := first[:3] + " "
		for {
			l, err := c.r.ReadString('\n')
			if err != nil {
				t.Fatalf("read multiline reply: %v", err)
			}
			lines = append(lines, strings.TrimRight(l, "\r\n"))
			if strings.HasPrefix(l, prefix) {
				break
			}
		}
	}
	return code, strings.Join(lines, "\n")
}

func (c *testFTPClient) openPASV(t *testing.T) net.Conn {
	t.Helper()
	code, msg := c.cmd(t, "PASV")
	if code != 227 {
		t.Fatalf("PASV expected 227, got %d: %s", code, msg)
	}
	start := strings.IndexByte(msg, '(')
	end := strings.IndexByte(msg, ')')
	if start < 0 || end <= start {
		t.Fatalf("bad PASV reply: %s", msg)
	}
	parts := strings.Split(msg[start+1:end], ",")
	if len(parts) != 6 {
		t.Fatalf("bad PASV tuple: %s", msg)
	}
	p1, _ := strconv.Atoi(parts[4])
	p2, _ := strconv.Atoi(parts[5])
	host := fmt.Sprintf("%s.%s.%s.%s:%d", parts[0], parts[1], parts[2], parts[3], p1*256+p2)
	dc, err := net.DialTimeout("tcp", host, 5*time.Second)
	if err != nil {
		t.Fatalf("dial PASV %s: %v", host, err)
	}
	return dc
}

func (c *testFTPClient) openEPSV(t *testing.T) net.Conn {
	t.Helper()
	code, msg := c.cmd(t, "EPSV")
	if code != 229 {
		t.Fatalf("EPSV expected 229, got %d: %s", code, msg)
	}
	start := strings.Index(msg, "(|||")
	end := strings.Index(msg, "|)")
	if start < 0 || end <= start+4 {
		t.Fatalf("bad EPSV reply: %s", msg)
	}
	port := msg[start+4 : end]
	dc, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 5*time.Second)
	if err != nil {
		t.Fatalf("dial EPSV port %s: %v", port, err)
	}
	return dc
}

func TestFTPServerFullWorkflow(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()
	tempDir := filepath.Join(root1, "uploads_tmp")
	if err := os.MkdirAll(tempDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tempDir, "secret.part"), []byte("hidden"), 0644); err != nil {
		t.Fatal(err)
	}
	// External file + symlink escape attempt
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outsideFile, []byte("secret-outside"), 0644); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outsideFile, filepath.Join(root1, "escape_link.txt"))

	var rootMu sync.RWMutex
	curRoot := root1
	getRoot := func() string {
		rootMu.RLock()
		defer rootMu.RUnlock()
		return curRoot
	}

	ftpSrv := NewFTPServer(FTPOptions{
		Auth:        "tester:pass123",
		AllowDelete: true,
		TempAbs:     tempDir,
		GetRootDir:  getRoot,
	})
	if err := ftpSrv.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("Start FTP: %v", err)
	}
	defer ftpSrv.Stop()
	_, _, boundAddr := ftpSrv.Status()

	cli := dialTestFTP(t, boundAddr)
	defer cli.Close()

	// Unauthenticated command must be rejected
	if code, _ := cli.cmd(t, "PWD"); code != 530 {
		t.Fatalf("expected 530 before auth, got %d", code)
	}
	// Wrong password rejected
	if code, _ := cli.cmd(t, "USER tester"); code != 331 {
		t.Fatalf("expected 331, got %d", code)
	}
	if code, _ := cli.cmd(t, "PASS wrong"); code != 530 {
		t.Fatalf("expected 530 on wrong pass, got %d", code)
	}
	// Valid login
	if code, _ := cli.cmd(t, "USER tester"); code != 331 {
		t.Fatalf("expected 331, got %d", code)
	}
	if code, _ := cli.cmd(t, "PASS pass123"); code != 230 {
		t.Fatalf("expected 230 on valid login, got %d", code)
	}
	if code, msg := cli.cmd(t, "FEAT"); code != 211 || !strings.Contains(msg, "MLSD") || !strings.Contains(msg, "UTF8") {
		t.Fatalf("unexpected FEAT: %d %s", code, msg)
	}
	if code, _ := cli.cmd(t, "OPTS UTF8 ON"); code != 200 {
		t.Fatalf("OPTS UTF8 ON failed: %d", code)
	}
	if code, _ := cli.cmd(t, "TYPE I"); code != 200 {
		t.Fatalf("TYPE I failed: %d", code)
	}

	// MKD + CWD + PWD + CDUP
	if code, _ := cli.cmd(t, "MKD 子目录"); code != 257 {
		t.Fatalf("MKD failed: %d", code)
	}
	if code, _ := cli.cmd(t, "CWD 子目录"); code != 250 {
		t.Fatalf("CWD failed: %d", code)
	}
	if code, msg := cli.cmd(t, "PWD"); code != 257 || !strings.Contains(msg, `"/子目录"`) {
		t.Fatalf("PWD unexpected: %d %s", code, msg)
	}

	// STOR over PASV with Chinese filename
	payload := bytes.Repeat([]byte("Hello MiniWeb FTP 断点续传!\n"), 500)
	dc := cli.openPASV(t)
	if code, _ := cli.cmd(t, "STOR 测试文件.bin"); code != 150 {
		t.Fatalf("STOR expected 150, got %d", code)
	}
	if _, err := dc.Write(payload); err != nil {
		t.Fatalf("write STOR data: %v", err)
	}
	_ = dc.Close()
	if code, _ := cli.readReply(t); code != 226 {
		t.Fatalf("STOR expected 226, got %d", code)
	}

	// SIZE + MDTM
	if code, msg := cli.cmd(t, "SIZE 测试文件.bin"); code != 213 || !strings.HasSuffix(msg, strconv.Itoa(len(payload))) {
		t.Fatalf("SIZE unexpected: %d %s", code, msg)
	}
	if code, _ := cli.cmd(t, "MDTM 测试文件.bin"); code != 213 {
		t.Fatalf("MDTM unexpected: %d", code)
	}

	// RETR with REST resume over EPSV
	resumeAt := 1234
	if code, _ := cli.cmd(t, fmt.Sprintf("REST %d", resumeAt)); code != 350 {
		t.Fatalf("REST expected 350, got %d", code)
	}
	dc2 := cli.openEPSV(t)
	if code, _ := cli.cmd(t, "RETR 测试文件.bin"); code != 150 {
		t.Fatalf("RETR expected 150, got %d", code)
	}
	got, err := io.ReadAll(dc2)
	_ = dc2.Close()
	if err != nil {
		t.Fatalf("read RETR: %v", err)
	}
	if code, _ := cli.readReply(t); code != 226 {
		t.Fatalf("RETR expected 226, got %d", code)
	}
	if !bytes.Equal(got, payload[resumeAt:]) {
		t.Fatalf("resumed RETR mismatch: got %d bytes, want %d", len(got), len(payload)-resumeAt)
	}

	// Active mode (PORT) LIST -la
	activeLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer activeLn.Close()
	aPort := activeLn.Addr().(*net.TCPAddr).Port
	if code, _ := cli.cmd(t, fmt.Sprintf("PORT 127,0,0,1,%d,%d", aPort>>8, aPort&0xFF)); code != 200 {
		t.Fatalf("PORT failed: %d", code)
	}
	listCh := make(chan string, 1)
	go func() {
		ac, aErr := activeLn.Accept()
		if aErr != nil {
			listCh <- ""
			return
		}
		defer ac.Close()
		b, _ := io.ReadAll(ac)
		listCh <- string(b)
	}()
	if code, _ := cli.cmd(t, "LIST -la"); code != 150 {
		t.Fatalf("LIST expected 150, got %d", code)
	}
	if code, _ := cli.readReply(t); code != 226 {
		t.Fatalf("LIST expected 226, got %d", code)
	}
	if listing := <-listCh; !strings.Contains(listing, "测试文件.bin") {
		t.Fatalf("LIST missing uploaded file: %q", listing)
	}

	// RNFR + RNTO
	if code, _ := cli.cmd(t, "RNFR 测试文件.bin"); code != 350 {
		t.Fatalf("RNFR failed: %d", code)
	}
	if code, _ := cli.cmd(t, "RNTO renamed.bin"); code != 250 {
		t.Fatalf("RNTO failed: %d", code)
	}

	// CDUP to root; verify MLSD hides uploads_tmp and escape_link.txt
	if code, _ := cli.cmd(t, "CDUP"); code != 250 {
		t.Fatalf("CDUP failed: %d", code)
	}
	dc3 := cli.openPASV(t)
	if code, _ := cli.cmd(t, "MLSD"); code != 150 {
		t.Fatalf("MLSD failed: %d", code)
	}
	mlsdBytes, _ := io.ReadAll(dc3)
	_ = dc3.Close()
	if code, _ := cli.readReply(t); code != 226 {
		t.Fatalf("MLSD end failed: %d", code)
	}
	mlsdText := string(mlsdBytes)
	if strings.Contains(mlsdText, "uploads_tmp") {
		t.Fatalf("MLSD should hide uploads_tmp: %s", mlsdText)
	}
	if strings.Contains(mlsdText, "escape_link.txt") {
		t.Fatalf("MLSD should hide symlink escaping root: %s", mlsdText)
	}
	if !strings.Contains(mlsdText, "type=dir;") || !strings.Contains(mlsdText, "子目录") {
		t.Fatalf("MLSD missing subdir: %s", mlsdText)
	}

	// Symlink escape RETR must fail
	if code, _ := cli.cmd(t, "RETR escape_link.txt"); code != 550 {
		t.Fatalf("expected 550 on symlink escape, got %d", code)
	}
	// uploads_tmp CWD must fail
	if code, _ := cli.cmd(t, "CWD uploads_tmp"); code != 550 {
		t.Fatalf("expected 550 on CWD uploads_tmp, got %d", code)
	}

	// DELE + RMD
	if code, _ := cli.cmd(t, "DELE /子目录/renamed.bin"); code != 250 {
		t.Fatalf("DELE failed: %d", code)
	}
	if code, _ := cli.cmd(t, "RMD /子目录"); code != 250 {
		t.Fatalf("RMD failed: %d", code)
	}

	// Hot-switch root directory and verify new file is served immediately
	if err := os.WriteFile(filepath.Join(root2, "switched.txt"), []byte("root2-content"), 0644); err != nil {
		t.Fatal(err)
	}
	rootMu.Lock()
	curRoot = root2
	rootMu.Unlock()

	dc4 := cli.openPASV(t)
	if code, _ := cli.cmd(t, "RETR switched.txt"); code != 150 {
		t.Fatalf("RETR after hot-switch failed: %d", code)
	}
	swBytes, _ := io.ReadAll(dc4)
	_ = dc4.Close()
	if code, _ := cli.readReply(t); code != 226 {
		t.Fatalf("RETR switched end failed: %d", code)
	}
	if string(swBytes) != "root2-content" {
		t.Fatalf("hot-switched content mismatch: %q", string(swBytes))
	}

	if code, _ := cli.cmd(t, "QUIT"); code != 221 {
		t.Fatalf("QUIT expected 221, got %d", code)
	}
}

func TestFTPReadOnlyAndDeleteDisabled(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "keep.txt"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Delete disabled (default)
	srv1 := NewFTPServer(FTPOptions{
		AllowDelete: false,
		GetRootDir:  func() string { return root },
	})
	if err := srv1.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer srv1.Stop()
	_, _, addr1 := srv1.Status()

	c1 := dialTestFTP(t, addr1)
	defer c1.Close()
	if code, _ := c1.cmd(t, "USER anonymous"); code != 230 {
		t.Fatalf("anonymous login failed: %d", code)
	}
	if code, _ := c1.cmd(t, "DELE keep.txt"); code != 550 {
		t.Fatalf("expected 550 when allowDelete=false, got %d", code)
	}

	// 2. Read-only mode
	srv2 := NewFTPServer(FTPOptions{
		ReadOnly:   true,
		GetRootDir: func() string { return root },
	})
	if err := srv2.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer srv2.Stop()
	_, _, addr2 := srv2.Status()

	c2 := dialTestFTP(t, addr2)
	defer c2.Close()
	if code, _ := c2.cmd(t, "USER anonymous"); code != 230 {
		t.Fatalf("anonymous login failed: %d", code)
	}
	if code, _ := c2.cmd(t, "MKD newdir"); code != 550 {
		t.Fatalf("expected 550 MKD in read-only, got %d", code)
	}
	if code, _ := c2.cmd(t, "STOR upload.txt"); code != 550 {
		t.Fatalf("expected 550 STOR in read-only, got %d", code)
	}
}

func buildTestTFTPReq(opcode uint16, filename, mode string, opts ...[2]string) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, opcode)
	buf.WriteString(filename)
	buf.WriteByte(0)
	buf.WriteString(mode)
	buf.WriteByte(0)
	for _, kv := range opts {
		buf.WriteString(kv[0])
		buf.WriteByte(0)
		buf.WriteString(kv[1])
		buf.WriteByte(0)
	}
	return buf.Bytes()
}

func tftpClientGet(t *testing.T, serverAddr, filename, mode string, opts ...[2]string) ([]byte, map[string]string, uint16) {
	t.Helper()
	raddr, err := net.ResolveUDPAddr("udp4", serverAddr)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	req := buildTestTFTPReq(tftpOpRRQ, filename, mode, opts...)
	if _, err := conn.WriteToUDP(req, raddr); err != nil {
		t.Fatal(err)
	}

	blkSize := 512
	oackOpts := map[string]string{}
	var out bytes.Buffer
	var peer *net.UDPAddr
	buf := make([]byte, 65536)
	var expectedBlock uint16 = 1

	for {
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("TFTP GET read failed: %v", err)
		}
		if peer == nil {
			peer = from
		}
		op := binary.BigEndian.Uint16(buf[:2])
		switch op {
		case tftpOpERROR:
			code := binary.BigEndian.Uint16(buf[2:4])
			return nil, nil, code
		case tftpOpOACK:
			fields := bytes.Split(buf[2:n], []byte{0})
			for i := 0; i+1 < len(fields); i += 2 {
				k := strings.ToLower(string(fields[i]))
				if k == "" {
					break
				}
				v := string(fields[i+1])
				oackOpts[k] = v
				if k == "blksize" {
					if bs, err := strconv.Atoi(v); err == nil {
						blkSize = bs
					}
				}
			}
			_, _ = conn.WriteToUDP(buildTFTPACK(0), peer)
		case tftpOpDATA:
			blk := binary.BigEndian.Uint16(buf[2:4])
			if blk != expectedBlock {
				t.Fatalf("TFTP GET unexpected block %d, want %d", blk, expectedBlock)
			}
			data := buf[4:n]
			out.Write(data)
			_, _ = conn.WriteToUDP(buildTFTPACK(blk), peer)
			if len(data) < blkSize {
				return out.Bytes(), oackOpts, 0
			}
			expectedBlock++
		default:
			t.Fatalf("unexpected opcode %d", op)
		}
	}
}

func tftpClientPut(t *testing.T, serverAddr, filename, mode string, payload []byte, opts ...[2]string) (map[string]string, uint16) {
	t.Helper()
	raddr, err := net.ResolveUDPAddr("udp4", serverAddr)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	req := buildTestTFTPReq(tftpOpWRQ, filename, mode, opts...)
	if _, err := conn.WriteToUDP(req, raddr); err != nil {
		t.Fatal(err)
	}

	blkSize := 512
	oackOpts := map[string]string{}
	buf := make([]byte, 4096)

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, peer, err := conn.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("TFTP PUT initial reply failed: %v", err)
	}
	op := binary.BigEndian.Uint16(buf[:2])
	if op == tftpOpERROR {
		return nil, binary.BigEndian.Uint16(buf[2:4])
	}
	if op == tftpOpOACK {
		fields := bytes.Split(buf[2:n], []byte{0})
		for i := 0; i+1 < len(fields); i += 2 {
			k := strings.ToLower(string(fields[i]))
			if k == "" {
				break
			}
			v := string(fields[i+1])
			oackOpts[k] = v
			if k == "blksize" {
				if bs, err := strconv.Atoi(v); err == nil {
					blkSize = bs
				}
			}
		}
	} else if op != tftpOpACK || binary.BigEndian.Uint16(buf[2:4]) != 0 {
		t.Fatalf("expected ACK(0) or OACK, got op=%d", op)
	}

	var block uint16 = 1
	offset := 0
	for {
		end := offset + blkSize
		if end > len(payload) {
			end = len(payload)
		}
		chunk := payload[offset:end]
		pkt := make([]byte, 4+len(chunk))
		binary.BigEndian.PutUint16(pkt[0:2], tftpOpDATA)
		binary.BigEndian.PutUint16(pkt[2:4], block)
		copy(pkt[4:], chunk)

		if _, err := conn.WriteToUDP(pkt, peer); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _, err := conn.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("TFTP PUT ACK(%d) read failed: %v", block, err)
		}
		ackOp := binary.BigEndian.Uint16(buf[:2])
		if ackOp == tftpOpERROR {
			return oackOpts, binary.BigEndian.Uint16(buf[2:4])
		}
		if ackOp != tftpOpACK || binary.BigEndian.Uint16(buf[2:4]) != block {
			t.Fatalf("expected ACK(%d), got op=%d blk=%d", block, ackOp, binary.BigEndian.Uint16(buf[2:4]))
		}
		if len(chunk) < blkSize {
			return oackOpts, 0
		}
		offset = end
		block++
	}
}

func TestTFTPServerFullWorkflow(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()

	// Exact 1024-byte file (2 * 512) tests trailing 0-byte termination block!
	exactData := bytes.Repeat([]byte("ABCD"), 256)
	if err := os.WriteFile(filepath.Join(root1, "exact1024.bin"), exactData, 0644); err != nil {
		t.Fatal(err)
	}
	// Larger file for blksize negotiation
	bigData := bytes.Repeat([]byte{0x01, 0x02, 0x03, 0xFE, 0xFF}, 4000) // 20,000 bytes
	if err := os.WriteFile(filepath.Join(root1, "firmware.bin"), bigData, 0644); err != nil {
		t.Fatal(err)
	}
	// Text file for netascii mode
	if err := os.WriteFile(filepath.Join(root1, "config.txt"), []byte("line1\nline2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	var rootMu sync.RWMutex
	curRoot := root1
	tftpSrv := NewTFTPServer(TFTPOptions{
		GetRootDir: func() string {
			rootMu.RLock()
			defer rootMu.RUnlock()
			return curRoot
		},
	})
	if err := tftpSrv.Start("127.0.0.1:0"); err != nil {
		t.Fatalf("Start TFTP: %v", err)
	}
	defer tftpSrv.Stop()
	_, _, boundAddr := tftpSrv.Status()

	// 1. Default 512-byte RRQ on exact 1024-byte file
	gotExact, _, errCode := tftpClientGet(t, boundAddr, "exact1024.bin", "octet")
	if errCode != 0 || !bytes.Equal(gotExact, exactData) {
		t.Fatalf("RRQ exact1024 failed: errCode=%d len=%d", errCode, len(gotExact))
	}

	// 2. RRQ with RFC 2347/2348/2349 options (blksize + tsize + timeout)
	gotBig, oack, errCode := tftpClientGet(t, boundAddr, "/firmware.bin", "octet",
		[2]string{"blksize", "1468"},
		[2]string{"tsize", "0"},
		[2]string{"timeout", "3"},
	)
	if errCode != 0 || !bytes.Equal(gotBig, bigData) {
		t.Fatalf("RRQ options failed: errCode=%d len=%d", errCode, len(gotBig))
	}
	if oack["blksize"] != "1468" || oack["tsize"] != strconv.Itoa(len(bigData)) || oack["timeout"] != "3" {
		t.Fatalf("unexpected OACK: %+v", oack)
	}

	// 3. RRQ netascii mode converts LF -> CRLF
	gotASCII, _, errCode := tftpClientGet(t, boundAddr, "config.txt", "netascii")
	if errCode != 0 || string(gotASCII) != "line1\r\nline2\r\n" {
		t.Fatalf("RRQ netascii mismatch: errCode=%d got=%q", errCode, string(gotASCII))
	}

	// 4. WRQ with blksize=1428
	uploadPayload := bytes.Repeat([]byte("TFTP-UPLOAD-DATA-"), 300)
	putOACK, putErr := tftpClientPut(t, boundAddr, "uploaded.bin", "octet", uploadPayload,
		[2]string{"blksize", "1428"},
		[2]string{"tsize", strconv.Itoa(len(uploadPayload))},
	)
	if putErr != 0 {
		t.Fatalf("WRQ failed with error code %d", putErr)
	}
	if putOACK["blksize"] != "1428" {
		t.Fatalf("unexpected WRQ OACK: %+v", putOACK)
	}
	saved, err := os.ReadFile(filepath.Join(root1, "uploaded.bin"))
	if err != nil || !bytes.Equal(saved, uploadPayload) {
		t.Fatalf("WRQ saved content mismatch: err=%v len=%d", err, len(saved))
	}

	// 5. WRQ netascii decodes CRLF -> LF
	if _, putErr := tftpClientPut(t, boundAddr, "ascii_up.txt", "netascii", []byte("a\r\nb\r\n")); putErr != 0 {
		t.Fatalf("WRQ netascii failed: %d", putErr)
	}
	savedASCII, err := os.ReadFile(filepath.Join(root1, "ascii_up.txt"))
	if err != nil || string(savedASCII) != "a\nb\n" {
		t.Fatalf("WRQ netascii saved mismatch: err=%v got=%q", err, string(savedASCII))
	}

	// 6. Missing file -> ERROR(1), path traversal -> ERROR(2)
	if _, _, code := tftpClientGet(t, boundAddr, "does_not_exist.bin", "octet"); code != tftpErrFileNotFound {
		t.Fatalf("expected error 1 on missing file, got %d", code)
	}
	if _, _, code := tftpClientGet(t, boundAddr, "../etc/passwd", "octet"); code != tftpErrAccessViolation {
		t.Fatalf("expected error 2 on traversal, got %d", code)
	}

	// 7. Hot-switch root dir
	if err := os.WriteFile(filepath.Join(root2, "newroot.txt"), []byte("hello-root2"), 0644); err != nil {
		t.Fatal(err)
	}
	rootMu.Lock()
	curRoot = root2
	rootMu.Unlock()
	gotSwitched, _, errCode := tftpClientGet(t, boundAddr, "newroot.txt", "octet")
	if errCode != 0 || string(gotSwitched) != "hello-root2" {
		t.Fatalf("TFTP hot-switch failed: errCode=%d got=%q", errCode, string(gotSwitched))
	}
}

func TestTFTPReadOnlyRejectsWRQ(t *testing.T) {
	root := t.TempDir()
	srv := NewTFTPServer(TFTPOptions{
		ReadOnly:   true,
		GetRootDir: func() string { return root },
	})
	if err := srv.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	defer srv.Stop()
	_, _, boundAddr := srv.Status()

	_, errCode := tftpClientPut(t, boundAddr, "blocked.bin", "octet", []byte("nope"))
	if errCode != tftpErrAccessViolation {
		t.Fatalf("expected error 2 on read-only WRQ, got %d", errCode)
	}
}
