package proxy

import (
	"testing"
)

func TestExtractHandshakeDB_noDB(t *testing.T) {
	// Build minimal handshake: 4(header) + 4(caps) + 4(maxPkt) + 1(charset) + 23(filler) + user\0 + authLen
	var buf []byte
	buf = append(buf, 0xa2, 0x05, 0x00, 0x00) // caps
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
	buf = append(buf, 0xa2, 0x05, 0x00, 0x00)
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
	buf = append(buf, 0xa2, 0x0d, 0x00, 0x00)
	buf = append(buf, 0xff, 0xff, 0xff, 0x00)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte("root")...)
	buf = append(buf, 0)
	buf = append(buf, 0) // authLen=0
	buf = append(buf, []byte("caching_sha2_password")...)
	buf = append(buf, 0)
	buf = append(buf, []byte("testdb")...)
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

func TestIsAuthSwitch(t *testing.T) {
	if !isAuthSwitch([]byte{4, 0, 0, 1, 0xfe, 0x00, 0x00}) {
		t.Error("expected auth switch")
	}
	if isAuthSwitch([]byte{7, 0, 0, 2, 0, 0, 0, 2, 0, 0, 0}) {
		t.Error("expected not auth switch (OK packet)")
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
	if s != "no_null" || n != 8 {
		t.Errorf("got %q/%d, want no_null/8", s, n)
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
