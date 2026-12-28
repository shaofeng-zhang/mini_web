package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tftpOpRRQ   uint16 = 1
	tftpOpWRQ   uint16 = 2
	tftpOpDATA  uint16 = 3
	tftpOpACK   uint16 = 4
	tftpOpERROR uint16 = 5
	tftpOpOACK  uint16 = 6

	tftpErrNotDefined        uint16 = 0
	tftpErrFileNotFound      uint16 = 1
	tftpErrAccessViolation   uint16 = 2
	tftpErrDiskFull          uint16 = 3
	tftpErrIllegalOperation  uint16 = 4
	tftpErrUnknownTransferID uint16 = 5
	tftpErrFileExists        uint16 = 6
	tftpErrNoSuchUser        uint16 = 7
	tftpErrBadOptions        uint16 = 8

	tftpDefaultBlkSize = 512
	tftpMinBlkSize     = 8
	tftpMaxBlkSize     = 65464
	tftpDefaultTimeout = 5 * time.Second
	tftpMaxRetries     = 5
)

// TFTPServer implements a lightweight, pure-stdlib RFC 1350 + RFC 2347/2348/2349 TFTP server
// sharing the live root directory and path safety checks of mini_web.
type TFTPServer struct {
	mu         sync.Mutex
	addr       string
	readOnly   bool
	tempAbs    string
	getRootDir func() string

	conn    *net.UDPConn
	cancel  context.CancelFunc
	running bool
	wg      sync.WaitGroup
}

type TFTPOptions struct {
	ReadOnly   bool
	TempAbs    string
	GetRootDir func() string
}

func NewTFTPServer(opts TFTPOptions) *TFTPServer {
	return &TFTPServer{
		readOnly:   opts.ReadOnly,
		tempAbs:    opts.TempAbs,
		getRootDir: opts.GetRootDir,
	}
}

func (s *TFTPServer) Start(listenAddr string) error {
	listenAddr = normalizeListenAddr(listenAddr, ":69")
	udpAddr, err := net.ResolveUDPAddr("udp", listenAddr)
	if err != nil {
		return fmt.Errorf("TFTP 监听地址无效 (%s): %w", listenAddr, err)
	}

	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	conn, err := net.ListenUDP("udp", udpAddr)
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("TFTP 无法监听 UDP %s: %w", listenAddr, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.conn = conn
	s.addr = listenAddr
	s.cancel = cancel
	s.running = true
	s.mu.Unlock()

	s.wg.Add(1)
	go s.serveLoop(ctx, conn)
	return nil
}

func (s *TFTPServer) Stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	conn := s.conn
	cancel := s.cancel
	s.conn = nil
	s.cancel = nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	s.wg.Wait()
}

func (s *TFTPServer) Status() (running bool, addr string, boundAddr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		boundAddr = s.conn.LocalAddr().String()
	}
	return s.running, s.addr, boundAddr
}

func (s *TFTPServer) serveLoop(ctx context.Context, conn *net.UDPConn) {
	defer s.wg.Done()
	buf := make([]byte, 4096)
	for {
		n, clientAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
			}
			s.mu.Lock()
			stillRunning := s.running
			s.mu.Unlock()
			if !stillRunning {
				return
			}
			continue
		}
		if n < 4 {
			continue
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])

		opcode := binary.BigEndian.Uint16(pkt[:2])
		if opcode != tftpOpRRQ && opcode != tftpOpWRQ {
			_ = sendTFTPError(conn, clientAddr, tftpErrIllegalOperation, "Illegal TFTP operation")
			continue
		}

		req, parseErr := parseTFTPRequest(pkt)
		if parseErr != nil {
			_ = sendTFTPError(conn, clientAddr, tftpErrIllegalOperation, parseErr.Error())
			continue
		}

		s.wg.Add(1)
		go func(r tftpRequest, addr *net.UDPAddr) {
			defer s.wg.Done()
			s.handleRequest(ctx, r, addr)
		}(req, clientAddr)
	}
}

type tftpRequest struct {
	opcode   uint16
	filename string
	mode     string
	opts     map[string]string
}

