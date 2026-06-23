package proxy

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"github.com/sirupsen/logrus"
)

type Server struct {
	cfg      config.Config
	bm       *branch.Manager
	listener net.Listener
}

func Start(cfg config.Config, bm *branch.Manager) (*Server, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.ProxyPort))
	if err != nil {
		return nil, fmt.Errorf("listen :%d: %w", cfg.ProxyPort, err)
	}
	srv := &Server{cfg: cfg, bm: bm, listener: ln}
	logrus.WithFields(logrus.Fields{"port": cfg.ProxyPort, "backend": cfg.DBAddr()}).Info("Proxy listening")
	go srv.serve()
	return srv, nil
}

func (s *Server) Stop() { if s.listener != nil { s.listener.Close() } }

func (s *Server) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil { return }
		go s.handle(conn)
	}
}

type connPair struct {
	client net.Conn
	mysql  net.Conn
	log    *logrus.Entry
}

func (s *Server) handle(client net.Conn) {
	defer client.Close()
	log := logrus.WithField("client", client.RemoteAddr().String())

	mysql, err := net.DialTimeout("tcp", s.cfg.DBAddr(), s.cfg.ConnTimeout)
	if err != nil {
		log.WithError(err).Error("Backend connection failed")
		return
	}
	defer mysql.Close()

	cp := &connPair{client: client, mysql: mysql, log: log}
	s.setKeepAlive(client)
	s.setKeepAlive(mysql)

	netData := s.handshake(cp)
	if netData == "" { return }

	s.bidi(cp, netData)
}

// handshake performs the full MySQL handshake substituting admin credentials.
// Returns the client's chosen database name (if any, may be a branch) for bidi filtering.
func (s *Server) handshake(cp *connPair) string {
	// 1. Read MySQL greeting (server version, auth challenge).
	greetPkt, err := readPacket(cp.mysql)
	if err != nil { cp.log.WithError(err).Error("Read greeting"); return "" }
	dbName, _ := s.writeHandshakePair(cp, greetPkt)
	return dbName
}

// writeHandshakePair sends the MySQL greeting to the client, reads the client
// handshake, extracts the requested database name, and completes admin
// authentication to MySQL. Returns the database the client requested.
func (s *Server) writeHandshakePair(cp *connPair, greetPkt *packet) (string, string) {
	// Send MySQL greeting to client (client needs server version, salt).
	if err := writePacket(cp.client, greetPkt); err != nil {
		cp.log.WithError(err).Error("Write greeting")
		return "", ""
	}

	// Read client handshake — extract DB name only.
	hsPkt, err := readPacket(cp.client)
	if err != nil {
		cp.log.WithError(err).Error("Read handshake")
		return "", ""
	}

	_, userName, clientDB, _ := parseClientHandshake(hsPkt)
	cp.log = cp.log.WithFields(logrus.Fields{"user": userName, "db": clientDB})

	if clientDB != "" && s.bm.IsBranch(clientDB) {
		base, bid := s.bm.Parse(clientDB)
		cp.log = cp.log.WithFields(logrus.Fields{"base": base, "branch": bid})

		// Ensure clone exists.
		if _, err := s.bm.GetOrCreate(context.Background(), base, bid); err != nil {
			cp.log.WithError(err).Error("Auto-create branch failed")
			s.sendMySQLError(cp.client, 1049, "Internal error creating branch")
			return "", ""
		}
		cp.log.Info("Branch ready")
	}

	// Authenticate to MySQL as admin.
	plugin, salt := parseGreeting(greetPkt)
	adminResp := buildClientHandshake(capFull, s.cfg.DBUser, s.cfg.DBPassword, "", plugin, salt)

	if err := writePacket(cp.mysql, &packet{seq: 1, data: adminResp}); err != nil {
		cp.log.WithError(err).Error("Admin handshake write")
		return "", ""
	}

	authResp, err := readPacket(cp.mysql)
	if err != nil || isMySQLError(authResp) {
		cp.log.WithError(err).Error("Admin auth failed")
		s.sendMySQLError(cp.client, 1045, "Internal auth error")
		return "", ""
	}

	// Handle auth switch (caching_sha2_password sends 0xfe).
	authResp = s.handleAuthSwitch(cp, authResp, salt)
	if authResp == nil {
		return "", ""
	}

	cp.log.Info("Admin auth OK")

	// Switch to clone DB if needed.
	if clientDB != "" {
		s.switchDB(cp, clientDB)
	}

	// Send OK to the client.
	s.sendHandshakeOK(cp.client, 2)
	return clientDB, userName
}

var capFull = uint32(0x0fa205) // extended flags for MySQL native auth

