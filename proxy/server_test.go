package proxy

import (
	"testing"
)

func TestParseClientHandshake_withDB(t *testing.T) {
	payload := make([]byte, 32)
	payload[0] = 0xa2; payload[1] = 0x05 // caps
	payload[5] = 255; payload[6] = 255; payload[7] = 255
	payload[8] = 45
	payload = append(payload, []byte("testuser")...)
	payload = append(payload, 0)
	payload = append(payload, 0) // authLen=0
	payload = append(payload, []byte("mydb")...)
	payload = append(payload, 0)

	pkt := &packet{data: packWithHeader(payload, 0)}
	_, user, db, _ := parseClientHandshake(pkt)
	if user != "testuser" { t.Errorf("user: got %q, want testuser", user) }
	if db != "mydb" { t.Errorf("db: got %q, want mydb", db) }
}

func TestParseClientHandshake_withPlugin(t *testing.T) {
	payload := make([]byte, 32)
	payload[0] = 0xa2; payload[1] = 0x0d
	payload[5] = 255; payload[6] = 255; payload[7] = 255
	payload[8] = 45
	payload = append(payload, []byte("root")...)
	payload = append(payload, 0)
	payload = append(payload, 0) // authLen
	payload = append(payload, []byte("caching_sha2_password")...)
	payload = append(payload, 0)
	payload = append(payload, []byte("testdb")...)
	payload = append(payload, 0)

	pkt := &packet{data: packWithHeader(payload, 0)}
	_, user, db, plugin := parseClientHandshake(pkt)
	if user != "root" { t.Errorf("user: got %q", user) }
	if db != "testdb" { t.Errorf("db: got %q", db) }
	if plugin != "caching_sha2_password" { t.Errorf("plugin: got %q", plugin) }
}

func TestParseClientHandshake_noDB(t *testing.T) {
	payload := make([]byte, 32)
	payload[0] = 0xa2
	payload[8] = 45
	payload = append(payload, 0)
	payload = append(payload, 0)

	pkt := &packet{data: packWithHeader(payload, 0)}
	_, _, db, _ := parseClientHandshake(pkt)
	if db != "" { t.Errorf("expected empty db, got %q", db) }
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

func TestParseGreetingSalt(t *testing.T) {
	// MySQL 9.7 greeting with caching_sha2_password, 21-byte salt
	greet := []byte{
		0x4d, 0x00, 0x00, 0x00, // header: len=77
		0x0a, // protocol = 10
		'9', '.', '7', '.', '0', 0x00, // version
		0xc7, 0x0a, 0x01, 0x00, // connection ID
		// auth data part 1 (8 bytes):
		0x12, 0x2a, 0x09, 0x61, 0x3c, 0x6b, 0x4b, 0x6f,
		0x00, // filler
		0xff, 0xff, // caps lower
		0x02, // charset
		0x00, 0x00, // status
		0xff, 0xdf, // caps upper
		0x15, // auth data len = 21
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, // reserved (10)
		// auth data part 2 (13 bytes):
		0x3b, 0x67, 0x4b, 0x0a, 0x31, 0x72, 0x0f, 0x7a, 0x5e, 0x27, 0x5f, 0x61, 0x00,
		// plugin name
		'c', 'a', 'c', 'h', 'i', 'n', 'g', '_', 's', 'h', 'a', '2', '_', 'p', 'a', 's', 's', 'w', 'o', 'r', 'd', 0x00,
	}
	pkt := &packet{data: greet}
	salt := parseGreetingSalt(pkt)
	if len(salt) == 0 {
		t.Fatal("empty salt")
	}
	// We should get 20 non-null bytes (the NUL terminator in part 2 is stripped)
	if len(salt) < 19 || len(salt) > 20 {
		t.Errorf("expected 19-20 salt bytes, got %d", len(salt))
	}
}

func TestNativeScramble(t *testing.T) {
	salt := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	h := nativeScramble(salt, "password")
	if len(h) != 20 { t.Errorf("expected 20 bytes, got %d", len(h)) }
	if len(nativeScramble(salt, "")) != 0 { t.Error("empty password should return nil") }
	if len(nativeScramble(nil, "pwd")) != 0 { t.Error("empty salt should return nil") }
}

func TestPackWithHeader(t *testing.T) {
	pkt := packWithHeader([]byte{0x00, 0x02, 0x00}, 2)
	if len(pkt) != 7 { t.Fatalf("expected 7 bytes, got %d", len(pkt)) }
	if pkt[3] != 2 { t.Errorf("expected seq=2, got %d", pkt[3]) }
	if pkt[4] != 0x00 || pkt[5] != 0x02 { t.Errorf("unexpected payload") }
}

func TestIsErrorPacket(t *testing.T) {
	// nil → true (safety: missing response = error)
	if !isErrorPacket(nil) { t.Error("nil packet is treated as error") }
	if !isErrorPacket(&packet{data: []byte{3, 0, 0, 0, 0xff, 0x15, 0x04}}) { t.Error("expected error") }
	if isErrorPacket(&packet{data: []byte{7, 0, 0, 2, 0, 0, 0, 2, 0, 0, 0}}) { t.Error("expected OK") }
}
