package mcp

const dashboardJS = `
var A='/api',selected=null,data={branches:[],stats:{},journal:[]};

function f(url){return fetch(url).then(function(r){if(!r.ok)throw Error(r.status);return r.json()})}
function s(b){return b?(b/1048576).toFixed(1)+' MB':'0 MB'}
function u(s){var p=s.split('h');return p.length>1?p[0]+'h '+p[1].split('m')[0]+'m':s}
function tf(t){return new Date(t).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}
function ago(t){var ms=Date.now()-new Date(t).getTime();return ms<1000?'now':ms<6e4?Math.round(ms/1000)+'s':ms<36e5?Math.round(ms/6e4)+'m':Math.round(ms/36e5)+'h ago'}
function icons(){try{lucide.createIcons()}catch(e){}}

function setText(id,val){var e=document.getElementById(id);if(e&&e.textContent!==val){e.textContent=val}}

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

// Simple hierarchical tree — no SVG, no library, just CSS
function renderTree(branches){
  var el=document.getElementById('branch-tree');if(!el)return;
  var active=branches.filter(function(b){return b.state==='ready'||b.state==='creating'});
  if(!active.length){el.innerHTML='<p class="text-xs text-slate-600 py-2">No active branches</p>';return}

  // Group by base_db
  var groups={},order=[];
  active.forEach(function(b){
    if(!groups[b.base_db]){groups[b.base_db]=[];order.push(b.base_db)}
    groups[b.base_db].push(b)
  });

  // Sort children by created_at
  Object.keys(groups).forEach(function(k){groups[k].sort(function(a,b){return new Date(a.created_at)-new Date(b.created_at)})});

  var h='';
  order.forEach(function(base){
    var children=groups[base];
    h+='<div class="ml-0">';
    // Source row
    h+='<div class="flex items-center gap-2 py-1.5 pl-3 rounded-lg" style="border-left:2px solid var(--acc)">';
    h+='<span class="w-2 h-2 rounded-full inline-block" style="background:var(--acc);flex-shrink:0"></span>';
    h+='<span class="font-semibold text-sm" style="color:var(--fg)">'+base+'</span>';
    h+='<span class="text-[10px] text-slate-600">source</span>';
    h+='</div>';

    // Branch children
    children.forEach(function(b){
      var isSel=b.name===selected;
      var stateColor=b.state==='ready'?'var(--green)':'#f59e0b';
      var stateBg=b.state==='ready'?'rgba(34,197,94,.1)':'rgba(245,158,11,.1)';
      var rowBg=isSel?'rgba(34,211,238,.06)':'';

      h+='<div class="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 pl-8 ml-3 rounded" style="border-left:2px solid rgba(255,255,255,.08);background:'+rowBg+'">';

      // Branch name (clickable)
      h+='<span class="font-semibold text-sm cursor-pointer hover:underline" style="color:'+(isSel?'var(--acc)':'var(--fg)')+'" onclick="sel(\x27'+b.name+'\x27)">'+b.branch_id+'</span>';

      // State badge
      h+='<span class="text-[10px] px-2 py-0.5 rounded font-medium" style="background:'+stateBg+';color:'+stateColor+'">'+b.state+'</span>';

      // Tables + size
      h+='<span class="text-[11px] text-slate-500">'+(b.table_count||0)+' tbl</span>';
      h+='<span class="text-[11px] text-slate-600">'+s(b.size_bytes)+'</span>';

      // TTL
      if(b.expires_at){
        var secs=Math.max(0,Math.round((new Date(b.expires_at).getTime()-Date.now())/1000));
        var tt=secs<60?secs+'s':secs<3600?Math.round(secs/60)+'m':'~'+Math.round(secs/3600)+'h';
        var tc=secs<60?'#ef4444':secs<300?'#f59e0b':'#64748b';
        h+='<span class="text-[11px]" style="color:'+tc+'">\u23f3 '+tt+'</span>';
      }

      // Selected detail
      if(isSel){
        h+='<span class="text-[11px] text-slate-500">last access: '+ago(b.last_access)+'</span>';
      }

      h+='</div>';
    });

    h+='</div>';
  });

  el.innerHTML=h;
}

function renderDetail(br,divergence){
  var el=document.getElementById('detail-panel');if(!el)return;
  if(!br){el.innerHTML='<p class="text-xs text-slate-600">Click a branch name to see details</p>';return}
  var sc={ready:'badge-ready',creating:'badge-creating',error:'badge-error',dropped:'badge-dropped'};
  var h='<div class="fade"><div class="flex items-start justify-between mb-3"><div><h3 class="text-sm font-semibold">'+br.branch_id+'</h3><p class="text-[11px] text-slate-500 mt-0.5"><span class="inline-code">'+br.name+'</span></p></div><span class="badge '+(sc[br.state]||'badge-dropped')+'">'+br.state+'</span></div>';
  h+='<div class="grid grid-cols-3 gap-2"><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--acc)">'+(br.table_count||0)+'</div><div class="text-[10px] text-slate-500">tables</div></div><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--green)">'+s(br.size_bytes)+'</div><div class="text-[10px] text-slate-500">size</div></div><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--amber)">'+ago(br.last_access)+'</div><div class="text-[10px] text-slate-500">last access</div></div></div>';
  if(br.expires_at){
    var secs=Math.max(0,Math.round((new Date(br.expires_at).getTime()-Date.now())/1000));
    h+='<div class="mt-3 text-xs flex items-center gap-1.5"><i class="lucide" data-lucide="hourglass" style="width:14px;height:14px;opacity:.5"></i><span class="countdown '+(secs<60?'danger':secs<300?'warning':'')+'">Expires in '+(secs<60?secs+'s':secs<3600?Math.round(secs/60)+'m':Math.round(secs/3600)+'h')+'</span></div>';
  }
  if(divergence){
    h+='<div class="mt-3 p-2 rounded-lg text-xs" style="background:rgba(255,255,255,.02)"><span class="font-medium">vs '+divergence.source_db+'</span> ';
    h+=divergence.schema_match?'<span style="color:var(--green)">schema match</span>':'<span style="color:var(--red)">schema differs</span>';
    if(divergence.tables_added&&divergence.tables_added.length)h+=' \u00b7 <span style="color:var(--green)">+'+divergence.tables_added.join(', ')+'</span>';
    if(divergence.tables_dropped&&divergence.tables_dropped.length)h+=' \u00b7 <span style="color:var(--red)">-'+divergence.tables_dropped.join(', ')+'</span>';
    if(divergence.row_diffs&&divergence.row_diffs.length)h+=' \u00b7 rows: '+divergence.row_diffs.map(function(d){return d.table+' '+(d.delta>0?'+':'')+d.delta}).join(', ');else h+=' \u00b7 rows match';
    h+='</div>';
  }
  if(br.clone_error)h+='<div class="mt-2 text-xs text-red-400" style="background:rgba(239,68,68,.08);padding:6px;border-radius:6px">'+br.clone_error+'</div>';
  h+='</div>';el.innerHTML=h;icons();
}

function renderActivity(j){
  var el=document.getElementById('activity');if(!el)return;
  el.innerHTML=!j.length?'<p class="text-xs text-slate-600">No events yet</p>':j.slice(0,30).map(function(x){var ic=x.event==='clone_done'?'git-merge':x.event==='clone_start'?'git-branch':x.event==='clone_error'?'alert-triangle':x.event==='drop'?'trash-2':'circle';return'<div class="flex items-center gap-2 py-0.5"><i class="lucide" data-lucide="'+ic+'" style="width:12px;height:12px;opacity:.4"></i><span class="text-[11px] text-slate-500 w-12 tabular-nums">'+tf(x.created_at)+'</span><span class="text-[11px] text-slate-400 w-20">'+x.event.replace(/_/g,' ')+'</span><span class="text-[11px] text-slate-300 truncate">'+x.branch_name+'</span></div>'}).join('');
  icons();
}

async function loadDashboard(){
  try{
    var b=await f(A+'/branches')||[],j=await f(A+'/journal?limit=30')||[],st=await f(A+'/stats');
    setText('uptime','uptime '+u(st.uptime||''));
    renderStats(st);
    data.branches=b;data.stats=st;data.journal=j;
    renderTree(b);
    renderActivity(j);
    if(selected){var br=b.find(function(x){return x.name===selected});if(br){var div=null;try{div=await f(A+'/branches/'+encodeURIComponent(selected)+'/divergence')}catch(e){}renderDetail(br,div)}}
    else if(b.length>0)sel(b[0].name);
  }catch(e){console.warn('load failed',e)}
}

async function sel(name){
  selected=name;
  var br=data.branches.find(function(x){return x.name===name});if(!br)return;
  var div=null;try{div=await f(A+'/branches/'+encodeURIComponent(name)+'/divergence')}catch(e){}
  renderDetail(br,div);
  renderTree(data.branches);
}

function patch(){loadDashboard()}

function setupNav(){
  var nav=document.createElement('nav');nav.id='tabs-row';nav.className='flex gap-1 mb-4';
  nav.innerHTML='<span onclick="showDashboard()" class="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs rounded-lg cursor-pointer" style="color:var(--acc);font-weight:500"><i class="lucide" data-lucide="columns-2" style="width:13px;height:13px"></i> Dashboard</span><span onclick="showDocs()" class="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs rounded-lg cursor-pointer text-slate-500"><i class="lucide" data-lucide="book-open" style="width:13px;height:13px"></i> Docs</span>';
  var h=document.querySelector('header');if(h)h.after(nav);icons();
}

function showDashboard(){
  var docs=document.getElementById('page-docs');if(docs)docs.classList.add('hidden');
  var panel=document.getElementById('dashboard-panel');if(panel)panel.style.display='';
  var tabs=document.querySelectorAll('#tabs-row span');
  if(tabs[0]){tabs[0].style.color='var(--acc)';tabs[0].style.fontWeight='500'}
  if(tabs[1]){tabs[1].style.color='var(--muted)';tabs[1].style.fontWeight='400'}
  loadDashboard();
}

function showDocs(){
  var docs=document.getElementById('page-docs');if(docs)docs.classList.remove('hidden');
  var panel=document.getElementById('dashboard-panel');if(panel)panel.style.display='none';
  var tabs=document.querySelectorAll('#tabs-row span');
  if(tabs[0]){tabs[0].style.color='var(--muted)';tabs[0].style.fontWeight='400'}
  if(tabs[1]){tabs[1].style.color='var(--acc)';tabs[1].style.fontWeight='500'}
}

document.addEventListener('DOMContentLoaded',function(){setupNav();icons();showDashboard();setInterval(patch,10000)});
`
