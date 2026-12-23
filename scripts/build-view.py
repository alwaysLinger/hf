#!/usr/bin/env python3
"""Generate the standalone M4 evidence explorer. No network or third-party packages."""
import csv
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DOCS = ROOT / "plans" / "m4"
EVIDENCE = DOCS / "evidence"
MATRIX = DOCS / "Hyperf_Go_M4_108组件迁移进度.csv"
OUTPUT = DOCS / "Hyperf_Go_M4验证全景.html"

# The intervention descriptions follow src/labs/verify/orders.py.
CASES = {
    "rollback": ("事务与互通", "事务回滚", "在事务提交前触发回滚。HTTP 返回 409，订单和发件箱都没有留下记录。"),
    "to_go": ("事务与互通", "PHP 发布，Go 消费", "另一端重放相同订单。首次请求返回 201，重放返回 200。订单号与四位小数金额按字符串传递。"),
    "to_php": ("事务与互通", "Go 发布，PHP 消费", "另一端重放相同订单。首次请求返回 201，重放返回 200。订单号与四位小数金额按字符串传递。"),
    "before_push": ("强制终止", "入队前中断", "订单已提交，队列仍为空。另一端从发件箱补发，再消费一次。"),
    "after_push": ("强制终止", "入队后中断", "消息已入队，SQL 的发布标记仍为零。另一端补发后收到两份，只有一份生效。"),
    "reserved": ("强制终止", "领取后中断", "任务仍被占用。到期后进入超时队列，由另一端显式重新装载并消费。"),
    "after_inbox": ("强制终止", "写入收件箱后中断", "进程退出使未提交的收件记录回滚。任务到期后，另一端从超时队列重新装载并执行。"),
    "before_ack": ("强制终止", "确认前中断", "影响已经落库，队列仍显示占用。超时后显式重载，同一事件被判为重复。"),
    "pop_gap": ("强制终止", "取出消息后、登记占用前中断", "五个队列都为空，发布标记却已写入，收件箱也没有记录。必须用事件 ID 对账并显式补发，才能恢复这笔订单。"),
    "late_ack": ("边界与并发", "旧确认迟到", "任务超时重载后生成新的投递凭据。旧凭据的确认被拒绝，新占用保留。再次重载后由 PHP 消费。"),
    "out_of_order": ("边界与并发", "版本乱序到达", "先到的版本 3 生效，随后到达的版本 1 和 2 只登记收件。最终投影保留版本 3。"),
    "real_delay": ("边界与并发", "两秒真实延迟", "PHP 设置两秒延迟。Go 提前领取时为空，实际等待后成功消费。"),
    "retry": ("重试与返回值", "异常重试耗尽", "两次延迟后进入失败队列，另一端显式重载。期间另一笔正常订单也已完成。重试用例通过调整 Redis 分值推进时间。"),
    "result_drop": ("重试与返回值", "回调返回 DROP", "消息离开队列，业务尚未生效。Go 从发件箱显式补发后恢复。"),
    "result_retry": ("重试与返回值", "回调返回 RETRY", "前两次进入延迟队列，第三次没有进入失败队列。随后由 Go 显式补发。"),
    "result_requeue": ("重试与返回值", "回调返回 REQUEUE", "本次回调出现 TypeError，失败队列为空。需核对事件并显式补发。"),
    "sigterm": ("边界与并发", "收到 SIGTERM", "Go 在确认前收到退出信号，处理完当前任务后停止领取。队列剩下一份重复消息，后续消费未重复生效。"),
    "concurrent": ("边界与并发", "十二路并发投递", "PHP 与 Go 各启动六个消费者。十二份投递共享同一个事件 ID，业务记录只更新一次。"),
    "unknown_version": ("边界与并发", "协议版本未知", "版本 99 被移入失败队列。验证脚本核对原始消息后主动移除，因此最终积压为零。"),
}


