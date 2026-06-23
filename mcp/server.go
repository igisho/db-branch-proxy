// Package mcp provides a minimal MCP (Model Context Protocol) HTTP server
// for agent lifecycle management over database branches.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"github.com/sirupsen/logrus"
)

// Server handles JSON-RPC and SSE requests.
type Server struct {
	cfg      config.Config
	branches *branch.Manager
	started  time.Time
	mu       sync.Mutex
	sse      map[chan string]struct{}
}

// Start begins listening on the configured MCP port. Non-blocking — runs the HTTP server.
func Start(cfg config.Config, bm *branch.Manager) error {
	s := &Server{
		cfg:      cfg,
		branches: bm,
		started:  time.Now(),
		sse:      make(map[chan string]struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.rpc)
	mux.HandleFunc("/mcp/sse", s.sseHandler)
	mux.HandleFunc("/health", s.health)

	logrus.WithField("port", cfg.MCPPort).Info("MCP server starting")
	return http.ListenAndServe(fmt.Sprintf(":%d", cfg.MCPPort), mux)
}

// ---- JSON-RPC ----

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
	if r.Method != http.MethodPost {
		writeJSON(w, 405, rpcResponse{JSONRPC: "2.0", Error: &rpcErr{Code: -32600, Message: "POST required"}})
		return
	}

	var req rpcRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, rpcResponse{JSONRPC: "2.0", Error: &rpcErr{Code: -32700, Message: "Parse error"}})
		return
	}

	res := s.dispatch(req)
	writeJSON(w, 200, res)
}

func (s *Server) dispatch(req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return s.initialize(req)
	case "tools/list":
		return s.toolsList(req)
	case "tools/call":
		return s.toolCall(req)
	default:
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcErr{Code: -32601, Message: "unknown method"}}
	}
}

func (s *Server) initialize(req rpcRequest) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result: map[string]interface{}{
			"protocolVersion": "2024-11-05",
			"serverInfo":      map[string]string{"name": "db-branch-proxy", "version": "1.0.0"},
			"capabilities":    map[string]map[string]bool{"tools": {}},
		},
	}
}

func (s *Server) toolsList(req rpcRequest) rpcResponse {
	tools := []map[string]interface{}{
		{
			"name":        "list_branches",
			"description": "List all active database branches with status and TTL info.",
			"inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		},
		{
			"name":        "create_branch",
			"description": "Manually create a branch by cloning the base database. Usual creation is automatic on first connect; use this for pre-warming.",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"base_db":   map[string]string{"type": "string", "description": "Base database name"},
					"branch_id": map[string]string{"type": "string", "description": "Branch identifier (e.g. feature-x)"},
				},
				"required": []string{"base_db", "branch_id"},
			},
		},
		{
			"name":        "drop_branch",
			"description": "Drop a branch database immediately, removing all its data.",
			"inputSchema": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"name": map[string]string{"type": "string", "description": "Full branch database name"},
				},
				"required": []string{"name"},
			},
		},
		{
			"name":        "get_status",
			"description": "Proxy health and active branch summary.",
			"inputSchema": map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		},
	}
	return rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]interface{}{"tools": tools}}
}

func (s *Server) toolCall(req rpcRequest) rpcResponse {
	var args struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &args); err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcErr{Code: -32602, Message: "invalid params"}}
	}

	result, err := s.runTool(args.Name, args.Arguments)
	if err != nil {
		return rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcErr{Code: -32000, Message: err.Error()}}
	}

	return rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  map[string]interface{}{"content": []map[string]interface{}{{"type": "text", "text": result}}},
	}
}

func (s *Server) runTool(name string, args map[string]interface{}) (string, error) {
	switch name {
	case "list_branches":
		return toJSON(s.branches.List())

	case "create_branch":
		base, _ := args["base_db"].(string)
		branchID, _ := args["branch_id"].(string)
		if base == "" || branchID == "" {
			return "", fmt.Errorf("base_db and branch_id required")
		}
		info, err := s.branches.GetOrCreate(context.Background(), base, branchID)
		if err != nil {
			return "", err
		}
		return toJSON(info)

	case "drop_branch":
		name, _ := args["name"].(string)
		if name == "" {
			return "", fmt.Errorf("name required")
		}
		if err := s.branches.Drop(context.Background(), name); err != nil {
			return "", err
		}
		return fmt.Sprintf(`{"status":"dropped","name":"%s"}`, name), nil

	case "get_status":
		list := s.branches.List()
		snapshot := map[string]interface{}{
			"status":       "ok",
			"uptime":       time.Since(s.started).String(),
			"branch_count": len(list),
			"branches":     list,
		}
		return toJSON(snapshot)

	default:
		return "", fmt.Errorf("unknown tool: %s", name)
	}
}

// ---- SSE ----

func (s *Server) sseHandler(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan string, 16)
	s.mu.Lock()
	s.sse[ch] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.sse, ch)
		s.mu.Unlock()
	}()

	fmt.Fprintf(w, "data: {\"type\":\"connected\"}\n\n")
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		}
	}
}

// ---- Health ----

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	list := s.branches.List()
	writeJSON(w, 200, map[string]interface{}{
		"status":       "ok",
		"uptime":       time.Since(s.started).String(),
		"branch_count": len(list),
		"branches":     list,
	})
}

// ---- Helpers ----

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func toJSON(v interface{}) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	return string(b), err
}
