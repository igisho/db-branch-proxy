package mcp

const dashboardJS = `
var A='/api',selected=null,data={branches:[],stats:{},journal:[]},raf=0;

function f(url){return fetch(url).then(function(r){if(!r.ok)throw Error(r.status);return r.json()})}
function s(b){return b?(b/1048576).toFixed(1)+' MB':'0 MB'}
function u(s){var p=s.split('h');return p.length>1?p[0]+'h '+p[1].split('m')[0]+'m':s}
function tf(t){return new Date(t).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}
function ago(t){var ms=Date.now()-new Date(t).getTime();return ms<1000?'now':ms<6e4?Math.round(ms/1000)+'s':ms<36e5?Math.round(ms/6e4)+'m':Math.round(ms/36e5)+'h ago'}
function ttlLeft(t){var s=Math.max(0,new Date(t).getTime()-Date.now());return s<0?'--':s<6e4?Math.round(s/1000)+'s':s<36e5?Math.round(s/6e4)+'m':Math.round(s/36e5)+'h'}
function ttlCls(t){var s=Math.max(0,new Date(t).getTime()-Date.now());return s<6e4?'danger':s<3e5?'warning':''}
function sd(s){return s==='ready'?'bg-green-500/15 text-green-400':s==='creating'?'bg-amber-500/15 text-amber-400':s==='error'?'bg-red-500/15 text-red-400':'bg-slate-500/15 text-slate-500'}

// Smooth stat updates — only change text, never innerHTML
function setText(id,val){var e=document.getElementById(id);if(e&&e.textContent!==val){e.textContent=val;e.classList.add('updating');setTimeout(function(){e.classList.remove('updating')},400)}}

// Patch stats grid incrementally
function renderStats(st){
  var items=[
    [st.ready||0,st.ready===1?'branch':'branches','var(--acc)'],
    [st.error||0,'errors','var(--red)'],
    [st.dropped||0,'dropped','var(--muted)'],
    [s((st.total_size_mb||0)*1048576),'total · TTL '+st.ttl,'var(--green)']
  ];
  var html=items.map(function(x){return'<div class="glass stat card p-3"><div class="text-2xl font-bold" style="color:'+x[2]+'">'+x[0]+'</div><div class="text-[10px] text-slate-500 mt-0.5 uppercase tracking-wider">'+x[1]+'</div></div>'}).join('');
  if(document.getElementById('stats-row').innerHTML!==html)document.getElementById('stats-row').innerHTML=html;
}

// SVG git-tree renderer
function renderTree(branches){
  var svg=document.getElementById('tree-svg');
  // Filter to ready + creating only, sort by age
  var active=branches.filter(function(b){return b.state==='ready'||b.state==='creating'});
  if(!active.length){svg.innerHTML='<text x="6" y="24" fill="var(--muted)" font-size="13">No active branches</text>';return}

  // Group by base_db
  var m={};active.forEach(function(b){(m[b.base_db]=m[b.base_db]||[]).push(b)});
  var bases=Object.keys(m);
  var w=800,h=Math.max(200,active.length*34+40);
  svg.setAttribute('viewBox','0 0 '+w+' '+h);

  var out='';
  out+='<text x="12" y="24" font-weight="600" fill="var(--fg)" font-size="13">'+bases.join(', ')+'</text>';
  out+='<circle cx="6" cy="20" r="5" fill="var(--acc)" opacity="0.8"/>';

  var y=54;
  bases.forEach(function(base){
    m[base].forEach(function(b,i){
      var path='M 6 '+(y-20)+' C 40 '+(y-12)+' 70 '+(y-8)+' 100 '+y;
      var labelCls=b.name===selected?'tree-label active':'tree-label';
      var dotR=b.name===selected?5:4;
      var dotFill=b.state==='ready'?'var(--green)':'var(--amber)';
      var dotCls='tree-dot';

      // Animate if expires soon
      if(b.expires_at){
        var left=new Date(b.expires_at).getTime()-Date.now();
        if(left<6e4)dotCls+=' expiring';
      }

      out+='<path d="'+path+'" class="tree-line"/>';
      out+='<circle cx="100" cy="'+y+'" r="'+dotR+'" fill="'+dotFill+'" class="'+dotCls+'" data-branch="'+b.name+'"/>';

      // Branch label
      var lbl=b.branch_id;
      if(selected===b.name)lbl+=' ('+(b.table_count||0)+' tbl, '+s(b.size_bytes)+')';
      out+='<text x="112" y="'+(y-2)+'" class="'+labelCls+'" font-size="13" style="cursor:pointer" data-branch="'+b.name+'">'+lbl+'</text>';

      // TTL countdown below label
      if(b.expires_at){
        var left=new Date(b.expires_at).getTime()-Date.now();
        var ttlTxt='';
        if(left<6e4)ttlTxt=Math.round(left/1000)+'s';
        else if(left<6e5)ttlTxt=Math.round(left/6e4)+'m';
        else if(left<36e5)ttlTxt=Math.round(left/36e5)+'m';
        else ttlTxt=Math.round(left/36e5)+'h';
        var ttlColor=left<6e4?'var(--red)':left<3e5?'var(--amber)':'var(--muted)';
        out+='<text x="112" y="'+(y+14)+'" font-size="10" fill="'+ttlColor+'">Expires in '+ttlTxt+'</text>';
      }

      y+=34;
    });
  });

  svg.innerHTML=out;

  // Click delegation
  svg.onclick=function(e){
    var t=e.target;var name=t.getAttribute('data-branch');
    if(name)sel(name);
  };
}

// Detail panel — smooth update with transition
function renderDetail(br,div){
  if(!br){document.getElementById('detail-panel').innerHTML='<p class="text-xs text-slate-600">Select a branch to view details</p>';return}
  var sc={ready:'badge-ready',creating:'badge-creating',error:'badge-error',dropped:'badge-dropped'};
  var td='<tspan fill="var(--muted)"> &#x2192; </tspan>';
  var h='<div class="fade"><div class="flex items-start justify-between mb-3"><div><h3 class="text-sm font-semibold">'+br.branch_id+'</h3><p class="text-[11px] text-slate-500 mt-0.5">'+br.base_db+td+br.name+'</p></div><span class="badge '+(sc[br.state]||'badge-dropped')+'">'+br.state+'</span></div>';
  h+='<div class="grid grid-cols-3 gap-2"><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--acc)">'+(br.table_count||0)+'</div><div class="text-[10px] text-slate-500">tables</div></div><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--green)">'+s(br.size_bytes)+'</div><div class="text-[10px] text-slate-500">size</div></div><div class="text-center text-xs"><div class="text-lg font-bold" style="color:var(--amber)">'+ago(br.last_access)+'</div><div class="text-[10px] text-slate-500">last access</div></div></div>';

  // TTL countdown
  if(br.expires_at){
    var left=Math.max(0,new Date(br.expires_at).getTime()-Date.now());
    var cls=left<6e4?'danger':left<3e5?'warning':'';
    h+='<div class="mt-3 text-xs flex items-center gap-1.5"><i class="lucide" data-lucide="hourglass" style="width:14px;height:14px;opacity:.5"></i><span class="countdown '+cls+'">Expires in '+ttlLeft(br.expires_at)+'</span></div>';
  }

  // Divergence
  if(div){
    h+='<div class="mt-3 p-2 rounded-lg text-xs" style="background:rgba(255,255,255,.02)">';
    h+='<span class="font-medium">vs '+div.source_db+'</span> ';
    h+=div.schema_match?'<span style="color:var(--green)">schema match</span>':'<span style="color:var(--red)">schema differs</span>';
    if(div.tables_added&&div.tables_added.length)h+=' · <span style="color:var(--green)">+'+div.tables_added.join(', ')+'</span>';
    if(div.tables_dropped&&div.tables_dropped.length)h+=' · <span style="color:var(--red)">-'+div.tables_dropped.join(', ')+'</span>';
    if(div.row_diffs&&div.row_diffs.length)h+=' · rows: '+div.row_diffs.map(function(d){return d.table+' '+(d.delta>0?'+':'')+d.delta}).join(', ');
    else h+=' · rows match';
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

function renderTabs(){
  var el=document.getElementById('tabs-row');
  if(!el){el=document.createElement('div');el.id='tabs-row';el.className='flex gap-1 mb-4';document.querySelector('header').after(el)}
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

// Patch loop — smooth 10s updates, no flickering
function patch(){
  loadDashboard().then(function(){
    // Update TTL countdowns
    var elems=document.querySelectorAll('.countdown');
    for(var i=0;i<elems.length;i++){
      var br=data.branches.find(function(x){return x.name===selected});
      if(br&&br.expires_at){
        var left=Math.max(0,new Date(br.expires_at).getTime()-Date.now());
        var txt=left<6e4?Math.round(left/1000)+'s':Math.round(left/6e4)+'m';
        elems[i].textContent='Expires in '+txt;
      }
    }
    renderTree(data.branches); // update TTL badges on tree
  });
}

// Nav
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
  if(tabs[1]){tabs[1].style.color='var(--acc)';tabs[1].style.fontWeight='500'}
}

// Kick off
lucide.createIcons();
showDashboard();
setInterval(patch,10000);
`
