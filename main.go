// DB Branch Proxy — Transparent MySQL proxy with database branching for agentic development.
//
// When an AI agent or development tool connects with a database name containing
// the configured separator (default __), the proxy automatically clones the base
// database into a per-branch isolated database.
//
// Example workflow:
//
//	Agent creates git branch "feature-xyz"
//	Agent changes DB connection to: jdbc:mysql://proxy:3308/align-test__feature-xyz
//	Proxy auto-creates: clone align-test → align-test__feature-xyz
//	Agent works completely isolated. Branch auto-dropped after TTL (default 30m).
//
// The proxy also exposes an MCP (Model Context Protocol) endpoint on a separate
// HTTP port for agent lifecycle management: list, create, drop branches, health checks.
//
// Usage:
//
//	db-branch-proxy
//
// All configuration is via environment variables (DB_BRANCH_ prefix):
//
//	DB_BRANCH_PROXY_PORT=3308          # MySQL proxy listen port
//	DB_BRANCH_MCP_PORT=9080            # MCP HTTP server port
//	DB_BRANCH_DB_HOST=192.168.1.100    # Real MySQL host
//	DB_BRANCH_DB_PORT=3306             # Real MySQL port
//	DB_BRANCH_DB_USER=root             # MySQL user
//	DB_BRANCH_DB_PASSWORD=secret       # MySQL password
//	DB_BRANCH_SEPARATOR=__             # Separator between base DB and branch name
//	DB_BRANCH_TTL=30m                  # Idle time before branch is auto-dropped
//	DB_BRANCH_CLEANUP_INTERVAL=5m      # How often cleanup runs
//	DB_BRANCH_CLONE_TIMEOUT=5m         # Max time for database cloning
//	DB_BRANCH_LOG_LEVEL=info           # debug, info, warn, error
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/backend"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/branch"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/mcp"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/proxy"
	"github.com/sirupsen/logrus"
)

func main() {
	cfg := config.LoadConfig()
	cfg.SetupLogging()

	logrus.WithFields(logrus.Fields{
		"proxy_port":    cfg.ProxyPort,
		"mcp_port":      cfg.MCPPort,
		"backend":       cfg.Backend,
		"db_addr":       cfg.DBAddr(),
		"separator":     cfg.BranchSeparator,
		"branch_ttl":    cfg.BranchTTL.String(),
		"clone_timeout": cfg.CloneTimeout.String(),
	}).Info("DB Branch Proxy starting")

	// 1. Connect to the real database.
	bm, err := backend.NewManager(backend.ConnectionConfig{
		DSN:     cfg.DSN(),
		Timeout: cfg.ConnectionTimeout,
	})
	if err != nil {
		logrus.WithError(err).Fatal("Failed to connect to backend database")
	}
	defer bm.Close()
	logrus.Info("Connected to backend database")

	// 2. Initialize branch manager with TTL cleanup.
	branchMgr := branch.NewManager(cfg, bm)

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	branchMgr.StartCleanupLoop(ctx)

	// 3. Start MCP HTTP server (non-blocking).
	mcpServer := mcp.NewServer(cfg, branchMgr)
	go func() {
		if err := mcpServer.Start(); err != nil {
			logrus.WithError(err).Error("MCP server stopped")
		}
	}()

	// 4. Start MySQL proxy server (blocks until shutdown).
	proxyServer := proxy.NewServer(cfg, branchMgr)
	if err := proxyServer.Start(ctx); err != nil {
		logrus.WithError(err).Fatal("Proxy server failed to start")
	}

	// Wait for shutdown signal.
	<-ctx.Done()
	logrus.Info("Shutting down...")

	// Graceful shutdown.
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	proxyServer.Stop()

	// Clean up tracked branches on shutdown (optional — set DB_BRANCH_CLEANUP_ON_EXIT=true).
	if os.Getenv("DB_BRANCH_CLEANUP_ON_EXIT") == "true" {
		for _, bi := range branchMgr.ListBranches() {
			logrus.WithField("branch", bi.Name).Info("Cleaning up branch on exit")
			if err := branchMgr.DropBranch(shutdownCtx, bi.Name); err != nil {
				logrus.WithError(err).WithField("branch", bi.Name).Error("Failed to drop branch on exit")
			}
		}
	}

	logrus.Info("Shutdown complete")
}
