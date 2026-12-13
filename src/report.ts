import { kinds, type Filter, type MapNode, type View } from './model.ts'

// An explicit allowlist keeps job IDs, diagnostic paths and unrelated selections out
// of the portable copy. File names are only ever rendered through textContent.
function reportData(view: View, filter: Filter, en: boolean, selected: MapNode[]) {
  const { total, files, phase, errors, reason } = view.status
  const { folder, name, kind, ext, min, max, before, after } = filter
  const rows = view.rows
    .slice(0, 500)
    .map(({ id, name, path, size, kind, modified, group }) => ({ id, name, path, size, kind, modified, group }))
  const visible = new Set(rows.map((row) => row.id))
  const scope = view.trail.at(-1)?.path || ''
  function branch(node: MapNode): object {
    const { name, dir, count, size, kind, more, children } = node
    return { name, dir, count, size, kind, more, children: children?.map(branch) }
  }
  return {
    en,
    kinds,
    scope,
    exported: new Date().toISOString(),
    scan: { total, files, complete: phase === 'done' && !reason, errors },
    filter: { folder, name, kind, ext, min, max, before, after },
    total: view.total,
    count: view.count,
    stats: view.stats,
    rows,
    nodes: view.nodes.map(branch),
    selected: selected.filter((row) => visible.has(row.id)).map((row) => row.id),
    outside: selected.reduce((sum, row) => (visible.has(row.id) ? sum : sum + row.size), 0),
    outsideCount: selected.filter((row) => !visible.has(row.id)).length,
  }
}

// Literal source remains standalone even after the surrounding Vite bundle is minified.
const viewer = String.raw`
'use strict';
const data = JSON.parse(document.getElementById('snapshot').textContent);
const t = (zh,en) => data.en ? en : zh;
const locale = t('zh-CN','en-US');
const el = id => document.getElementById(id);
function add(parent, tag, text) {
  const child = document.createElement(tag);
  if (text != null) child.textContent = text;
  parent.append(child);
  return child;
}
const count = n => n.toLocaleString(locale);
const date = n => n ? new Date(n * 1000).toLocaleString(locale) : '—';
function bytes(n) {
  const u = Math.min(5, Math.floor(Math.log10(Math.max(n, 1)) / 3));
  return (n / 1000 ** u).toLocaleString(locale, {maximumFractionDigits:2}) + ' ' + ['B','KB','MB','GB','TB','PB'][u];
}
function metric(node, n) {
  node.textContent = bytes(n);
  node.title = count(n) + ' B';
}
const kind = key => data.kinds[key]?.[data.en ? 1 : 0] || key;
const color = key => data.kinds[key]?.[2] || '#4277ed';
const scope = data.scope || t('全部扫描目录', 'All scanned folders');
const conditions = Object.entries(data.filter).map(([key,value]) => {
  const v = key === 'before' || key === 'after' ? date(value) :
    key === 'min' || key === 'max' ? count(value) + ' B' : key === 'kind' ? kind(value) : value;
  const label = {folder:t('目录','Folder'),name:t('文件名含','Name contains'),kind:t('类型','Type'),ext:t('扩展名','Extension'),
    before:t('修改早于','Before'),after:t('修改晚于','After'),min:'>',max:'<'}[key];
  return label + ' ' + v;
});
const scan = data.scan;
el('scope').textContent = [scope,...conditions].join('  ·  ');
el('date').textContent = new Date(data.exported).toLocaleString(locale);
if (!scan.complete || scan.errors) el('warning').textContent = t('部分结果，扫描未全部完成或有条目无法读取。','Partial snapshot. The scan is incomplete or includes unreadable entries.');
metric(el('total'),data.total);
el('count').textContent = count(data.count) + t(' 个文件',' files') + '  ·  ' + count(data.total) + ' B';
el('basis').textContent = t('整个扫描范围','Entire scan') + '  ·  ' + bytes(scan.total) + '  ·  ' + count(scan.files) + t(' 个文件',' files');

const labels = {
  age:{day:t('24 小时内','Within 24 h'),week:t('1–7 天','1–7 days'),month:t('7 天至 1 个月','7 days–1 month'),
    year:t('1 个月至 1 年','1 month–1 year'),twoYears:t('1–2 年','1–2 years'),older:t('2 年以上','2+ years'),unknown:t('时间未知','Unknown')},
  size:{tiny:'< 1 MB', small:'1–100 MB', medium:'100 MB–1 GB', large:'1–5 GB', huge:'≥ 5 GB'}
};
function bar(parent,title,n,total,paint,action) {
  const b = add(parent,action ? 'button' : 'div');
  b.className = 'bar';
  if (action) b.onclick = action;
  const label = add(b,'span',title);
  label.title = title;
  const ratio = total ? n / total : 0;
  const line = add(b,'i');
  const fill = add(line,'i');
  fill.style.width = (100 * ratio) + '%';
  fill.style.backgroundColor = paint;
  metric(add(b,'b'),n);
  add(b,'small',(ratio*100).toFixed(1)+'%');
}
function distribution() {
  const dimension = el('dimension').value;
  const box = el('distribution');
  box.replaceChildren();
  for (const row of data.stats[dimension] || []) {
    const key = row.key;
    const name = dimension === 'kind' ? kind(key) : dimension === 'ext' ?
      (key === '…' ? t('其余扩展名','Other extensions') : key ? '.' + key : t('无扩展名','No extension')) : labels[dimension][key] || key;
    bar(box,name + ' · ' + count(row.count),row.size,data.total,dimension === 'kind' ? color(key) : '#4277ed');
  }
  if (!box.childElementCount) box.textContent = t('没有匹配的文件','No matching files');
}
el('dimension').onchange = distribution;
distribution();

const stack = [{name:scope,children:data.nodes,size:data.total}];
function browse() {
  const box = el('folders');
  box.replaceChildren();
  const root = stack.at(-1);
  el('up').disabled = stack.length === 1;
  el('trail').textContent = stack.map(row => row.name).join(' / ');
  for (const row of root.children) {
    const open = row.children?.length ? () => { stack.push(row); browse() } : null;
    const label = row.more ? t('其余项目','Remaining items') : (open ? '› ' : '') + row.name;
    bar(box,label,row.size,root.size,color(row.kind),open);
  }
  if (!box.childElementCount) box.textContent = t('没有匹配的文件','No matching files');
}
el('up').onclick = () => { if (stack.length > 1) stack.pop(); browse() };
browse();

const selected = new Set(data.selected);
let outside = data.outsideCount;
function preview() {
  let removed = outside ? data.outside : 0;
  for (const row of data.rows) if (selected.has(row.id)) removed += row.size;
  el('selected').textContent = count(selected.size + outside) + t(' 个文件',' files');
  if (outside) el('selected').textContent += t('，含明细外 ',' incl. ') + count(outside) + t(' 个',' outside list');
  metric(el('removed'),removed);
  metric(el('remainder'),Math.max(0,scan.total - removed));
}
el('clear').onclick = () => { selected.clear(); outside = 0; preview(); list() };
function list() {
  const term = el('find').value.toLowerCase().trim();
  const rows = data.rows.filter(r => r.path.toLowerCase().includes(term));
  const cmp = {size:(a,b) => b.size-a.size,small:(a,b) => a.size-b.size,
    name:(a,b) => a.name.localeCompare(b.name,locale),time:(a,b) => (b.modified||0)-(a.modified||0)};
  rows.sort(cmp[el('sort').value]);
  el('summary').textContent = count(rows.length) + ' / ' + count(data.rows.length) + '  ·  ' + bytes(rows.reduce((n,r) => n+r.size,0));
  const body = el('items');
  body.replaceChildren();
  for (const row of rows) {
    const tr = add(body,'tr');
    const input = add(add(tr,'td'),'input');
    input.type = 'checkbox';
    input.checked = selected.has(row.id);
    input.setAttribute('aria-label',t('预演移除 ','Simulate removal of ') + row.path);
    input.onchange = () => {
      if (input.checked) selected.add(row.id);
      else selected.delete(row.id);
      preview();
    };
    const file = add(tr,'td');
    add(file,'strong',row.name);
    add(file,'small',row.path);
    const type = add(tr,'td',kind(row.kind));
    if (row.group) add(type,'small',t('重复组 ','Group ') + row.group);
    metric(add(tr,'td'),row.size);
    add(tr,'td',date(row.modified));
  }
  if (!rows.length) add(add(body,'tr'),'td',t('无匹配文件','No matching files')).colSpan = 5;
}
el('find').oninput = list;
el('sort').onchange = list;
preview();
list();
`

