package mcp

const dashboardJS = `
var A='/api',selected=null,data={branches:[],stats:{},journal:[]};

function f(url){return fetch(url).then(function(r){if(!r.ok)throw Error(r.status);return r.json()})}
function s(b){return b?(b/1048576).toFixed(1)+' MB':'0 MB'}
function u(s){var p=s.split('h');return p.length>1?p[0]+'h '+p[1].split('m')[0]+'m':s}
function tf(t){return new Date(t).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}
function ago(t){var ms=Date.now()-new Date(t).getTime();return ms<1000?'now':ms<6e4?Math.round(ms/1000)+'s':ms<36e5?Math.round(ms/6e4)+'m':Math.round(ms/36e5)+'h ago'}

function setText(id,val){var e=document.getElementById(id);if(e&&e.textContent!==val){e.textContent=val;e.classList.add('updating');setTimeout(function(){e.classList.remove('updating')},400)}}

function renderStats(st){
  var items=[
    [st.ready||0,st.ready===1?'branch':'branches','var(--acc)'],
    [st.error||0,'errors','var(--red)'],
    [st.dropped||0,'dropped','var(--muted)'],
    [s((st.total_size_mb||0)*1048576),'total \u00b7 TTL '+st.ttl,'var(--green)']
  ];
  var html=items.map(function(x){return'<div class="glass stat card p-3"><div class="text-2xl font-bold" style="color:'+x[2]+'">'+x[0]+'</div><div class="text-[10px] text-slate-500 mt-0.5 uppercase tracking-wider">'+x[1]+'</div></div>'}).join('');
  if(document.getElementById('stats-row').innerHTML!==html)document.getElementById('stats-row').innerHTML=html;
}

// ── Git-log style tree ──
function renderTree(branches){
  var svg=document.getElementById('tree-svg');
  var active=branches.filter(function(b){return b.state==='ready'||b.state==='creating'});
  if(!active.length){svg.innerHTML='<text x="20" y="28" fill="var(--muted)" font-size="14" font-weight="500" font-family="system-ui">No active branches</text>';svg.style.height='60px';return}

  var m={};active.forEach(function(b){(m[b.base_db]=m[b.base_db]||[]).push(b)});
  var bases=Object.keys(m);
  var rowH=52;
  var total=active.length;
  var h=Math.max(120,total*rowH+60);
  svg.setAttribute('viewBox','0 0 960 '+h);
  svg.style.width='100%';svg.style.height=h+'px';

  var html='<defs><filter id="glow"><feGaussianBlur stdDeviation="1.5" result="b"/><feMerge><feMergeNode in="b"/><feMergeNode in="SourceGraphic"/></feMerge></filter></defs>';
  html+='<rect width="960" height="'+h+'" fill="none"/>';

  var cy=32;
  bases.forEach(function(base,i){
    // Source commit marker
    var sx=20;
    html+='<circle cx="'+sx+'" cy="'+(cy-6)+'" r="5" fill="var(--acc)" opacity="0.8"/>';
    html+='<text x="34" y="'+(cy-2)+'" font-weight="700" font-size="15" fill="var(--fg)" font-family="system-ui">'+base+'</text>';

    cy+=14;

    m[base].forEach(function(b,j){
      var isSel=b.name===selected;
      var bx=36;
      var color=b.state==='ready'?'#22c55e':'#f59e0b';
      var r=isSel?7:5;

      // Vertical branch line
      var lineTop=cy-10,lineBot=cy+rowH-10;
      html+='<line x1="'+bx+'" y1="'+lineTop+'" x2="'+bx+'" y2="'+cy+'" stroke="rgba(255,255,255,.08)" stroke-width="2"/>';

      // Horizontal connector
      var hx1=sx+12,hx2=bx-r;
      html+='<line x1="'+hx1+'" y1="'+cy+'" x2="'+hx2+'" y2="'+cy+'" stroke="rgba(255,255,255,.08)" stroke-width="2"/>';

      // Dot with glow on selected
      var glow=isSel?' filter="url(#glow)"':'';
      html+='<circle cx="'+bx+'" cy="'+cy+'" r="'+r+'" fill="'+color+'"'+glow+' class="tree-dot" style="cursor:pointer" data-branch="'+b.name+'"/>';

      // Branch name — bold, readable
      var nmX=bx+16,nmY=cy-6;
      var nmColor='var(--fg)';
      if(isSel)nmColor='var(--acc)';
      html+='<text x="'+nmX+'" y="'+nmY+'" font-weight="600" font-size="14" fill="'+nmColor+'" font-family="system-ui" style="cursor:pointer" data-branch="'+b.name+'">'+b.branch_id+'</text>';

      // State badge
      var bgX=bx+16,bgY=cy+6;
      var badgeLabel=b.state;
      var badgeBg='#1a2e1a',badgeColor='#4ade80';
      if(b.state==='creating'){badgeBg='#2e2414';badgeColor='#fbbf24'}
      html+='<rect x="'+bgX+'" y="'+bgY+'" width="54" height="20" rx="4" fill="'+badgeBg+'" opacity="0.7"/>';
      html+='<text x="'+(bgX+27)+'" y="'+(bgY+14)+'" font-size="11" fill="'+badgeColor+'" font-weight="600" font-family="system-ui" text-anchor="middle">'+badgeLabel+'</text>';

      // TTL
      if(b.expires_at){
        var secs=Math.max(0,Math.round((new Date(b.expires_at).getTime()-Date.now())/1000));
        var tt=secs<60?secs+'s':secs<3600?Math.round(secs/60)+'m':Math.round(secs/3600)+'h';
        var tc=secs<60?'#ef4444':secs<300?'#f59e0b':'#94a3b8';
        html+='<text x="'+(bgX+62)+'" y="'+(bgY+14)+'" font-size="11" fill="'+tc+'" font-weight="500" font-family="system-ui">\u23f3 '+tt+'</text>';
      }

      // Detail row when selected
      if(isSel){
        var dtY=cy+30;
        html+='<text x="'+(bx+16)+'" y="'+dtY+'" font-size="12" fill="var(--muted)" font-weight="500" font-family="system-ui">'+((b.table_count||0)+' tables \u00b7 '+s(b.size_bytes)+' \u00b7 '+ago(b.last_access))+'</text>';
      }

      cy+=rowH;
    });
    cy+=4;
  });

  svg.innerHTML=html;
  svg.onclick=function(e){
    var t=e.target;var name=t.getAttribute('data-branch');
    if(name)sel(name);
  };
}

// ── Detail panel ──
function renderDetail(br,divergence){
  if(!br){document.getElementById('detail-panel').innerHTML='<p class="text-xs text-slate-600">Select a branch to view details</p>';return}
  var sc={ready:'badge-ready',creating:'badge-creating',error:'badge-error',dropped:'badge-dropped'};
  var h='<div class="fade"><div class="flex items-start justify-between mb-3"><div><h3 class="text-sm font-semibold">'+br.branch_id+'</h3><p class="text-[11px] text-slate-500 mt-0.5"><span class="inline-code">'+br.name+'</span></p></div><span class="badge '+(sc[br.state]||'badge-dropped')+'">'+br.state+'</span></div>';
  h+='<div class="grid grid-cols-3 gap-2"><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--acc)">'+(br.table_count||0)+'</div><div class="text-[10px] text-slate-500">tables</div></div><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--green)">'+s(br.size_bytes)+'</div><div class="text-[10px] text-slate-500">size</div></div><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--amber)">'+ago(br.last_access)+'</div><div class="text-[10px] text-slate-500">last access</div></div></div>';

  if(br.expires_at){
    var secs=Math.max(0,Math.round((new Date(br.expires_at).getTime()-Date.now())/1000));
    var tt=secs<60?secs+'s':secs<3600?Math.round(secs/60)+'m':Math.round(secs/3600)+'h';
    var cls=secs<60?'danger':secs<300?'warning':'';
    h+='<div class="mt-3 text-xs flex items-center gap-1.5"><i class="lucide" data-lucide="hourglass" style="width:14px;height:14px;opacity:.5"></i><span class="countdown '+cls+'">Expires in '+tt+'</span></div>';
  }

  if(divergence){
    h+='<div class="mt-3 p-2 rounded-lg text-xs" style="background:rgba(255,255,255,.02)">';
    h+='<span class="font-medium">vs '+divergence.source_db+'</span> ';
    h+=divergence.schema_match?'<span style="color:var(--green)">schema match</span>':'<span style="color:var(--red)">schema differs</span>';
    if(divergence.tables_added&&divergence.tables_added.length)h+=' \u00b7 <span style="color:var(--green)">+'+divergence.tables_added.join(', ')+'</span>';
    if(divergence.tables_dropped&&divergence.tables_dropped.length)h+=' \u00b7 <span style="color:var(--red)">-'+divergence.tables_dropped.join(', ')+'</span>';
    if(divergence.row_diffs&&divergence.row_diffs.length)h+=' \u00b7 rows: '+divergence.row_diffs.map(function(d){return d.table+' '+(d.delta>0?'+':'')+d.delta}).join(', ');
    else h+=' \u00b7 rows match';
    h+='</div>';
  }

  if(br.clone_error)h+='<div class="mt-2 text-xs text-red-400" style="background:rgba(239,68,68,.08);padding:6px;border-radius:6px">'+br.clone_error+'</div>';
  h+='</div>';
  document.getElementById('detail-panel').innerHTML=h;
  lucide.createIcons();
}

function renderActivity(j){
  var h=!j.length?'<p class="text-xs text-slate-600">No events yet</p>':
    j.slice(0,30).map(function(x){
      var ic=x.event==='clone_done'?'git-merge':x.event==='clone_start'?'git-branch':x.event==='clone_error'?'alert-triangle':x.event==='drop'?'trash-2':'circle';
      return'<div class="flex items-center gap-2 py-0.5"><i class="lucide" data-lucide="'+ic+'" style="width:12px;height:12px;opacity:.4"></i><span class="text-[11px] text-slate-500 w-12 tabular-nums">'+tf(x.created_at)+'</span><span class="text-[11px] text-slate-400 w-20">'+x.event.replace(/_/g,' ')+'</span><span class="text-[11px] text-slate-300 truncate">'+x.branch_name+'</span></div>';
    }).join('');
  document.getElementById('activity').innerHTML=h;
  lucide.createIcons();
}

async function loadDashboard(){
  try{
    var b=await f(A+'/branches')||[],j=await f(A+'/journal?limit=30')||[],st=await f(A+'/stats');
    setText('uptime','uptime '+u(st.uptime||''));
    renderStats(st);
    data.branches=b;data.stats=st;data.journal=j;
    renderTree(b);
    renderActivity(j);
    if(selected){
      var br=b.find(function(x){return x.name===selected});
      if(br){
        try{var div=await f(A+'/branches/'+encodeURIComponent(selected)+'/divergence')}catch(e){div=null}
        renderDetail(br,div);
      }
    }else if(b.length>0)sel(b[0].name);
  }catch(e){console.warn('load failed',e)}
}

async function sel(name){
  selected=name;
  var br=data.branches.find(function(x){return x.name===name});
  if(!br)return;
  try{var div=await f(A+'/branches/'+encodeURIComponent(name)+'/divergence')}catch(e){div=null}
  renderDetail(br,div);
  renderTree(data.branches);
}

function patch(){
  loadDashboard();
}

document.addEventListener('DOMContentLoaded',function(){
  var nav=document.createElement('nav');
  nav.id='tabs-row';
  nav.className='flex gap-1 mb-4';
  nav.innerHTML='<span class="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs rounded-lg cursor-pointer" style="color:var(--acc);font-weight:500" onclick="showDashboard()"><i class="lucide" data-lucide="columns-2" style="width:13px;height:13px"></i> Dashboard</span> <span class="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs rounded-lg cursor-pointer text-slate-500 hover:text-slate-300" onclick="showDocs()"><i class="lucide" data-lucide="book-open" style="width:13px;height:13px"></i> Docs</span>';
  document.querySelector('header').after(nav);
  lucide.createIcons();
  showDashboard();
});

function showDashboard(){
  document.getElementById('page-docs').classList.add('hidden');
  document.getElementById('dashboard-panel').style.display='';
  var tabs=document.querySelectorAll('#tabs-row span');
  if(tabs[0]){tabs[0].style.color='var(--acc)';tabs[0].style.fontWeight='500'}
  if(tabs[1]){tabs[1].style.color='var(--muted)';tabs[1].style.fontWeight='400'}
  loadDashboard();
}

function showDocs(){
  document.getElementById('page-docs').classList.remove('hidden');
  document.getElementById('dashboard-panel').style.display='none';
  var tabs=document.querySelectorAll('#tabs-row span');
  if(tabs[0]){tabs[0].style.color='var(--muted)';tabs[0].style.fontWeight='400'}
  if(tabs[1]){tabs[1].style.color='var(--acc)';tabs[1].style.font-weight='500'}
}

lucide.createIcons();
showDashboard();
setInterval(patch,10000);
`
