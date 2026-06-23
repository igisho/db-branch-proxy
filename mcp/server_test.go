package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/backend"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	mgr := branch.New(&stubBackend{dbs: map[string]bool{"testdb": true}}, branch.Options{})
	return &Server{cfg: config.DefaultConfig(), branches: mgr, started: time.Now()}
}

type stubBackend struct {
	dbs      map[string]bool
	cloneErr error
	branches []backend.BranchRow
	journal  []backend.JournalEvent
}

func (s *stubBackend) Bootstrap(_ context.Context) error  { return nil }
func (s *stubBackend) Close() error                       { return nil }
func (s *stubBackend) DatabaseExists(_ context.Context, name string) (bool, error) { return s.dbs[name], nil }
func (s *stubBackend) CreateDatabase(_ context.Context, name string) error         { s.dbs[name] = true; return nil }
func (s *stubBackend) DropDatabase(_ context.Context, name string) error           { delete(s.dbs, name); return nil }
func (s *stubBackend) CloneDatabase(_ context.Context, src, tgt string) error {
	if s.cloneErr != nil { return s.cloneErr }
	s.dbs[tgt] = true
	return nil
}
func (s *stubBackend) InsertBranch(_ context.Context, row backend.BranchRow) error {
	s.branches = append(s.branches, row); return nil
}
func (s *stubBackend) AtomicInsertBranch(_ context.Context, row backend.BranchRow) (bool, error) {
	s.branches = append(s.branches, row); return true, nil
}
func (s *stubBackend) GrantCopyToDB(_ context.Context, user, db string) error { return nil }
func (s *stubBackend) UpdateBranchState(_ context.Context, name, state, errMsg string) error {
	for i, br := range s.branches {
		if br.Name == name { s.branches[i].State = state; s.branches[i].CloneError = errMsg }
	}
	return nil
}
func (s *stubBackend) TouchBranch(_ context.Context, name string) error          { return nil }
func (s *stubBackend) MarkDropped(_ context.Context, name string) error {
	for i, br := range s.branches {
		if br.Name == name { s.branches[i].State = "dropped"; now := time.Now(); s.branches[i].DroppedAt = &now }
	}
	return nil
}
func (s *stubBackend) GetBranch(_ context.Context, name string) (*backend.BranchRow, error) {
	for _, br := range s.branches {
		if br.Name == name { return &br, nil }
	}
	return nil, nil
}
func (s *stubBackend) ListBranches(_ context.Context, state string) ([]backend.BranchRow, error) {
	if state == "" { return s.branches, nil }
	var r []backend.BranchRow
	for _, br := range s.branches {
		if br.State == state || br.State == "ready" { r = append(r, br) }
	}
	return r, nil
}
func (s *stubBackend) ListExpired(_ context.Context, ttl time.Duration) ([]backend.BranchRow, error) { return nil, nil }
func (s *stubBackend) LogEvent(_ context.Context, branchName, event, details string) error {
	s.journal = append(s.journal, backend.JournalEvent{BranchName: branchName, Event: event, Details: details})
	return nil
}
func (s *stubBackend) Journal(_ context.Context, limit int) ([]backend.JournalEvent, error) { return s.journal, nil }
func (s *stubBackend) PurgeDropped(_ context.Context) (int64, int64, error) {
	var kept []backend.BranchRow
	var deleted int64
	for _, br := range s.branches {
		if br.State == "dropped" {
			deleted++
			continue
		}
		kept = append(kept, br)
	}
	s.branches = kept
	return deleted, 0, nil
}
func (s *stubBackend) TableCount(_ context.Context, dbName string) (int, error)           { return 3, nil }
func (s *stubBackend) SizeBytes(_ context.Context, dbName string) (int64, error)          { return 5000000, nil }
func (s *stubBackend) Divergence(_ context.Context, source, branch string) (*backend.DivergenceReport, error) {
	return &backend.DivergenceReport{BranchName: branch, SourceDB: source, SchemaMatch: true}, nil
}

func TestToolsList(t *testing.T) {
	s := newTestServer(t)
	res := s.toolsList(rpcRequest{ID: 1})
	result := res.Result.(map[string]interface{})
	tools := result["tools"].([]map[string]interface{})
	if len(tools) != 5 { t.Errorf("expected 5 tools, got %d", len(tools)) }
}

func TestToolCallListBranches(t *testing.T) {
	s := newTestServer(t)
	s.branches.GetOrCreate(context.Background(), "testdb", "feat")
	params, _ := json.Marshal(map[string]interface{}{"name": "list_branches"})
	res := s.toolCall(rpcRequest{ID: 2, Params: params})
	if res.Error != nil { t.Fatalf("unexpected error: %v", res.Error) }
	result := res.Result.(map[string]interface{})
	content := result["content"].([]map[string]interface{})
	text := content[0]["text"].(string)
	if !strings.Contains(text, "testdb__feat") { t.Errorf("missing branch: %s", text) }
}

func TestToolCallCreateBranch(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{
		"name": "create_branch", "arguments": map[string]interface{}{"base_db": "testdb", "branch_id": "newfeat"},
	})
	res := s.toolCall(rpcRequest{ID: 3, Params: params})
	if res.Error != nil { t.Fatalf("unexpected error: %v", res.Error) }
}