def read_data():
    with MATRIX.open(encoding="utf-8-sig", newline="") as source:
        table = csv.DictReader(source)
        keys = ["阶段", "Composer 包", "领域", "关键能力", "迁移动作", "M4 验证方式",
                "M4 本轮发现", "M4 复测与证据", "M4 剩余边界"]
        missing = set(keys).difference(table.fieldnames or [])
        if missing:
            raise ValueError(f"Missing CSV columns: {sorted(missing)}")
        rows = list(table)
    if len(rows) != 108 or len({r["Composer 包"] for r in rows}) != 108:
        raise ValueError("Expected 108 distinct components")
    names, runs = [], []
    for tool, version in (("primary", "1.26.12"), ("go127", "1.27.0")):
        for db, title in (("mysql", "MySQL"), ("tidb", "TiDB")):
            folder = EVIDENCE / tool / db
            orders, summary = [json.loads((folder / f"{k}.json").read_text(encoding="utf-8"))
                               for k in ("orders", "summary")]
            ids = [r["case"] for r in orders]
            if summary["cases"] != len(ids) or len(ids) != 26 or len(set(ids)) != 26:
                raise ValueError(f"Unexpected scenario count in {folder}")
            if names and ids != names:
                raise ValueError(f"Different scenario list in {folder}")
            if summary["kill_count"] != sum(r.get("kill", {}).get("exit") == -9 for r in orders):
                raise ValueError(f"Inconsistent kill count in {folder}")
            names = ids
            env_path = folder / "environment.json"
            env = json.loads(env_path.read_text(encoding="utf-8")) if env_path.is_file() else {}
            runs.append(dict(go=env.get("go", version).removeprefix("go"), db=title,
                             server=env.get("server", "").split("TiDB-v")[-1], redis=env.get("redis", ""),
                             path=folder.relative_to(ROOT).as_posix(), summary=summary, orders=orders))
    meta = []
    for name in names:
        prefix, _, suffix = name.partition("_")
        key = suffix if prefix in ("php", "go") else name
        group, label, description = CASES[key]
        side = {"php": "PHP", "go": "Go"}.get(prefix, "")
        if side and not key.startswith("to_"):
            label = f"{side} · {label}"
        meta.append([group, label, description])
    return {"runs": runs, "meta": meta, "components": rows}


