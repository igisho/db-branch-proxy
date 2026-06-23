package mcp

const dashboardJS = `
var A='/api',T=document.getElementById('tabs'),C=document.getElementById('page-dashboard'),D=document.getElementById('page-docs'),P=C.parentElement;
var tab=0,tabs=[{l:'Dashboard',e:'&#x25A0;'},{l:'Documentation',e:'&#x1F4D6;'}];

function f(u){return fetch(u).then(function(r){if(!r.ok)throw Error(r.status);return r.json()})}
function s(b){return b?(b/1048576).toFixed(1)+' MB':'0 MB'}
function t(x){return new Date(x).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}
function u(x){var p=x.split('h');return p.length>1?p[0]+'h '+p[1].split('m')[0]+'m':x}
function a(x){var ms=Date.now()-new Date(x).getTime();if(ms<60000)return 'now';var m=Math.round(ms/60000);return m<60?m+'m ago':Math.round(m/60)+'h ago'}
function d(s){return({'ready':'<span class=\"status-dot dot-ready\"></span>','creating':'<span class=\"status-dot dot-creating\"></span>','error':'<span class=\"status-dot dot-error\"></span>','dropped':'<span class=\"status-dot dot-dropped\"></span>'})[s]+' '+s}

function renderTabs(){T.innerHTML=tabs.map(function(t,i){return'<span class=\"tab'+(i===tab?' active':'')+'\" onclick=\"nav('+i+')\">'+t.e+' '+t.l+'</span>'}).join('')}
function nav(i){tab=i;if(i===0){C.classList.remove('hidden');D.classList.add('hidden')}else{C.classList.add('hidden');D.classList.remove('hidden')}renderTabs();if(i===0)loadDashboard()}

async function loadDashboard(){
  try{
    var b=await f(A+'/branches')||[],j=await f(A+'/journal?limit=30')||[],st=await f(A+'/stats');
    document.getElementById('uptime').textContent='uptime '+u(st.uptime||'');
    document.getElementById('stats').innerHTML=[
      [st.ready||0,'active','text-cyan-400','Branches'],[st.error||0,'failed clones','text-red-400','Errors'],
      [st.dropped||0,'archived','text-slate-500','Dropped'],[s((st.total_size_mb||0)*1048576),'TTL '+st.ttl,'text-emerald-400','Total Size']
    ].map(function(x){return'<div class=\"glass card p-4\"><div class=\"text-3xl font-bold '+x[2]+'\">'+x[0]+'</div><div class=\"text-xs text-slate-500 mt-1\">'+x[3]+'</div><div class=\"text-xs text-slate-600\">'+x[1]+'</div></div>'}).join('');
    var active=b.filter(function(x){return x.state==='ready'||x.state==='creating'});
    var m={};b.forEach(function(x){(m[x.base_db]=m[x.base_db]||[]).push(x)});
    var th='';Object.keys(m).forEach(function(base){
      th+='<div class=\"relative pl-8 py-1\"><div class=\"branch-node branch-node-active\"></div><div class=\"branch-tree-line\"></div><span class=\"text-slate-400 text-xs\">source</span> <span class=\"font-medium\">'+base+'</span></div>';
      m[base].forEach(function(x){
        var cls=x.state==='ready'?'cursor-pointer hover:text-cyan-300':x.state==='dropped'?'opacity-40':'';
        th+='<div class=\"relative pl-8 py-1 '+cls+'\" onclick=\"sel(\\''+x.name+'\\')\"><div class=\"branch-node '+(x.state==='ready'?'branch-node-active':'')+'\"></div>'+d(x.state)+' <span class=\"text-slate-300\">'+x.branch_id+'</span></div>';
      });
    });
    if(Object.keys(m).length===0) th='<p class=\"text-slate-600 text-xs\">No branches yet. Connect with a <span class=\"inline-code\">__branch</span> suffix to create one.</p>';
    document.getElementById('tree').innerHTML=th;
    document.getElementById('journal-list').innerHTML=(j||[]).slice(0,20).map(function(x){return'<div class=\"flex gap-3 text-xs\"><span class=\"text-slate-500 w-14\">'+t(x.created_at)+'</span><span class=\"text-slate-400 w-20\">'+x.event.replace('_',' ')+'</span><span class=\"text-slate-300\">'+x.branch_name+'</span></div>'}).join('');
    if(active.length>0) sel(active[0].name);
  }catch(e){document.getElementById('stats').innerHTML='<div class=\"glass p-4 text-red-400\">'+e.message+'</div>'}
  try{await f('/health');document.getElementById('db-status').className='text-green-400'}catch(e){document.getElementById('db-status').className='text-red-400'}
}

async function sel(name){
  var detail=document.getElementById('detail');
  detail.innerHTML='<p class=\"text-slate-500 text-sm animate-pulse\">Loading...</p>';
  try{
    var br=await f(A+'/branches/'+encodeURIComponent(name));
    var div=null;try{div=await f(A+'/branches/'+encodeURIComponent(name)+'/divergence')}catch(e){}
    var sc={ready:'text-green-400',creating:'text-amber-400',error:'text-red-400',dropped:'text-slate-500'};
    var h='<div class=\"space-y-4\"><div class=\"flex justify-between items-start\"><div><h3 class=\"text-lg font-semibold text-white\">'+br.branch_id+'</h3><p class=\"text-xs text-slate-500\">'+br.base_db+' &#x2192; '+br.name+'</p></div><span class=\"text-sm font-medium '+(sc[br.state]||'text-slate-500')+'\">'+d(br.state)+'</span></div><div class=\"grid grid-cols-3 gap-3\"><div class=\"glass p-3 text-center\"><div class=\"text-xl text-cyan-400\">'+(br.table_count||0)+'</div><div class=\"text-xs text-slate-500\">tables</div></div><div class=\"glass p-3 text-center\"><div class=\"text-xl text-emerald-400\">'+s(br.size_bytes)+'</div><div class=\"text-xs text-slate-500\">size</div></div><div class=\"glass p-3 text-center\"><div class=\"text-xl text-amber-400\">'+a(br.last_access)+'</div><div class=\"text-xs text-slate-500\">last access</div></div></div>';
    if(div){h+='<div class=\"glass p-3 text-sm\"><p class=\"text-xs text-slate-400 mb-2\">Divergence from '+div.source_db+'</p><div class=\"flex gap-2 mb-2\"><span class=\"text-xs '+(div.schema_match?'text-green-400':'text-red-400')+'\">schema: '+(div.schema_match?'match OK':'differs')+'</span></div>';
      if(div.tables_added&&div.tables_added.length)h+='<p class=\"text-xs text-amber-400\">+'+div.tables_added.join(', ')+'</p>';
      if(div.tables_dropped&&div.tables_dropped.length)h+='<p class=\"text-xs text-red-400\">-'+div.tables_dropped.join(', ')+'</p>';
      if(div.row_diffs&&div.row_diffs.length)h+='<div class=\"text-xs mt-1 text-slate-500\">rows: '+div.row_diffs.map(function(d){return d.table+' '+(d.delta>0?'+':'')+d.delta}).join(', ')+'</div>';
      else h+='<p class=\"text-xs text-slate-600\">rows: match</p>';
      h+='</div>';
    }
    if(br.clone_error)h+='<div class=\"text-xs text-red-400 bg-red-400/10 rounded-lg p-3\">'+br.clone_error+'</div>';
    h+='</div>';detail.innerHTML=h;
  }catch(e){detail.innerHTML='<p class=\"text-sm text-red-400\">Failed to load: '+e.message+'</p>'}
}

renderTabs();nav(0);setInterval(function(){if(tab===0)loadDashboard()},10000);
`
