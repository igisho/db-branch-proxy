package mcp

const dashboardHTML = "<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n<meta charset=\"UTF-8\">\n<meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\">\n<title>DB Branch Proxy - Dashboard</title>\n<script src=\"https://cdn.tailwindcss.com\"><"+"/script>\n<style>\n  :root { --bg: #0a0a0f; --glass: rgba(255,255,255,0.03); --glass-hover: rgba(255,255,255,0.06); --glass-border: rgba(255,255,255,0.06); --acc: #22d3ee; --acc-glow: rgba(34,211,238,0.15); }\n  body { background: var(--bg); color: #e2e8f0; font-family: system-ui, -apple-system, sans-serif; }\n  .glass { background: var(--glass); border: 1px solid var(--glass-border); backdrop-filter: blur(20px); border-radius: 16px; }\n  .glass-hover:hover { background: var(--glass-hover); border-color: rgba(255,255,255,0.1); }\n  .glow-text { color: var(--acc); text-shadow: 0 0 20px var(--acc-glow); }\n  .card { transition: all 0.2s ease; }\n  .card:hover { transform: translateY(-2px); box-shadow: 0 8px 32px rgba(0,0,0,0.3); }\n  .pulse { animation: pulse 2s infinite; }\n  @keyframes pulse { 0%,100%{opacity:1} 50%{opacity:0.6} }\n  .status-dot { width: 8px; height: 8px; border-radius: 50%; display: inline-block; }\n  .dot-ready { background: #22c55e; box-shadow: 0 0 8px rgba(34,197,94,0.5); }\n  .dot-error { background: #ef4444; box-shadow: 0 0 8px rgba(239,68,68,0.5); }\n  .dot-creating { background: #f59e0b; animation: pulse 1s infinite; }\n  .dot-dropped { background: #6b7280; }\n  .branch-tree-line { position: absolute; left: 20px; top: 40px; bottom: 0; width: 2px; background: linear-gradient(180deg, var(--acc) 0%, transparent 100%); }\n  .branch-node { position: absolute; left: 14px; top: 20px; width: 14px; height: 14px; border-radius: 50%; border: 2px solid var(--acc); background: var(--bg); }\n  .branch-node-active { background: var(--acc); box-shadow: 0 0 12px var(--acc-glow); }\n  .fade-in { animation: fadeIn 0.5s ease-out; }\n  @keyframes fadeIn { from{opacity:0;transform:translateY(12px)} to{opacity:1;transform:translateY(0)} }\n  ::-webkit-scrollbar { width: 6px; } ::-webkit-scrollbar-track { background: transparent; } ::-webkit-scrollbar-thumb { background: rgba(255,255,255,0.1); border-radius: 3px; }\n</style>\n</head>\n<body class=\"min-h-screen p-6 md:p-10\">\n  <div class=\"max-w-6xl mx-auto\">\n    <header class=\"flex flex-col md:flex-row md:items-end justify-between mb-10 gap-4 fade-in\">\n      <div>\n        <h1 class=\"text-3xl font-bold\" style=\"letter-spacing:-0.5px\">\n          <span class=\"glow-text\">&#x2B21;</span> DB Branch Proxy\n        </h1>\n        <p class=\"text-slate-400 mt-1 text-sm\">Branch isolation for agentic development</p>\n      </div>\n      <div class=\"flex gap-6 text-sm text-slate-500\">\n        <div id=\"uptime\" class=\"text-slate-400\">--</div>\n        <div>Proxy: <span id=\"px-status\" class=\"text-green-400\">&#x25CF;</span></div>\n        <div>MCP: <span class=\"text-green-400\">&#x25CF;</span></div>\n        <div>DB: <span id=\"db-status\" class=\"text-green-400\">&#x25CF;</span></div>\n      </div>\n    </header>\n\n    <div id=\"stats\" class=\"grid grid-cols-2 md:grid-cols-4 gap-4 mb-8 fade-in\"></div>\n\n    <div class=\"grid grid-cols-1 lg:grid-cols-3 gap-6\">\n      <div class=\"lg:col-span-1\">\n        <div class=\"glass p-5 h-full\">\n          <h2 class=\"text-sm font-semibold text-slate-400 uppercase tracking-wider mb-4\">Branch Tree</h2>\n          <div id=\"tree\" class=\"space-y-1 text-sm\"></div>\n        </div>\n      </div>\n      <div class=\"lg:col-span-2 space-y-6\">\n        <div id=\"detail\" class=\"glass p-5 fade-in\" style=\"min-height:200px\">\n          <p class=\"text-slate-500 text-sm\">Select a branch to view details</p>\n        </div>\n        <div id=\"journal\" class=\"glass p-5\">\n          <h2 class=\"text-sm font-semibold text-slate-400 uppercase tracking-wider mb-4\">Recent Events</h2>\n          <div id=\"journal-list\" class=\"space-y-2 text-sm\"></div>\n        </div>\n      </div>\n    </div>\n  </div>\n\n<"+"script>\n"+
"var API='/api';\n"+
"function fetchJSON(u){return fetch(u).then(function(r){if(!r.ok)throw Error(r.status);return r.json()})}\n"+
"function fmtSize(b){return b?(b/1048576).toFixed(1)+' MB':'0 MB'}\n"+
"function fmtTime(t){return new Date(t).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}\n"+
"function fmtUptime(s){var p=s.split('h');return p.length>1?p[0]+'h '+p[1].split('m')[0]+'m':s}\n"+
"function ago(t){var ms=Date.now()-new Date(t).getTime();if(ms<60000)return 'now';var m=Math.round(ms/60000);return m<60?m+'m ago':Math.round(m/60)+'h ago'}\n"+
"function dot(s){return({'ready':'<span class=\"status-dot dot-ready\"></span>','creating':'<span class=\"status-dot dot-creating\"></span>','error':'<span class=\"status-dot dot-error\"></span>','dropped':'<span class=\"status-dot dot-dropped\"></span>'})[s]+' '+s}\n"+
"function h(tag,cls,html){return '<'+tag+' class=\"'+cls+'\">'+(html||'')+'</'+tag+'>'}\n"+
"async function load(){\n"+
"  try{\n"+
"    var branches=await fetchJSON(API+'/branches');\n"+
"    var journal=await fetchJSON(API+'/journal?limit=30');\n"+
"    var stats=await fetchJSON(API+'/stats');\n"+
"    document.getElementById('uptime').textContent='uptime '+fmtUptime(stats.uptime||'');\n"+
"    var st=document.getElementById('stats');\n"+
"    st.innerHTML=[\n"+
"      [stats.ready||0,'active','text-cyan-400','Branches'],\n"+
"      [stats.error||0,'failed clones','text-red-400','Errors'],\n"+
"      [stats.dropped||0,'archived','text-slate-500','Dropped'],\n"+
"      [fmtSize((stats.total_size_mb||0)*1048576),'TTL '+stats.ttl,'text-emerald-400','Total Size']\n"+
"    ].map(function(s){return '<div class=\"glass card p-4\"><div class=\"text-3xl font-bold '+s[2]+'\">'+s[0]+'</div><div class=\"text-xs text-slate-500 mt-1\">'+s[3]+'</div><div class=\"text-xs text-slate-600\">'+s[1]+'</div></div>'}).join('');\n"+
"    var active=branches.filter(function(b){return b.state==='ready'||b.state==='creating'});\n"+
"    var baseMap={}; branches.forEach(function(b){(baseMap[b.base_db]=baseMap[b.base_db]||[]).push(b)});\n"+
"    var treeHtml='';\n"+
"    Object.keys(baseMap).forEach(function(base){\n"+
"      treeHtml+='<div class=\"relative pl-8 py-1\"><div class=\"branch-node branch-node-active\"></div><div class=\"branch-tree-line\"></div><span class=\"text-slate-400 text-xs\">source</span> <span class=\"font-medium\">'+base+'</span></div>';\n"+
"      baseMap[base].forEach(function(b){\n"+
"        var cls=b.state==='ready'?'cursor-pointer hover:text-cyan-300':b.state==='dropped'?'opacity-40':'';\n"+
"        treeHtml+='<div class=\"relative pl-8 py-1 '+cls+'\" onclick=\"selectBranch(\\''+b.name+'\\')\"><div class=\"branch-node '+(b.state==='ready'?'branch-node-active':'')+'\"></div>'+dot(b.state)+' <span class=\"text-slate-300\">'+b.branch_id+'</span></div>';\n"+
"      });\n"+
"    });\n"+
"    if(Object.keys(baseMap).length===0) treeHtml='<p class=\"text-slate-600 text-xs\">No branches yet. Connect with a __branch suffix to create one.</p>';\n"+
"    document.getElementById('tree').innerHTML=treeHtml;\n"+
"    document.getElementById('journal-list').innerHTML=journal.slice(0,20).map(function(j){return '<div class=\"flex gap-3 text-xs\"><span class=\"text-slate-500 w-14\">'+fmtTime(j.created_at)+'</span><span class=\"text-slate-400 w-20\">'+j.event.replace('_',' ')+'</span><span class=\"text-slate-300\">'+j.branch_name+'</span></div>'}).join('');\n"+
"    if(active.length>0) selectBranch(active[0].name);\n"+
"  }catch(e){document.getElementById('stats').innerHTML='<div class=\"glass p-4 text-red-400\">'+e.message+'</div>'}\n"+
"  try{await fetchJSON('/health');document.getElementById('db-status').className='text-green-400'}\n"+
"  catch(e){document.getElementById('db-status').className='text-red-400'}\n"+
"}\n"+
"async function selectBranch(name){\n"+
"  var detail=document.getElementById('detail');\n"+
"  detail.innerHTML='<p class=\"text-slate-500 text-sm animate-pulse\">Loading...</p>';\n"+
"  try{\n"+
"    var br=await fetchJSON(API+'/branches/'+encodeURIComponent(name));\n"+
"    var div=null; try{div=await fetchJSON(API+'/branches/'+encodeURIComponent(name)+'/divergence')}catch(e){}\n"+
"    var sc={ready:'text-green-400',creating:'text-amber-400',error:'text-red-400',dropped:'text-slate-500'};\n"+
"    var html='<div class=\"space-y-4\">'+\n"+
"      '<div class=\"flex justify-between items-start\">'+\n"+
"        '<div><h3 class=\"text-lg font-semibold text-white\">'+br.branch_id+'</h3>'+\n"+
"        '<p class=\"text-xs text-slate-500\">'+br.base_db+' &#x2192; '+br.name+'</p></div>'+\n"+
"        '<span class=\"text-sm font-medium '+(sc[br.state]||'text-slate-500')+'\">'+dot(br.state)+'</span>'+\n"+
"      '</div>'+\n"+
"      '<div class=\"grid grid-cols-3 gap-3\">'+\n"+
"        '<div class=\"glass p-3 text-center\"><div class=\"text-xl text-cyan-400\">'+(br.table_count||0)+'</div><div class=\"text-xs text-slate-500\">tables</div></div>'+\n"+
"        '<div class=\"glass p-3 text-center\"><div class=\"text-xl text-emerald-400\">'+fmtSize(br.size_bytes)+'</div><div class=\"text-xs text-slate-500\">size</div></div>'+\n"+
"        '<div class=\"glass p-3 text-center\"><div class=\"text-xl text-amber-400\">'+ago(br.last_access)+'</div><div class=\"text-xs text-slate-500\">last access</div></div>'+\n"+
"      '</div>';\n"+
"    if(div){\n"+
"      html+='<div class=\"glass p-3 text-sm\">'+\n"+
"        '<p class=\"text-xs text-slate-400 mb-2\">Divergence from '+div.source_db+'</p>'+\n"+
"        '<div class=\"flex gap-2 mb-2\"><span class=\"text-xs '+(div.schema_match?'text-green-400':'text-red-400')+'\">schema: '+(div.schema_match?'match OK':'differs')+'</span></div>';\n"+
"      if(div.tables_added&&div.tables_added.length) html+='<p class=\"text-xs text-amber-400\">+'+div.tables_added.join(', ')+'</p>';\n"+
"      if(div.tables_dropped&&div.tables_dropped.length) html+='<p class=\"text-xs text-red-400\">-'+div.tables_dropped.join(', ')+'</p>';\n"+
"      if(div.row_diffs&&div.row_diffs.length) html+='<div class=\"text-xs mt-1 text-slate-500\">rows: '+div.row_diffs.map(function(d){return d.table+' '+(d.delta>0?'+':'')+d.delta}).join(', ')+'</div>';\n"+
"      else html+='<p class=\"text-xs text-slate-600\">rows: match</p>';\n"+
"      html+='</div>';\n"+
"    }\n"+
"    if(br.clone_error) html+='<div class=\"text-xs text-red-400 bg-red-400/10 rounded-lg p-3\">'+br.clone_error+'</div>';\n"+
"    html+='</div>';\n"+
"    detail.innerHTML=html;\n"+
"  }catch(e){detail.innerHTML='<p class=\"text-sm text-red-400\">Failed to load: '+e.message+'</p>'}\n"+
"}\n"+
"load();setInterval(load,10000);\n"+
"<"+"/script>\n</body>\n</html>"
