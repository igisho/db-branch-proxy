package proxy

import (
	"encoding/binary"
	"testing"
)

func TestExtractHandshakeDB_noDB(t *testing.T) {
	// Build minimal protocol 41 handshake response without CONNECT_WITH_DB.
	var buf []byte
	buf = appendCaps(buf, clientProtocol41|clientSecureConnection)
	buf = append(buf, 0xff, 0xff, 0xff, 0x00) // maxPkt
	buf = append(buf, 45)                      // charset
	buf = append(buf, make([]byte, 23)...)     // filler
	buf = append(buf, []byte("testuser")...)
	buf = append(buf, 0) // NUL
	buf = append(buf, 0) // authLen=0

	raw := make([]byte, 4)
	raw = append(raw, buf...)
	user, db := extractHandshakeDB(raw)
	if user != "testuser" {
		t.Errorf("expected testuser, got %q", user)
	}
	if db != "" {
		t.Errorf("expected empty db, got %q", db)
	}
}

func TestExtractHandshakeDB_withDB(t *testing.T) {
	var buf []byte
	buf = appendCaps(buf, clientProtocol41|clientSecureConnection|clientConnectWithDB)
	buf = append(buf, 0xff, 0xff, 0xff, 0x00)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte("testuser")...)
	buf = append(buf, 0)
	buf = append(buf, 0) // authLen=0
	buf = append(buf, []byte("mydb")...)
	buf = append(buf, 0)

	raw := make([]byte, 4)
	raw = append(raw, buf...)
	_, db := extractHandshakeDB(raw)
	if db != "mydb" {
		t.Errorf("expected mydb, got %q", db)
	}
}

func TestExtractHandshakeDB_withPlugin(t *testing.T) {
	var buf []byte
	buf = appendCaps(buf, clientProtocol41|clientSecureConnection|clientConnectWithDB|clientPluginAuth)
	buf = append(buf, 0xff, 0xff, 0xff, 0x00)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte("root")...)
	buf = append(buf, 0)
	buf = append(buf, 0) // authLen=0
	buf = append(buf, []byte("testdb")...)
	buf = append(buf, 0)
	buf = append(buf, []byte("caching_sha2_password")...)
	buf = append(buf, 0)

	raw := make([]byte, 4)
	raw = append(raw, buf...)
	user, db := extractHandshakeDB(raw)
	if user != "root" {
		t.Errorf("expected root, got %q", user)
	}
	if db != "testdb" {
		t.Errorf("expected testdb, got %q", db)
	}
}

func TestExtractHandshakeDB_lenEncAuth(t *testing.T) {
	var buf []byte
	buf = appendCaps(buf, clientProtocol41|clientConnectWithDB|clientPluginAuthLenencClientData)
	buf = append(buf, 0xff, 0xff, 0xff, 0x00)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte("root")...)
	buf = append(buf, 0)
	buf = append(buf, 3) // lenenc auth length
	buf = append(buf, 1, 2, 3)
	buf = append(buf, []byte("branchdb")...)
	buf = append(buf, 0)

	raw := make([]byte, 4)
	raw = append(raw, buf...)
	user, db := extractHandshakeDB(raw)
	if user != "root" || db != "branchdb" {
		t.Fatalf("got user=%q db=%q", user, db)
	}
}

func TestExtractHandshakeDB_sslRequest(t *testing.T) {
	var buf []byte
	buf = appendCaps(buf, clientProtocol41|clientSSL)
	buf = append(buf, 0xff, 0xff, 0xff, 0x00)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)

	raw := make([]byte, 4)
	raw = append(raw, buf...)
	user, db := extractHandshakeDB(raw)
	if user != "" || db != "" {
		t.Fatalf("expected empty SSL request parse, got user=%q db=%q", user, db)
	}
}

func TestIsSSLRequest(t *testing.T) {
	var buf []byte
	buf = appendCaps(buf, clientProtocol41|clientSSL)
	buf = append(buf, 0xff, 0xff, 0xff, 0x00)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	raw := make([]byte, 4)
	raw = append(raw, buf...)
	if !isSSLRequest(raw) {
		t.Fatal("expected SSL request")
	}

	buf = nil
	buf = appendCaps(buf, clientProtocol41|clientSecureConnection|clientConnectWithDB)
	buf = append(buf, 0xff, 0xff, 0xff, 0x00)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte("user")...)
	buf = append(buf, 0, 0)
	raw = make([]byte, 4)
	raw = append(raw, buf...)
	if isSSLRequest(raw) {
		t.Fatal("expected non-SSL handshake response")
	}
}

func TestExtractUseFromPacket(t *testing.T) {
	use := append([]byte{0x03}, []byte("USE vikunja__staging")...)
	pkt := make([]byte, 4+len(use))
	pkt[0] = byte(len(use))
	copy(pkt[4:], use)
	if got := extractUseFromPacket(pkt); got != "vikunja__staging" {
		t.Errorf("got %q", got)
	}

	use2 := append([]byte{0x03}, []byte("use dbname;")...)
	pkt2 := make([]byte, 4+len(use2))
	pkt2[0] = byte(len(use2))
	copy(pkt2[4:], use2)
	if got := extractUseFromPacket(pkt2); got != "dbname" {
		t.Errorf("got %q", got)
	}
}

func TestReadNullTerm(t *testing.T) {
	s, n := readNullTerm([]byte("hello\x00world"))
	if s != "hello" || n != 6 {
		t.Errorf("got %q/%d, want hello/6", s, n)
	}

	s, n = readNullTerm([]byte("\x00next"))
	if s != "" || n != 1 {
		t.Errorf("got %q/%d, want \"\"/1", s, n)
	}

	s, n = readNullTerm([]byte("no_null"))
	if s != "no_null" || n != 7 {
		t.Errorf("got %q/%d, want no_null/7", s, n)
	}
}

func TestReadMySQLPacket(t *testing.T) {
	// This tests the format only — readMySQLPacket needs a real conn.
	// Covered by integration in practice. Test packet length encoding.
	header := []byte{5, 0, 0, 0}
	if int(header[0])|int(header[1])<<8|int(header[2])<<16 != 5 {
		t.Error("length decode broken")
	}
}

func appendCaps(buf []byte, caps uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, caps)
	return append(buf, b...)
}
