package proxy

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"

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

func (s *Server) Stop()                     { if s.listener != nil { s.listener.Close() } }
func (s *Server) setKeepAlive(conn net.Conn) { /* noop for test compat */ }

func (s *Server) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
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

	clientDB := s.handshake(cp)
	if clientDB == "" && cp.client == nil {
		// handshake already closed client on error
		return
	}
	s.bidi(cp)
}

// handshake performs admin authentication to MySQL.
// Returns the database name the client requested (for branch detection).
func (s *Server) handshake(cp *connPair) string {
	// 1. Read MySQL greeting.
	greetPkt, err := readPacket(cp.mysql)
	if err != nil {
		cp.log.WithError(err).Error("Read greeting")
		return ""
	}

	// 2. Forward greeting to client.
	if err := writePacket(cp.client, greetPkt); err != nil {
		cp.log.WithError(err).Error("Write greeting")
		return ""
	}

	// 3. Read client handshake (just to detect branch db).
	hsPkt, err := readPacket(cp.client)
	if err != nil {
		cp.log.WithError(err).Error("Read handshake")
		return ""
	}
	_, _, clientDB, _ := parseClientHandshake(hsPkt)
	cp.log = cp.log.WithFields(logrus.Fields{"db": clientDB})

	// 4. Ensure branch clone exists.
	if clientDB != "" && s.bm.IsBranch(clientDB) {
		base, bid := s.bm.Parse(clientDB)
		cp.log = cp.log.WithFields(logrus.Fields{"base": base, "branch": bid})
		if _, err := s.bm.GetOrCreate(context.Background(), base, bid); err != nil {
			cp.log.WithError(err).Error("Auto-create branch failed")
			s.writeError(cp.client, 2, 1049, "Internal error creating branch")
			return ""
		}
		cp.log.Info("Branch ready")
	}

	// 5. Authenticate to MySQL as admin (always mysql_native_password — no auth switch).
	salt := parseGreetingSalt(greetPkt)
	adminPkt := buildNativeHandshake(s.cfg.DBUser, s.cfg.DBPassword, salt, "")
	if err := writePacket(cp.mysql, &packet{seq: 1, data: adminPkt}); err != nil {
		cp.log.WithError(err).Error("Admin handshake write")
		s.writeError(cp.client, 2, 1045, "Internal auth error")
		return ""
	}

	resp, err := readPacket(cp.mysql)
	if err != nil || isErrorPacket(resp) {
		cp.log.WithError(err).Error("Admin auth failed")
		s.writeError(cp.client, 2, 1045, "Internal auth error")
		return ""
	}
	cp.log.Info("Admin auth OK")

	// 6. Switch to clone DB.
	s.initDB(cp, clientDB)

	// 7. Send OK to client.
	s.writeOK(cp.client, 2, 0, 0)
	return clientDB
}

// buildNativeHandshake builds a mysql_native_password handshake response.
func buildNativeHandshake(user, password string, salt []byte, db string) []byte {
	// Capability flags
	caps := uint32(clientProtocol41 | clientSecureConn | clientPluginAuth | clientDeprecateEOF)
	if db != "" {
		caps |= clientConnectDB
	}

	var buf []byte
	buf = appendU32LE(buf, caps)              // 4: capabilities
	buf = appendU32LE(buf, 0x00ffffff)        // 4: max packet size
	buf = append(buf, 45)                     // 1: charset utf8mb4
	buf = append(buf, make([]byte, 23)...)    // 23: reserved

	// Username
	if user != "" {
		buf = append(buf, []byte(user)...)
	}
	buf = append(buf, 0) // NUL

	// Auth response
	hash := nativeScramble(salt, password)
	buf = append(buf, byte(len(hash)))
	buf = append(buf, hash...)

	// Database
	if db != "" {
		buf = append(buf, []byte(db)...)
		buf = append(buf, 0)
	}

	// Auth plugin name
	buf = append(buf, []byte("mysql_native_password")...)
	buf = append(buf, 0)

	return packWithHeader(buf, 1)
}

