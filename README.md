# ⬡ DB Branch Proxy

<p align="center">
  <strong>Branch isolation, zero code changes.</strong><br>
  A transparent MySQL proxy that clones databases on-the-fly for AI-assisted development.
</p>

<p align="center">
  <img src="docs/screenshot-dashboard.png" alt="DB Branch Proxy Dashboard" width="800">
</p>

## What is this?

You're an AI coding agent. You need to test schema migrations. Or run integration tests. Or let a developer experiment without trashing the staging database.

**DB Branch Proxy** solves this with a single convention:

```
Before:  mysql://db-host:3306/myapp
After:   mysql://proxy-host:5009/myapp__feature-xyz
```

The `__` suffix triggers an automatic, isolated database clone. No API calls. No special drivers. No `CREATE DATABASE` scripts. Just change the database name.

---

<p align="center">
  <img src="docs/how-it-works.svg" alt="How it works" width="650">
</p>

## Key Features

- 🧪 **Zero-config branching** — `database__branch` convention, transparent to your code
- 🔐 **TLS-aware MySQL auth** — works with MySQL 8/9 `caching_sha2_password` clients
- 🛡️ **4-layer safety** — system DBs rejected, SourceGuard allowlist, non-branch protection, deployment defaults
- ⏱️ **Auto-cleanup TTL** — branches expire after 30 min (configurable)
- 🔁 **Crash recovery** — state persisted in MySQL, survives proxy restart
- 📊 **Glassmorphism dashboard** — real-time branch tree, divergence reports, event journal
- 🤖 **MCP native** — AI agents manage branches via JSON-RPC tools
- 🗄️ **Framework agnostic** — Jmix, Spring Boot, Hibernate, Rails, Django, Go, PHP, Node.js — any MySQL client
- 🐳 **Single Docker container** — 12 MB image, deploy anywhere

## 30-Second Quick Start

```bash
# 1. Deploy
docker run -d \
  --name db-branch-proxy \
  -p 5009:5009 -p 9081:9081 \
  -e DB_HOST=192.168.1.190 \
  -e DB_USER=root \
  -e DB_PASSWORD=your-pass \
  -e DB_BRANCH_SOURCE_GUARD=myapp,align-test \
  -e LOG_LEVEL=info \
  db-branch-proxy:latest

# 2. Connect (change only the database name)
# Before: mysql://192.168.1.190:3306/myapp
# After:  mysql://proxy:5009/myapp__my-feature

# 3. Open dashboard
open http://proxy:9081/ui/
```

That's it. The proxy clones `myapp` → `myapp__my-feature` and routes your connection to the clone.

## IntelliJ + Auto Git-Branch

<p align="center">
  <img src="docs/intellij-setup.svg" alt="IntelliJ Run Configuration" width="500">
</p>

1. **Run → Edit Configurations** → your Spring Boot config
2. Set **Environment variables**: `DB_BRANCH_ID` → (leave value empty for now)
3. **Before Launch → + → Run External Tool**:
   * Program: `bash`
   * Arguments: `-c 'export DB_BRANCH_ID=$(git branch --show-current)'`
   * Working directory: `$ProjectFileDir$`
4. Set **datasource URL**: `jdbc:mysql://unraid:5009/align-test__${DB_BRANCH_ID}`

Now every time you run your app, the connection string auto-expands to your current git branch.

## Dashboard

The built-in dashboard runs at `http://proxy:9081/ui/` — dark glassmorphism UI with:

| Tab | What you see |
|-----|-------------|
| **Dashboard** | Stats, branch tree with source→branch hierarchy, detail panel with divergence analysis, event journal |
| **Documentation** | Full usage guide with connection string examples, configuration reference, MCP API docs, IntelliJ setup |

Demo-only screenshots are in [`docs/`](docs/).

The Activity panel also includes a `Purge dropped` action to clear historical dropped-branch records from the dashboard.

## MCP Tools

AI agents (Claude Code, Cursor, etc.) call the MCP endpoint at `http://proxy:9081/mcp`:

| Tool | What it does |
|------|-------------|
| `list_branches` | All branches — name, state, age, size, TTL |
| `create_branch` | Pre-warm a branch before connecting |
| `drop_branch` | Immediately drop a branch database |
| `get_status` | Health, uptime, branch count |
| `get_divergence` | Schema/row comparison against source DB |

```json
{
  "mcpServers": {
    "db-branch-proxy": {
      "url": "http://proxy:9081/mcp"
    }
  }
}
```

## REST API

```
GET  /api/branches
POST /api/branches/purge-dropped
GET  /api/branches/:name
GET  /api/branches/:name/divergence
GET  /api/journal?limit=50
GET  /api/stats
GET  /health
```

## Configuration

All via environment variables:

