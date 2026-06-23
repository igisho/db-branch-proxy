package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"github.com/sirupsen/logrus"
)

// Server is the MySQL proxy server.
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
	logrus.WithFields(logrus.Fields{
		"port":    cfg.ProxyPort,
		"backend": cfg.DBAddr(),
	}).Info("Proxy listening")
	go srv.serve()
	return srv, nil
}

func (s *Server) Stop() {
	if s.listener != nil { s.listener.Close() }
}

func (s *Server) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil { return }
		go s.handle(conn)
	}
}

type connPair struct {
	client   net.Conn
	mysql    net.Conn
	log      *logrus.Entry
	userName string // remembered from handshake for grant-on-USE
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

	if !s.handshake(cp) { return }
	s.forwardLoop(cp)
}

func (s *Server) handshake(cp *connPair) bool {
	// 1. Forward MySQL greeting to client.
	greet, err := readPacket(cp.mysql)
	if err != nil { cp.log.WithError(err).Error("Read greeting failed"); return false }
	if err := writePacket(cp.client, greet); err != nil { return false }

	// 2. Read client handshake.
	hs, err := readPacket(cp.client)
	if err != nil { cp.log.WithError(err).Error("Read handshake failed"); return false }

	// 3. Detect branch in handshake DB field.
	dbName, userName := parseHandshake(hs.data)
	cp.userName = userName  // remember for USE-grant later
	if dbName != "" && s.bm.IsBranch(dbName) {
		base, bid := s.bm.Parse(dbName)
		cp.log = cp.log.WithFields(logrus.Fields{"db": dbName, "base": base, "branch": bid, "user": userName})
		cp.log.Info("Branch detected")

		// Ensure clone exists (no-op if already ready).
		if _, err := s.bm.GetOrCreate(context.Background(), base, bid); err != nil {
			cp.log.WithError(err).Error("Auto-create branch failed")
			return false
		}

		// Grant privileges on EVERY connection — idempotent, survives container restarts.
		// MySQL 8.0+: GRANT takes effect immediately (no FLUSH PRIVILEGES needed).
		// MySQL 5.7: FLUSH PRIVILEGES is called inside GrantCopyToDB.
		if userName != "" {
			if err := s.bm.GrantUserToDB(context.Background(), userName, dbName); err != nil {
				cp.log.WithError(err).Warn("Grant to branch failed — auth may be denied by MySQL")
				// Continue anyway — maybe grants already exist from previous run.
			}
		}
	}

	// 4. Forward handshake to MySQL (unchanged — grants now exist).
	if err := writePacket(cp.mysql, hs); err != nil { return false }

	// 5. Forward MySQL auth response to client.
	resp, err := readPacket(cp.mysql)
	if err != nil { cp.log.WithError(err).Error("Read response failed"); return false }
	return writePacket(cp.client, resp) == nil
}

func (s *Server) forwardLoop(cp *connPair) {
	done := make(chan struct{})
	errs := make(chan error, 2)

	go func() {
		defer close(done)
		s.forwardClientToMySQL(cp, errs)
	}()
	go func() {
		_, err := io.Copy(cp.client, cp.mysql)
		errs <- err
	}()

	<-done
	cp.mysql.Close()
	cp.log.Info("Connection closed")
}

func (s *Server) forwardClientToMySQL(cp *connPair, errs chan<- error) {
	var buf [4096]byte
	for {
		n, err := cp.client.Read(buf[:])
		if err != nil { errs <- err; return }
		if dbName := extractUse(buf[:n]); dbName != "" && s.bm.IsBranch(dbName) {
			cp.log.WithField("use_db", dbName).Info("USE detected")
			s.bm.Touch(context.Background(), dbName)
			base, bid := s.bm.Parse(dbName)
			if _, err := s.bm.GetOrCreate(context.Background(), base, bid); err != nil {
				cp.log.WithError(err).Error("USE branch create failed")
			}
		}
		if _, err := cp.mysql.Write(buf[:n]); err != nil { errs <- err; return }
	}
}

// ---- Packet I/O ----

type packet struct {
	seq  int
	data []byte
}

func readPacket(conn net.Conn) (*packet, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil { return nil, err }
	length := int(header[0]) | int(header[1])<<8 | int(header[2])<<16
	seq := int(header[3])
	payload := make([]byte, length)
	if _, err := io.ReadFull(conn, payload); err != nil { return nil, err }
	return &packet{seq: seq, data: append(header, payload...)}, nil
}

func writePacket(conn net.Conn, p *packet) error {
	_, err := conn.Write(p.data)
	return err
}

// ---- Handshake parsing ----

// parseHandshake extracts the database name and username from a MySQL handshake packet.
func parseHandshake(data []byte) (dbName, userName string) {
	pl := data[4:] // strip 4-byte header
	if len(pl) < 32 { return "", "" }
	pos := 32

	// Username: from pos to first NUL.
	userStart := pos
	for pos < len(pl) && pl[pos] != 0 { pos++ }
	userName = string(pl[userStart:pos])
	pos++ // skip NUL

	if pos >= len(pl) { return "", "" }

	// Auth response (length-prefixed).
	authLen := int(pl[pos])
	pos += 1 + authLen
	if pos >= len(pl) { return "", "" }

	// Next null-terminated field.
	fieldStart := pos
	for pos < len(pl) && pl[pos] != 0 { pos++ }
	if pos <= fieldStart { return "", "" }

	field := string(pl[fieldStart:pos])

	if isAuthPlugin(field) {
		pos++ // skip NUL
		dbStart := pos
		for pos < len(pl) && pl[pos] != 0 { pos++ }
		if pos > dbStart {
			return string(pl[dbStart:pos]), userName
		}
		return "", ""
	}

	if isDBName(field) {
		return field, userName
	}
	return "", ""
}

func isAuthPlugin(s string) bool {
	return s == "mysql_native_password" || s == "caching_sha2_password" || s == "sha256_password"
}

func isDBName(s string) bool { return len(s) > 0 }

// parseDB is the legacy single-return version for tests.
func parseDB(p *packet) string {
	n, _ := parseHandshake(p.data)
	return n
}

// ---- USE command detection ----

func extractUse(data []byte) string {
	if len(data) < 9 || data[4] != 0x03 { return "" }
	query := string(data[5:])
	dbName, found := strings.CutPrefix(query, "USE ")
	if !found { dbName, found = strings.CutPrefix(query, "use ") }
	if !found { return "" }
	dbName = strings.TrimSuffix(dbName, ";")
	return strings.TrimSpace(dbName)
}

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