func buildClientHandshake(caps uint32, user, password, db, plugin string, salt []byte) []byte {
	if caps&0x00800000 != 0 { caps |= 0x00080000 } // PLUGIN_AUTH requires SECURE_AUTH

	var buf []byte
	buf = appendUint32(buf, caps)                       // 4: capability flags
	buf = appendUint32(buf, 16777215)                    // 4: max packet size
	buf = append(buf, 45)                                // 1: charset utf8mb4
	buf = append(buf, make([]byte, 23)...)               // 23: filler

	if user != "" {
		buf = append(buf, []byte(user)...)
	}
	buf = append(buf, 0) // NUL

	// Auth response
	hash := scramble(salt, password, plugin)
	if len(hash) > 0 {
		buf = append(buf, byte(len(hash)))
		buf = append(buf, hash...)
	} else {
		buf = append(buf, 0)
	}

	// DB
	if db != "" {
		caps |= 0x0008 // CONNECT_WITH_DB
		binary.LittleEndian.PutUint32(buf[:4], caps)
		buf = append(buf, []byte(db)...)
		buf = append(buf, 0)
	}

	// Auth plugin name
	if caps&0x00080000 != 0 && plugin != "" {
		buf = append(buf, []byte(plugin)...)
		buf = append(buf, 0)
	}

	// Header
	payload := make([]byte, 4+len(buf))
	payload[0] = byte(len(buf))
	payload[1] = byte(len(buf) >> 8)
	payload[2] = byte(len(buf) >> 16)
	payload[3] = 1 // seq
	copy(payload[4:], buf)
	return payload
}

func parseClientHandshake(pkt *packet) (caps uint32, user, db, plugin string) {
	data := pkt.data
	if len(data) < 36 { return }
	payload := data[4:]
	caps = binary.LittleEndian.Uint32(payload)
	pos := 4              // caps
	pos += 4              // max packet
	pos += 1              // charset
	pos += 23             // filler
	userEnd := pos
	for userEnd < len(payload) && payload[userEnd] != 0 { userEnd++ }
	user = string(payload[pos:userEnd])
	pos = userEnd + 1
	if pos >= len(payload) { return }

	// Auth response length
	authLen := 0
	if pos < len(payload) {
		authLen = int(payload[pos])
	}
	pos += 1 + authLen
	if pos >= len(payload) { return }

	// Next null-terminated string: could be DB or auth plugin
	fieldStart := pos
	for pos < len(payload) && payload[pos] != 0 { pos++ }
	if pos <= fieldStart { return }
	field := string(payload[fieldStart:pos])
	pos++

	if isAuthPlugin(field) {
		plugin = field
		if pos < len(payload) {
			dbStart := pos
			for pos < len(payload) && payload[pos] != 0 { pos++ }
			if pos > dbStart { db = string(payload[dbStart:pos]) }
		}
	} else {
		db = field
	}
	return
}

func (s *Server) handleAuthSwitch(cp *connPair, resp *packet, salt []byte) *packet {
	data := resp.data
	if len(data) >= 5 && data[4] == 0xfe {
		cp.log.Info("Auth switch")
		payload := data[5:]
		end := 0
		for end < len(payload) && payload[end] != 0 { end++ }
		plugin := string(payload[:end])
		authData := payload[end+1:]
		hash := scramble(authData, s.cfg.DBPassword, plugin)
		response := buildPayload(hash, resp.seq+1)
		if err := writePacket(cp.mysql, &packet{seq: resp.seq + 1, data: response}); err != nil {
			return nil
		}
		res, err := readPacket(cp.mysql)
		if err != nil { return nil }
		if isMySQLError(res) {
			cp.log.Error("Auth switch failed")
			return nil
		}
		return res
	}
	return resp
}

func (s *Server) switchDB(cp *connPair, dbName string) {
	cmd := append([]byte{0x02}, []byte(dbName)...)
	req := buildPayload(cmd, 0)
	writePacket(cp.mysql, &packet{seq: 0, data: req})
	resp, err := readPacket(cp.mysql)
	if err != nil || isMySQLError(resp) {
		cp.log.WithError(err).Error("Switch DB failed")
	}
}

func (s *Server) sendHandshakeOK(conn net.Conn, seq int) {
	ok := buildHandshakeOK(seq)
	conn.Write(ok)
}

func buildHandshakeOK(seq int) []byte {
	okPayload := []byte{0, 0, 0x02, 0, 0x02, 0, 0, 0}
	if seq != 0 { okPayload[3] = byte(seq) }
	return okPayload
}

func (s *Server) sendMySQLError(conn net.Conn, code uint16, msg string) {
	data := make([]byte, 4+13+len(msg))
	data[3] = 2 // seq
	pos := 4
	data[pos] = 0xff; pos++
	binary.LittleEndian.PutUint16(data[pos:], code); pos += 2
	data[pos] = '#'; pos++
	copy(data[pos:], msg); pos += len(msg)
	conn.Write(data[:pos])
}

