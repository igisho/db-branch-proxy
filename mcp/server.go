// Package mcp provides a minimal MCP (Model Context Protocol) HTTP+SSE endpoint
// for AI agents to manage database branches.
//
// The MCP protocol is implemented as a JSON-RPC 2.0 over HTTP POST, with optional
// SSE streaming for server-initiated messages (used for lifecycle notifications).
//
// Tools exposed:
//   - list_branches: list all active branches with status and TTL info
//   - create_branch: manually create a branch (normally auto-created on connect)
//   - drop_branch: drop a branch immediately
//   - get_status: proxy health and connection stats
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

// Server implements an MCP-compatible HTTP JSON-RPC endpoint.
type Server struct {
	cfg config.Config
	bm  *branch.Manager

	mu      sync.Mutex
	started time.Time

	// SSE subscribers for lifecycle events.
	sseClients map[chan string]struct{}
}

// NewServer creates an MCP HTTP server.
func NewServer(cfg config.Config, bm *branch.Manager) *Server {
	return &Server{
		cfg:        cfg,
		bm:         bm,
		started:    time.Now(),
		sseClients: make(map[chan string]struct{}),
	}
}

// Start begins listening for HTTP requests on the configured MCP port.
func (s *Server) Start() error {
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", s.handleJSONRPC)
	mux.HandleFunc("/mcp/sse", s.handleSSE)
	mux.HandleFunc("/health", s.handleHealth)

	addr := fmt.Sprintf(":%d", s.cfg.MCPPort)
	logrus.WithField("mcp_port", s.cfg.MCPPort).Info("MCP server starting")

	return http.ListenAndServe(addr, mux)
}

// ---- JSON-RPC handler ----

// jsonRPCRequest is a JSON-RPC 2.0 request.
type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// jsonRPCResponse is a JSON-RPC 2.0 response.
type jsonRPCResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id,omitempty"`
	Result  interface{} `json:"result,omitempty"`
	Error   *rpcError   `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) handleJSONRPC(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}

	var req jsonRPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.writeError(w, nil, -32700, "Parse error")
		return
	}

	var result interface{}
	var rpcErr *rpcError

	switch req.Method {
	case "initialize":
		result = map[string]interface{}{
			"protocolVersion": "2024-11-05",
			"serverInfo": map[string]interface{}{
				"name":    "db-branch-proxy",
				"version": "1.0.0",
			},
			"capabilities": map[string]interface{}{
				"tools": map[string]bool{},
			},
		}

	case "tools/list":
		result = s.listTools()

	case "tools/call":
		result, rpcErr = s.callTool(req.Params)

	default:
		rpcErr = &rpcError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)}
	}

	w.Header().Set("Content-Type", "application/json")
	resp := jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
		Result:  result,
		Error:   rpcErr,
	}
	json.NewEncoder(w).Encode(resp)
}

func (s *Server) writeError(w http.ResponseWriter, id interface{}, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(jsonRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	})
}

// ---- SSE handler ----

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan string, 16)
	s.mu.Lock()
	s.sseClients[ch] = struct{}{}
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.sseClients, ch)
		s.mu.Unlock()
	}()

	// Send initial status.
	fmt.Fprintf(w, "data: {\"type\":\"connected\"}\n\n")
	flusher.Flush()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		}
	}
}

// ---- Health check ----

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	uptime := time.Since(s.started).String()
	branches := s.bm.ListBranches()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":        "ok",
		"uptime":        uptime,
		"branch_count":  len(branches),
		"branches":      branches,
	})
}

// ---- Tool implementations ----

type toolDef struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema"`
}

func (s *Server) listTools() map[string]interface{} {
	tools := []toolDef{
		{
			Name:        "list_branches",
			Description: "List all active database branches with their status, base DB, TTL info, and creation time.",
			InputSchema: map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{},
			},
		},
		{
			Name:        "create_branch",
			Description: "Manually create a branch by cloning the base database. Normally branches are auto-created on first connect. Use this for pre-warming.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"base_db": map[string]string{
						"type":        "string",
						"description": "Name of the base database to clone from.",
					},
					"branch_id": map[string]string{
						"type":        "string",
						"description": "Branch identifier (e.g. feature-xyz). Full DB name will be {base}__{branch}.",
					},
				},
				"required": []string{"base_db", "branch_id"},
			},
		},
		{
			Name:        "drop_branch",
			Description: "Drop a branch database immediately, deleting all its data.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"name": map[string]string{
						"type":        "string",
						"description": "Full database name of the branch to drop (e.g. align-test__feature-xyz).",
					},
				},
				"required": []string{"name"},
			},
		},
		{
			Name:        "get_status",
			Description: "Get proxy health status, uptime, and active connection info.",
			InputSchema: map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{},
			},
		},
	}

	return map[string]interface{}{"tools": tools}
}

type toolCallParams struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

func (s *Server) callTool(raw json.RawMessage) (interface{}, *rpcError) {
	var params toolCallParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("Invalid params: %v", err)}
	}

	switch params.Name {
	case "list_branches":
		branches := s.bm.ListBranches()
		return map[string]interface{}{
			"content": []map[string]interface{}{
				{
					"type": "text",
					"text": mustJSON(branches),
				},
			},
		}, nil

	case "create_branch":
		baseDB, _ := params.Arguments["base_db"].(string)
		branchID, _ := params.Arguments["branch_id"].(string)
		if baseDB == "" || branchID == "" {
			return nil, &rpcError{Code: -32602, Message: "base_db and branch_id are required"}
		}

		info, err := s.bm.GetOrCreateBranch(context.Background(), baseDB, branchID)
		if err != nil {
			return nil, &rpcError{Code: -32000, Message: fmt.Sprintf("Failed to create branch: %v", err)}
		}

		return map[string]interface{}{
			"content": []map[string]interface{}{
				{
					"type": "text",
					"text": mustJSON(info),
				},
			},
		}, nil

	case "drop_branch":
		name, _ := params.Arguments["name"].(string)
		if name == "" {
			return nil, &rpcError{Code: -32602, Message: "name is required"}
		}

		if err := s.bm.DropBranch(context.Background(), name); err != nil {
			return nil, &rpcError{Code: -32000, Message: fmt.Sprintf("Failed to drop branch: %v", err)}
		}

		return map[string]interface{}{
			"content": []map[string]interface{}{
				{
					"type": "text",
					"text": fmt.Sprintf(`{"status":"dropped","name":"%s"}`, name),
				},
			},
		}, nil

	case "get_status":
		branches := s.bm.ListBranches()
		uptime := time.Since(s.started).String()
		return map[string]interface{}{
			"content": []map[string]interface{}{
				{
					"type": "text",
					"text": mustJSON(map[string]interface{}{
						"status":       "ok",
						"uptime":       uptime,
						"branch_count": len(branches),
						"branches":     branches,
					}),
				},
			},
		}, nil

	default:
		return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("Tool not found: %s", params.Name)}
	}
}

// ---- Notification broadcasting ----

// NotifyBroadcast sends an SSE event to all connected clients.
func (s *Server) NotifyBroadcast(eventType string, data interface{}) {
	payload, _ := json.Marshal(map[string]interface{}{
		"type": eventType,
		"data": data,
	})

	s.mu.Lock()
	defer s.mu.Unlock()

	for ch := range s.sseClients {
		select {
		case ch <- string(payload):
		default:
			// Client too slow, skip.
		}
	}
}

func mustJSON(v interface{}) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}