PAGE = r"""<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>Hyperf → Go · M4 验证全景</title>
<style>
:root{--line:#dce5e5;--ink:#132d37;--muted:#526873;--teal:#006d62;--mint:#e0f5ee;--amber:#914712;--warm:#fff2da}
*{box-sizing:border-box}body{margin:0;background:#f4f7f7;color:var(--ink);font:15px/1.65 "PingFang SC","Microsoft YaHei","Noto Sans CJK SC",system-ui,sans-serif}
button,select,input{max-width:100%;font:inherit;color:inherit;background:white;border:1px solid #cbd9db;border-radius:8px;padding:8px 12px}
button,select,summary{cursor:pointer}button:hover,select:hover{border-color:var(--teal)}:focus-visible{outline:3px solid #1a91c0;outline-offset:2px}
a{color:var(--teal);text-underline-offset:3px}h1,h2,h3,p,dl{margin:0}h1{font-size:clamp(26px,4vw,40px);line-height:1.22;letter-spacing:-.04em}
h2{font-size:22px;line-height:1.35}h3{font-size:20px;line-height:1.36}small,.hint{color:var(--muted);font-size:13px}
header{background:#102f39;color:white;padding:23px 0 42px}.wrap{max-width:1130px;width:92%;margin:auto}
nav,.line,.toolbar,.filter{display:flex;gap:10px;flex-wrap:wrap;align-items:center}nav{margin-bottom:26px;gap:22px;font-size:14px}nav a{color:#d7e7e9;text-decoration:none}nav a:hover{text-decoration:underline}
nav b{margin-right:auto;color:#91e7cd;letter-spacing:.12em;font-size:13px}header p{color:#cddfe1;margin-top:9px}
section{scroll-margin:16px;margin-top:34px}.line{justify-content:space-between}.toolbar{margin-top:16px}.card{border-radius:14px;background:white;border:1px solid var(--line);padding:20px}
.runs{margin-top:-22px;display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:9px}.runs button{text-align:left;padding:15px 17px;line-height:1.55;border-radius:12px}
.runs button b{font-size:16px;display:block}.runs [aria-pressed=true]{box-shadow:inset 0 0 0 1px var(--teal);background:var(--mint);border-color:var(--teal);color:var(--teal)}
.metrics{display:grid;grid-template-columns:repeat(6,1fr);gap:12px;margin:19px 0 10px}.metrics div{border-left:2px solid #b4d1cf;padding-left:16px}.metrics b{font-size:27px;line-height:1.1;display:block;font-variant-numeric:tabular-nums}.metrics span{color:var(--muted);font-size:14px}
.num{font:600 13px ui-monospace,monospace;color:var(--teal);margin-right:10px}.toolbar select{min-width:0;flex:1}.toolbar button{padding:8px 15px}
#rail{display:grid;grid-template-columns:repeat(26,minmax(0,1fr));gap:4px;margin:10px 0 16px}#rail button{font-size:13px;padding:6px 0;border-radius:5px;color:var(--muted)}
#rail .cut{color:var(--amber);background:var(--warm);border-color:#efd8b4}#rail [aria-pressed=true]{color:#fff;background:var(--teal);border-color:var(--teal)}
.detail{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1.18fr);gap:28px;padding:25px}
.detail p{margin:13px 0 16px}.tag{display:inline-block;vertical-align:middle;font-size:12px;padding:2px 8px;color:var(--teal);background:var(--mint);border-radius:6px;margin-right:5px}.tag.warn{color:var(--amber);background:var(--warm)}
#tags{margin-bottom:10px}code,pre,.mono{font:13px/1.6 ui-monospace,monospace;overflow-wrap:anywhere}pre{padding:15px;max-height:370px;overflow:auto;background:#102f39;color:#d4fff3;border-radius:9px;white-space:pre-wrap}
.steps{font-size:14px;display:grid;gap:7px}.steps div{display:grid;grid-template-columns:88px 1fr;gap:6px}.steps b{color:var(--muted);font-weight:500}.steps span{overflow-wrap:anywhere}
table{border-collapse:collapse;width:100%;font-size:14px;font-variant-numeric:tabular-nums}th,td{text-align:right;padding:7px;border-bottom:1px solid #e8eeee}th{font-weight:500;color:var(--muted);font-size:13px}th:first-child,td:first-child{text-align:left}td strong{color:var(--teal)}td:last-child{font-weight:600}
#proof{border-top:1px solid var(--line);padding-top:13px;margin-top:13px}
details>summary{color:var(--teal);font-weight:600}details[open]>summary{margin-bottom:12px}#raw{margin-top:9px}
.filter{margin:15px 0 12px}.filter input{flex:1;min-width:180px}.filter select{max-width:200px}
#items{margin-top:12px;padding:0 18px}#items details+details{border-top:1px solid var(--line)}
#items summary{display:grid;grid-template-columns:25px 43px minmax(0,1.2fr) minmax(0,1.5fr) minmax(0,.8fr);align-items:center;gap:7px;padding:13px 0;list-style:none;color:var(--ink);font-size:14px;overflow-wrap:anywhere}
#items summary::-webkit-details-marker{display:none}#items summary:before{content:"+";color:var(--teal);font-size:18px}#items details[open] summary:before{content:"−"}#items summary span{font-weight:400;color:var(--muted)}
#items summary em{font-style:normal;color:var(--teal);text-align:right;font-size:13px}dl{display:grid;grid-template-columns:135px 1fr;gap:8px 14px;padding:16px;background:#f6f9f9;font-size:14px;border-radius:10px;margin-bottom:16px}
dt{color:var(--muted)}dd{margin:0;overflow-wrap:anywhere}footer{margin:24px 0 38px}.empty{padding:22px 0}
@media(max-width:850px){#rail{grid-template-columns:repeat(13,minmax(0,1fr))}.runs{grid-template-columns:repeat(2,minmax(0,1fr))}.detail{grid-template-columns:1fr;gap:20px}.metrics{grid-template-columns:repeat(3,1fr)}}
@media(max-width:610px){nav{gap:12px}nav b{width:100%}.wrap{width:93%}.runs button{padding:11px}.runs button b{font-size:14px}.metrics div{padding-left:8px}.metrics b{font-size:23px}.detail{padding:16px}.toolbar{gap:6px}.toolbar button{padding:8px}.toolbar select{flex-basis:100%;order:-1}.filter select{min-width:0;max-width:100%;flex:1}.filter input{flex-basis:100%}#items{padding:0 11px}#items summary{grid-template-columns:15px 31px 1fr minmax(50px,25%);gap:5px;font-size:13px}#items summary span:nth-of-type(2){grid-column:3/5}#items summary em{grid-area:1/4}dl{grid-template-columns:1fr;gap:3px}dd{margin-bottom:9px}}
@media print{body{background:white}header{color:var(--ink);background:white}header p{color:var(--muted)}nav,.filter,.toolbar,#rail{display:none}#items details:not([open]){display:none}.detail,details{break-inside:avoid}}
</style>
</head>
<body>
<header><div class="wrap">
<nav><b>HYPERF &nbsp; → &nbsp; GO &nbsp; / &nbsp; M4</b><a href="#play">场景回放</a><a href="#catalog">组件检索</a></nav>
<h1>订单从提交到确认，哪里可能丢消息？</h1>
<p>对照 PHP 与 Go 的订单、发件箱、队列和收件记录。选择运行环境，查看同一场景的观测结果。</p>
</div></header>
<main class="wrap">
<noscript>请启用 JavaScript 以查看内嵌数据，无需联网。</noscript>
<div class="runs" id="runs" role="group" aria-label="运行环境"></div>
<div class="metrics" id="metrics"></div>
<div class="hint" id="scope"></div>
<section id="play">
<div class="line"><h2><span class="num">01</span>订单场景回放</h2><span class="hint">浅橙色标出 SIGKILL 场景，深绿色为当前项</span></div>
<div class="toolbar"><button id="prev">← 上一项</button><select id="pick" aria-label="选择场景"></select><button id="next">下一项 →</button><button id="gap">回到丢失窗口</button></div>
<div id="rail" role="group" aria-label="场景编号"></div>
<div class="detail card" aria-live="polite">
<article><div id="tags"></div><h3 id="title"></h3><p id="desc"></p><div class="steps" id="steps"></div></article>
<article><div id="comparison"></div><div class="hint" id="proof"></div></article>
</div>
<details id="raw" class="card"><summary>查看本场景原始记录与本轮汇总</summary><div class="hint mono" id="source"></div><pre id="json"></pre></details>
</section>
<section id="catalog">
<div class="line"><h2><span class="num">02</span>108 个组件的迁移记录</h2><b id="count" aria-live="polite"></b></div>
<div class="filter"><input type="search" id="query" placeholder="搜索包名、能力、证据或限制" aria-label="检索组件"><select id="phase" aria-label="迁移阶段"></select><select id="method" aria-label="M4 验证方式"></select><button id="reset">重置</button></div>
<p class="hint">优先列出 M4 组件。展开一行查看验证方式、复测入口与剩余边界。阶段归属不代表已完成迁移。</p>
<div id="items" class="card"></div>
</section>
<footer class="hint">离线记录 · 数据已嵌入本页。更换环境仅切换归档，不会启动测试。组件中的外部文档链接需要联网。</footer>
</main>
<script id="data" type="application/json">__M4_DATA__</script>
<script>
"use strict";
const el=id=>document.getElementById(id);
const {runs,meta,components}=JSON.parse(el('data').textContent);
const create=(type,text='',cls='')=>{const n=document.createElement(type);n.textContent=text;n.className=cls;return n};
const initial=runs[0].orders.findIndex(x=>x.case==='php_pop_gap');
let selected=0,index=initial;
const groups=new Map();
meta.forEach(([key,title],i)=>{
 if(!groups.has(key)){
   const g=create('optgroup');g.label=key;groups.set(key,g);el('pick').append(g)
 }
 groups.get(key).append(new Option(String(i+1).padStart(2,'0')+' · '+title,i));
 const b=create('button',i+1,runs[0].orders[i].kill?'cut':'');
 b.title=title;b.setAttribute('aria-label',(i+1)+' '+title);b.onclick=()=>choose(i);el('rail').append(b)
});
for(const [i,r] of runs.entries()){
 const b=create('button');b.append(create('b',r.db+' '+r.server),create('small','Go '+r.go+' · '+r.summary.cases+' 项'));
 b.onclick=()=>{selected=i;render()};el('runs').append(b)
}
function choose(i){index=(i+meta.length)%meta.length;render()}
el('prev').onclick=()=>choose(index-1);
el('next').onclick=()=>choose(index+1);
el('gap').onclick=()=>choose(initial);
el('pick').onchange=e=>choose(+e.target.value);
const mark=(id,idx)=>Array.from(el(id).children).forEach((b,i)=>b.setAttribute('aria-pressed',String(i===idx)));
const queue=q=>Object.entries({waiting:'等待',reserved:'占用',delayed:'延迟',timeout:'超时',failed:'失败'}).filter(([k])=>q[k]).map(([k,l])=>l+' '+q[k]).join(' · ')||'五列均为 0';
function step(name,value){
 const row=create('div');row.append(create('b',name),create('span',value));el('steps').append(row)
}
function render(){
 const r=runs[selected],s=r.summary,c=r.orders[index];
 const [group,label,desc]=meta[index];
 mark('runs',selected);mark('rail',index);el('pick').value=index;
 el('metrics').replaceChildren();
 for(const [value,name] of [[s.kill_count,'强制终止'],[s.events,'发件记录'],[s.receipts,'收件记录'],[s.orders,'投影订单'],[s.effects,'投影生效'],[Object.values(s.pending).reduce((a,b)=>a+b,0),'最终积压']]){
   const box=create('div');box.append(create('b',value),create('span',name));el('metrics').append(box)
 }
 el('scope').textContent=r.db+' '+r.server+' · Go '+r.go+(r.redis?' · Redis '+r.redis:'')+'　以上是单次运行的汇总。四组环境重复验证相同场景，结果不叠加。';
 el('tags').replaceChildren(create('span',group,'tag'),create('code',c.case));
 el('title').textContent=label;el('desc').textContent=desc;el('steps').replaceChildren();
 if(c.kill)step('终止信号','SIGKILL · '+c.kill.side.toUpperCase()+' · 退出码 '+c.kill.exit);
 if(c.queue)step('中断时队列',queue(c.queue));
 if(c.all_queues===0)step('中断时队列','等待、占用、延迟、超时、失败均为 0');
 if(c.repair||c.trace)step('恢复方式','Go 根据事件 ID 显式补发');
 if(c.expiry)step('超时方式',c.expiry==='real'?'真实等待':'调整 Redis 有序集合的到期分值');
 if(c.outcomes||c.recovered){
  const a=c.outcomes||[c.recovered];step('消费结果',['applied','duplicate'].map((x,i)=>(i?'重复 ':'生效 ')+a.filter(y=>y===x).length+' 次').join(' · '))
 }
 if(c.response)step('HTTP 响应',c.response.status+' · '+c.response.state);
 if(c.http){step('首次 / 重放',c.http.status+' / '+c.replay.status);step('订单 ID',c.envelope.order_id);step('金额',c.envelope.amount)}
 if(c.received)step('到达顺序',c.received.map((v,i)=>'v'+v+' '+(c.results[i]==='stale'?'过期':'生效')).join(' → '));
 if(c.rejected)step('旧凭据','确认被拒绝');
 if(c.seconds)step('设置延迟',c.seconds+' 秒');
 if(c.failed)step('隔离时观测','失败队列 '+c.failed+' 条');
 if(c.worker)step('进程退出','退出码 '+c.worker.exit+' · 剩余 '+c.remaining+' 条');
 (c.observations||[]).forEach(({action,queue:q},i)=>step('第 '+(i+1)+' 次',action+' · '+queue(q)));
 (c.trace||[]).forEach(([action,q],i)=>step('第 '+(i+1)+' 次',action+' · '+queue(q)));
 const pane=el('comparison');pane.replaceChildren();
 if(c.db){
  const t=create('table');const head=t.createTHead().insertRow();
  for(const name of (c.before?['数据库指标','恢复前','最终值']:['数据库指标','最终值']))head.append(create('th',name));
  const body=t.createTBody();
  for(const [k,name] of Object.entries({orders:'订单数',events:'发件记录',published:'发布计数',inbox:'收件记录',version:'投影版本',effects:'投影生效次数'})){
   const row=body.insertRow();row.insertCell().textContent=name;
   if(c.before)row.insertCell().textContent=c.before[k];
   const val=row.insertCell();
   if(c.before&&c.before[k]!==c.db[k])val.append(create('strong',c.db[k]));
   else val.textContent=c.db[k]
  }
  pane.append(t)
 }else pane.append(create('h3','隔离无效消息'),create('p','该场景未记录订单 SQL 快照。'));
 el('proof').textContent=c.db?'表内仅统计当前订单。发布计数取自 SQL 标记的累计值，不等于实际入队次数。':'失败队列的瞬时数量与全轮清理后的积压分别记录。';
 el('source').textContent=r.path+'/{orders.json, summary.json}';
 el('json').textContent=JSON.stringify({scenario:c,summary:s},null,2);
}
function filters(id,key,title){
 const box=el(id);box.append(new Option(title,''));
 for(const v of [...new Set(components.map(x=>x[key]))].sort())if(v)box.append(new Option(v,v))
}
filters('phase','阶段','所有阶段');filters('method','M4 验证方式','所有验证方式');
const entries=components.slice().sort((a,b)=>Number(b['阶段']==='M4')-Number(a['阶段']==='M4')).map(row=>{
 const d=create('details'),s=create('summary');
 s.append(create('span',row['阶段']),create('b',row['Composer 包']),create('span',row['关键能力']),create('em',row['M4 验证方式']));
 const dl=create('dl');
 for(const [k,v] of Object.entries(row)){
   if(!v||['阶段','Composer 包','关键能力'].includes(k))continue;
   const val=create('dd');
   if(/^https:\/\/(github\.com|hyperf\.wiki)\//.test(v)){
    const a=create('a',k+' ↗');a.href=v;a.target='_blank';a.rel='noopener noreferrer';val.append(a)
   }else val.textContent=v;
   dl.append(create('dt',k),val)
 }
 d.append(s,dl);return {d,row,text:Object.values(row).join(' ').toLowerCase()}
});
function search(){
 const phase=el('phase').value,method=el('method').value,terms=el('query').value.toLowerCase().trim().split(/\s+/);
 const matches=entries.filter(({row,text})=>(!phase||row['阶段']===phase)&&(!method||row['M4 验证方式']===method)&&terms.every(t=>text.includes(t)));
 el('items').replaceChildren(...matches.map(x=>x.d));el('count').textContent=matches.length+' / '+components.length;
 if(!matches.length)el('items').append(create('p','没有匹配结果，请尝试其他关键词或重置条件。','empty'))
}
el('query').oninput=search;el('phase').onchange=search;el('method').onchange=search;
el('reset').onclick=()=>{for(const id of ['query','phase','method'])el(id).value='';search()};
render();search();
</script>
</body></html>
"""


if __name__ == "__main__":
    data = json.dumps(read_data(), ensure_ascii=False, separators=(",", ":"), allow_nan=False)
    # Prevent embedded evidence from closing the inert JSON script element.
    OUTPUT.write_text(PAGE.replace("__M4_DATA__", data.replace("<", r"\u003c")), encoding="utf-8")
    print(OUTPUT.relative_to(ROOT))
