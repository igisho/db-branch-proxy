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
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"github.com/sirupsen/logrus"
)

// Capability flags.
const (
	cLongPassword = 1 << iota
	cFoundRows
	cLongFlag
	cConnectWithDB
	cNoSchema
	cCompress
	cODBC
	cLocalFiles
	cIgnoreSpace
	cProtocol41
	cInteractive
	cSSL
	cIgnoreSigpipe
	cTransactions
	cReserved
	cSecureConnection
	cMultiStatements
	cMultiResults
	cPSMultiResults
	cPluginAuth
	cConnectAttrs
	cPluginAuthLenenc
	cCanHandleExpiredPasswords
	cSessionTrack
	cDeprecateEOF
)

var capClient = uint32(
	cLongPassword | cFoundRows | cLongFlag | cConnectWithDB |
		cProtocol41 | cTransactions | cSecureConnection |
		cMultiStatements | cMultiResults | cPSMultiResults |
		cPluginAuth | cConnectAttrs | cPluginAuthLenenc |
		cCanHandleExpiredPasswords | cSessionTrack | cDeprecateEOF,
)

// Server is the MySQL proxy.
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
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer func() {
				if r := recover(); r != nil {
					logrus.WithField("panic", r).Error("Proxy panic recovered")
				}
				c.Close()
			}()
			s.handle(c)
		}(conn)
	}
}

type chanConn struct {
	conn net.Conn
	rx   chan []byte
	tx   chan []byte
	done chan struct{}
}

func startChan(c net.Conn) *chanConn {
	cc := &chanConn{conn: c, rx: make(chan []byte, 1), tx: make(chan []byte, 1), done: make(chan struct{})}
	go func() {
		defer close(cc.done)
		for {
			hdr := make([]byte, 4)
			if _, err := io.ReadFull(c, hdr); err != nil {
				return
			}
			n := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
			pl := make([]byte, n)
			if n > 0 {
				if _, err := io.ReadFull(c, pl); err != nil {
					return
				}
			}
			cc.rx <- append(hdr, pl...)
		}
	}()
	go func() {
		for pkt := range cc.tx {
			if _, err := c.Write(pkt); err != nil {
				return
			}
		}
	}()
	return cc
}

func (cc *chanConn) read() []byte {
	select {
	case p := <-cc.rx:
		return p
	case <-cc.done:
		return nil
	}
}

func (cc *chanConn) write(p []byte) {
	select {
	case cc.tx <- p:
	case <-cc.done:
	}
}

func (cc *chanConn) close() {
	cc.conn.Close()
}

// ---- handle ----

func (s *Server) handle(client net.Conn) {
	log := logrus.WithField("client", client.RemoteAddr().String())

	mysqlConn, err := net.DialTimeout("tcp", s.cfg.DBAddr(), s.cfg.ConnTimeout)
	if err != nil {
		log.WithError(err).Error("Backend connection failed")
		return
	}
	defer mysqlConn.Close()

	cc := startChan(client)
	ms := startChan(mysqlConn)
	defer ms.close()

	// 1. Read MySQL greeting.
	raw := ms.read()
	if raw == nil || len(raw) < 5 {
		log.Error("No greeting from MySQL")
		return
	}
	greet := &pkt{data: raw}

	// 2. Forward to client.
	cc.write(raw)

	// 3. Read client handshake.
	raw = cc.read()
	if raw == nil || len(raw) < 36 {
		log.Error("No handshake from client")
		return
	}
	_, _, clientDB, _ := parseHS(raw)

	log = log.WithFields(logrus.Fields{"db": clientDB, "branch": clientDB})

	// 4. Ensure branch exists.
	if s.bm != nil && clientDB != "" && s.bm.IsBranch(clientDB) {
		base, bid := s.bm.Parse(clientDB)
		log = log.WithFields(logrus.Fields{"base": base, "branch": bid})
		_, err := s.bm.GetOrCreate(context.Background(), base, bid)
		if err != nil {
			log.WithError(err).Error("Branch create failed")
			errPkt(1049, "Branch create failed", 2)
			cc.write(errPkt(1049, "Branch create failed", 2))
			return
		}
		log.Info("Branch ready")
	}

	// 5. Authenticate as admin.
	plugin, salt := parseGreeting(greet)
	ok := s.adminAuth(ms, plugin, salt)
	if !ok {
		log.Error("Admin auth failed")
		cc.write(errPkt(1045, "Admin auth failed", 2))
		return
	}
	log.Info("Admin auth OK")

	// 6. Switch to clone DB.
	if clientDB != "" {
		s.switchDB(ms, clientDB)
	}

	// 7. Send OK to client.
	cc.write(okPkt(0, 0, 2))

	// 8. Bidirectional proxy.
	s.proxy(cc, ms)
}