// nativeScramble computes mysql_native_password auth response.
// SHA1(password) XOR SHA1(salt + SHA1(SHA1(password)))
func nativeScramble(salt []byte, password string) []byte {
	if password == "" || len(salt) == 0 {
		return nil
	}
	h1 := sha1Hash([]byte(password))
	h2 := sha1Hash(h1)
	stage2 := sha1Hash(append(salt, h2...))
	return xorBytes(stage2, h1)
}

// initDB sends COM_INIT_DB to switch MySQL database.
func (s *Server) initDB(cp *connPair, db string) {
	if db == "" {
		return
	}
	payload := append([]byte{0x02}, []byte(db)...)
	pkt := packWithHeader(payload, 0)
	writePacket(cp.mysql, &packet{seq: 0, data: pkt})
	resp, err := readPacket(cp.mysql)
	if err != nil || isErrorPacket(resp) {
		cp.log.WithError(err).Warn("initDB failed")
	}
}

// writeOK sends a MySQL OK packet to the client.
func (s *Server) writeOK(conn net.Conn, seq byte, affectedRows, lastInsertID uint64) {
	var payload []byte
	payload = append(payload, 0x00) // OK header
	payload = appendLenencInt(payload, affectedRows)
	payload = appendLenencInt(payload, lastInsertID)
	payload = append(payload, 0x02, 0x00) // status = SERVER_STATUS_AUTOCOMMIT
	payload = append(payload, 0x00, 0x00) // warnings = 0
	conn.Write(packWithHeader(payload, int(seq)))
}

// writeError sends a MySQL error packet.
func (s *Server) writeError(conn net.Conn, seq byte, code uint16, msg string) {
	var payload []byte
	payload = append(payload, 0xff) // ERR header
	payload = appendU16LE(payload, code)
	payload = append(payload, '#')
	payload = append(payload, []byte(msg)...)
	conn.Write(packWithHeader(payload, int(seq)))
}

// parseGreetingSalt extracts the 20-byte scramble salt from MySQL greeting.
func parseGreetingSalt(pkt *packet) []byte {
	pl := pkt.payload()
	if len(pl) < 20 {
		return nil
	}
	pos := 1
	for pos < len(pl) && pl[pos] != 0 {
		pos++ // skip server version
	}
	pos++    // NUL
	pos += 4 // connection ID

	// Auth data part 1 (8 bytes).
	salt := make([]byte, 0, 20)
	salt = append(salt, pl[pos:pos+8]...)
	pos += 8
	pos++    // filler byte
	pos += 2 // lower caps
	pos++    // charset
	pos += 2 // status
	pos += 2 // upper caps

	if pos >= len(pl) {
		return salt
	}
	authLen := int(pl[pos])
	pos++
	pos += 10 // reserved

	part2 := authLen - 8
	if part2 > 13 {
		part2 = 13 // safety clamp
	}
	// Read exactly authLen-8 bytes (skip trailing NUL if present).
	end := pos + part2
	if end > len(pl) {
		end = len(pl)
	}
	for i := pos; i < end && len(salt) < 20; i++ {
		if pl[i] != 0 {
			salt = append(salt, pl[i])
		}
	}
	return salt
}

// parseClientHandshake extracts capabilities, user, database, and auth plugin
// from a MySQL client handshake packet.
func parseClientHandshake(pkt *packet) (caps uint32, user, db, plugin string) {
	pl := pkt.payload()
	if len(pl) < 32 {
		return
	}
	caps = binary.LittleEndian.Uint32(pl)
	pos := 4 + 4 + 1 + 23 // skip caps + maxPkt + charset + filler
	if pos >= len(pl) {
		return
	}

	// Username (null-terminated).
	userEnd := pos
	for userEnd < len(pl) && pl[userEnd] != 0 {
		userEnd++
	}
	user = string(pl[pos:userEnd])
	pos = userEnd + 1
	if pos >= len(pl) {
		return
	}

	// Auth response length.
	authLen := int(pl[pos])
	pos += 1 + authLen
	if pos >= len(pl) {
		return
	}

	// Next field: either database name or auth plugin name.
	fieldStart := pos
	for pos < len(pl) && pl[pos] != 0 {
		pos++
	}
	if pos <= fieldStart {
		return
	}
	field := string(pl[fieldStart:pos])
	pos++

	if field == "mysql_native_password" || field == "caching_sha2_password" || field == "sha256_password" {
		plugin = field
		// Next field is database.
		if pos < len(pl) {
			dbStart := pos
			for pos < len(pl) && pl[pos] != 0 {
				pos++
			}
			if pos > dbStart {
				db = string(pl[dbStart:pos])
			}
		}
	} else {
		db = field
	}
	return
}

