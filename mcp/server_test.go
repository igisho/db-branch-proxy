package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	mgr := branch.New(&stubBackend{dbs: map[string]bool{"testdb": true}}, branch.Options{})
	return &Server{
		cfg:      config.DefaultConfig(),
		branches: mgr,
		started:  time.Now(),
		sse:      make(map[chan string]struct{}),
	}
}

type stubBackend struct {
	dbs      map[string]bool
	cloneErr error
}

func (s *stubBackend) DatabaseExists(_ context.Context, name string) (bool, error) { return s.dbs[name], nil }
func (s *stubBackend) CreateDatabase(_ context.Context, name string) error {
	s.dbs[name] = true
	return nil
}
func (s *stubBackend) DropDatabase(_ context.Context, name string) error {
	delete(s.dbs, name)
	return nil
}
func (s *stubBackend) CloneDatabase(_ context.Context, src, tgt string) error {
	if s.cloneErr != nil {
		return s.cloneErr
	}
	s.dbs[tgt] = true
	return nil
}
func (s *stubBackend) Close() error { return nil }

func TestInitialize(t *testing.T) {
	s := newTestServer(t)
	res := s.initialize(rpcRequest{ID: 1})
	if res.JSONRPC != "2.0" {
		t.Error("invalid jsonrpc version")
	}
	result := res.Result.(map[string]interface{})
	if result["protocolVersion"] != "2024-11-05" {
		t.Errorf("protocol: %v", result["protocolVersion"])
	}
}

func TestToolsList(t *testing.T) {
	s := newTestServer(t)
	res := s.toolsList(rpcRequest{ID: 1})
	result := res.Result.(map[string]interface{})
	tools := result["tools"].([]map[string]interface{})
	if len(tools) != 4 {
		t.Errorf("expected 4 tools, got %d", len(tools))
	}
	names := map[string]bool{}
	for _, t := range tools {
		names[t["name"].(string)] = true
	}
	for _, want := range []string{"list_branches", "create_branch", "drop_branch", "get_status"} {
		if !names[want] {
			t.Errorf("missing tool: %s", want)
		}
	}
}

func TestToolCallListBranches(t *testing.T) {
	s := newTestServer(t)
	s.branches.GetOrCreate(context.Background(), "testdb", "feat")

	params, _ := json.Marshal(map[string]interface{}{"name": "list_branches"})
	res := s.toolCall(rpcRequest{ID: 2, Params: params})
	if res.Error != nil {
		t.Fatalf("unexpected error: %v", res.Error)
	}
	result := res.Result.(map[string]interface{})
	content := result["content"].([]map[string]interface{})
	text := content[0]["text"].(string)
	if !strings.Contains(text, "testdb__feat") {
		t.Errorf("list result missing branch: %s", text)
	}
}

func TestToolCallCreateBranch(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{
		"name":      "create_branch",
		"arguments": map[string]interface{}{"base_db": "testdb", "branch_id": "newfeat"},
	})
	res := s.toolCall(rpcRequest{ID: 3, Params: params})
	if res.Error != nil {
		t.Fatalf("unexpected error: %v", res.Error)
	}
	result := res.Result.(map[string]interface{})
	content := result["content"].([]map[string]interface{})
	if !strings.Contains(content[0]["text"].(string), "ready") {
		t.Error("branch not ready")
	}
}

func TestToolCallCreateBranchMissingArgs(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{
		"name":      "create_branch",
		"arguments": map[string]interface{}{},
	})
	res := s.toolCall(rpcRequest{ID: 4, Params: params})
	if res.Error == nil {
		t.Fatal("expected error for missing args")
	}
}

func TestToolCallDropBranch(t *testing.T) {
	s := newTestServer(t)
	s.branches.GetOrCreate(context.Background(), "testdb", "feat")

	params, _ := json.Marshal(map[string]interface{}{
		"name":      "drop_branch",
		"arguments": map[string]interface{}{"name": "testdb__feat"},
	})
	res := s.toolCall(rpcRequest{ID: 5, Params: params})
	if res.Error != nil {
		t.Fatalf("unexpected error: %v", res.Error)
	}
}

func TestToolCallDropBranchMissing(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{
		"name":      "drop_branch",
		"arguments": map[string]interface{}{},
	})
	res := s.toolCall(rpcRequest{ID: 6, Params: params})
	if res.Error == nil {
		t.Fatal("expected error for missing name")
	}
}

func TestToolCallGetStatus(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{"name": "get_status"})
	res := s.toolCall(rpcRequest{ID: 7, Params: params})
	if res.Error != nil {
		t.Fatalf("unexpected error: %v", res.Error)
	}
}

func TestToolCallUnknown(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{"name": "no_such_tool"})
	res := s.toolCall(rpcRequest{ID: 8, Params: params})
	if res.Error == nil {
		t.Fatal("expected error for unknown tool")
	}
}

func TestDispatchUnknownMethod(t *testing.T) {
	s := newTestServer(t)
	res := s.dispatch(rpcRequest{Method: "not_a_method", ID: 9})
	if res.Error == nil || res.Error.Code != -32601 {
		t.Errorf("expected -32601, got %+v", res.Error)
	}
}

func TestRPCGetOnly(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	w := httptest.NewRecorder()
	s.rpc(w, req)
	if w.Code != 405 {
		t.Errorf("GET should return 405, got %d", w.Code)
	}
}

func TestRPCInvalidJSON(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("not json"))
	w := httptest.NewRecorder()
	s.rpc(w, req)
	if w.Code != 400 {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestHealthEndpoint(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	w := httptest.NewRecorder()
	s.health(w, req)

	if w.Code != 200 {
		t.Fatalf("health returned %d", w.Code)
	}
	var body map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["status"] != "ok" {
		t.Error("health status not ok")
	}
}

func TestSSEEndpointHeaders(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/mcp/sse", nil)
	ctx, cancel := context.WithCancel(req.Context())
	req = req.WithContext(ctx)
	cancel()

	w := httptest.NewRecorder()
	s.sseHandler(w, req)

	if w.Header().Get("Content-Type") != "text/event-stream" {
		t.Errorf("expected SSE content-type, got %s", w.Header().Get("Content-Type"))
	}
}

func TestToJSON(t *testing.T) {
	s, err := toJSON(map[string]string{"a": "b"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s, `"a"`) {
		t.Errorf("unexpected JSON: %s", s)
	}
}
