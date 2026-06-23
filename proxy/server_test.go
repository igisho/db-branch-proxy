package proxy

import (
	"testing"
)

// MySQL handshake payload layout: 4(caps)+4(maxPkt)+1(charset)+23(filler)=32 bytes, then user\0...

func TestParseClientHandshake_withDB(t *testing.T) {
	payload := make([]byte, 32)
	payload[0] = 0xa2; payload[1] = 0x05 // caps
	payload[5] = 255; payload[6] = 255; payload[7] = 255 // maxPacketSize
	payload[8] = 45 // utf8mb4
	payload = append(payload, []byte("testuser")...)
	payload = append(payload, 0)  // NUL
	payload = append(payload, 0)  // authLen=0
	payload = append(payload, []byte("mydb")...)
	payload = append(payload, 0)  // NUL

	pkt := &packet{data: buildPayload(payload, 0)}
	_, user, db, _ := parseClientHandshake(pkt)
	if user != "testuser" { t.Errorf("user: got %q, want testuser", user) }
	if db != "mydb" { t.Errorf("db: got %q, want mydb", db) }
}

func TestParseClientHandshake_withPlugin(t *testing.T) {
	payload := make([]byte, 32)
	payload[0] = 0xa2; payload[1] = 0x0d // caps with PLUGIN_AUTH
	payload[5] = 255; payload[6] = 255; payload[7] = 255
	payload[8] = 45
	payload = append(payload, []byte("root")...)
	payload = append(payload, 0)
	payload = append(payload, 0) // authLen
	payload = append(payload, []byte("caching_sha2_password")...)
	payload = append(payload, 0)
	payload = append(payload, []byte("testdb")...)
	payload = append(payload, 0)

	pkt := &packet{data: buildPayload(payload, 0)}
	_, user, db, plugin := parseClientHandshake(pkt)
	if user != "root" { t.Errorf("user: got %q, want root", user) }
	if db != "testdb" { t.Errorf("db: got %q, want testdb", db) }
	if plugin != "caching_sha2_password" { t.Errorf("plugin: got %q", plugin) }
}

func TestParseClientHandshake_noDB(t *testing.T) {
	payload := make([]byte, 32)
	payload[0] = 0xa2
	payload[8] = 45
	payload = append(payload, 0) // empty user
	payload = append(payload, 0) // authLen=0

	pkt := &packet{data: buildPayload(payload, 0)}
	_, user, db, _ := parseClientHandshake(pkt)
	if db != "" { t.Errorf("expected empty db, got %q", db) }
	if user != "" { t.Errorf("expected empty user, got %q", user) }
}

func TestExtractUse(t *testing.T) {
	use := append([]byte{0x03}, []byte("USE vikunja__staging")...)
	pkt := make([]byte, 4+len(use))
	pkt[0] = byte(len(use))
	copy(pkt[4:], use)
	if got := extractUse(pkt); got != "vikunja__staging" {
		t.Errorf("got %q", got)
	}
}

func TestIsAuthPlugin(t *testing.T) {
	if !isAuthPlugin("caching_sha2_password") { t.Error("expected true") }
	if !isAuthPlugin("mysql_native_password") { t.Error("expected true") }
	if isAuthPlugin("other") { t.Error("expected false") }
}

func TestIsOKPacket(t *testing.T) {
	ok := []byte{7, 0, 0, 2, 0, 0, 0, 2, 0, 0, 0}
	if !isOKPacket(&packet{data: ok}) { t.Error("expected OK") }
	err := []byte{8, 0, 0, 0, 0xff, 0x15, 0x04}
	if isOKPacket(&packet{data: err}) { t.Error("expected not OK") }
}

func TestScramble(t *testing.T) {
	salt := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	if len(scramble(salt, "password", "mysql_native_password")) != 20 {
		t.Error("native scramble wrong length")
	}
	if len(scramble(salt, "password", "caching_sha2_password")) != 20 {
		t.Error("sha2 scramble wrong length")
	}
	if len(scramble(salt, "", "mysql_native_password")) != 0 {
		t.Error("empty password should return nil")
	}
}

func TestParseGreeting(t *testing.T) {
	payload := append([]byte{10}, []byte("8.0.33")...)
	payload = append(payload, 0)
	payload = append(payload, 1, 0, 0, 0)                    // conn ID
	payload = append(payload, 1, 2, 3, 4, 5, 6, 7, 8)       // salt part 1
	payload = append(payload, 0)                              // filler
	payload = append(payload, 0xff, 0xf7)                    // caps lower
	payload = append(payload, 45)                             // charset
	payload = append(payload, 0, 0)                           // status
	payload = append(payload, 0xff, 0xdf)                    // caps upper
	payload = append(payload, 21)                             // auth data len
	payload = append(payload, make([]byte, 10)...)            // reserved
	payload = append(payload, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21) // salt part 2
	payload = append(payload, []byte("mysql_native_password")...)
	payload = append(payload, 0)

	pkt := &packet{data: buildPayload(payload, 0)}
	plugin, salt := parseGreeting(pkt)
	if plugin != "mysql_native_password" { t.Errorf("plugin: got %q", plugin) }
	if len(salt) != 21 { t.Errorf("salt length: got %d, want 21", len(salt)) }
}
