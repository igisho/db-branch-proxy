package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/backend"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"github.com/sirupsen/logrus"
)

// Server handles MCP JSON-RPC and REST API.
type Server struct {
	cfg      config.Config
	branches *branch.Manager
	started  time.Time
}

// Start begins listening on the configured port.
func Start(cfg config.Config, bm *branch.Manager) error {
	s := &Server{cfg: cfg, branches: bm, started: time.Now()}

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.rpc)
	mux.HandleFunc("/health", s.health)

	// REST API for dashboard.
	mux.HandleFunc("/api/branches", s.apiBranches)
	mux.HandleFunc("/api/branches/purge-dropped", s.apiPurgeDropped)
	mux.HandleFunc("/api/branches/", s.apiBranchDetail)
	mux.HandleFunc("/api/journal", s.apiJournal)
	mux.HandleFunc("/api/stats", s.apiStats)

mux.HandleFunc("/ui/", serveUI)
	mux.HandleFunc("/ui", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ui/", http.StatusMovedPermanently)
	})

	// Root redirect (safe: registered before other patterns).
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/ui/", http.StatusMovedPermanently)
	})

	logrus.WithField("port", cfg.MCPPort).Info("MCP + API + UI server starting")
	return http.ListenAndServe(fmt.Sprintf(":%d", cfg.MCPPort), mux)
}