| Variable | Default | Notes |
|----------|---------|-------|
| `PROXY_PORT` | `5009` | MySQL proxy listen port |
| `MCP_PORT` | `9081` | Dashboard + MCP API port |
| `DB_HOST` | `localhost` | MySQL server host |
| `DB_PORT` | `3306` | MySQL server port |
| `DB_USER` | `root` | Needs CREATE/DROP DATABASE |
| `DB_PASSWORD` | — | |
| `DB_BRANCH_TTL` | `30m` | Auto-drop inactive after |
| `DB_BRANCH_CLEANUP_INTERVAL` | `5m` | Expiry check frequency |
| `DB_BRANCH_SEPARATOR` | `__` | Branch name separator |
| `DB_BRANCH_SOURCE_GUARD` | *(all)* | Allowlist: `align-test,staging` |
| `DB_BRANCH_CLONE_TIMEOUT` | `5m` | Max clone duration |
| `DB_BRANCH_CLEANUP_ON_EXIT` | `false` | Drop all on shutdown |
| `LOG_LEVEL` | `info` | debug/info/warn/error |

### SourceGuard

**Always set this in production.** Only listed databases can be cloned:

```bash
DB_BRANCH_SOURCE_GUARD=align-test,myapp-staging   # ← only these
DB_BRANCH_SOURCE_GUARD=                           # ← empty = dangerous (all allowed)
```

## Framework Compatibility

DB Branch Proxy speaks **raw MySQL wire protocol** — any MySQL client works:

If your MySQL users authenticate with `caching_sha2_password` (common on MySQL 8/9), connect to the proxy with TLS enabled.

```java
// Jmix / Spring Boot
jdbc:mysql://proxy:5009/mydb__feature-x
```
```python
# SQLAlchemy
mysql://user:pass@proxy:5009/mydb__feature-x
```
```go
// database/sql
sql.Open("mysql", "user:pass@tcp(proxy:5009)/mydb__feature-x")
```
```javascript
// Node.js mysql2
mysql.createConnection({host:'proxy',port:5009,database:'mydb__feature-x'})
```
```php
// PDO
new PDO('mysql:host=proxy;port=5009;dbname=mydb__feature-x', $user, $pass)
```
```yaml
# Rails database.yml
database: mydb__feature-x
host: proxy
port: 5009
```
```elixir
# Ecto
url: "mysql://user:pass@proxy:5009/mydb__feature-x"
```

```bash
# mysql CLI with TLS
mysql --ssl-mode=REQUIRED -h proxy -P 5009 -u user -p mydb__feature-x
```

## Safety Architecture

Four independent layers protect source databases:

| Layer | Mechanism |
|-------|-----------|
| **1 — Backend** | Hard-rejects `mysql`, `information_schema`, `sys`, `performance_schema` + `src==tgt` |
| **2 — Branch Manager** | Refuses drops without `__` separator; checks SourceGuard before clone |
| **3 — SourceGuard** | Env-var allowlist — only listed DBs are cloneable |
| **4 — Deployment** | CI/CD injects `DB_BRANCH_SOURCE_GUARD` with production-safe default |

## Architecture

```
           TCP :5009                          TCP :3306
  App ──────────────▶ DB Branch Proxy ──────────────▶ MySQL
  USE mydb__feat          │
                           │ clone mydb → mydb__feat
                           │
                      :9081 (HTTP)
                      ├── /mcp   → MCP JSON-RPC
                      ├── /api/* → REST
                      └── /ui/   → Dashboard
```

```
db-branch-proxy/
├── main.go              Entry point
├── config/              Environment config
├── backend/             Database ops (MySQL impl + interface)
│   ├── interface.go     Backend contract
│   └── mysql.go         MySQL via database/sql
├── branch/              Branch lifecycle & TTL cleanup
│   └── branch.go        Parse, clone, drop, expire
├── proxy/               MySQL wire protocol server
│   └── server.go        Handshake, USE detection, routing
├── mcp/                 MCP + REST + Dashboard
│   ├── server.go        HTTP handler
│   ├── ui.go            Glassmorphism dashboard
│   └── docs.go          Embedded documentation
├── Dockerfile           Multi-stage (golang → alpine)
└── docker-compose.yml
```

## Development

```bash
git clone https://github.com/user/db-branch-proxy.git
cd db-branch-proxy

# Build & test
go build ./...
go test ./...

# Run locally
DB_HOST=127.0.0.1 DB_USER=root DB_PASSWORD=pass go run .
```

Before a GitHub release, replace the placeholder clone URL above with the real repository URL.

## Upcoming

- [ ] PostgreSQL backend
- [ ] ntfy / Signal alerting on divergence detection
- [ ] Pre-warmed branch pools (instant clone)
- [ ] Row-level branching (shared schema, isolated rows)
- [ ] Prometheus metrics

## License

MIT — use it, fork it, ship it.

---

<p align="center">
  <sub>Built for the agentic development era. Works with any MySQL client. Zero application changes.</sub>
</p>
