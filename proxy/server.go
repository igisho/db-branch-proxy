package proxy

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"github.com/sirupsen/logrus"
)

// Server is a transparent MySQL proxy for branch databases.
// Handshake packets pass through unmodified. Branch detection uses
// the database name from the client handshake. Cloning and GRANT
// operations use the backend's admin connection (separate from proxy pipeline).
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
		go s.handle(conn)
	}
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

	// ---- Phase 1: Read MySQL greeting, forward to client ----
	greet, err := readMySQLPacket(mysql)
	if err != nil {
		log.WithError(err).Error("Read greeting")
		return
	}
	greet = stripClientSSLFromGreeting(greet)
	if _, err := client.Write(greet); err != nil {
		return
	}

	// ---- Phase 2: Read client handshake, extract branch db ----
	hs, err := readMySQLPacket(client)
	if err != nil {
		log.WithError(err).Error("Read handshake")
		return
	}
	userName, dbName := extractHandshakeDB(hs)
	log = log.WithField("db", dbName).WithField("user", userName)

	// ---- Phase 3: If branch, ensure clone + grants exist ----
	if s.bm != nil && dbName != "" && s.bm.IsBranch(dbName) {
		base, bid := s.bm.Parse(dbName)
		log = log.WithFields(logrus.Fields{"base": base, "branch": bid})
		info, err := s.bm.GetOrCreate(context.Background(), base, bid)
		if err != nil {
			log.WithError(err).Error("Branch create failed")
			writeMySQLError(client, 2, 1049, "Failed to create branch database")
			return
		}
		log.WithFields(logrus.Fields{"tables": info.TableCount, "size": info.SizeBytes}).Info("Branch ready")

		// Grant user access on the clone DB.
		if userName != "" {
			if err := s.bm.GrantUserToDB(context.Background(), userName, dbName); err != nil {
				// Log but don't fail — grants may already exist.
				log.WithError(err).Warn("Grant failed — client auth may be denied")
			}
		}
	}

	// ---- Phase 4: Forward handshake to MySQL ----
	if _, err := mysql.Write(hs); err != nil {
		return
	}

	// ---- Phase 5: Transparent auth + query proxying ----
	// After the client handshake is forwarded, keep the rest of the session
	// byte-for-byte transparent. MySQL 8 auth (for example
	// caching_sha2_password) may use multi-step exchanges beyond a single
	// auth-switch packet, and trying to interpret them here can deadlock.

	// ---- Phase 6: If branch, send COM_INIT_DB on MySQL side ----
	// The client already sent the DB name in the handshake, but MySQL
	// may need an explicit USE. Not needed — CONNECT_WITH_DB in handshake
	// already sets the database. We skip this.

	// ---- Phase 7: Bidirectional proxy ----
	s.proxy(client, mysql)
	log.Info("Disconnected")
}

func (s *Server) proxy(client, mysql net.Conn) {
	errc := make(chan error, 2)

	go func() {
		var buf [4096]byte
		for {
			n, err := client.Read(buf[:])
			if err != nil {
				errc <- err
				return
			}
			// USE detection for branch tracking
			if db := extractUseFromPacket(buf[:n]); db != "" && s.bm != nil && s.bm.IsBranch(db) {
				go func(name string) {
					base, bid := s.bm.Parse(name)
					s.bm.GetOrCreate(context.Background(), base, bid)
				}(db)
			}
			if _, err := mysql.Write(buf[:n]); err != nil {
				errc <- err
				return
			}
		}
	}()

	go func() {
		_, err := io.Copy(client, mysql)
		errc <- err
	}()

	<-errc
}

// ---- Protocol helpers (read-only, no auth implementation) ----

func readMySQLPacket(conn net.Conn) ([]byte, error) {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return nil, err
	}
	n := int(hdr[0]) | int(hdr[1])<<8 | int(hdr[2])<<16
	pl := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(conn, pl); err != nil {
			return nil, err
		}
	}
	return append(hdr, pl...), nil
}