func parseTFTPRequest(pkt []byte) (tftpRequest, error) {
	opcode := binary.BigEndian.Uint16(pkt[:2])
	fields := bytes.Split(pkt[2:], []byte{0})
	// Expected at least filename, mode, and trailing empty byte after final NUL.
	if len(fields) < 3 {
		return tftpRequest{}, errors.New("malformed TFTP request packet")
	}
	filename := string(fields[0])
	mode := strings.ToLower(string(fields[1]))
	if filename == "" {
		return tftpRequest{}, errors.New("empty filename")
	}
	if mode != "octet" && mode != "netascii" {
		return tftpRequest{}, fmt.Errorf("unsupported transfer mode: %s", mode)
	}

	opts := make(map[string]string)
	rest := fields[2:]
	for i := 0; i+1 < len(rest); i += 2 {
		k := strings.ToLower(string(rest[i]))
		if k == "" {
			break
		}
		v := string(rest[i+1])
		opts[k] = v
	}

	return tftpRequest{
		opcode:   opcode,
		filename: filename,
		mode:     mode,
		opts:     opts,
	}, nil
}

func buildTFTPErrorPacket(code uint16, msg string) []byte {
	pkt := make([]byte, 4+len(msg)+1)
	binary.BigEndian.PutUint16(pkt[0:2], tftpOpERROR)
	binary.BigEndian.PutUint16(pkt[2:4], code)
	copy(pkt[4:], msg)
	pkt[len(pkt)-1] = 0
	return pkt
}

func sendTFTPError(conn *net.UDPConn, addr *net.UDPAddr, code uint16, msg string) error {
	_, err := conn.WriteToUDP(buildTFTPErrorPacket(code, msg), addr)
	return err
}

func buildTFTPACK(block uint16) []byte {
	pkt := make([]byte, 4)
	binary.BigEndian.PutUint16(pkt[0:2], tftpOpACK)
	binary.BigEndian.PutUint16(pkt[2:4], block)
	return pkt
}

func buildTFTPOACK(opts [][2]string) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, tftpOpOACK)
	for _, kv := range opts {
		buf.WriteString(kv[0])
		buf.WriteByte(0)
		buf.WriteString(kv[1])
		buf.WriteByte(0)
	}
	return buf.Bytes()
}

func (s *TFTPServer) resolveTFTPPath(filename string, mustExist bool) (string, string, error) {
	rootAbs := s.getRootDir()
	full, relSlash, err := resolveSafePath(rootAbs, filename, mustExist)
	if err != nil {
		return "", "", err
	}
	if relSlash == "" {
		return "", "", errors.New("文件名不能为空")
	}
	if isSameOrInsideTemp(s.tempAbs, full) {
		return "", "", errors.New("禁止访问断点上传临时目录")
	}
	return full, relSlash, nil
}

func negotiateTFTPOptions(req tftpRequest, fileSize int64) (blkSize int, timeout time.Duration, oackPairs [][2]string, err error) {
	blkSize = tftpDefaultBlkSize
	timeout = tftpDefaultTimeout

	if v, ok := req.opts["blksize"]; ok {
		n, parseErr := strconv.Atoi(v)
		if parseErr != nil || n < tftpMinBlkSize || n > tftpMaxBlkSize {
			return 0, 0, nil, fmt.Errorf("invalid blksize: %s", v)
		}
		blkSize = n
		oackPairs = append(oackPairs, [2]string{"blksize", strconv.Itoa(blkSize)})
	}
	if v, ok := req.opts["timeout"]; ok {
		n, parseErr := strconv.Atoi(v)
		if parseErr != nil || n < 1 || n > 255 {
			return 0, 0, nil, fmt.Errorf("invalid timeout: %s", v)
		}
		timeout = time.Duration(n) * time.Second
		oackPairs = append(oackPairs, [2]string{"timeout", strconv.Itoa(n)})
	}
	if v, ok := req.opts["tsize"]; ok {
		if req.opcode == tftpOpRRQ {
			if fileSize >= 0 {
				oackPairs = append(oackPairs, [2]string{"tsize", strconv.FormatInt(fileSize, 10)})
			}
		} else {
			if sz, parseErr := strconv.ParseInt(v, 10, 64); parseErr == nil && sz >= 0 {
				oackPairs = append(oackPairs, [2]string{"tsize", strconv.FormatInt(sz, 10)})
			}
		}
	}
	return blkSize, timeout, oackPairs, nil
}