// adminAuth authenticates to MySQL using proxy credentials.
func (s *Server) adminAuth(ms *chanConn, plugin string, salt []byte) bool {
	if len(salt) == 0 {
		return false
	}

	// Try mysql_native_password first.
	if plugin == "mysql_native_password" {
		return s.tryNative(ms, salt)
	}

	// For caching_sha2_password: send initial fast-auth, handle auth switch.
	hash := sha256Scramble(salt, s.cfg.DBPassword)
	authPkt := buildAuthPkt(s.cfg.DBUser, hash, "", "caching_sha2_password", 1)
	ms.write(authPkt)

	resp := ms.read()
	if resp == nil {
		return false
	}

	// Auth switch (0xfe)?
	if len(resp) >= 5 && resp[4] == 0xfe {
		// Parse: 0xfe + plugin\0 + data
		pl := resp[4:] // skip header
		if len(pl) < 2 {
			return false
		}
		// pl[0] = 0xfe
		end := 1
		for end < len(pl) && pl[end] != 0 {
			end++
		}
		// switchPlugin := string(pl[1:end])
		authData := pl[end+1:]
		// Full auth: send plain password XOR'd with authData
		plain := make([]byte, len(s.cfg.DBPassword)+1)
		copy(plain, s.cfg.DBPassword)
		// XOR with authData
		for i := range plain {
			if i < len(authData) {
				plain[i] ^= authData[i]
			}
		}
		// special marker for "full auth" = append NUL
		response := buildAuthPkt("", plain, "", "", int(resp[3])+1)
		ms.write(response)

		resp = ms.read()
		if resp == nil {
			return false
		}
	}

	// Check response: OK (0x00) or Error (0xff)?
	if len(resp) < 5 {
		return false
	}
	if resp[4] == 0x00 {
		return true
	}
	if resp[4] == 0xff {
		return false
	}
	return false
}

func (s *Server) tryNative(ms *chanConn, salt []byte) bool {
	hash := nativeScramble(salt, s.cfg.DBPassword)
	authPkt := buildAuthPkt(s.cfg.DBUser, hash, "", "mysql_native_password", 1)
	ms.write(authPkt)

	resp := ms.read()
	if resp == nil || len(resp) < 5 {
		return false
	}
	if resp[4] == 0x00 {
		return true
	}
	if resp[4] == 0xff {
		return false
	}
	// Auth switch? Unusual for native_password but handle it.
	if resp[4] == 0xfe {
		// Same as caching_sha2_password auth switch
		pl := resp[4:]
		end := 1
		for end < len(pl) && pl[end] != 0 {
			end++
		}
		authData := pl[end+1:]
		plain := make([]byte, len(s.cfg.DBPassword)+1)
		copy(plain, s.cfg.DBPassword)
		for i := range plain {
			if i < len(authData) {
				plain[i] ^= authData[i]
			}
		}
		response := buildAuthPkt("", plain, "", "", int(resp[3])+1)
		ms.write(response)
		resp = ms.read()
		if resp == nil || len(resp) < 5 {
			return false
		}
		return resp[4] == 0x00
	}
	return false
}

func (s *Server) switchDB(ms *chanConn, db string) {
	payload := append([]byte{0x02}, []byte(db)...)
	pkt := buildPkt(payload, 0)
	ms.write(pkt)
	ms.read() // discard response
}

// proxy bidirectionally copies packets.
func (s *Server) proxy(cc, ms *chanConn) {
	// Interleave: client→mysql with USE detection, mysql→client straight.
	errCh := make(chan struct{}, 2)

	go func() {
		defer func() { errCh <- struct{}{} }()
		for {
			p := cc.read()
			if p == nil {
				return
			}
			// Detect USE for branch tracking.
			if db := extractUse(p); db != "" && s.bm != nil && s.bm.IsBranch(db) {
				go func(name string) {
					base, bid := s.bm.Parse(name)
					s.bm.GetOrCreate(context.Background(), base, bid)
				}(db)
			}
			ms.write(p)
		}
	}()

	go func() {
		defer func() { errCh <- struct{}{} }()
		for {
			p := ms.read()
			if p == nil {
				return
			}
			cc.write(p)
		}
	}()

	<-errCh
	// Drain the other direction briefly.
	select {
	case <-errCh:
	case <-time.After(100 * time.Millisecond):
	}
}

// ---- Packet builders ----

func buildAuthPkt(user string, auth []byte, db, plugin string, seq int) []byte {
	var buf []byte
	buf = appendU32LE(buf, capClient)
	buf = appendU32LE(buf, 0x00ffffff)
	buf = append(buf, 45)                   // utf8mb4
	buf = append(buf, make([]byte, 23)...) // reserved

	if user != "" {
		buf = append(buf, []byte(user)...)
	}
	buf = append(buf, 0) // NUL

	buf = append(buf, byte(len(auth)))
	buf = append(buf, auth...)

	if db != "" {
		buf = append(buf, []byte(db)...)
		buf = append(buf, 0)
	}

	if plugin != "" {
		buf = append(buf, []byte(plugin)...)
		buf = append(buf, 0)
	}

	return buildPkt(buf, seq)
}