func TestToolCallCreateBranchMissingArgs(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{"name": "create_branch", "arguments": map[string]interface{}{}})
	res := s.toolCall(rpcRequest{ID: 4, Params: params})
	if res.Error == nil { t.Fatal("expected error") }
}

func TestToolCallDropBranch(t *testing.T) {
	s := newTestServer(t)
	s.branches.GetOrCreate(context.Background(), "testdb", "feat")
	params, _ := json.Marshal(map[string]interface{}{"name": "drop_branch", "arguments": map[string]interface{}{"name": "testdb__feat"}})
	res := s.toolCall(rpcRequest{ID: 5, Params: params})
	if res.Error != nil { t.Fatalf("unexpected error: %v", res.Error) }
}

func TestToolCallDropBranchMissing(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{"name": "drop_branch", "arguments": map[string]interface{}{}})
	res := s.toolCall(rpcRequest{ID: 6, Params: params})
	if res.Error == nil { t.Fatal("expected error") }
}

func TestToolCallGetStatus(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{"name": "get_status"})
	res := s.toolCall(rpcRequest{ID: 7, Params: params})
	if res.Error != nil { t.Fatalf("unexpected error: %v", res.Error) }
}

func TestToolCallUnknown(t *testing.T) {
	s := newTestServer(t)
	params, _ := json.Marshal(map[string]interface{}{"name": "no_such_tool"})
	res := s.toolCall(rpcRequest{ID: 8, Params: params})
	if res.Error == nil { t.Fatal("expected error") }
}

func TestDispatchUnknownMethod(t *testing.T) {
	s := newTestServer(t)
	res := s.dispatch(rpcRequest{Method: "not_a_method", ID: 9})
	if res.Error == nil || res.Error.Code != -32601 { t.Error("expected -32601") }
}

func TestRPCGetOnly(t *testing.T) {
	s := newTestServer(t)
	w := httptest.NewRecorder()
	s.rpc(w, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if w.Code != 405 { t.Errorf("GET should return 405, got %d", w.Code) }
}

func TestRPCInvalidJSON(t *testing.T) {
	s := newTestServer(t)
	w := httptest.NewRecorder()
	s.rpc(w, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("not json")))
	if w.Code != 400 { t.Errorf("expected 400, got %d", w.Code) }
}

func TestHealthEndpoint(t *testing.T) {
	s := newTestServer(t)
	w := httptest.NewRecorder()
	s.health(w, httptest.NewRequest(http.MethodGet, "/health", nil))
	if w.Code != 200 { t.Fatal("health failed") }
	var body map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["status"] != "ok" { t.Error("health status not ok") }
}

func TestAPIBranches(t *testing.T) {
	s := newTestServer(t)
	s.branches.GetOrCreate(context.Background(), "testdb", "feat")
	w := httptest.NewRecorder()
	s.apiBranches(w, httptest.NewRequest(http.MethodGet, "/api/branches", nil))
	if w.Code != 200 { t.Fatalf("api/branches returned %d", w.Code) }
}

func TestAPIJournal(t *testing.T) {
	s := newTestServer(t)
	w := httptest.NewRecorder()
	s.apiJournal(w, httptest.NewRequest(http.MethodGet, "/api/journal", nil))
	if w.Code != 200 { t.Fatalf("api/journal returned %d", w.Code) }
}

func TestAPIStats(t *testing.T) {
	s := newTestServer(t)
	w := httptest.NewRecorder()
	s.apiStats(w, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	if w.Code != 200 { t.Fatalf("api/stats returned %d", w.Code) }
}

func TestAPIPurgeDropped(t *testing.T) {
	s := newTestServer(t)
	s.branches.GetOrCreate(context.Background(), "testdb", "keep")
	s.branches.GetOrCreate(context.Background(), "testdb", "gone")
	if err := s.branches.Drop(context.Background(), "testdb__gone"); err != nil { t.Fatal(err) }
	w := httptest.NewRecorder()
	s.apiPurgeDropped(w, httptest.NewRequest(http.MethodPost, "/api/branches/purge-dropped", nil))
	if w.Code != 200 { t.Fatalf("api/purge-dropped returned %d", w.Code) }
	list, err := s.branches.List(context.Background(), "")
	if err != nil { t.Fatal(err) }
	if len(list) != 1 || list[0].Name != "testdb__keep" { t.Fatalf("unexpected branches after purge: %+v", list) }
}

func TestUIThatItRenders(t *testing.T) {
	w := httptest.NewRecorder()
	serveUI(w, httptest.NewRequest(http.MethodGet, "/ui/", nil))
	if w.Code != 200 { t.Fatal("ui/ failed") }
	if !strings.Contains(w.Body.String(), "DB Branch Proxy") { t.Error("UI missing title") }
}

func TestToJSON(t *testing.T) {
	s, err := toJSON(map[string]string{"a": "b"})
	if err != nil { t.Fatal(err) }
	if !strings.Contains(s, `"a"`) { t.Errorf("unexpected JSON: %s", s) }
}