// bidi forwards data between client and MySQL after handshake.
// Filters USE commands for branch detection.
func (s *Server) bidi(cp *connPair, clientDB string) {
	errc := make(chan error, 2)

	go func() {
		var buf [4096]byte
		for {
			n, err := cp.client.Read(buf[:])
			if err != nil { errc <- err; return }
			if db := extractUse(buf[:n]); db != "" && s.bm.IsBranch(db) {
				s.bm.Touch(context.Background(), db)
				base, bid := s.bm.Parse(db)
				s.bm.GetOrCreate(context.Background(), base, bid)
			}
			if _, err := cp.mysql.Write(buf[:n]); err != nil { errc <- err; return }
		}
	}()

	go func() {
		_, err := io.Copy(cp.client, cp.mysql)
		errc <- err
	}()

	<-errc
	cp.log.Info("Disconnected")
}

// ---- MySQL packet helpers ----

type packet struct {
	seq  int
	data []byte
}

func readPacket(conn net.Conn) (*packet, error) {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil { return nil, err }
	n := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
	seq := int(hdr[3])
	pl := make([]byte, n)
	if _, err := io.ReadFull(conn, pl); err != nil { return nil, err }
	return &packet{seq: seq, data: append(hdr, pl...)}, nil
}

func writePacket(conn net.Conn, p *packet) error {
	_, err := conn.Write(p.data)
	return err
}

func buildPayload(data []byte, seq int) []byte {
	hdr := []byte{byte(len(data)), byte(len(data) >> 8), byte(len(data) >> 16), byte(seq)}
	return append(hdr, data...)
}

// ---- Greeting parsing ----

func parseGreeting(pkt *packet) (plugin string, salt []byte) {
	data := pkt.data
	if len(data) < 5 { return "mysql_native_password", nil }
	pl := data[4:]
	pos := 1
	for pos < len(pl) && pl[pos] != 0 { pos++ } // server version
	pos++ // NUL
	pos += 4 // connection ID
	if pos+8 > len(pl) { return "mysql_native_password", nil }
	salt = append(salt, pl[pos:pos+8]...)
	pos += 8
	pos++ // filler
	pos += 2 // lower caps
	pos++    // charset
	pos += 2 // status
	pos += 2 // upper caps
	if pos >= len(pl) { return "mysql_native_password", salt }
	authLen := int(pl[pos])
	pos++
	pos += 10 // reserved
	part2 := authLen - 8
	if part2 > 0 && pos+part2 <= len(pl) {
		salt = append(salt, pl[pos:pos+part2]...)
		pos += part2
	}
	pluginStart := pos
	for pos < len(pl) && pl[pos] != 0 { pos++ }
	if pos > pluginStart { plugin = string(pl[pluginStart:pos]) }
	if plugin == "" { plugin = "mysql_native_password" }
	return
}

func scramble(salt []byte, password, plugin string) []byte {
	if password == "" { return nil }
	if plugin == "caching_sha2_password" {
		return xorBytes(sha256Hash(sha256Hash([]byte(password))), salt)
	}
	// mysql_native_password
	h1 := sha1Hash([]byte(password))
	h2 := sha1Hash(h1)
	return xorBytes(sha1Hash(append(salt, h2...)), h1)
}

// ---- USE detection ----

func extractUse(data []byte) string {
	if len(data) < 9 || data[4] != 0x03 { return "" }
	q := string(data[5:])
	db, ok := strings.CutPrefix(q, "USE ")
	if !ok { db, ok = strings.CutPrefix(q, "use ") }
	if !ok { return "" }
	db, _ = strings.CutSuffix(db, ";")
	return strings.TrimSpace(db)
}

// ---- Auth helpers ----

func isAuthPlugin(s string) bool {
	return s == "mysql_native_password" || s == "caching_sha2_password" || s == "sha256_password"
}

func isMySQLError(pkt *packet) bool {
	if pkt == nil { return true }
	return len(pkt.data) >= 5 && pkt.data[4] == 0xff
}

func isOKPacket(pkt *packet) bool {
	if pkt == nil || len(pkt.data) < 5 { return false }
	return pkt.data[4] == 0x00
}

// ---- Crypto ----

func sha1Hash(data []byte) []byte {
	h := sha1.Sum(data)
	return h[:]
}

func sha256Hash(data []byte) []byte {
	h := sha256.Sum256(data)
	return h[:]
}

func xorBytes(a, b []byte) []byte {
	n := len(a)
	if len(b) < n { n = len(b) }
	res := make([]byte, n)
	for i := 0; i < n; i++ { res[i] = a[i] ^ b[i] }
	return res
}

// ---- Binary helpers ----

func appendUint32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// ---- Networking ----

func (s *Server) setKeepAlive(conn net.Conn) {
	if tcp, ok := conn.(*net.TCPConn); ok {
		tcp.SetKeepAlive(true)
		tcp.SetKeepAlivePeriod(s.cfg.KeepAlive)
		if raw, err := tcp.SyscallConn(); err == nil {
			raw.Control(func(fd uintptr) {
				syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_NODELAY, 1)
			})
		}
	}
}
