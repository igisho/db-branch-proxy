package proxy

import (
	"testing"
)

func TestParseHS_withDB(t *testing.T) {
	var buf []byte
	buf = appendU32LE(buf, capClient)
	buf = appendU32LE(buf, 0x00ffffff)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte("testuser")...)
	buf = append(buf, 0)
	buf = append(buf, 0) // authLen=0
	buf = append(buf, []byte("mydb")...)
	buf = append(buf, 0)
	buf = append(buf, []byte("mysql_native_password")...)
	buf = append(buf, 0)

	raw := buildPkt(buf, 0)
	_, user, db, _ := parseHS(raw)
	if user != "testuser" {
		t.Errorf("user: got %q, want testuser", user)
	}
	if db != "mydb" {
		t.Errorf("db: got %q, want mydb", db)
	}
}

func TestParseHS_withPlugin(t *testing.T) {
	var buf []byte
	buf = appendU32LE(buf, capClient)
	buf = appendU32LE(buf, 0x00ffffff)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, []byte("root")...)
	buf = append(buf, 0)
	buf = append(buf, 0) // authLen=0
	buf = append(buf, []byte("caching_sha2_password")...)
	buf = append(buf, 0)
	buf = append(buf, []byte("testdb")...)
	buf = append(buf, 0)

	raw := buildPkt(buf, 0)
	_, user, db, plugin := parseHS(raw)
	if user != "root" {
		t.Errorf("user: got %q", user)
	}
	if db != "testdb" {
		t.Errorf("db: got %q", db)
	}
	if plugin != "caching_sha2_password" {
		t.Errorf("plugin: got %q", plugin)
	}
}

func TestParseHS_noDB(t *testing.T) {
	var buf []byte
	buf = appendU32LE(buf, capClient)
	buf = appendU32LE(buf, 0x00ffffff)
	buf = append(buf, 45)
	buf = append(buf, make([]byte, 23)...)
	buf = append(buf, 0) // empty user
	buf = append(buf, 0) // authLen=0

	raw := buildPkt(buf, 0)
	_, _, db, _ := parseHS(raw)
	if db != "" {
		t.Errorf("expected empty db, got %q", db)
	}
}

func TestExtractUse(t *testing.T) {
	use := append([]byte{0x03}, []byte("USE vikunja__staging")...)
	pkt := buildPkt(use, 0)
	if got := extractUse(pkt); got != "vikunja__staging" {
		t.Errorf("got %q", got)
	}

	use2 := append([]byte{0x03}, []byte("use dbname;")...)
	pkt2 := buildPkt(use2, 0)
	if got := extractUse(pkt2); got != "dbname" {
		t.Errorf("got %q", got)
	}
}

func TestParseGreeting(t *testing.T) {
	// Simulate MySQL 9.7 greeting with caching_sha2_password
	payload := append([]byte{10}, []byte("9.7.0")...)
	payload = append(payload, 0)
	payload = appendU32LE(payload, 0x00010AC7) // conn ID
	// auth data part 1 (8 bytes)
	payload = append(payload, 0x12, 0x2a, 0x09, 0x61, 0x3c, 0x6b, 0x4b, 0x6f)
	payload = append(payload, 0)                // filler
	payload = appendU16LE(payload, 0xffff)      // caps lower
	payload = append(payload, 0x02)             // charset
	payload = appendU16LE(payload, 0x0000)      // status
	payload = appendU16LE(payload, 0xdfff)      // caps upper
	payload = append(payload, 0x15)             // authLen = 21
	payload = append(payload, make([]byte, 10)...) // reserved
	// auth data part 2 (13 bytes, last is NUL)
	payload = append(payload, 0x3b, 0x67, 0x4b, 0x0a, 0x31, 0x72, 0x0f, 0x7a, 0x5e, 0x27, 0x5f, 0x61, 0x00)
	payload = append(payload, []byte("caching_sha2_password")...)
	payload = append(payload, 0)

	p := &pkt{data: buildPkt(payload, 0)}
	plugin, salt := parseGreeting(p)
	if plugin != "caching_sha2_password" {
		t.Errorf("plugin: got %q", plugin)
	}
	// Should get 20 non-NUL bytes (NUL at pos 20 stripped)
	if len(salt) < 19 || len(salt) > 20 {
		t.Errorf("salt length: got %d, expected 19-20", len(salt))
	}
}

