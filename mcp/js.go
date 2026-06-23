package mcp

const dashboardJS = `
var A='/api',selected=null,data={branches:[],stats:{},journal:[]};

function f(url){return fetch(url).then(function(r){if(!r.ok)throw Error(r.status);return r.json()})}
function s(b){return b?(b/1048576).toFixed(1)+' MB':'0 MB'}
function u(s){var p=s.split('h');return p.length>1?p[0]+'h '+p[1].split('m')[0]+'m':s}
function tf(t){return new Date(t).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}
function ago(t){var ms=Date.now()-new Date(t).getTime();return ms<1000?'now':ms<6e4?Math.round(ms/1000)+'s':ms<36e5?Math.round(ms/6e4)+'m':Math.round(ms/36e5)+'h ago'}
function icons(){try{lucide.createIcons()}catch(e){}}

function setText(id,val){var e=document.getElementById(id);if(e&&e.textContent!==val){e.textContent=val;e.classList.add('updating');setTimeout(function(){e.classList.remove('updating')},400)}}

function renderStats(st){
  var items=[
    [st.ready||0,st.ready===1?'branch':'branches','var(--acc)'],
    [st.error||0,'errors','var(--red)'],
    [st.dropped||0,'dropped','var(--muted)'],
    [s((st.total_size_mb||0)*1048576),'total \u00b7 TTL '+st.ttl,'var(--green)']
  ];
  var html=items.map(function(x){return'<div class="glass stat card p-3"><div class="text-2xl font-bold" style="color:'+x[2]+'">'+x[0]+'</div><div class="text-[10px] text-slate-500 mt-0.5 uppercase tracking-wider">'+x[1]+'</div></div>'}).join('');
  var el=document.getElementById('stats-row');if(el&&el.innerHTML!==html)el.innerHTML=html;
}

// GitgraphJS-based tree
function renderTree(branches){
  var container=document.getElementById('gitgraph');if(!container)return;
  var active=branches.filter(function(b){return b.state==='ready'||b.state==='creating'});
  container.innerHTML='';
  if(!active.length){container.innerHTML='<p class="text-xs text-slate-600 py-4">No active branches</p>';return}

  var groups={};active.forEach(function(b){(groups[b.base_db]=groups[b.base_db]||[]).push(b)});

  var tpl=GitgraphJS.templateExtend(GitgraphJS.TemplateName.Metro,{
    colors:['#22d3ee','#a78bfa','#f59e0b','#22c55e','#ef4444','#818cf8'],
    branch:{lineWidth:3,label:{font:'bold 13px system-ui',borderRadius:6}},
    commit:{message:{displayAuthor:false,displayHash:false,font:'13px system-ui',color:'#e2e8f0'},dot:{size:8},spacing:44},
    tag:{font:'bold 10px system-ui'}
  });

  var gg=GitgraphJS.createGitgraph(container,tpl);

  Object.keys(groups).forEach(function(base){
    var children=groups[base];
    var master=gg.branch({name:base,style:{color:'#22d3ee',label:{bgColor:'#0e2a38'}}});
    master.commit({subject:base+' source',style:{message:{color:'#64748b'},dot:{color:'#22d3ee',size:6}}});

    children.sort(function(a,b){return new Date(a.created_at)-new Date(b.created_at)});
    children.forEach(function(b){
      var isSel=b.name===selected;
      var color=isSel?'#a78bfa':b.state==='ready'?'#22c55e':'#f59e0b';
      var branch=gg.branch({name:b.branch_id,from:master,style:{color:color,label:{bgColor:isSel?'#1a1a2e':'#0a1a0a'}}});
      branch.commit({subject:b.state+' \u2014 '+b.table_count+' tbl \u00b7 '+s(b.size_bytes),style:{message:{color:color,font:'bold 13px system-ui'},dot:{color:color,size:isSel?10:7}}});
      if(b.expires_at){
        var secs=Math.max(0,Math.round((new Date(b.expires_at).getTime()-Date.now())/1000));
        var tt=secs<60?secs+'s':secs<3600?Math.round(secs/60)+'m':Math.round(secs/3600)+'h';
        branch.commit({subject:'\u23f3 '+tt,style:{message:{color:secs<60?'#ef4444':secs<300?'#f59e0b':'#64748b',font:'12px system-ui'},dot:{size:4,color:secs<60?'#ef4444':secs<300?'#f59e0b':'#64748b'}}});
      }
    });
  });

  // Click on branch label text
  setTimeout(function(){
    var svg=container.querySelector('svg');if(!svg)return;
    svg.querySelectorAll('text').forEach(function(t){
      active.forEach(function(b){
        if(t.textContent.trim()===b.branch_id){t.style.cursor='pointer';t.onclick=function(e){e.stopPropagation();sel(b.name)}}
      });
    });
  },200);
}

function renderDetail(br,divergence){
  var el=document.getElementById('detail-panel');if(!el)return;
  if(!br){el.innerHTML='<p class="text-xs text-slate-600">Click a branch label to see details</p>';return}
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
