// Package proxy implements a transparent MySQL protocol proxy.
// When the database name in the MySQL handshake contains a branch separator,
// the proxy auto-creates a cloned branch database before forwarding the connection.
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

// Start begins listening on the configured proxy port.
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

// Stop closes the listener.
func (s *Server) Stop() {
	if s.listener != nil {
		s.listener.Close()
	}
}

func (s *Server) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return // listener closed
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

	// Connect to backend MySQL.
	mysql, err := net.DialTimeout("tcp", s.cfg.DBAddr(), s.cfg.ConnTimeout)
	if err != nil {
		log.WithError(err).Error("Backend connection failed")
		return
	}
	defer mysql.Close()

	cp := &connPair{client: client, mysql: mysql, log: log}
	s.setKeepAlive(client)
	s.setKeepAlive(mysql)

	// Handshake: forward greeting → forward client response (with branch detection).
	if !s.handshake(cp) {
		return
	}

	// Bidirectional forward.
	s.forwardLoop(cp)
}

func (s *Server) handshake(cp *connPair) bool {
	// 1. Read MySQL greeting, forward to client.
	greet, err := readPacket(cp.mysql)
	if err != nil {
		cp.log.WithError(err).Error("Read greeting failed")
		return false
	}
	if err := writePacket(cp.client, greet); err != nil {
		return false
	}

	// 2. Read client handshake.
	hs, err := readPacket(cp.client)
	if err != nil {
		cp.log.WithError(err).Error("Read handshake failed")
		return false
	}

	// 3. Detect branch database name and ensure clone exists.
	if dbName := parseDB(hs); dbName != "" && s.bm.IsBranch(dbName) {
		base, bid := s.bm.Parse(dbName)
		cp.log = cp.log.WithFields(logrus.Fields{"db": dbName, "base": base, "branch": bid})
		cp.log.Info("Branch detected — auto-creating")
		if _, err := s.bm.GetOrCreate(context.Background(), base, bid); err != nil {
			cp.log.WithError(err).Error("Auto-create branch failed — connection will proceed anyway")
		}
	}

	// 4. Forward handshake to MySQL.
	if err := writePacket(cp.mysql, hs); err != nil {
		return false
	}

	// 5. Forward MySQL response to client.
	resp, err := readPacket(cp.mysql)
	if err != nil {
		cp.log.WithError(err).Error("Read response failed")
		return false
	}
	return writePacket(cp.client, resp) == nil
}

func (s *Server) forwardLoop(cp *connPair) {
	done := make(chan struct{})
	errs := make(chan error, 2)

	// Client → MySQL.
	go func() {
		defer close(done)
		s.forwardClientToMySQL(cp, errs)
	}()

	// MySQL → Client.
	go func() {
		_, err := io.Copy(cp.client, cp.mysql)
		errs <- err
	}()

	<-done
	cp.mysql.Close() // stop the io.Copy
	cp.log.Info("Connection closed")
}

func (s *Server) forwardClientToMySQL(cp *connPair, errs chan<- error) {
	var buf [4096]byte
	for {
		n, err := cp.client.Read(buf[:])
		if err != nil {
			errs <- err
			return
		}

		// Check for USE dbname command to detect branch switch.
		if dbName := extractUse(buf[:n]); dbName != "" && s.bm.IsBranch(dbName) {
			base, bid := s.bm.Parse(dbName)
			cp.log.WithFields(logrus.Fields{"use_db": dbName}).Info("USE detected")
			s.bm.Touch(context.Background(), dbName)
			s.bm.GetOrCreate(context.Background(), base, bid)
		}

		if _, err := cp.mysql.Write(buf[:n]); err != nil {
			errs <- err
			return
		}
	}
}

// ---- MySQL packet helpers ----

type packet struct {
	seq  int
	data []byte
}

func readPacket(conn net.Conn) (*packet, error) {
	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, err
	}
	length := int(header[0]) | int(header[1])<<8 | int(header[2])<<16
	seq := int(header[3])
	payload := make([]byte, length)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return nil, err
	}
	return &packet{seq: seq, data: append(header, payload...)}, nil
}

func writePacket(conn net.Conn, p *packet) error {
	_, err := conn.Write(p.data)
	return err
}

// parseDB extracts the database name from a client handshake response packet.
func parseDB(p *packet) string {
	pl := p.data[4:] // strip 4-byte header
	if len(pl) < 32 {
		return ""
	}

	pos := 32 // skip capabilities(4)+maxPacketSize(4)+charset(1)+reserved(23)

	// Skip null-terminated username.
	for pos < len(pl) && pl[pos] != 0 {
		pos++
	}
	pos++ // skip NUL

	if pos >= len(pl) {
		return ""
	}

	// Skip length-prefixed auth response.
	if pos < len(pl) {
		authLen := int(pl[pos])
		pos += 1 + authLen
	}

	if pos >= len(pl) {
		return ""
	}

	// Read next null-terminated field.
	end := pos
	for end < len(pl) && pl[end] != 0 {
		end++
	}
	if end <= pos {
		return ""
	}

	field := string(pl[pos:end])

	// Check if it's an auth plugin name.
	if field == "mysql_native_password" || field == "caching_sha2_password" || field == "sha256_password" {
		pos = end + 1
		start := pos
		for pos < len(pl) && pl[pos] != 0 {
			pos++
		}
		if pos > start {
			return string(pl[start:pos])
		}
		return ""
	}

	if isDBName(field) {
		return field
	}
	return ""
}

func isDBName(s string) bool {
	return len(s) > 0
}

// extractUse parses a USE database_name command from a MySQL COM_QUERY packet.
// Packet layout: header(4) + cmd(1, must be 0x03=COM_QUERY) + "USE {dbname}"
func extractUse(data []byte) string {
	if len(data) < 9 || data[4] != 0x03 {
		return ""
	}
	query := string(data[5:])
	dbName, found := strings.CutPrefix(query, "USE ")
	if !found {
		dbName, found = strings.CutPrefix(query, "use ")
	}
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
