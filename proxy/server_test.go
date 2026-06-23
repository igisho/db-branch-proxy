package proxy

import (
	"net"
	"testing"
)

func TestParseDBNoDB(t *testing.T) {
	// Empty packet — should return empty.
	p := &packet{data: make([]byte, 40)}
	if db := parseDB(p); db != "" {
		t.Errorf("expected empty, got %q", db)
	}

	// Too short.
	p2 := &packet{data: make([]byte, 20)}
	if db := parseDB(p2); db != "" {
		t.Errorf("expected empty for short packet, got %q", db)
	}
}

func TestParseDBWithAuthPlugin(t *testing.T) {
	// Simulate handshake with caching_sha2_password and database name.
	// Layout: header(4) + capabilities(4) + maxPacketSize(4) + charset(1) + reserved(23) = 36
	// Then: username\0 + authLen(1) + authData(N) + plugin\0 + dbname\0
	payload := make([]byte, 4+32)
	payload = append(payload, []byte("root")...)     // username
	payload = append(payload, 0)                      // NUL
	payload = append(payload, 0)                      // authLen = 0 (no password)
	payload = append(payload, []byte("caching_sha2_password")...) // plugin
	payload = append(payload, 0)                      // NUL
	payload = append(payload, []byte("mydb")...)      // database
	payload = append(payload, 0)                      // NUL

	p := &packet{data: payload}
	db := parseDB(p)
	if db != "mydb" {
		t.Errorf("expected 'mydb', got %q", db)
	}
}

func TestParseDBWithoutAuthPlugin(t *testing.T) {
	// Old client without auth plugin announcement — database name comes right after auth data.
	payload := make([]byte, 4+32)
	payload = append(payload, []byte("appuser")...) // username
	payload = append(payload, 0)                     // NUL
	payload = append(payload, 20)                    // authLen
	payload = append(payload, make([]byte, 20)...)   // auth data (all zeros)
	payload = append(payload, []byte("olddb")...)    // database name
	payload = append(payload, 0)                     // NUL

	p := &packet{data: payload}
	db := parseDB(p)
	if db != "olddb" {
		t.Errorf("expected 'olddb', got %q", db)
	}
}

func TestIsDBName(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"mydb", true},
		{"myapp__feature", true},
		{"", false},
	}
	for _, tt := range tests {
		got := isDBName(tt.input)
		if got != tt.want {
			t.Errorf("isDBName(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestExtractUse(t *testing.T) {
	tests := []struct {
		data []byte
		want string
	}{
		// MySQL COM_QUERY packet: header(4) + cmd(1) + "USE dbname"
		// cmd byte 0x03, then the query text.
		{[]byte{0, 0, 0, 0, 3, 'U', 'S', 'E', ' ', 'm', 'y', 'd', 'b'}, "mydb"},
		{[]byte{0, 0, 0, 0, 3, 'U', 'S', 'E', ' ', 'm', 'y', 'd', 'b', ';'}, "mydb"},
		{[]byte{}, ""},
		{[]byte{0, 0, 0, 0, 3, 'U', 'S', 'E'}, ""},
		{[]byte{0, 0, 0, 0, 3, 'U', 'S', 'E', ' '}, ""},
	}
	for _, tt := range tests {
		got := extractUse(tt.data)
		if got != tt.want {
			t.Errorf("extractUse(%q) = %q, want %q", tt.data, got, tt.want)
		}
	}
}

func TestReadWritePacket_Roundtrip(t *testing.T) {
	server, client := pipe()
	defer server.Close()
	defer client.Close()

	// Write a valid MySQL packet: 4-byte header + 4-byte payload.
	// The packet data = [length(3), seq(1), payload...]
	go func() {
		writePacket(server, &packet{seq: 1, data: []byte{4, 0, 0, 1, 'O', 'K', '!', '!'}})
	}()

	p, err := readPacket(client)
	if err != nil {
		t.Fatalf("readPacket: %v", err)
	}
	if len(p.data) != 8 || p.seq != 1 {
		t.Errorf("got length=%d seq=%d, want 8 bytes seq=1", len(p.data), p.seq)
	}
}

// pipe creates a connected pair of net.Conns.
func pipe() (net.Conn, net.Conn) {
	s, c := net.Pipe()
	return s, c
}
