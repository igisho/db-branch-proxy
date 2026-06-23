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

	sourceGuard := make(map[string]bool, len(cfg.SourceGuard))
	for _, db := range cfg.SourceGuard {
		sourceGuard[db] = true
	}

	logrus.WithFields(logrus.Fields{
		"proxy_port": cfg.ProxyPort,
		"mcp_port":   cfg.MCPPort,
		"db_addr":    cfg.DBAddr(),
		"ttl":        cfg.TTL.String(),
		"guard":      cfg.SourceGuard,
	}).Info("DB Branch Proxy starting")

	db, err := backend.NewMySQL(backend.ConnectionConfig{
		DSN:     cfg.DSN(),
		Timeout: cfg.ConnTimeout.String(),
	})
	if err != nil {
		logrus.WithError(err).Fatal("Failed to connect to database")
	}
	defer db.Close()

	if err := db.Bootstrap(context.Background()); err != nil {
		logrus.WithError(err).Fatal("Failed to bootstrap schema")
	}

	branches := branch.New(db, branch.Options{
		Separator:    cfg.Separator,
		TTL:          cfg.TTL,
		CloneTimeout: cfg.CloneTimeout,
		DropTimeout:  30 * time.Second,
		SourceGuard:  sourceGuard,
	})

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	go branches.CleanupLoop(ctx, cfg.CleanupEvery)

	go func() {
		if err := mcp.Start(cfg, branches); err != nil {
			logrus.WithError(err).Error("MCP server stopped")
		}
	}()

	srv, err := proxy.Start(cfg, branches)
	if err != nil {
		logrus.WithError(err).Fatal("Proxy failed to start")
	}

	<-ctx.Done()
	logrus.Info("Shutting down...")
	srv.Stop()

	if os.Getenv("DB_BRANCH_CLEANUP_ON_EXIT") == "true" {
		list, _ := branches.List(context.Background(), "")
		for _, bi := range list {
			branches.Drop(context.Background(), bi.Name)
		}
	}

	logrus.Info("Shutdown complete")
}
