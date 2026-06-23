package mcp

import (
	"net/http"
)

// serveUI renders the complete dashboard HTML with docs embedded.
func serveUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(200)
	w.Write([]byte(pageShell(dashboardJS, docsHTML)))
}

// pageShell wraps JS and docs content in the full HTML shell.
// Uses string concatenation (not Sprintf) to avoid %% escaping issues.
func pageShell(js, docs string) []byte {
	html := `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>DB Branch Proxy</title>
<script src="https://cdn.tailwindcss.com"><` + `/script>
<link rel="icon" href="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'><text y='28' font-size='28'>&#x2B21;</text></svg>">
<style>
:root{--bg:#0a0a0f;--glass:rgba(255,255,255,.03);--glass-hover:rgba(255,255,255,.06);--glass-border:rgba(255,255,255,.06);--acc:#22d3ee;--acc-glow:rgba(34,211,238,.15)}
*{box-sizing:border-box;margin:0;padding:0}
body{background:var(--bg);color:#e2e8f0;font-family:system-ui,-apple-system,sans-serif}
.glass{background:var(--glass);border:1px solid var(--glass-border);backdrop-filter:blur(20px);border-radius:16px}
.glass-hover:hover{background:var(--glass-hover);border-color:rgba(255,255,255,.1)}
.glow-text{color:var(--acc);text-shadow:0 0 20px var(--acc-glow)}
.card{transition:all .2s ease}
.card:hover{transform:translateY(-2px);box-shadow:0 8px 32px rgba(0,0,0,.3)}
.pulse{animation:pulse 2s infinite}
@keyframes pulse{0%%,100%%{opacity:1}50%%{opacity:.6}}
.status-dot{width:8px;height:8px;border-radius:50%%;display:inline-block}
.dot-ready{background:#22c55e;box-shadow:0 0 8px rgba(34,197,94,.5)}
.dot-error{background:#ef4444;box-shadow:0 0 8px rgba(239,68,68,.5)}
.dot-creating{background:#f59e0b;animation:pulse 1s infinite}
.dot-dropped{background:#6b7280}
.branch-tree-line{position:absolute;left:20px;top:40px;bottom:0;width:2px;background:linear-gradient(180deg,var(--acc) 0%%,transparent 100%%)}
.branch-node{position:absolute;left:14px;top:20px;width:14px;height:14px;border-radius:50%%;border:2px solid var(--acc);background:var(--bg)}
.branch-node-active{background:var(--acc);box-shadow:0 0 12px var(--acc-glow)}
.fade-in{animation:fadeIn .5s ease-out}
@keyframes fadeIn{from{opacity:0;transform:translateY(12px)}to{opacity:1;transform:translateY(0)}}
::-webkit-scrollbar{width:6px}::-webkit-scrollbar-track{background:transparent}::-webkit-scrollbar-thumb{background:rgba(255,255,255,.1);border-radius:3px}
.tab{transition:all .2s;border-bottom:2px solid transparent;padding:8px 20px;cursor:pointer;font-size:14px;color:#64748b}
.tab.active{color:var(--acc);border-bottom-color:var(--acc)}
.tab:hover{color:#94a3b8}
.code-block{background:rgba(0,0,0,.4);border:1px solid rgba(255,255,255,.08);border-radius:10px;padding:16px;overflow-x:auto;font-family:'JetBrains Mono','Fira Code',monospace;font-size:13px;line-height:1.6}
.code-block .k{color:#c084fc}.code-block .s{color:#4ade80}.code-block .c{color:#64748b}.code-block .v{color:#facc15}
.inline-code{background:rgba(255,255,255,.06);border:1px solid rgba(255,255,255,.1);border-radius:4px;padding:2px 6px;font-family:monospace;font-size:13px}
.prose{line-height:1.8}.prose h2{font-size:20px;font-weight:600;margin-top:32px;margin-bottom:12px;color:#f1f5f9}
.prose h3{font-size:16px;font-weight:600;margin-top:20px;margin-bottom:8px;color:#e2e8f0}
.prose p{margin-bottom:12px;color:#94a3b8}.prose ul{margin-bottom:12px;padding-left:20px;color:#94a3b8}
.prose li{margin-bottom:4px}.prose strong{color:#e2e8f0}
table{width:100%%;font-size:13px;border-collapse:collapse}
th{text-align:left;border-bottom:1px solid rgba(255,255,255,.06);padding:8px 12px;color:#94a3b8}
td{padding:8px 12px;border-bottom:1px solid rgba(255,255,255,.04)}
</style>
</head>
<body class="min-h-screen p-6 md:p-10">
<div class="max-w-6xl mx-auto">
<header class="flex flex-col md:flex-row md:items-end justify-between mb-8 gap-4">
<div><h1 class="text-3xl font-bold" style="letter-spacing:-.5px"><span class="glow-text">&#x2B21;</span> DB Branch Proxy</h1>
<p class="text-slate-400 mt-1 text-sm">Branch isolation for agentic development</p></div>
<div class="flex items-center gap-6 text-sm text-slate-500">
<div id="uptime" class="text-slate-400">--</div>
<div>Proxy: <span id="px-status" class="text-green-400">&#x25CF;</span></div>
<div>DB: <span id="db-status" class="text-green-400">&#x25CF;</span></div>
</div></header>
<nav id="tabs" class="flex gap-1 mb-8"></nav>
<div id="page-dashboard" class="hidden">
<div id="stats" class="grid grid-cols-2 md:grid-cols-4 gap-4 mb-8 fade-in"></div>
<div class="grid grid-cols-1 lg:grid-cols-3 gap-6">
<div class="lg:col-span-1"><div class="glass p-5 h-full"><h2 class="text-sm font-semibold text-slate-400 uppercase tracking-wider mb-4">Branch Tree</h2><div id="tree" class="space-y-1 text-sm"></div></div></div>
<div class="lg:col-span-2 space-y-6">
<div id="detail" class="glass p-5 fade-in" style="min-height:200px"><p class="text-slate-500 text-sm">Select a branch to view details</p></div>
<div class="glass p-5"><h2 class="text-sm font-semibold text-slate-400 uppercase tracking-wider mb-4">Recent Events</h2><div id="journal-list" class="space-y-2 text-sm"></div></div>
</div></div></div>
<div id="page-docs" class="hidden prose">`
	html += docs
	html += `</div>
</div>
<script>`
	html += js
	html += `</script>
</body></html>`
	return []byte(html)
}