// bidi transparently proxies data between client and MySQL after handshake.
func (s *Server) bidi(cp *connPair) {
	errc := make(chan error, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// client → mysql
	go func() {
		defer cancel()
		var buf [4096]byte
		for {
			n, err := cp.client.Read(buf[:])
			if err != nil {
				errc <- err
				return
			}
			// Detect USE commands for branch auto-creation.
			if db := extractUse(buf[:n]); db != "" && s.bm != nil && s.bm.IsBranch(db) {
				go func(name string) {
					base, bid := s.bm.Parse(name)
					s.bm.GetOrCreate(ctx, base, bid)
				}(db)
			}
			if _, err := cp.mysql.Write(buf[:n]); err != nil {
				errc <- err
				return
			}
		}
	}()

	// mysql → client
	go func() {
		defer cancel()
		_, err := io.Copy(cp.client, cp.mysql)
		errc <- err
	}()

	// Wait for either direction to close.
	<-errc
	// Drain the other error so the goroutine doesn't block.
	select {
	case <-errc:
	default:
	}
	cp.log.Info("Disconnected")
}

// ---- MySQL wire helpers ----

type packet struct {
	seq  int
	data []byte // header + payload
}

func (p *packet) payload() []byte {
	if p == nil || len(p.data) < 4 {
		return nil
	}
	return p.data[4:]
}

func readPacket(conn net.Conn) (*packet, error) {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return nil, err
	}
	n := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
	seq := int(hdr[3])
	pl := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(conn, pl); err != nil {
			return nil, err
		}
	}
	return &packet{seq: seq, data: append(hdr, pl...)}, nil
}

func writePacket(conn net.Conn, p *packet) error {
	if p == nil || len(p.data) < 4 {
		return nil
	}
	_, err := conn.Write(p.data)
	return err
}

func packWithHeader(payload []byte, seq int) []byte {
	hdr := []byte{byte(len(payload)), byte(len(payload) >> 8), byte(len(payload) >> 16), byte(seq)}
	return append(hdr, payload...)
}

// ---- Auth helpers ----

func isErrorPacket(pkt *packet) bool {
	if pkt == nil {
		return true
	}
	return len(pkt.data) >= 5 && pkt.data[4] == 0xff
}

func sha1Hash(data []byte) []byte {
	h := sha1.Sum(data)
	return h[:]
}

func xorBytes(a, b []byte) []byte {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	res := make([]byte, n)
	for i := 0; i < n; i++ {
		res[i] = a[i] ^ b[i]
	}
	return res
}

// ---- Binary helpers ----

func appendU32LE(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

func appendU16LE(b []byte, v uint16) []byte {
	return append(b, byte(v), byte(v>>8))
}

func appendLenencInt(b []byte, v uint64) []byte {
	if v < 251 {
		return append(b, byte(v))
	}
	if v < 65536 {
		return append(b, 0xfc, byte(v), byte(v>>8))
	}
	if v < 1<<24 {
		return append(b, 0xfd, byte(v), byte(v>>8), byte(v>>16))
	}
	return append(b, 0xfe, byte(v), byte(v>>8), byte(v>>16), byte(v>>24), byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56))
}

// ---- USE detection ----

func extractUse(data []byte) string {
	if len(data) < 9 || data[4] != 0x03 {
		return ""
	}
	q := string(data[5:])
	db, ok := strings.CutPrefix(q, "USE ")
	if !ok {
		db, ok = strings.CutPrefix(q, "use ")
		if !ok {
			return ""
		}
	}
	db, _ = strings.CutSuffix(db, ";")
	return strings.TrimSpace(db)
}

// ---- Capability flags ----

const (
	clientProtocol41  = 1 << 9  // 512
	clientConnectDB   = 1 << 3  // 8
	clientSecureConn  = 1 << 15 // 32768
	clientPluginAuth  = 1 << 19 // 524288
	clientDeprecateEOF = 1 << 24 // 16777216
)