func (s *TFTPServer) handleRequest(ctx context.Context, req tftpRequest, clientAddr *net.UDPAddr) {
	// Open a dedicated ephemeral UDP socket (TID) per RFC 1350.
	network := "udp4"
	if clientAddr.IP.To4() == nil {
		network = "udp6"
	}
	xferConn, err := net.ListenUDP(network, &net.UDPAddr{Port: 0})
	if err != nil {
		return
	}
	defer xferConn.Close()

	// Cancel transfer promptly when server stops.
	stopCh := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = xferConn.Close()
		case <-stopCh:
		}
	}()
	defer close(stopCh)

	if req.opcode == tftpOpRRQ {
		s.handleRRQ(xferConn, req, clientAddr)
	} else {
		s.handleWRQ(xferConn, req, clientAddr)
	}
}

func sameUDPAddr(a, b *net.UDPAddr) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Port == b.Port && a.IP.Equal(b.IP)
}

func (s *TFTPServer) handleRRQ(conn *net.UDPConn, req tftpRequest, clientAddr *net.UDPAddr) {
	full, relSlash, err := s.resolveTFTPPath(req.filename, true)
	if err != nil {
		code := tftpErrAccessViolation
		if errors.Is(err, os.ErrNotExist) {
			code = tftpErrFileNotFound
		}
		_ = sendTFTPError(conn, clientAddr, code, err.Error())
		return
	}
	f, err := os.Open(full)
	if err != nil {
		_ = sendTFTPError(conn, clientAddr, tftpErrFileNotFound, "File not found")
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		_ = sendTFTPError(conn, clientAddr, tftpErrAccessViolation, "Cannot read directory")
		return
	}

	var reader io.Reader = f
	fileSize := info.Size()
	if req.mode == "netascii" {
		reader = newNetASCIIEncodeReader(f)
		fileSize = -1 // encoded length differs from raw file size
	}

	blkSize, timeout, oackPairs, optErr := negotiateTFTPOptions(req, fileSize)
	if optErr != nil {
		_ = sendTFTPError(conn, clientAddr, tftpErrBadOptions, optErr.Error())
		return
	}

	recvBuf := make([]byte, 512)
	if len(oackPairs) > 0 {
		oackPkt := buildTFTPOACK(oackPairs)
		if !sendAndWaitACK(conn, clientAddr, oackPkt, 0, timeout, recvBuf) {
			return
		}
	}

	dataBuf := make([]byte, 4+blkSize)
	binary.BigEndian.PutUint16(dataBuf[0:2], tftpOpDATA)

	var block uint16 = 1
	var totalSent int64
	for {
		n, readErr := readFullChunk(reader, dataBuf[4:4+blkSize])
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			_ = sendTFTPError(conn, clientAddr, tftpErrNotDefined, "Read error")
			return
		}
		binary.BigEndian.PutUint16(dataBuf[2:4], block)
		pkt := dataBuf[:4+n]

		if !sendAndWaitACK(conn, clientAddr, pkt, block, timeout, recvBuf) {
			return
		}
		totalSent += int64(n)
		if n < blkSize {
			break
		}
		block++ // uint16 wraparound supports files > 32 MB
	}
	log.Printf("[TFTP] 下载完成: /%s (%s, blksize=%d) -> %s", relSlash, formatBytes(totalSent), blkSize, clientAddr)
}

func readFullChunk(r io.Reader, dst []byte) (int, error) {
	total := 0
	for total < len(dst) {
		n, err := r.Read(dst[total:])
		total += n
		if err != nil {
			return total, err
		}
		if n == 0 {
			break
		}
	}
	return total, nil
}

