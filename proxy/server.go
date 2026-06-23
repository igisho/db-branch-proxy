// Package proxy implements a transparent MySQL protocol proxy that intercepts
// the database name from client handshakes and USE commands. When the database
// name contains the configured branch separator (default __), the proxy
// auto-creates a cloned branch database on first connect.
//
// Architecture:
//
//	Client App ──▶ Proxy (port 3308) ──▶ Real MySQL (port 3306)
//
// The proxy is fully transparent — clients don't need any special drivers or
// connection string changes beyond using the branch-separated database name.
package proxy

import (
	"context"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"syscall"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"github.com/sirupsen/logrus"
)

// Server is the MySQL protocol proxy server.
type Server struct {
	cfg     config.Config
	bm      *branch.Manager
	listener net.Listener
}

// NewServer creates a new proxy server.
func NewServer(cfg config.Config, bm *branch.Manager) *Server {
	return &Server{cfg: cfg, bm: bm}
}

// Start begins listening on the configured proxy port.
func (s *Server) Start(ctx context.Context) error {
	var err error
	s.listener, err = net.Listen("tcp", fmt.Sprintf(":%d", s.cfg.ProxyPort))
	if err != nil {
		return fmt.Errorf("listen on :%d: %w", s.cfg.ProxyPort, err)
	}

	logrus.WithFields(logrus.Fields{
		"proxy_port": s.cfg.ProxyPort,
		"backend":    s.cfg.Backend,
		"db_addr":    s.cfg.DBAddr(),
	}).Info("Proxy server listening")

	go s.acceptLoop(ctx)
	return nil
}

// Stop gracefully shuts down the listener.
func (s *Server) Stop() error {
	if s.listener != nil {
		return s.listener.Close()
	}
	return nil
}

// acceptLoop accepts connections until the context is cancelled.
func (s *Server) acceptLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
				logrus.WithError(err).Error("Accept failed")
				continue
			}
		}
		go s.handleConnection(ctx, conn)
	}
}

// handleConnection processes a single client connection through the proxy.
func (s *Server) handleConnection(ctx context.Context, clientConn net.Conn) {
	defer clientConn.Close()

	clientAddr := clientConn.RemoteAddr().String()
	log := logrus.WithField("client", clientAddr)
	log.Info("New connection")

	// Connect to real MySQL server.
	mysqlConn, err := net.DialTimeout("tcp", s.cfg.DBAddr(), s.cfg.ConnectionTimeout)
	if err != nil {
		log.WithError(err).Error("Failed to connect to backend MySQL")
		return
	}
	defer mysqlConn.Close()

	// Configure keepalive and TCP optimizations.
	s.configureKeepAlive(mysqlConn)
	s.configureKeepAlive(clientConn)
	mysqlConn.SetDeadline(time.Now().Add(s.cfg.ReadTimeout))
	clientConn.SetDeadline(time.Now().Add(s.cfg.ReadTimeout))

	// ---- MySQL handshake phase ----

	// 1. Read server greeting.
	serverGreeting, err := readPacket(mysqlConn)
	if err != nil {
		log.WithError(err).Error("Failed to read MySQL server greeting")
		return
	}
	if err := writePacket(clientConn, serverGreeting); err != nil {
		log.WithError(err).Error("Failed to forward server greeting")
		return
	}

	// 2. Read client handshake response.
	clientHandshake, err := readPacket(clientConn)
	if err != nil {
		log.WithError(err).Error("Failed to read client handshake")
		return
	}

	// 3. Extract database name and handle branching.
	dbName := parseDatabaseName(clientHandshake)
	log = log.WithField("db", dbName)

	if dbName != "" && s.bm.IsBranch(dbName) {
		baseDB, branchID := s.bm.ParseDBName(dbName)
		log = log.WithFields(logrus.Fields{
			"base_db":   baseDB,
			"branch_id": branchID,
		})
		log.Info("Branch database detected — ensuring clone exists")

		if _, err := s.bm.GetOrCreateBranch(ctx, baseDB, branchID); err != nil {
			log.WithError(err).Error("Failed to create branch")
			// Let the connection proceed — MySQL will return an error
			// about the database not existing, which is informative.
		}
	}

	// 4. Forward handshake to MySQL.
	if err := writePacket(mysqlConn, clientHandshake); err != nil {
		log.WithError(err).Error("Failed to forward handshake to MySQL")
		return
	}

	// 5. Read and forward MySQL response.
	serverResponse, err := readPacketWithTimeout(mysqlConn, s.cfg.ReadTimeout)
	if err != nil {
		log.WithError(err).Warn("Timeout reading MySQL response, sending OK")
		s.sendGenericOK(clientConn, 2)
	} else {
		if err := writePacket(clientConn, serverResponse); err != nil {
			log.WithError(err).Error("Failed to forward server response")
			return
		}
	}

	log.Info("Handshake completed")

	// Clear deadlines for normal operation.
	mysqlConn.SetDeadline(time.Time{})
	clientConn.SetDeadline(time.Time{})

	// ---- Bidirectional forwarding phase ----

	done := make(chan struct{})

	// Client → MySQL (intercept USE commands for branch detection).
	go func() {
		defer close(done)
		s.forwardWithUseInterception(clientConn, mysqlConn, log)
	}()

	// MySQL → Client
	io.Copy(clientConn, mysqlConn)

	<-done
	log.Info("Connection closed")
}