// ---- JSON-RPC (unchanged core) ----

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id,omitempty"`
	Result  interface{} `json:"result,omitempty"`
	Error   *rpcErr     `json:"error,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) rpc(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { writeJSON(w, 405, rpcResponse{JSONRPC: "2.0", Error: &rpcErr{Code: -32600, Message: "POST required"}}); return }
	var req rpcRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil { writeJSON(w, 400, rpcResponse{JSONRPC: "2.0", Error: &rpcErr{Code: -32700, Message: "Parse error"}}); return }
	res := s.dispatch(req)
	writeJSON(w, 200, res)
}

func (s *Server) dispatch(req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize": return s.init(req)
	case "tools/list": return s.toolsList(req)
	case "tools/call": return s.toolCall(req)
	default: return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcErr{Code: -32601, Message: "unknown method"}}
	}
}

func (s *Server) init(req rpcRequest) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]interface{}{
		"protocolVersion": "2024-11-05",
		"serverInfo":      map[string]string{"name": "db-branch-proxy", "version": "2.0.0"},
		"capabilities":    map[string]map[string]bool{"tools": {}},
	}}
}

func (s *Server) toolsList(req rpcRequest) rpcResponse {
	tools := []map[string]interface{}{
		{"name": "list_branches", "description": "List all branches with status and TTL info.", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
		{"name": "create_branch", "description": "Manually pre-warm a branch.", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"base_db": map[string]string{"type": "string"}, "branch_id": map[string]string{"type": "string"}}, "required": []string{"base_db", "branch_id"}}},
		{"name": "drop_branch", "description": "Drop a branch database.", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"name": map[string]string{"type": "string"}}, "required": []string{"name"}}},
		{"name": "get_status", "description": "Proxy health summary.", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
		{"name": "get_divergence", "description": "Compare a branch against its source database.", "inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"name": map[string]string{"type": "string"}}, "required": []string{"name"}}},
	}
	return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]interface{}{"tools": tools}}
}

func (s *Server) toolCall(req rpcRequest) rpcResponse {
	var args struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	json.Unmarshal(req.Params, &args)
	result, err := s.runTool(args.Name, args.Arguments)
	if err != nil { return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcErr{Code: -32000, Message: err.Error()}} }
	return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]interface{}{"content": []map[string]interface{}{{"type": "text", "text": result}}}}
}

func (s *Server) runTool(name string, args map[string]interface{}) (string, error) {
	switch name {
	case "list_branches":
		list, err := s.branches.List(context.Background(), "")
		if err != nil { return "", err }
		return toJSON(list)
	case "create_branch":
		base, _ := args["base_db"].(string)
		bid, _ := args["branch_id"].(string)
		if base == "" || bid == "" { return "", fmt.Errorf("base_db and branch_id required") }
		info, err := s.branches.GetOrCreate(context.Background(), base, bid)
		if err != nil { return "", err }
		return toJSON(info)
	case "drop_branch":
		name, _ := args["name"].(string)
		if name == "" { return "", fmt.Errorf("name required") }
		if err := s.branches.Drop(context.Background(), name); err != nil { return "", err }
		return fmt.Sprintf(`{"status":"dropped","name":"%s"}`, name), nil
	case "get_status":
		list, _ := s.branches.List(context.Background(), "")
		return toJSON(map[string]interface{}{"status": "ok", "uptime": time.Since(s.started).String(), "branch_count": len(list), "branches": list})
	case "get_divergence":
		name, _ := args["name"].(string)
		if name == "" { return "", fmt.Errorf("name required") }
		return "", fmt.Errorf("use REST /api/branches/%s/divergence instead", name)
	default:
		return "", fmt.Errorf("unknown tool: %s", name)
	}
}

// ---- REST API ----

func (s *Server) apiBranches(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]string{"error": "GET required"})
		return
	}
	state := r.URL.Query().Get("state")
	list, err := s.branches.List(r.Context(), state)
	if err != nil { writeJSON(w, 500, map[string]string{"error": err.Error()}); return }
	if list == nil { list = []backend.BranchRow{} }
	// Inject expires_at = last_access + TTL.
	for i := range list {
		t := list[i].LastAccess.Add(s.cfg.TTL)
		list[i].ExpiresAt = &t
	}
	writeJSON(w, 200, list)
}

func (s *Server) apiPurgeDropped(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "POST required"})
		return
	}
	branchesDeleted, journalDeleted, err := s.branches.PurgeDropped(r.Context())
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]interface{}{
		"status":           "ok",
		"branches_deleted": branchesDeleted,
		"journal_deleted":  journalDeleted,
	})
}

func (s *Server) apiBranchDetail(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/branches/")
	if name == "" { s.apiBranches(w, r); return }

	if strings.HasSuffix(name, "/divergence") {
		name = strings.TrimSuffix(name, "/divergence")
		s.apiDivergence(w, r, name)
		return
	}

	br, err := s.branches.List(r.Context(), "")
	if err != nil { writeJSON(w, 500, map[string]string{"error": err.Error()}); return }
	for _, b := range br {
		if b.Name == name {
			t := b.LastAccess.Add(s.cfg.TTL)
			b.ExpiresAt = &t
			writeJSON(w, 200, b); return
		}
	}
	writeJSON(w, 404, map[string]string{"error": "not found"})
}

func (s *Server) apiDivergence(w http.ResponseWriter, r *http.Request, name string) {
	rep, err := s.branches.Divergence(r.Context(), name)
	if err != nil { writeJSON(w, 500, map[string]string{"error": err.Error()}); return }
	writeJSON(w, 200, rep)
}

func (s *Server) apiJournal(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" { fmt.Sscanf(l, "%d", &limit) }
	events, err := s.branches.Journal(r.Context(), limit)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if events == nil { events = []backend.JournalEvent{} }
	writeJSON(w, 200, events)
}

func (s *Server) apiStats(w http.ResponseWriter, r *http.Request) {
	list, err := s.branches.List(r.Context(), "")
	if err != nil { writeJSON(w, 500, map[string]string{"error": err.Error()}); return }

	var ready, errorB, dropped int
	var totalSize int64
	for _, br := range list {
		switch br.State {
		case "ready": ready++
		case "error": errorB++
		case "dropped": dropped++
		}
		totalSize += br.SizeBytes
	}
	writeJSON(w, 200, map[string]interface{}{
		"total_branches": len(list),
		"ready":          ready,
		"error":          errorB,
		"dropped":        dropped,
		"total_size_mb":  float64(totalSize) / 1024 / 1024,
		"uptime":         time.Since(s.started).String(),
		"ttl":            s.cfg.TTL.String(),
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	list, _ := s.branches.List(r.Context(), "ready")
	writeJSON(w, 200, map[string]interface{}{"status": "ok", "uptime": time.Since(s.started).String(), "ready_branches": len(list)})
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func toJSON(v interface{}) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	return string(b), err
}