func sendAndWaitACK(conn *net.UDPConn, clientAddr *net.UDPAddr, pkt []byte, expectedBlock uint16, timeout time.Duration, recvBuf []byte) bool {
	for attempt := 0; attempt <= tftpMaxRetries; attempt++ {
		if _, err := conn.WriteToUDP(pkt, clientAddr); err != nil {
			return false
		}
		deadline := time.Now().Add(timeout)
		for {
			_ = conn.SetReadDeadline(deadline)
			n, from, err := conn.ReadFromUDP(recvBuf)
			if err != nil {
				if ne, ok := err.(net.Error); ok && ne.Timeout() {
					break // retransmit
				}
				return false
			}
			if !sameUDPAddr(from, clientAddr) {
				_ = sendTFTPError(conn, from, tftpErrUnknownTransferID, "Unknown transfer ID")
				continue
			}
			if n < 4 {
				continue
			}
			op := binary.BigEndian.Uint16(recvBuf[:2])
			if op == tftpOpERROR {
				return false
			}
			if op == tftpOpACK {
				ackBlock := binary.BigEndian.Uint16(recvBuf[2:4])
				if ackBlock == expectedBlock {
					return true
				}
				// Ignore duplicate/stale ACK to prevent Sorcerer's Apprentice Syndrome.
			}
		}
	}
	return false
}

func (s *TFTPServer) handleWRQ(conn *net.UDPConn, req tftpRequest, clientAddr *net.UDPAddr) {
	if s.readOnly {
		_ = sendTFTPError(conn, clientAddr, tftpErrAccessViolation, "Server is read-only")
		return
	}
	full, relSlash, err := s.resolveTFTPPath(req.filename, false)
	if err != nil {
		_ = sendTFTPError(conn, clientAddr, tftpErrAccessViolation, err.Error())
		return
	}
	if err := validatePathSegments("/" + relSlash); err != nil {
		_ = sendTFTPError(conn, clientAddr, tftpErrAccessViolation, err.Error())
		return
	}
	parent := filepath.Dir(full)
	if pInfo, err := os.Stat(parent); err != nil || !pInfo.IsDir() {
		_ = sendTFTPError(conn, clientAddr, tftpErrFileNotFound, "Parent directory does not exist")
		return
	}

	blkSize, timeout, oackPairs, optErr := negotiateTFTPOptions(req, -1)
	if optErr != nil {
		_ = sendTFTPError(conn, clientAddr, tftpErrBadOptions, optErr.Error())
		return
	}

	tmpPath := fmt.Sprintf("%s.tftp_tmp_%d", full, time.Now().UnixNano())
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		_ = sendTFTPError(conn, clientAddr, tftpErrAccessViolation, "Cannot create file")
		return
	}
	succeeded := false
	defer func() {
		_ = f.Close()
		if !succeeded {
			_ = os.Remove(tmpPath)
		}
	}()

	var writer io.Writer = f
	var decoder *netASCIIDecodeWriter
	if req.mode == "netascii" {
		decoder = &netASCIIDecodeWriter{dst: f}
		writer = decoder
	}

	var initialReply []byte
	if len(oackPairs) > 0 {
		initialReply = buildTFTPOACK(oackPairs)
	} else {
		initialReply = buildTFTPACK(0)
	}

	recvBuf := make([]byte, 4+blkSize+64)
	var expectedBlock uint16 = 1
	lastReply := initialReply
	var totalWritten int64

	for {
		var payload []byte
		received := false
		for attempt := 0; attempt <= tftpMaxRetries; attempt++ {
			if _, err := conn.WriteToUDP(lastReply, clientAddr); err != nil {
				return
			}
			deadline := time.Now().Add(timeout)
			for {
				_ = conn.SetReadDeadline(deadline)
				n, from, err := conn.ReadFromUDP(recvBuf)
				if err != nil {
					if ne, ok := err.(net.Error); ok && ne.Timeout() {
						break // retransmit last ACK/OACK
					}
					return
				}
				if !sameUDPAddr(from, clientAddr) {
					_ = sendTFTPError(conn, from, tftpErrUnknownTransferID, "Unknown transfer ID")
					continue
				}
				if n < 4 {
					continue
				}
				op := binary.BigEndian.Uint16(recvBuf[:2])
				if op == tftpOpERROR {
					return
				}
				if op != tftpOpDATA {
					continue
				}
				blk := binary.BigEndian.Uint16(recvBuf[2:4])
				if blk == expectedBlock {
					payload = recvBuf[4:n]
					received = true
					break
				}
				// Re-ACK duplicate previous block
				if blk == expectedBlock-1 {
					_, _ = conn.WriteToUDP(buildTFTPACK(blk), clientAddr)
				}
			}
			if received {
				break
			}
		}
		if !received {
			return
		}

		if len(payload) > 0 {
			if _, err := writer.Write(payload); err != nil {
				_ = sendTFTPError(conn, clientAddr, tftpErrDiskFull, "Write error")
				return
			}
			totalWritten += int64(len(payload))
		}

		ackPkt := buildTFTPACK(expectedBlock)
		if len(payload) < blkSize {
			if decoder != nil {
				if err := decoder.Flush(); err != nil {
					_ = sendTFTPError(conn, clientAddr, tftpErrDiskFull, "Write error")
					return
				}
			}
			if err := f.Sync(); err != nil {
				_ = sendTFTPError(conn, clientAddr, tftpErrDiskFull, "Sync error")
				return
			}
			if err := f.Close(); err != nil {
				_ = sendTFTPError(conn, clientAddr, tftpErrDiskFull, "Close error")
				return
			}
			if err := renameWithRetry(tmpPath, full); err != nil {
				_ = os.Remove(full)
				if err2 := renameWithRetry(tmpPath, full); err2 != nil {
					_ = sendTFTPError(conn, clientAddr, tftpErrAccessViolation, "Failed to save file")
					return
				}
			}
			succeeded = true
			// Send final ACK (and linger briefly in case final ACK is lost)
			_, _ = conn.WriteToUDP(ackPkt, clientAddr)
			log.Printf("[TFTP] 上传完成: /%s (%s, blksize=%d) <- %s", relSlash, formatBytes(totalWritten), blkSize, clientAddr)
			return
		}
		lastReply = ackPkt
		expectedBlock++
	}
}