const styles = `
*{box-sizing:border-box}body{margin:0;background:#f4f6fa;color:#182634;font:14px/1.55 system-ui,sans-serif;font-variant-numeric:tabular-nums}
main{max-width:1160px;margin:auto;padding:30px 24px}header,.line{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap}
h1,h2,p{margin:0}h1{font-size:24px}h2{font-size:16px}p,small,time{color:#5a6a7f}small{display:block;font-size:12px}
#scope,#trail{overflow-wrap:anywhere;margin:6px 0}#warning{color:#ad4c00}article,section{background:white;border:1px solid #dfe5ed;border-radius:12px;padding:20px;margin:18px 0}
article{border-top:4px solid #4277ed}.metrics,.plots{display:grid;grid-template-columns:1fr 1fr;gap:16px}.metrics{grid-template-columns:repeat(3,1fr);margin-bottom:16px}
.metrics b{display:block;font-size:clamp(20px,3vw,30px);letter-spacing:-.04em;color:#215dd0}#removed{color:#c16c11}#remainder{color:#148476}
.plots section{margin:0;min-width:0}input,button,select{font:inherit;color:inherit;background:white;border:1px solid #cad3df;border-radius:6px;padding:6px 10px;max-width:100%}
select,button,input[type=checkbox]{cursor:pointer}button:disabled{opacity:.5;cursor:auto}button:hover:enabled{background:#edf3ff}input[type=checkbox]{width:16px;height:16px}
.plot{max-height:310px;overflow:auto;margin-top:12px}.bar{display:grid;grid-template-columns:35% 1fr auto 44px;text-align:left;align-items:center;gap:8px;width:100%;border:none;padding:7px 3px;font-size:13px}
.bar span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.bar small{text-align:right}.bar i{display:block;border-radius:4px;background:#eef1f7;height:8px}
#summary{margin:10px 0}#summary,.bar b{font-weight:600}.scroll{overflow:auto;max-height:560px}table{width:100%;min-width:620px;text-align:left;border-collapse:collapse;font-size:13px}
td,th{border-bottom:1px solid #e1e7ef;padding:10px 8px}th{position:sticky;top:0;background:#f6f8fb;font-weight:500}
td:nth-child(2){overflow-wrap:anywhere;width:52%}td:nth-child(4){white-space:nowrap}tr:has(:checked){background:#ebf2ff}footer,p{font-size:13px}
@media(max-width:820px){main{padding:16px}.plots,.metrics{grid-template-columns:1fr}section,article{padding:14px}}
@media print{body{background:white}main{padding:0}.scroll,.plot{max-height:none;overflow:visible}thead th{position:static}tr{break-inside:avoid}button,input{display:none}.bar{display:grid}}
`

