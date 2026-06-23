package proxy

import (
	"context"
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

	// ---- Phase 4: Forward handshake to MySQL (transparent auth) ----
	if _, err := mysql.Write(hs); err != nil {
		return
	}

	// ---- Phase 5: Forward auth response to client ----
	authResp, err := readMySQLPacket(mysql)
	if err != nil {
		log.WithError(err).Error("Read auth response")
		return
	}
	if _, err := client.Write(authResp); err != nil {
		return
	}

	// Handle auth switch (0xfe - caching_sha2_password)
	for isAuthSwitch(authResp) {
		// Forward auth switch to client
		clientResp, err := readMySQLPacket(client)
		if err != nil {
			return
		}
		if _, err := mysql.Write(clientResp); err != nil {
			return
		}
		// Forward MySQL's response back
		authResp, err = readMySQLPacket(mysql)
		if err != nil {
			return
		}
		if _, err := client.Write(authResp); err != nil {
			return
		}
	}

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
// Format: 4(header) + 4(caps) + 4(maxPkt) + 1(charset) + 23(filler) + user\0 + authLen + auth + [plugin\0] + [db\0]
func extractHandshakeDB(raw []byte) (user, db string) {
	if len(raw) < 36 {
		return "", ""
	}
	pl := raw[4:]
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

	// Skip auth response.
	authLen := int(pl[pos])
	pos += 1 + authLen
	if pos >= len(pl) {
		return user, ""
	}

	// Read next field.
	field, nextPos := readNullTerm(pl[pos:])
	if nextPos == 0 {
		return user, ""
	}
	pos += nextPos

	// If field is an auth plugin, the DB comes after it.
	if field == "mysql_native_password" || field == "caching_sha2_password" || field == "sha256_password" {
		db, _ := readNullTerm(pl[pos:])
		return user, db
	}
	return user, field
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

func isAuthSwitch(raw []byte) bool {
	return len(raw) >= 5 && raw[4] == 0xfe
}

func readNullTerm(data []byte) (string, int) {
	end := 0
	for end < len(data) && data[end] != 0 {
		end++
	}
	if end == 0 && (len(data) == 0 || data[0] == 0) {
		return "", 1
	}
	return string(data[:end]), end + 1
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
