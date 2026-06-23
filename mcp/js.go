package mcp

const dashboardJS = `
var A='/api',selected=null,data={branches:[],stats:{},journal:[]};

function f(url){return fetch(url).then(function(r){if(!r.ok)throw Error(r.status);return r.json()})}
function s(b){return b?(b/1048576).toFixed(1)+' MB':'0 MB'}
function u(s){var h=0,m=0,sec=0;var x;x=s.match(/(\d+)h/);if(x)h=+x[1];x=s.match(/(\d+)m/);if(x)m=+x[1];x=s.match(/([\d.]+)s/);if(x)sec=Math.round(parseFloat(x[1]));var parts=[];if(h)parts.push(h+'h');if(h||m)parts.push(m+'min');parts.push(sec+'s');return parts.join(' ');}
function tf(t){return new Date(t).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}
function ago(t){var ms=Date.now()-new Date(t).getTime();return ms<1000?'now':ms<6e4?Math.round(ms/1000)+'s':ms<36e5?Math.round(ms/6e4)+'m':Math.round(ms/36e5)+'h ago'}
function icons(){try{lucide.createIcons()}catch(e){}}
function activeBranches(branches){return branches.filter(function(b){return b.state==='ready'||b.state==='creating'})}

// Real TTL — minutes precision, not just hours
function ttl(t){
  var ms=new Date(t).getTime()-Date.now();
  if(ms<=0)return{text:'expired',cls:'danger'};
  var m=Math.round(ms/60000);
  if(m<1)return{text:Math.round(ms/1000)+'s',cls:'danger'};
  if(m<60)return{text:m+'m',cls:m<5?'danger':m<15?'warning':''};
  var h=Math.floor(m/60);var rm=m%60;
  if(h<24)return{text:rm?h+'h '+rm+'m':h+'h',cls:h<1?'warning':''};
  return{text:Math.floor(h/24)+'d',cls:''};
}

function setText(id,val){var e=document.getElementById(id);if(e&&e.textContent!==val){e.textContent=val}}
function setDisabled(id,disabled,label){var e=document.getElementById(id);if(!e)return;e.disabled=!!disabled;e.style.opacity=disabled?'.55':'1';e.style.cursor=disabled?'default':'pointer';if(label)e.textContent=label}

function renderStats(st){
  var items=[
    [st.ready||0,st.ready===1?'branch':'branches','var(--acc)'],
    [st.error||0,'errors','var(--red)'],
    [st.dropped||0,'dropped','var(--muted)'],
    [s((st.total_size_mb||0)*1048576),'total \u00b7 TTL '+st.ttl,'var(--green)']
  ];
  var html=items.map(function(x){return'<div class="glass card p-3"><div class="text-2xl font-bold" style="color:'+x[2]+'">'+x[0]+'</div><div class="text-[10px] text-slate-500 mt-0.5 uppercase tracking-wider">'+x[1]+'</div></div>'}).join('');
  var el=document.getElementById('stats-row');if(el&&el.innerHTML!==html)el.innerHTML=html;
}

function renderTree(branches){
  var el=document.getElementById('branch-tree');if(!el)return;
  var active=activeBranches(branches);
  if(!active.length){el.innerHTML='<p class="text-xs text-slate-600 py-2">No active branches</p>';return}
  var groups={},order=[];
  active.forEach(function(b){if(!groups[b.base_db]){groups[b.base_db]=[];order.push(b.base_db)}groups[b.base_db].push(b)});
  Object.keys(groups).forEach(function(k){groups[k].sort(function(a,b){return new Date(a.created_at)-new Date(b.created_at)})});

  var h='';
  order.forEach(function(base){
    var children=groups[base];
    h+='<div class="py-1"><div class="flex items-center gap-2 pl-2" style="border-left:2px solid var(--acc)">';
    h+='<span class="w-2 h-2 rounded-full inline-block flex-shrink-0" style="background:var(--acc)"></span>';
    h+='<span class="font-semibold text-sm" style="color:var(--fg)">'+base+'</span><span class="text-[10px] text-slate-600">source</span>';
    h+='</div>';
    children.forEach(function(b){
      var isSel=b.name===selected;
      var t=ttl(b.expires_at);
      var rowBg=isSel?'rgba(34,211,238,.06)':'';
      h+='<div class="flex flex-wrap items-center gap-x-3 gap-y-0.5 py-1.5 pl-6 ml-3 rounded" style="border-left:2px solid rgba(255,255,255,.08);background:'+rowBg+'">';
      h+='<span class="font-semibold text-sm cursor-pointer hover:underline" style="color:'+(isSel?'var(--acc)':'var(--fg)')+'" onclick="sel(\x27'+b.name+'\x27)">'+b.branch_id+'</span>';
      h+='<span class="text-[10px] px-1.5 py-0.5 rounded font-medium" style="background:'+(b.state==='ready'?'rgba(34,197,94,.1)':'rgba(245,158,11,.1)')+';color:'+(b.state==='ready'?'var(--green)':'#f59e0b')+'">'+b.state+'</span>';
      h+='<span class="text-[11px] text-slate-500">'+(b.table_count||0)+' tbl \u00b7 '+s(b.size_bytes)+'</span>';
      h+='<span class="text-[11px]" style="color:'+(t.cls==='danger'?'#ef4444':t.cls==='warning'?'#f59e0b':'#64748b')+'">\u23f3 '+t.text+'</span>';
      if(isSel)h+='<span class="text-[11px] text-slate-500">\u00b7 '+ago(b.last_access)+'</span>';
      h+='</div>';
    });
    h+='</div>';
  });
  el.innerHTML=h;
}

function renderDetail(br,divergence){
  var el=document.getElementById('detail-panel');if(!el)return;
  if(!br){el.innerHTML='<p class="text-xs text-slate-600">No active branch selected</p>';return}
  var sc={ready:'badge-ready',creating:'badge-creating',error:'badge-error',dropped:'badge-dropped'};
  var t=ttl(br.expires_at);
  var h='<div class="fade"><div class="flex items-start justify-between mb-3"><div><h3 class="text-sm font-semibold">'+br.branch_id+'</h3><p class="text-[11px] text-slate-500 mt-0.5"><span class="inline-code">'+br.name+'</span></p></div><span class="badge '+(sc[br.state]||'badge-dropped')+'">'+br.state+'</span></div>';
  h+='<div class="grid grid-cols-3 gap-2"><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--acc)">'+(br.table_count||0)+'</div><div class="text-[10px] text-slate-500">tables</div></div><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--green)">'+s(br.size_bytes)+'</div><div class="text-[10px] text-slate-500">size</div></div><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--amber)">'+ago(br.last_access)+'</div><div class="text-[10px] text-slate-500">last access</div></div></div>';
  h+='<div class="mt-3 text-xs flex items-center gap-1.5"><i class="lucide" data-lucide="hourglass" style="width:14px;height:14px;opacity:.5"></i><span class="countdown '+(t.cls==='danger'?'danger':t.cls==='warning'?'warning':'')+'">Expires in '+t.text+'</span></div>';
  if(divergence){
    h+='<div class="mt-3 rounded-lg" style="background:rgba(255,255,255,.02);overflow:hidden">';
    // Schema status header
    h+='<div class="flex items-center justify-between px-3 py-2" style="background:'+(divergence.schema_match?'rgba(34,197,94,.06)':'rgba(239,68,68,.06)')+'">';
    h+='<span class="text-xs font-semibold">Schema</span>';
    h+='<span class="text-xs font-medium" style="color:'+(divergence.schema_match?'var(--green)':'var(--red)')+'">'+(divergence.schema_match?'match':'differs')+'</span>';
    h+='</div>';
    // Changes
    var hasAdds=divergence.tables_added&&divergence.tables_added.length;
    var hasDrops=divergence.tables_dropped&&divergence.tables_dropped.length;
    if(hasAdds||hasDrops){
      h+='<div class="px-3 py-2 space-y-1.5">';
      if(hasAdds){
        h+='<div><div class="text-[10px] text-slate-500 uppercase tracking-wider mb-1">Added ('+divergence.tables_added.length+')</div>';
        h+='<div class="flex flex-wrap gap-1">'+divergence.tables_added.map(function(t){return'<span class="text-[11px] px-2 py-0.5 rounded font-mono" style="background:rgba(34,197,94,.1);color:#4ade80">+ '+t+'</span>'}).join('')+'</div></div>';
      }
      if(hasDrops){
        h+='<div><div class="text-[10px] text-slate-500 uppercase tracking-wider mb-1">Dropped ('+divergence.tables_dropped.length+')</div>';
        h+='<div class="flex flex-wrap gap-1">'+divergence.tables_dropped.map(function(t){return'<span class="text-[11px] px-2 py-0.5 rounded font-mono" style="background:rgba(239,68,68,.1);color:#f87171">- '+t+'</span>'}).join('')+'</div></div>';
      }
      h+='</div>';
    }
    // Rows + Size comparison
    var brR=divergence.branch_rows||0,srcR=divergence.source_rows||0;
    var brS=divergence.branch_size_bytes||0,srcS=divergence.source_size_bytes||0;
    h+='<div class="grid grid-cols-2 gap-0" style="border-top:1px solid rgba(255,255,255,.04)">';
    // Rows
    h+='<div class="px-3 py-2"><div class="text-[10px] text-slate-500 uppercase tracking-wider mb-0.5">Row count</div>';
    if(brR===srcR){
      h+='<span class="text-xs" style="color:var(--green)">'+brR+' rows</span>';
    }else{
      h+='<div class="text-xs"><span style="color:var(--acc)">'+brR+'</span><span class="text-slate-600"> vs </span><span style="color:var(--muted)">'+srcR+'</span></div>';
    }
    h+='</div>';
    // Size
    h+='<div class="px-3 py-2"><div class="text-[10px] text-slate-500 uppercase tracking-wider mb-0.5">Size</div>';
    h+='<div class="text-xs"><span style="color:var(--acc)">'+s(brS)+'</span><span class="text-slate-600"> vs </span><span style="color:var(--muted)">'+s(srcS)+'</span></div>';
    h+='</div></div>';
    // Row-level diffs
    if(divergence.row_diffs&&divergence.row_diffs.length){
      h+='<div class="px-3 py-2" style="border-top:1px solid rgba(255,255,255,.04)">';
      h+='<div class="text-[10px] text-slate-500 uppercase tracking-wider mb-1">Row changes</div>';
      divergence.row_diffs.forEach(function(d){
        var c=d.delta>0?'#4ade80':d.delta<0?'#f87171':'#94a3b8';
        var sign=d.delta>0?'+':'';
        h+='<div class="text-[11px] flex justify-between"><span class="font-mono">'+d.table+'</span><span style="color:'+c+'">'+sign+d.delta+'</span></div>';
      });
      h+='</div>';
    }
    h+='</div>';
  }
  if(br.clone_error)h+='<div class="mt-2 text-xs text-red-400" style="background:rgba(239,68,68,.08);padding:6px;border-radius:6px">'+br.clone_error+'</div>';
  h+='</div>';el.innerHTML=h;icons();
}

// Color-coded activity by event type
var evtColor={
  clone_done:'#22c55e',clone_start:'#22d3ee',clone_error:'#ef4444',
  drop:'#f59e0b',cleanup:'#a78bfa'
};
function renderActivity(j){
  var el=document.getElementById('activity');if(!el)return;
  el.innerHTML=!j.length?'<p class="text-xs text-slate-600">No events yet</p>':j.slice(0,30).map(function(x){
    var c=evtColor[x.event]||'#64748b';
    var ic=x.event==='clone_done'?'git-merge':x.event==='clone_start'?'git-branch':x.event==='clone_error'?'alert-triangle':x.event==='drop'?'trash-2':x.event==='cleanup'?'clock':'circle';
    return'<div class="flex items-center gap-2 py-0.5"><i class="lucide" data-lucide="'+ic+'" style="width:12px;height:12px;color:'+c+'"></i><span class="text-[11px] text-slate-500 w-12 tabular-nums">'+tf(x.created_at)+'</span><span class="text-[11px] font-medium w-20" style="color:'+c+'">'+x.event.replace(/_/g,' ')+'</span><span class="text-[11px] text-slate-300 truncate">'+x.branch_name+'</span></div>';
  }).join('');
  icons();
}

async function loadDashboard(){
  try{
    var b=await f(A+'/branches')||[],j=await f(A+'/journal?limit=30')||[],st=await f(A+'/stats');
    var active=activeBranches(b);
    setText('uptime','uptime '+u(st.uptime||''));
    renderStats(st);data.branches=b;data.stats=st;data.journal=j;
    renderTree(b);renderActivity(j);
    if(selected){
      var br=active.find(function(x){return x.name===selected});
      if(br){var div=null;try{div=await f(A+'/branches/'+encodeURIComponent(selected)+'/divergence')}catch(e){}renderDetail(br,div)}
      else{selected=null}
    }
    if(!selected){
      if(active.length>0)sel(active[0].name);
      else renderDetail(null,null);
    }
  }catch(e){console.warn('load failed',e)}
}
async function sel(name){selected=name;var br=activeBranches(data.branches).find(function(x){return x.name===name});if(!br){selected=null;renderDetail(null,null);renderTree(data.branches);return}var div=null;try{div=await f(A+'/branches/'+encodeURIComponent(name)+'/divergence')}catch(e){}renderDetail(br,div);renderTree(data.branches)}
async function purgeDropped(){
  if(!confirm('Purge dropped branch history?'))return;
  setDisabled('purge-dropped',true,'Purging...');
  try{
    await fetch(A+'/branches/purge-dropped',{method:'POST'}).then(function(r){if(!r.ok)throw Error(r.status);return r.json()});
    selected=null;
    await loadDashboard();
  }catch(e){console.warn('purge failed',e);alert('Purge failed');}
  finally{setDisabled('purge-dropped',false,'Purge dropped')}
}
function patch(){loadDashboard()}

function setupNav(){
  var nav=document.createElement('nav');nav.id='tabs-row';nav.className='flex gap-1 mb-4';
  nav.innerHTML='<span onclick="showDashboard()" class="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs rounded-lg cursor-pointer" style="color:var(--acc);font-weight:500"><i class="lucide" data-lucide="columns-2" style="width:13px;height:13px"></i> Dashboard</span><span onclick="showDocs()" class="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs rounded-lg cursor-pointer text-slate-500"><i class="lucide" data-lucide="book-open" style="width:13px;height:13px"></i> Docs</span>';
  var h=document.querySelector('header');if(h)h.after(nav);icons();
}
function showDashboard(){
  document.getElementById('page-docs').classList.add('hidden');
  document.getElementById('dashboard-panel').classList.remove('hidden');
  var t=document.querySelectorAll('#tabs-row span');
  if(t[0]){t[0].style.color='var(--acc)';t[0].style.fontWeight='500'}
  if(t[1]){t[1].style.color='var(--muted)';t[1].style.fontWeight='400'}
  loadDashboard();
}
function showDocs(){
  document.getElementById('dashboard-panel').classList.add('hidden');
  document.getElementById('page-docs').classList.remove('hidden');
  var t=document.querySelectorAll('#tabs-row span');
  if(t[0]){t[0].style.color='var(--muted)';t[0].style.fontWeight='400'}
  if(t[1]){t[1].style.color='var(--acc)';t[1].style.fontWeight='500'}
}
document.addEventListener('DOMContentLoaded',function(){setupNav();icons();showDashboard();setInterval(patch,10000)});
`