export function downloadReport(view: View, filter: Filter, en: boolean, selected: MapNode[]): void {
  const t = (zh: string, english: string) => (en ? english : zh)
  const title = t('存储空间分析报告', 'Storage analysis report')
  const data = reportData(view, filter, en, selected)
  // An HTML parser sees script end tags before JSON syntax, including inside strings.
  const payload = JSON.stringify(data).replaceAll('<', '\\u003c')
  const nonce = Array.from(crypto.getRandomValues(new Uint8Array(16)), (n) => n.toString(16).padStart(2, '0')).join(
    '',
  )
  const html = `<!doctype html><html lang="${t('zh-CN', 'en')}"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'nonce-${nonce}'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<meta name="viewport" content="width=device-width,initial-scale=1"><title>${title}</title><style>${styles}</style></head>
<body><main><header><h1>${title}</h1><time id="date"></time></header>
<p id="scope"></p><p id="warning"></p>
<article><div class="metrics">
<div>${t('当前范围匹配', 'Matching files')}<b id="total"></b><small id="count"></small></div>
<div>${t('预演移除', 'Simulated removal')}<b id="removed"></b><small id="selected"></small></div>
<div>${t('整个扫描范围预演后', 'Entire scan after simulation')}<b id="remainder"></b><small id="basis"></small></div>
</div><div class="line"><p>${t('按文件逻辑大小估算，勾选明细只改变本页，不会修改 NAS 文件。', 'Logical size estimate. Selections only change this page and never modify NAS files.')}</p>
<button id="clear">${t('清空预演', 'Clear simulation')}</button></div></article>
<div class="plots"><section><div class="line"><h2>${t('空间分布', 'Distribution')}</h2>
<select id="dimension" aria-label="${t('按维度统计', 'Group by')}"><option value="kind">${t('文件类型', 'File type')}</option>
<option value="ext">${t('扩展名', 'Extension')}</option><option value="age">${t('上次修改', 'Last modified')}</option>
<option value="size">${t('文件大小', 'File size')}</option></select></div><div id="distribution" class="plot"></div></section>
<section><div class="line"><h2>${t('目录占用', 'Folder usage')}</h2><button id="up">${t('上一级', 'Up')}</button></div>
<p id="trail"></p><div id="folders" class="plot"></div></section></div>
<section><div class="line"><h2>${t('最大文件', 'Largest files')}</h2>
<input id="find" type="search" placeholder="${t('在明细中搜索路径', 'Search listed paths')}" aria-label="${t('搜索路径', 'Search paths')}">
<select id="sort" aria-label="${t('文件排序', 'Sort files')}"><option value="size">${t('从大到小', 'Largest first')}</option>
<option value="small">${t('从小到大', 'Smallest first')}</option><option value="name">${t('按名称', 'Name')}</option>
<option value="time">${t('最近修改', 'Recently modified')}</option></select></div>
<p id="summary"></p><div class="scroll"><table><thead><tr><th>${t('预演', 'Select')}</th><th>${t('文件与路径', 'File and path')}</th>
<th>${t('类型', 'Type')}</th><th>${t('大小', 'Size')}</th><th>${t('修改时间', 'Last modified')}</th></tr></thead><tbody id="items"></tbody></table></div></section>
<footer>${t('此离线快照包含路径信息，请谨慎分享。用量汇总覆盖导出时的匹配结果。目录图保留最多 800 个节点，点击 › 下钻。文件明细最多 500 条，重复组可能不完整。', 'This offline snapshot contains paths. Share carefully. Totals cover all matches at export. Browse up to 800 chart nodes using ›. Details include up to 500 files. Duplicate groups may be incomplete.')}</footer>
</main><script id="snapshot" type="application/json" nonce="${nonce}">${payload}</script><script nonce="${nonce}">${viewer}</script></body></html>`
  const url = URL.createObjectURL(new Blob([html], { type: 'text/html;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = 'storage-' + data.exported.slice(0, 10) + '.html'
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 30_000)
}