// extractHandshakeDB extracts the database name from a MySQL client handshake.
// Format (Protocol 41): 4(header) + 4(caps) + 4(maxPkt) + 1(charset) +
// 23(filler) + user\0 + auth + [db\0] + [plugin\0] + [attrs]
func extractHandshakeDB(raw []byte) (user, db string) {
	if len(raw) < 36 {
		return "", ""
	}
	pl := raw[4:]
	caps := binary.LittleEndian.Uint32(pl[:4])
	if len(pl) == 32 && caps&clientSSL != 0 {
		return "", ""
	}

	pos := 4 + 4 + 1 + 23 // skip caps + maxPkt + charset + filler
	if pos >= len(pl) {
		return "", ""
	}

	// Read username.
	userEnd := pos
	for userEnd < len(pl) && pl[userEnd] != 0 {
		userEnd++
	}
	user = string(pl[pos:userEnd])
	pos = userEnd + 1 // NUL
	if pos >= len(pl) {
		return user, ""
	}

	// Skip auth response according to capability flags.
	var ok bool
	pos, ok = skipAuthResponse(pl, pos, caps)
	if !ok || pos > len(pl) {
		return user, ""
	}
	if pos >= len(pl) {
		return user, ""
	}

	if caps&clientConnectWithDB == 0 {
		return user, ""
	}

	db, nextPos := readNullTerm(pl[pos:])
	if nextPos == 0 {
		return user, ""
	}
	return user, db
}

func extractUseFromPacket(raw []byte) string {
	if len(raw) < 9 || raw[4] != 0x03 {
		return ""
	}
	q := string(raw[5:])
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

func readNullTerm(data []byte) (string, int) {
	if len(data) == 0 {
		return "", 0
	}
	end := 0
	for end < len(data) && data[end] != 0 {
		end++
	}
	if end == len(data) {
		return string(data), end
	}
	if end == 0 && (len(data) == 0 || data[0] == 0) {
		return "", 1
	}
	return string(data[:end]), end + 1
}

const (
	clientConnectWithDB             = 0x00000008
	clientSSL                       = 0x00000800
	clientPluginAuth                = 0x00080000
	clientConnectAttrs              = 0x00100000
	clientPluginAuthLenencClientData = 0x00200000
	clientSecureConnection          = 0x00008000
)

func stripClientSSLFromGreeting(raw []byte) []byte {
	if len(raw) < 4+1+2+4+8+1+2 {
		return raw
	}
	pl := append([]byte(nil), raw[4:]...)
	pos := 0
	pos++ // protocol version
	for pos < len(pl) && pl[pos] != 0 {
		pos++
	}
	if pos+1+4+8+1+2 > len(pl) {
		return raw
	}
	pos++ // server version NUL
	pos += 4 + 8 + 1
	lower := binary.LittleEndian.Uint16(pl[pos : pos+2])
	lower &^= uint16(clientSSL)
	binary.LittleEndian.PutUint16(pl[pos:pos+2], lower)
	if pos+2+1+2+2 > len(pl) {
		return append(raw[:4], pl...)
	}
	upperPos := pos + 2 + 1 + 2
	upper := binary.LittleEndian.Uint16(pl[upperPos : upperPos+2])
	upper &^= uint16(clientSSL >> 16)
	binary.LittleEndian.PutUint16(pl[upperPos:upperPos+2], upper)
	return append(raw[:4], pl...)
}

func skipAuthResponse(pl []byte, pos int, caps uint32) (int, bool) {
	if pos >= len(pl) {
		return pos, false
	}
	if caps&clientPluginAuthLenencClientData != 0 {
		n, used, ok := readLenEncInt(pl[pos:])
		if !ok || pos+used+int(n) > len(pl) {
			return pos, false
		}
		return pos + used + int(n), true
	}
	if caps&clientSecureConnection != 0 {
		n := int(pl[pos])
		pos++
		if pos+n > len(pl) {
			return pos, false
		}
		return pos + n, true
	}
	_, used := readNullTerm(pl[pos:])
	if used == 0 {
		return pos, false
	}
	return pos + used, true
}

func readLenEncInt(data []byte) (uint64, int, bool) {
	if len(data) == 0 {
		return 0, 0, false
	}
	switch data[0] {
	case 0xfc:
		if len(data) < 3 {
			return 0, 0, false
		}
		return uint64(binary.LittleEndian.Uint16(data[1:3])), 3, true
	case 0xfd:
		if len(data) < 4 {
			return 0, 0, false
		}
		return uint64(data[1]) | uint64(data[2])<<8 | uint64(data[3])<<16, 4, true
	case 0xfe:
		if len(data) < 9 {
			return 0, 0, false
		}
		return binary.LittleEndian.Uint64(data[1:9]), 9, true
	case 0xff:
		return 0, 0, false
	default:
		return uint64(data[0]), 1, true
	}
}

func writeMySQLError(conn net.Conn, seq byte, code uint16, msg string) {
	payload := []byte{0xff}
	payload = append(payload, byte(code), byte(code>>8))
	payload = append(payload, '#')
	payload = append(payload, []byte(msg)...)
	pkt := []byte{byte(len(payload)), byte(len(payload) >> 8), byte(len(payload) >> 16), seq}
	pkt = append(pkt, payload...)
	conn.Write(pkt)
}
