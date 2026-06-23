package mcp

const docsHTML = `<div class="glass p-6 mb-6 fade-in">
  <h2 class="text-2xl font-bold text-white mb-2">📖 Documentation</h2>
  <p class="text-slate-400 text-sm">Everything you need to know about DB Branch Proxy — a transparent MySQL proxy that creates isolated database branches for development and AI-assisted coding.</p>
</div>

<div class="glass p-6 mb-6">
<h2>How It Works</h2>
<div class="grid grid-cols-1 md:grid-cols-3 gap-6 mt-4">
  <div class="glass p-4 text-center">
    <div class="text-3xl mb-2">1&#xFE0F;&#x20E3;</div>
    <p class="text-sm text-slate-300">You connect with <span class="inline-code">database__branch-id</span> as the database name</p>
  </div>
  <div class="glass p-4 text-center">
    <div class="text-3xl mb-2">2&#xFE0F;&#x20E3;</div>
    <p class="text-sm text-slate-300">The proxy clones the source database into an isolated copy</p>
  </div>
  <div class="glass p-4 text-center">
    <div class="text-3xl mb-2">3&#xFE0F;&#x20E3;</div>
    <p class="text-sm text-slate-300">Your app works on the branch — zero risk to the source</p>
  </div>
</div>
  <p class="text-xs text-slate-600 mt-4">Branches auto-expire after the configured TTL (default 30 min), or you can drop them manually. Dropped history can be purged from the Activity panel.</p>
</div>

<div class="glass p-6 mb-6">
<h2>Quick Start</h2>

<h3>1. Deploy</h3>
<div class="code-block"><span class="c"># docker-compose.yml</span>
<span class="k">services</span>:
  <span class="v">db-branch-proxy</span>:
    <span class="k">image</span>: <span class="s">db-branch-proxy:latest</span>
    <span class="k">ports</span>:
      - <span class="s">"5009:5009"</span>   <span class="c"># MySQL proxy</span>
      - <span class="s">"9081:9081"</span>   <span class="c"># MCP + Dashboard UI</span>
    <span class="k">environment</span>:
      <span class="v">DB_HOST</span>: <span class="s">192.168.1.190</span>
      <span class="v">DB_PORT</span>: <span class="s">3306</span>
      <span class="v">DB_USER</span>: <span class="s">root</span>
      <span class="v">DB_PASSWORD</span>: <span class="s">your-password</span>
      <span class="v">DB_BRANCH_SOURCE_GUARD</span>: <span class="s">align-test,myapp-dev</span></div>

<h3>2. Connect</h3>
<p>Change your app's connection string to point at the proxy, using <span class="inline-code">__branch-id</span> as the database name:</p>
<div class="code-block"><span class="c"># JDBC (Jmix, Spring Boot, etc.)</span>
jdbc:mysql://<span class="v">proxy-host</span>:5009/<span class="v">align-test</span>__<span class="v">feature-xyz</span>

<span class="c"># Go</span>
dsn:<span class="v">proxy-host</span>:5009/<span class="v">align-test</span>__<span class="v">feature-xyz</span>

<span class="c"># Python (SQLAlchemy)</span>
mysql://<span class="v">proxy-host</span>:5009/<span class="v">align-test</span>__<span class="v">feature-xyz</span></div>

<h3>3. That's it</h3>
<p>The proxy clones <span class="inline-code">align-test</span> into a new database called <span class="inline-code">align-test__feature-xyz</span> and transparently routes your connection to the clone. Your app never knows the difference.</p>
</div>

<div class="glass p-6 mb-6">
<h2>IntelliJ IDEA Setup (Auto Git-Branch Detection)</h2>

<p>The simplest way to auto-detect your git branch: use a <strong>Before Launch</strong> shell script in your IntelliJ Run Configuration.</p>

<h3>Step by Step</h3>
<ol class="text-sm text-slate-400 space-y-2" style="padding-left:20px;list-style:decimal">
  <li>Open <strong>Run &rarr; Edit Configurations</strong></li>
  <li>Select your Spring Boot / Application run config</li>
  <li>In the <strong>Environment variables</strong> field, add:<br>
    <span class="inline-code">DB_BRANCH_ID</span></li>
  <li>In <strong>Before Launch</strong>, click <strong>+</strong> &rarr; <strong>Run External Tool</strong></li>
  <li>Create a new tool:<br>
    <strong>Program:</strong> <span class="inline-code">bash</span><br>
    <strong>Arguments:</strong> <span class="inline-code">-c 'export DB_BRANCH_ID=$(git branch --show-current)'</span><br>
    <strong>Working directory:</strong> <span class="inline-code">$ProjectFileDir$</span></li>
  <li>Set your datasource URL to:<br>
    <span class="inline-code">jdbc:mysql://unraid:5009/align-test__${DB_BRANCH_ID}</span></li>
</ol>

<div class="glass p-4 mt-4" style="background:rgba(34,211,238,0.05);border-color:rgba(34,211,238,0.15)">
  <p class="text-xs text-cyan-300"><strong>&#x1F4A1; Alternative: env file.</strong> Add <span class="inline-code">DB_BRANCH_ID=$(git branch --show-current)</span> to your <span class="inline-code">.env</span> and use <strong>EnvFile</strong> plugin to load it automatically. Then set URL to <span class="inline-code">jdbc:mysql://unraid:5009/align-test__${DB_BRANCH_ID}</span>.</p>
</div>
</div>

<div class="glass p-6 mb-6">
<h2>Connection String Convention</h2>
<p>The proxy uses the double-underscore separator <span class="inline-code">__</span> to split the database name into <strong>source</strong> and <strong>branch ID</strong>:</p>
<div class="code-block">database_name = <span class="v">{source}</span>__<span class="v">{branch-id}</span>

<span class="c"># Examples:</span>
align-test__feature-xyz
myapp__fix-bug-1234
analytics__experiment-a</div>

<p class="mt-2 text-sm text-slate-400">The proxy creates a new database named exactly as the full connection string database name, cloned from the source.</p>
<p class="mt-2 text-sm text-slate-400">If your MySQL users use <span class="inline-code">caching_sha2_password</span> (common on MySQL 8/9), connect with TLS enabled.</p>
</div>

<div class="glass p-6 mb-6">
<h2>Configuration</h2>

<div class="overflow-x-auto mt-3">
<table style="width:100%;font-size:13px;border-collapse:collapse">
<thead><tr style="text-align:left;border-bottom:1px solid rgba(255,255,255,0.06)"><th style="padding:8px 12px;color:#94a3b8">Variable</th><th style="padding:8px 12px;color:#94a3b8">Default</th><th style="padding:8px 12px;color:#94a3b8">Description</th></tr></thead>
<tbody>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">DB_HOST</td><td style="padding:8px 12px;color:#64748b">localhost</td><td style="padding:8px 12px">MySQL server host</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">DB_PORT</td><td style="padding:8px 12px;color:#64748b">3306</td><td style="padding:8px 12px">MySQL server port</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">DB_USER</td><td style="padding:8px 12px;color:#64748b">root</td><td style="padding:8px 12px">MySQL user (needs CREATE/DROP DATABASE)</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">DB_PASSWORD</td><td style="padding:8px 12px;color:#64748b">-</td><td style="padding:8px 12px">MySQL password</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">PROXY_PORT</td><td style="padding:8px 12px;color:#64748b">5009</td><td style="padding:8px 12px">MySQL proxy port</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">MCP_PORT</td><td style="padding:8px 12px;color:#64748b">9081</td><td style="padding:8px 12px">MCP API + Dashboard port</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">DB_BRANCH_TTL</td><td style="padding:8px 12px;color:#64748b">30m</td><td style="padding:8px 12px">Auto-drop inactive branches after</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">DB_BRANCH_CLEANUP_INTERVAL</td><td style="padding:8px 12px;color:#64748b">5m</td><td style="padding:8px 12px">How often to check expired branches</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">DB_BRANCH_SOURCE_GUARD</td><td style="padding:8px 12px;color:#64748b">(all)</td><td style="padding:8px 12px">Comma-separated allowlist of databases that can be cloned</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">DB_BRANCH_CLEANUP_ON_EXIT</td><td style="padding:8px 12px;color:#64748b">false</td><td style="padding:8px 12px">Drop all branches on shutdown</td></tr>
<tr><td style="padding:8px 12px;font-family:monospace">DB_BRANCH_SEPARATOR</td><td style="padding:8px 12px;color:#64748b">__</td><td style="padding:8px 12px">Branch name separator</td></tr>
</tbody></table></div>

<h3 class="mt-6">SourceGuard</h3>
<p>Always set <span class="inline-code">DB_BRANCH_SOURCE_GUARD</span> to protect production databases:</p>
<div class="code-block"><span class="c"># Only these databases can be cloned:</span>
<span class="v">DB_BRANCH_SOURCE_GUARD</span>=<span class="s">align-test,myapp-staging</span>

<span class="c"># Empty = all non-system databases are cloneable (dangerous in production)</span>
<span class="v">DB_BRANCH_SOURCE_GUARD</span>=</div>
</div>

<div class="glass p-6 mb-6">
<h2>MCP (Model Context Protocol)</h2>
<p>The proxy exposes MCP tools for AI coding agents (Claude Code, Cursor, etc.) on <span class="inline-code">http://proxy:9081/mcp</span>:</p>

<div class="overflow-x-auto mt-3">
<table style="width:100%;font-size:13px;border-collapse:collapse">
<thead><tr style="text-align:left;border-bottom:1px solid rgba(255,255,255,0.06)"><th style="padding:8px 12px;color:#94a3b8">Tool</th><th style="padding:8px 12px;color:#94a3b8">Description</th></tr></thead>
<tbody>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">list_branches</td><td style="padding:8px 12px">List all branches with status and TTL</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">create_branch</td><td style="padding:8px 12px">Pre-warm a branch (base_db + branch_id)</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">drop_branch</td><td style="padding:8px 12px">Drop a branch database</td></tr>
<tr style="border-bottom:1px solid rgba(255,255,255,0.04)"><td style="padding:8px 12px;font-family:monospace">get_status</td><td style="padding:8px 12px">Proxy health and branch summary</td></tr>
<tr><td style="padding:8px 12px;font-family:monospace">get_divergence</td><td style="padding:8px 12px">Compare branch schema/rows against source</td></tr>
</tbody></table></div>

<h3 class="mt-4">REST API</h3>
<div class="code-block"><span class="c"># Branch management</span>
GET  /api/branches
GET  /api/branches/:name
GET  /api/branches/:name/divergence

<span class="c"># Monitoring</span>
POST /api/branches/purge-dropped
GET  /api/journal?limit=50
GET  /api/stats
GET  /health</div>
</div>

<div class="glass p-6 mb-6">
<h2>Safety Architecture</h2>
<p>DB Branch Proxy uses a <strong>4-layer defense</strong> to prevent accidental damage to source databases:</p>

<div class="space-y-3 mt-3">
  <div class="glass p-3" style="background:rgba(34,197,94,0.05);border-color:rgba(34,197,94,0.1)">
    <p class="text-sm text-green-400"><strong>Layer 1 — Backend</strong></p>
    <p class="text-xs text-slate-400">Hard-rejects system databases (<span class="inline-code">mysql</span>, <span class="inline-code">information_schema</span>, <span class="inline-code">sys</span>, <span class="inline-code">performance_schema</span>) at the SQL level. Also rejects <span class="inline-code">src == tgt</span> clone attempts.</p>
  </div>
  <div class="glass p-3" style="background:rgba(168,85,247,0.05);border-color:rgba(168,85,247,0.1)">
    <p class="text-sm text-purple-400"><strong>Layer 2 — Branch Manager</strong></p>
    <p class="text-xs text-slate-400">Refuses to drop databases that lack the <span class="inline-code">__</span> branch separator. Checks SourceGuard allowlist before cloning.</p>
  </div>
  <div class="glass p-3" style="background:rgba(34,211,238,0.05);border-color:rgba(34,211,238,0.1)">
    <p class="text-sm text-cyan-400"><strong>Layer 3 — SourceGuard</strong></p>
    <p class="text-xs text-slate-400">Only databases explicitly listed in <span class="inline-code">DB_BRANCH_SOURCE_GUARD</span> can be cloned. Empty list = all allowed (dev only).</p>
  </div>
  <div class="glass p-3" style="background:rgba(251,191,36,0.05);border-color:rgba(251,191,36,0.1)">
    <p class="text-sm text-amber-400"><strong>Layer 4 — Deployment</strong></p>
    <p class="text-xs text-slate-400">GitLab CI/CD pipeline injects <span class="inline-code">DB_BRANCH_SOURCE_GUARD</span> via environment variables with production-safe defaults.</p>
  </div>
</div>
</div>

<div class="glass p-6 mb-6">
<h2>Use Cases</h2>

<div class="grid grid-cols-1 md:grid-cols-2 gap-4 mt-3">
  <div class="glass p-4" style="background:rgba(34,211,238,0.03)">
    <p class="text-sm font-medium text-cyan-300">&#x1F9EA; AI-Assisted Development</p>
    <p class="text-xs text-slate-400 mt-1">Let AI coding agents (Claude Code, Cursor, Copilot) work on a real database clone. If they break something — the source is untouched.</p>
  </div>
  <div class="glass p-4" style="background:rgba(168,85,247,0.03)">
    <p class="text-sm font-medium text-purple-300">&#x1F527; Feature Branch Testing</p>
    <p class="text-xs text-slate-400 mt-1">Each git branch gets its own database. Run integration tests in parallel without conflicts.</p>
  </div>
  <div class="glass p-4" style="background:rgba(34,197,94,0.03)">
    <p class="text-sm font-medium text-green-300">&#x1F4CA; Schema Migration Dry-Runs</p>
    <p class="text-xs text-slate-400 mt-1">Clone production, run Liquibase/Flyway migrations, check for issues — then throw away the clone.</p>
  </div>
  <div class="glass p-4" style="background:rgba(251,191,36,0.03)">
    <p class="text-sm font-medium text-amber-300">&#x1F3AF; Isolated Staging</p>
    <p class="text-xs text-slate-400 mt-1">Give each team member an isolated copy of the staging database. No more "who dropped my test data?"</p>
  </div>
</div>
</div>

<div class="glass p-6 mb-6">
<h2>Framework Compatibility</h2>
<p>DB Branch Proxy is <strong>framework-agnostic</strong> — it works with any MySQL client:</p>

<div class="code-block"><span class="c"># Jmix / Spring Boot (JDBC)</span>
jdbc:mysql://<span class="v">proxy</span>:5009/<span class="v">mydb</span>__<span class="v">feature-x</span>

<span class="c"># Hibernate</span>
hibernate.connection.url=jdbc:mysql://<span class="v">proxy</span>:5009/<span class="v">mydb</span>__<span class="v">feature-x</span>

<span class="c"># Go (database/sql)</span>
db, _ := sql.Open(<span class="s">"mysql"</span>, <span class="s">"user:pass@tcp(proxy:5009)/mydb__feature-x"</span>)

<span class="c"># mysql CLI with TLS</span>
mysql --ssl-mode=REQUIRED -h <span class="v">proxy</span> -P 5009 -u <span class="v">user</span> -p <span class="v">mydb</span>__<span class="v">feature-x</span>

<span class="c"># Python (SQLAlchemy)</span>
DATABASE_URL=mysql://user:pass@<span class="v">proxy</span>:5009/<span class="v">mydb</span>__<span class="v">feature-x</span>

<span class="c"># PHP (PDO)</span>
$pdo = <span class="k">new</span> PDO(<span class="s">'mysql:host=proxy;port=5009;dbname=mydb__feature-x'</span>, ...);

<span class="c"># Node.js (mysql2)</span>
mysql.createConnection({host:<span class="s">'proxy'</span>,port:5009,database:<span class="s">'mydb__feature-x'</span>})

<span class="c"># Rails (database.yml)</span>
database: mydb__feature-x
host: proxy
port: 5009</div>
</div>

<div class="glass p-6 mb-6">
<h2>Persistence & Crash Recovery</h2>
<p>All branch state is stored in MySQL itself, under the <span class="inline-code">__db_branch_proxy</span> schema:</p>
<ul class="text-sm text-slate-400 space-y-1" style="padding-left:20px">
  <li><strong>branches</strong> — lifecycle tracking (name, state, timestamps, clone errors)</li>
  <li><strong>clone_journal</strong> — audit log of all clone/drop/cleanup events</li>
  <li><strong>migrations</strong> — schema version tracking</li>
</ul>
<p class="text-sm text-slate-400 mt-2">If the proxy crashes or restarts, it simply reconnects and reads existing branch state — no data loss, no zombie branches.</p>
</div>

<div class="glass p-6 mb-6">
<h2>License & Contributing</h2>
<p>DB Branch Proxy is open source (MIT license). Contributions welcome.</p>
<div class="code-block">git clone https://github.com/user/db-branch-proxy.git
<span class="k">cd</span> db-branch-proxy
go build ./...
go test ./...</div>
</div>`