// forwardWithUseInterception forwards client data to MySQL while watching for
// USE dbname commands that might switch to a branched database.
func (s *Server) forwardWithUseInterception(clientConn, mysqlConn net.Conn, log *logrus.Entry) {
	buffer := make([]byte, 4096)
	for {
		n, err := clientConn.Read(buffer)
		if err != nil {
			if err != io.EOF {
				log.WithError(err).Error("Read error from client")
			}
			return
		}

		if n > 0 {
			// Detect USE command and handle branch auto-creation.
			if dbName := extractUseDatabase(buffer[:n]); dbName != "" && s.bm.IsBranch(dbName) {
				baseDB, branchID := s.bm.ParseDBName(dbName)
				log.WithFields(logrus.Fields{
					"use_db":    dbName,
					"base_db":   baseDB,
					"branch_id": branchID,
				}).Info("USE command for branch detected")

				s.bm.Touch(dbName)
				if _, err := s.bm.GetOrCreateBranch(context.Background(), baseDB, branchID); err != nil {
					log.WithError(err).Error("Failed to create branch from USE command")
				}
			} else if dbName != "" && s.bm.IsBranch(dbName) {
				s.bm.Touch(dbName)
			}
		}

		if _, err := mysqlConn.Write(buffer[:n]); err != nil {
			log.WithError(err).Error("Write error to MySQL")
			return
		}
	}
}

// configureKeepAlive sets TCP keepalive and TCP_NODELAY on the connection.
func (s *Server) configureKeepAlive(conn net.Conn) {
	if tcpConn, ok := conn.(*net.TCPConn); ok {
		tcpConn.SetKeepAlive(true)
		tcpConn.SetKeepAlivePeriod(s.cfg.KeepAlivePeriod)

		if rawConn, err := tcpConn.SyscallConn(); err == nil {
			rawConn.Control(func(fd uintptr) {
				syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_NODELAY, 1)
			})
		}
	}
}

// sendGenericOK sends a minimal MySQL OK packet to keep the client happy.
func (s *Server) sendGenericOK(conn net.Conn, seqID int) {
	okPacket := MySQLPacket{
		SequenceID: seqID,
		Payload:    []byte{0x00, 0x00, 0x00, 0x02, 0x00, 0x00, 0x00},
	}
	writePacket(conn, &okPacket)
}

// ---- MySQL packet helpers ----

// MySQLPacket represents a MySQL protocol packet.
type MySQLPacket struct {
	Length     int
	SequenceID int
	Payload    []byte
	FullPacket []byte
}

func readPacket(conn net.Conn) (*MySQLPacket, error) {
	return readPacketWithTimeout(conn, 0)
}

