package mcp

import (
	"net/http"
)

func serveUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(200)
	w.Write([]byte(pageShell(dashboardJS, docsHTML)))
}

func pageShell(js, docs string) []byte {
	h := `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>DB Branch Proxy</title>
<link rel="stylesheet" href="https://unpkg.com/lucide-static@latest/font/lucide.css">
<script src="https://cdn.tailwindcss.com"></script>
<script>tailwind.config={corePlugins:{preflight:true}}</script>
<link rel="icon" href="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'><text y='28' font-size='28'>🔄</text></svg>">
<style>
:root{--bg:#050510;--fg:#e2e8f0;--muted:#64748b;--acc:#22d3ee;--acc2:#a78bfa;--glass:rgba(255,255,255,.03);--glass-b:rgba(255,255,255,.05);--glass-h:rgba(255,255,255,.08);--red:#ef4444;--green:#22c55e;--amber:#f59e0b}
*,*::before,*::after{box-sizing:border-box;margin:0;padding:0}
body{background:var(--bg);color:var(--fg);font:14px/1.5 system-ui,-apple-system,sans-serif;overflow-x:hidden}
.glass{background:var(--glass);border:1px solid var(--glass-b);backdrop-filter:blur(20px);border-radius:14px;transition:all .3s ease}
.glass-h:hover{background:var(--glass-h);border-color:rgba(255,255,255,.12);transform:translateY(-1px)}
.stat{transition:all .4s ease}
.stat.updating{transform:scale(1.02)}
.mono{font-family:'SF Mono','Fira Code','JetBrains Mono',monospace}
.fade{animation:fadeIn .4s ease}
@keyframes fadeIn{from{opacity:0;transform:translateY(8px)}to{opacity:1;transform:translateY(0)}}
::-webkit-scrollbar{width:5px}::-webkit-scrollbar-track{background:transparent}::-webkit-scrollbar-thumb{background:rgba(255,255,255,.06);border-radius:3px}
.tree-line{stroke:rgba(34,211,238,.2);stroke-width:2;fill:none}
.tree-node{cursor:pointer;transition:all .2s}
.tree-node:hover .tree-label{color:var(--acc)}
.tree-label{font-size:13px;fill:var(--muted);transition:fill .2s}
.tree-label.active{fill:var(--acc)}
.tree-dot{transition:r .3s}
.tree-dot.expiring{animation:pulse 1.5s infinite}
@keyframes pulse{0%,100%{opacity:1}50%{opacity:.3}}
.detail-row{transition:opacity .3s}
.detail-row.enter{animation:fadeIn .3s ease}
.badge{display:inline-flex;align-items:center;gap:4px;padding:2px 8px;border-radius:6px;font-size:12px;font-weight:500}
.badge-ready{background:rgba(34,197,94,.12);color:var(--green)}
.badge-creating{background:rgba(245,158,11,.12);color:var(--amber)}
.badge-error{background:rgba(239,68,68,.12);color:var(--red)}
.badge-dropped{background:rgba(100,116,139,.12);color:var(--muted)}
.countdown{font-variant-numeric:tabular-nums;transition:color .3s}
.countdown.warning{color:var(--amber)}
.countdown.danger{color:var(--red)}
.lucide{width:16px;height:16px;vertical-align:-3px}
.lucide-lg{width:20px;height:20px}
.lucide-xl{width:28px;height:28px}
.inline-code{background:rgba(255,255,255,.06);border:1px solid rgba(255,255,255,.1);border-radius:4px;padding:2px 6px;font-size:13px}
.prose{line-height:1.8}.prose h2{font-size:20px;font-weight:600;margin-top:28px;margin-bottom:12px;color:#f1f5f9}
.prose h3{font-size:16px;font-weight:600;margin-top:20px;margin-bottom:8px;color:#e2e8f0}
.prose p,.prose li{margin-bottom:10px;color:var(--muted)}.prose strong{color:var(--fg)}
.prose ul{padding-left:20px;margin-bottom:10px}
.code-block{background:rgba(0,0,0,.4);border:1px solid rgba(255,255,255,.08);border-radius:10px;padding:14px;overflow-x:auto;font-size:13px;line-height:1.6}
.code-block .k{color:#c084fc}.code-block .s{color:#4ade80}.code-block .c{color:#64748b}.code-block .v{color:#facc15}
table{width:100%;font-size:13px;border-collapse:collapse}
th{text-align:left;border-bottom:1px solid rgba(255,255,255,.06);padding:8px 12px;color:var(--muted)}
td{padding:8px 12px;border-bottom:1px solid rgba(255,255,255,.04)}
</style>
</head>
<body class="min-h-screen p-4 md:p-8">
<div class="max-w-5xl mx-auto">
<header class="flex flex-col sm:flex-row sm:items-end justify-between mb-6 gap-3">
  <div><h1 class="text-2xl font-bold tracking-tight"><i class="lucide lucide-lg" data-lucide="git-branch" style="color:var(--acc);width:22px;height:22px"></i> DB Branch Proxy</h1>
  <p class="text-xs text-slate-500 mt-0.5">Branch isolation for agentic development</p></div>
  <div class="flex items-center gap-4 text-xs text-slate-500">
    <span id="uptime" class="text-slate-400 tabular-nums">--</span>
  </div>
</header>

<div id="dashboard-panel">
<div id="stats-row" class="grid grid-cols-2 sm:grid-cols-4 gap-3 mb-6"></div>

<div class="grid grid-cols-1 lg:grid-cols-5 gap-4">
  <div class="lg:col-span-3 glass p-4">
    <div class="flex items-center gap-2 mb-3"><i class="lucide" data-lucide="git-graph" style="color:var(--acc)"></i><span class="text-xs font-semibold text-slate-400 uppercase tracking-wider">Branch Tree</span></div>
    <div id="branch-tree" class="space-y-1"></div>
  </div>
  <div class="lg:col-span-2 space-y-4">
    <div id="detail-panel" class="glass p-4" style="min-height:160px">
      <p class="text-xs text-slate-600">Select a branch to view details</p>
    </div>
    <div class="glass p-4">
      <div class="flex items-center justify-between gap-3 mb-3">
        <div class="flex items-center gap-2"><i class="lucide" data-lucide="list" style="color:var(--acc)"></i><span class="text-xs font-semibold text-slate-400 uppercase tracking-wider">Activity</span></div>
        <button id="purge-dropped" onclick="purgeDropped()" class="text-[11px] px-2 py-1 rounded-lg" style="background:rgba(239,68,68,.08);color:#fca5a5;border:1px solid rgba(239,68,68,.18)">Purge dropped</button>
      </div>
      <div id="activity" class="space-y-1.5 text-xs max-h-48 overflow-y-auto"></div>
    </div>
  </div>
</div>
</div>

<div id="page-docs" class="hidden prose mt-8">` + docs + `</div>
</div>
<script src="https://unpkg.com/lucide@latest"></script>
<script>` + js + `</script>
</body></html>`
	return []byte(h)
}