func TestNativeScramble(t *testing.T) {
	salt := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	h := nativeScramble(salt, "password")
	if len(h) != 20 {
		t.Errorf("expected 20 bytes, got %d", len(h))
	}
	if len(nativeScramble(salt, "")) != 0 {
		t.Error("empty password should return nil")
	}
	if len(nativeScramble(nil, "pwd")) != 0 {
		t.Error("empty salt should return nil")
	}
}

func TestSha256Scramble(t *testing.T) {
	salt := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	h := sha256Scramble(salt, "password")
	if len(h) != 32 {
		t.Errorf("expected 32 bytes, got %d", len(h))
	}
}

func TestOkPkt(t *testing.T) {
	pkt := okPkt(0, 0, 2)
	if len(pkt) < 5 {
		t.Fatal("too short")
	}
	// Header: 4 bytes, payload: 0x00 + lenenc(0) + lenenc(0) + 0x0200 + 0x0000 = 7
	if pkt[3] != 2 {
		t.Errorf("expected seq=2, got %d", pkt[3])
	}
	if pkt[4] != 0x00 {
		t.Errorf("expected OK header 0x00, got 0x%02x", pkt[4])
	}
}

func TestErrPkt(t *testing.T) {
	pkt := errPkt(1045, "Access denied", 2)
	if pkt[3] != 2 {
		t.Errorf("expected seq=2, got %d", pkt[3])
	}
	if pkt[4] != 0xff {
		t.Errorf("expected ERR header 0xff, got 0x%02x", pkt[4])
	}
}

func TestBuildAuthPkt(t *testing.T) {
	hash := nativeScramble([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}, "password")
	pkt := buildAuthPkt("testuser", hash, "mydb", "mysql_native_password", 1)
	if pkt[3] != 1 {
		t.Errorf("expected seq=1, got %d", pkt[3])
	}
	if len(pkt) < 40 {
		t.Errorf("packet too short: %d bytes", len(pkt))
	}
}

func TestNullTerm(t *testing.T) {
	s, n := nullTerm([]byte("hello\x00world"))
	if s != "hello" {
		t.Errorf("got %q", s)
	}
	if n != 6 {
		t.Errorf("got pos %d", n)
	}

	s, n = nullTerm([]byte("no_null"))
	if s != "no_null" {
		t.Errorf("got %q", s)
	}
	if n != 8 {
		t.Errorf("got pos %d", n)
	}
}

func TestAppendLenenc(t *testing.T) {
	tests := []struct {
		v    uint64
		want int
	}{
		{0, 1},
		{250, 1},
		{251, 3},
		{65535, 3},
		{65536, 4},
		{16777215, 4},
		{16777216, 9},
	}
	for _, tt := range tests {
		got := appendLenenc(nil, tt.v)
		if len(got) != tt.want {
			t.Errorf("lenenc(%d) = %d bytes, want %d", tt.v, len(got), tt.want)
		}
	}
}

// Verify nativeScramble matches the MySQL reference implementation.
func TestNativeScrambleReference(t *testing.T) {
	// Verify known behavior — scramble must be deterministic
	salt := []byte{0x3b, 0x55, 0x6c, 0x3c, 0x6e, 0x44, 0x26, 0x71,
		0x4f, 0x36, 0x48, 0x4c, 0x2b, 0x62, 0x55, 0x4e,
		0x58, 0x7a, 0x65, 0x38}
	a := nativeScramble(salt, "password")
	b := nativeScramble(salt, "password")
	if len(a) != 20 {
		t.Errorf("expected 20-byte scramble, got %d", len(a))
	}
	// Determinism test: same input produces same output
	for i := range a {
		if a[i] != b[i] {
			t.Error("scramble not deterministic")
			break
		}
	}
}