func readPacketWithTimeout(conn net.Conn, timeout time.Duration) (*MySQLPacket, error) {
	if timeout > 0 {
		conn.SetReadDeadline(time.Now().Add(timeout))
		defer conn.SetReadDeadline(time.Time{})
	}

	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return nil, fmt.Errorf("timeout reading packet header: %w", err)
		}
		return nil, fmt.Errorf("read header: %w", err)
	}

	packetLength := int(header[0]) | int(header[1])<<8 | int(header[2])<<16
	sequenceID := int(header[3])

	payload := make([]byte, packetLength)
	if _, err := io.ReadFull(conn, payload); err != nil {
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			return nil, fmt.Errorf("timeout reading payload: %w", err)
		}
		return nil, fmt.Errorf("read payload: %w", err)
	}

	fullPacket := append(header, payload...)
	return &MySQLPacket{
		Length:     packetLength,
		SequenceID: sequenceID,
		Payload:    payload,
		FullPacket: fullPacket,
	}, nil
}

func writePacket(conn net.Conn, p *MySQLPacket) error {
	_, err := conn.Write(p.FullPacket)
	return err
}

// parseDatabaseName extracts the database name from a MySQL client handshake packet.
// Handles both old (no auth method) and new (with caching_sha2_password etc.) clients.
func parseDatabaseName(packet *MySQLPacket) string {
	if len(packet.Payload) < 32 {
		return ""
	}

	pos := 32 // Skip capability flags (4) + max packet size (4) + charset (1) + reserved (23)

	// Skip null-terminated username.
	usernameStart := pos
	for pos < len(packet.Payload) && packet.Payload[pos] != 0 {
		pos++
	}
	_ = string(packet.Payload[usernameStart:pos]) // username for debug
	pos++

	if pos >= len(packet.Payload) {
		return ""
	}

	// Skip length-prefixed password.
	if pos < len(packet.Payload) {
		passwordLen := int(packet.Payload[pos])
		pos++
		pos += passwordLen
	}

	if pos >= len(packet.Payload) {
		return ""
	}

	// Read next null-terminated field.
	nextStart := pos
	nextEnd := nextStart
	for nextEnd < len(packet.Payload) && packet.Payload[nextEnd] != 0 {
		nextEnd++
	}

	if nextEnd <= nextStart {
		return ""
	}

	nextField := string(packet.Payload[nextStart:nextEnd])

	// Check if it's an auth method name.
	if nextField == "mysql_native_password" ||
		nextField == "caching_sha2_password" ||
		nextField == "sha256_password" {
		pos = nextEnd + 1

		// Next field should be the database name.
		dbStart := pos
		dbEnd := dbStart
		for dbEnd < len(packet.Payload) && packet.Payload[dbEnd] != 0 {
			dbEnd++
		}
		if dbEnd > dbStart {
			dbName := string(packet.Payload[dbStart:dbEnd])
			if isDatabaseName(dbName) {
				return dbName
			}
		}
		return ""
	}

	// No auth method — this might be the database name directly.
	if isDatabaseName(nextField) {
		return nextField
	}

	return ""
}

// isDatabaseName heuristically checks whether a string looks like a database name
// rather than client attributes or internal MySQL fields.
func isDatabaseName(s string) bool {
	return len(s) > 0 &&
		!strings.Contains(s, "_client_") &&
		!strings.Contains(s, "\x0c")
}

// extractUseDatabase parses a "USE database_name" command from a raw MySQL packet.
func extractUseDatabase(data []byte) string {
	if len(data) < 8 {
		return ""
	}
	// Skip 4-byte packet header and "USE " (4 bytes).
	start := 8
	end := start
	for end < len(data) && data[end] != 0 && data[end] != ';' && data[end] != ' ' {
		end++
	}
	if end > start {
		return string(data[start:end])
	}
	return ""
}

// validateDBName checks that a database name is safe to create.
func validateDBName(dbName string) error {
	if dbName == "" {
		return fmt.Errorf("database name cannot be empty")
	}

	lower := strings.ToLower(dbName)
	for _, reserved := range []string{"information_schema", "mysql", "performance_schema", "sys"} {
		if lower == reserved {
			return fmt.Errorf("reserved database name: %s", dbName)
		}
	}

	validPattern := regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	if !validPattern.MatchString(dbName) {
		return fmt.Errorf("invalid characters in database name: %s", dbName)
	}

	return nil
}