func okPkt(affected, lastInsertID uint64, seq int) []byte {
	var p []byte
	p = append(p, 0x00) // OK
	p = appendLenenc(p, affected)
	p = appendLenenc(p, lastInsertID)
	p = append(p, 0x02, 0x00) // autocommit
	p = append(p, 0x00, 0x00) // warnings
	return buildPkt(p, seq)
}

func errPkt(code uint16, msg string, seq int) []byte {
	var p []byte
	p = append(p, 0xff) // ERR
	p = appendU16LE(p, code)
	p = append(p, '#')
	p = append(p, []byte(msg)...)
	return buildPkt(p, seq)
}

func buildPkt(payload []byte, seq int) []byte {
	hdr := []byte{byte(len(payload)), byte(len(payload) >> 8), byte(len(payload) >> 16), byte(seq)}
	return append(hdr, payload...)
}

// ---- Greeting parsing ----

type pkt struct{ data []byte }

func (p *pkt) payload() []byte {
	if len(p.data) < 4 {
		return nil
	}
	return p.data[4:]
}

func parseGreeting(p *pkt) (plugin string, salt []byte) {
	pl := p.payload()
	if len(pl) < 20 {
		return "", nil
	}
	pos := 1
	for pos < len(pl) && pl[pos] != 0 {
		pos++
	}
	pos++    // NUL
	pos += 4 // conn ID

	if pos+8 > len(pl) {
		return "", nil
	}
	salt = append(salt, pl[pos:pos+8]...)
	pos += 8
	pos++    // filler
	pos += 2 // lower caps
	pos++    // charset
	pos += 2 // status
	pos += 2 // upper caps

	if pos >= len(pl) {
		return "", salt
	}
	authLen := int(pl[pos])
	pos++
	pos += 10 // reserved

	// Read part 2 (up to 13 bytes). Salt = max 20 non-NUL bytes.
	// Always advance pos by full remaining count so we land on plugin name.
	remaining := authLen - 8
	if remaining > 13 {
		remaining = 13
	}
	for i := 0; i < remaining && pos < len(pl); i++ {
		if pl[pos] != 0 && len(salt) < 20 {
			salt = append(salt, pl[pos])
		}
		pos++
	}

	// Auth plugin name (null-terminated).
	pluginStart := pos
	for pos < len(pl) && pl[pos] != 0 {
		pos++
	}
	if pos > pluginStart {
		plugin = string(pl[pluginStart:pos])
	}
	if plugin == "" {
		plugin = "mysql_native_password"
	}
	return
}

// ---- Handshake parsing ----

func parseHS(raw []byte) (caps uint32, user, db, plugin string) {
	if len(raw) < 36 {
		return
	}
	pl := raw[4:]
	caps = binary.LittleEndian.Uint32(pl)
	pos := 4 + 4 + 1 + 23 // caps + maxPkt + charset + filler
	if pos >= len(pl) {
		return
	}

	userEnd := pos
	for userEnd < len(pl) && pl[userEnd] != 0 {
		userEnd++
	}
	user = string(pl[pos:userEnd])
	pos = userEnd + 1
	if pos >= len(pl) {
		return
	}

	authLen := int(pl[pos])
	pos += 1 + authLen
	if pos >= len(pl) {
		return
	}

	field, nextPos := nullTerm(pl[pos:])
	pos += nextPos

	switch field {
	case "mysql_native_password", "caching_sha2_password", "sha256_password":
		plugin = field
		if pos < len(pl) {
			db, _ = nullTerm(pl[pos:])
		}
	default:
		db = field
	}
	return
}

func nullTerm(data []byte) (string, int) {
	end := 0
	for end < len(data) && data[end] != 0 {
		end++
	}
	return string(data[:end]), end + 1
}

// ---- Auth scramble ----

func nativeScramble(salt []byte, password string) []byte {
	if password == "" || len(salt) == 0 {
		return nil
	}
	h1 := sha1Hash([]byte(password))
	h2 := sha1Hash(h1)
	return xorBytes(sha1Hash(append(salt, h2...)), h1)
}

func sha256Scramble(salt []byte, password string) []byte {
	if password == "" || len(salt) == 0 {
		return nil
	}
	// XOR(SHA256(password), SHA256(SHA256(SHA256(password)) + salt))
	h1 := sha256Hash([]byte(password))
	h2 := sha256Hash(h1)
	h3 := sha256Hash(append(h2, salt...))
	return xorBytes(h1, h3)
}

// ---- Crypto helpers ----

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

func appendLenenc(b []byte, v uint64) []byte {
	if v < 251 {
		return append(b, byte(v))
	}
	if v < 65536 {
		return append(b, 0xfc, byte(v), byte(v>>8))
	}
	if v < 1<<24 {
		return append(b, 0xfd, byte(v), byte(v>>8), byte(v>>16))
	}
	return append(b, 0xfe, byte(v), byte(v>>8), byte(v>>16), byte(v>>24),
		byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56))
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
