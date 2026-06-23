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
	cfg := config.Load()
	cfg.SetupLogging()

	logrus.WithFields(logrus.Fields{
		"proxy_port": cfg.ProxyPort,
		"mcp_port":   cfg.MCPPort,
		"db_addr":    cfg.DBAddr(),
		"ttl":        cfg.TTL.String(),
	}).Info("DB Branch Proxy starting")

	// 1. Connect to MySQL.
	db, err := backend.NewMySQL(backend.ConnectionConfig{
		DSN:     cfg.DSN(),
		Timeout: cfg.ConnTimeout.String(),
	})
	if err != nil {
		logrus.WithError(err).Fatal("Failed to connect to database")
	}
	defer db.Close()
	logrus.Info("Connected to database")

	// 2. Branch manager with TTL cleanup.
	branches := branch.New(db, branch.Options{
		Separator:    cfg.Separator,
		TTL:          cfg.TTL,
		CloneTimeout: cfg.CloneTimeout,
		DropTimeout:  30 * time.Second,
	})

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	go branches.CleanupLoop(ctx, cfg.CleanupEvery)

	// 3. MCP server.
	go func() {
		if err := mcp.Start(cfg, branches); err != nil {
			logrus.WithError(err).Error("MCP server stopped")
		}
	}()

	// 4. Proxy server (blocks).
	srv, err := proxy.Start(cfg, branches)
	if err != nil {
		logrus.WithError(err).Fatal("Proxy failed to start")
	}

	<-ctx.Done()
	logrus.Info("Shutting down...")
	srv.Stop()

	if os.Getenv("DB_BRANCH_CLEANUP_ON_EXIT") == "true" {
		for _, bi := range branches.List() {
			branches.Drop(context.Background(), bi.Name)
		}
	}

	logrus.Info("Shutdown complete")
}
