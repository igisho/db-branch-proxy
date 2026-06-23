# DB Branch Proxy

> Transparent database proxy with branch isolation for agentic development.

**DB Branch Proxy** sits between your application and MySQL, automatically cloning databases when it detects a branch suffix in the connection string. Designed for AI-assisted development workflows where multiple agents need isolated database environments.

```
┌──────────────┐      ┌──────────────────┐      ┌──────────────┐
│  Jmix / App  │─────▶│  DB Branch Proxy │─────▶│  Real MySQL  │
│              │      │  port 3308       │      │  port 3306    │
│  Database:   │      │                  │      │              │
│  app__feat-x │      │  auto-clones     │      │  app          │
│              │      │  app → app__feat-x│     │  app__feat-x  │
└──────────────┘      └──────────────────┘      └──────────────┘
```

## How It Works

1. **Agent creates a git branch** `feature/user-auth`
2. **Agent changes DB connection** to `jdbc:mysql://proxy:3308/app__feature-user-auth`
3. **Proxy detects the branch separator** (`__`) and auto-clones `app` → `app__feature-user-auth`
4. **Agent works in complete isolation** — schema changes, test data, migrations all safe
5. **Branch auto-drops** after TTL (default 30 min of no connections)

No special drivers. No extra API calls. Just change the database name in your connection string.

## Quick Start

### Docker Compose

```yaml
services:
  db-branch-proxy:
    image: gitlab.showcheeks.sk/lobster.link/db-branch-proxy:latest
    ports:
      - "3308:3308"   # MySQL proxy
      - "9080:9080"   # MCP endpoint
    environment:
      DB_BRANCH_DB_HOST: "192.168.1.190"
      DB_BRANCH_DB_PORT: "3306"
      DB_BRANCH_DB_USER: "root"
      DB_BRANCH_DB_PASSWORD: "${MYSQL_ROOT_PASSWORD}"
```

### Application Connection String

Instead of:
```
jdbc:mysql://192.168.1.190:3306/app
```

Use:
```
jdbc:mysql://proxy-host:3308/app__my-feature-branch
```

The `__` separator tells the proxy to create an isolated clone of `app`.

## MCP (Model Context Protocol)

AI agents can manage branches via the built-in MCP endpoint on port 9080.

### Tools

| Tool | Description |
|------|-------------|
| `list_branches` | List all active branches with status, age, TTL |
| `create_branch` | Manually pre-warm a branch before connecting |
| `drop_branch` | Immediately drop a branch database |
| `get_status` | Proxy health, uptime, active connections |

### Example MCP Configuration

```json
{
  "mcpServers": {
    "db-branch-proxy": {
      "url": "http://proxy-host:9080/mcp"
    }
  }
}
```

### Health Check

```bash
curl http://proxy-host:9080/health
```

```json
{
  "status": "ok",
  "uptime": "2h15m",
  "branch_count": 3,
  "branches": [
    {
      "name": "app__feature-auth",
      "base_db": "app",
      "branch_id": "feature-auth",
      "state": "ready",
      "created_at": "2026-06-23T07:00:00Z",
      "last_access": "2026-06-23T07:15:00Z"
    }
  ]
}
```

## Configuration

All settings via environment variables (prefix `DB_BRANCH_`):

| Variable | Default | Description |
|----------|---------|-------------|
| `DB_BRANCH_PROXY_PORT` | `3308` | MySQL proxy listen port |
| `DB_BRANCH_MCP_PORT` | `9080` | MCP HTTP server port |
| `DB_BRANCH_BACKEND` | `mysql` | Database backend (mysql only for now) |
| `DB_BRANCH_DB_HOST` | `localhost` | Real MySQL server host |
| `DB_BRANCH_DB_PORT` | `3306` | Real MySQL server port |
| `DB_BRANCH_DB_USER` | `root` | MySQL user for admin operations |
| `DB_BRANCH_DB_PASSWORD` | *(empty)* | MySQL password |
| `DB_BRANCH_SEPARATOR` | `__` | String separating base DB from branch ID |
| `DB_BRANCH_TTL` | `30m` | Inactive branch lifetime before auto-drop |
| `DB_BRANCH_CLEANUP_INTERVAL` | `5m` | How often cleanup goroutine runs |
| `DB_BRANCH_CLONE_TIMEOUT` | `5m` | Max time for database cloning |
| `DB_BRANCH_CONNECTION_TIMEOUT` | `10s` | Backend connection timeout |
| `DB_BRANCH_LOG_LEVEL` | `info` | Log level: debug, info, warn, error |
| `DB_BRANCH_CLEANUP_ON_EXIT` | `false` | Drop all branches on shutdown |

## Development Workflow Example

```bash
# Agent starts working on a new feature
git checkout -b feature/article-metrics

# Agent's task: update connection string in application.properties
# From:  jdbc:mysql://192.168.1.190:3306/align-test
# To:    jdbc:mysql://192.168.1.190:3308/align-test__feature-article-metrics

# Agent runs the app — proxy auto-clones the database
./gradlew bootRun
# > DB Branch Proxy: Cloning align-test → align-test__feature-article-metrics
# > DB Branch Proxy: Branch ready

# Agent works, runs tests, makes schema changes via Liquibase
# All changes are isolated to align-test__feature-article-metrics

# After merge, branch auto-drops after 30 min of idle
```

## Architecture

```
db-branch-proxy/
├── main.go              # Entry point — wires everything together
├── config/
│   └── config.go        # Environment-based configuration
├── backend/
│   └── manager.go       # Database-agnostic CRUD (MySQL implementation)
├── proxy/
│   └── server.go        # MySQL wire protocol proxy
├── branch/
│   └── manager.go       # Branch lifecycle: parse, clone, TTL cleanup
├── mcp/
│   └── server.go        # MCP JSON-RPC HTTP + SSE endpoint
├── Dockerfile
└── docker-compose.yml
```

## Future Roadmap

- [x] MySQL backend with automatic branch cloning
- [x] MCP endpoint for agent lifecycle management
- [x] TTL-based cleanup goroutine
- [x] Pure SQL clone (no external `mysqldump` dependency)
- [ ] PostgreSQL backend support
- [ ] MariaDB backend support
- [ ] Git worktree auto-detection
- [ ] Prometheus metrics endpoint
- [ ] Branch template / pre-warmed pools for instant clones
- [ ] Row-level branching (shared schema, isolated rows per branch)

## License

MIT

---

Inspired by the concept behind [mysql-auto-db-proxy](https://github.com/Ibmurai/mysql-auto-db-proxy), built for the agentic development era.