// netASCIIEncodeReader converts LF -> CRLF and bare CR -> CR NUL per RFC 764 / RFC 1350.
type netASCIIEncodeReader struct {
	src     io.Reader
	buf     [4096]byte
	pending []byte
	prevCR  bool
}

func newNetASCIIEncodeReader(r io.Reader) *netASCIIEncodeReader {
	return &netASCIIEncodeReader{src: r}
}

func (r *netASCIIEncodeReader) Read(p []byte) (int, error) {
	if len(r.pending) > 0 {
		n := copy(p, r.pending)
		r.pending = r.pending[n:]
		return n, nil
	}
	n, err := r.src.Read(r.buf[:])
	if n > 0 {
		out := make([]byte, 0, n*2)
		for _, b := range r.buf[:n] {
			if r.prevCR {
				if b == '\n' {
					out = append(out, '\r', '\n')
					r.prevCR = false
					continue
				}
				out = append(out, '\r', 0)
				r.prevCR = false
			}
			if b == '\r' {
				r.prevCR = true
			} else if b == '\n' {
				out = append(out, '\r', '\n')
			} else {
				out = append(out, b)
			}
		}
		if err == io.EOF && r.prevCR {
			out = append(out, '\r', 0)
			r.prevCR = false
		}
		copied := copy(p, out)
		r.pending = out[copied:]
		if copied > 0 {
			return copied, nil
		}
	}
	if err == io.EOF && r.prevCR {
		r.prevCR = false
		out := []byte{'\r', 0}
		copied := copy(p, out)
		r.pending = out[copied:]
		return copied, nil
	}
	return 0, err
}

// netASCIIDecodeWriter converts CRLF -> LF and CR NUL -> CR per RFC 1350.
type netASCIIDecodeWriter struct {
	dst    io.Writer
	prevCR bool
}

func (w *netASCIIDecodeWriter) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p))
	for _, b := range p {
		if w.prevCR {
			w.prevCR = false
			if b == '\n' {
				out = append(out, '\n')
				continue
			}
			if b == 0 {
				out = append(out, '\r')
				continue
			}
			out = append(out, '\r')
		}
		if b == '\r' {
			w.prevCR = true
		} else {
			out = append(out, b)
		}
	}
	if len(out) > 0 {
		if _, err := w.dst.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (w *netASCIIDecodeWriter) Flush() error {
	if w.prevCR {
		w.prevCR = false
		_, err := w.dst.Write([]byte{'\r'})
		return err
	}
	return nil
}
