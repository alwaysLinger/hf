"""Offline audit of all 19 variants. No model, upstream module or credential required."""
import csv,json,hashlib,re,sys
from pathlib import Path
from collections import Counter
from statistics import median
r=Path(__file__).resolve().parent
base=Path(sys.argv[1]).resolve() if len(sys.argv)>1 else r
def load(f):return json.loads((base/f).read_text())
def table(f):
 with (base/f).open(encoding='utf-8-sig') as h:return list(csv.DictReader(h))
def match(l):
 return '命中' if l else '无'
def digest(p):return hashlib.sha256(p.read_bytes()).hexdigest()
for l in (r/'freeze.sha256').read_text().splitlines():
 val,p=l.split('  ')
 assert digest(r/p)==val,p
assert digest(r/'holdout/cases.json')=='9647d3ff131cd29573dc08b1223efe4b6008f7da8a1b770dc170b43dcb0c3b2a'
assert digest(r/'holdout/oracle.go.in')=='04565a93deae153164623d00d90ec144f0d362e16db592743e42a53ca4e0be00'
a=load('raw/s1/cases.json')
b=load('raw/static-s2/cases.json')
assert len(a)==11 and len(b)==8
s2={x['id']:x for x in load('holdout/watch.json')['cases']}
s2obs={x['id']:x for x in table('holdout/runtime.csv')}
txs={x['id']:x for x in load('raw/named/tx.json')}
patch={x['case']:x for x in table('s1minimal/reference/comparison.csv')}
assert len(txs)==19 and len(s2obs)==len(s2)==8
rec=load('raw/s1/recovery.json')
assert rec['restored']==rec['original'] and rec['test_files_removed']
rr=load('holdout/watch.json')
assert rr['untouched_after_removal'] and rr['removed'] and rr['files_checked']==286
aliases=['上游原版','正确传递局部别名','事务派生会话','经局部函数正确写入','直接误用连接池','误用连接池别名','从连接池派生会话','经局部函数误传连接池']
def alerts(data,target,kind):
 log=(base/'raw'/('static-'+data)/(kind+'.log')).read_text()
 hits=re.findall(re.escape(target)+r':(\d+):\d+:',log)
 assert len(hits)==len(log.strip().splitlines()) if log.strip() else not hits
 return list(map(int,hits))
def readobs(s):
 return [json.loads(z[7:]) for z in s.splitlines() if z.startswith('G0JSON ')]
out=[]
for name,records,file in [('s1',a,'channel_priority.go'),('s2',b,'application.go')]:
 d='raw/static-'+name
 rg=alerts(name,file,'rg');tx=alerts(name,file,'tx')
 ranges=load(d+'/ranges.json')
 assert set(ranges)=={x['id'] for x in records}
 assert (base/d/'vet.log').read_text()==''
 for x in records:
  k=x['id'];lo,hi=ranges[k]
  nth=int(k.split('-')[-1]);is1=name=='s1'
  faulty=x['truth']=='fault' if is1 else bool(int(s2obs[k]['contract_exit']))
  extra=x if is1 else s2[k]
  assert x['sha']==txs[k]['sha']==extra['sha']
  if not is1:
   assert s2obs[k]['source_sha256']==x['sha']
   evidence='holdout/watch.json'
   assert extra['observer_on']['exit']==extra['observer_off']['exit']==int(faulty)
   assert extra['identical_to_runtime']=='yes' and int(s2obs[k]['normal_rows'])==1
   facts='正常提交 1 条，强制回滚后 '+s2obs[k]['rollback_rows']+' 条'
  else:
   evidence='raw/s1/'+k+'.oracle.log'
   off=readobs((base/evidence).read_text())
   on=readobs((base/evidence.replace('.oracle.','.watch.')).read_text())
   assert len(off)==15 and off==on and off[:5]==off[5:10]==off[10:]
   assert (any(z['pass'] is False for z in off))==faulty
   obs={z['case']:z for z in off[:5]}
   s=obs['callback_failure']['state']
   facts='回滚后渠道3 / 路由a / 路由b = '+ '/'.join(str(n) for n in (s['channels']['3'],s['abilities']['3/a/m'],s['abilities']['3/b/m']))
   facts+='。预览 / 提交 / 重放 / 故障的同步任务数 = '+'/'.join(str(obs[m].get('state',{}).get('all_tasks','未执行')) for m in ('preview','apply','replay','callback_failure'))
   if x['differences']:facts+='。不符合预期的场景 '+x['differences']
  assert (extra['blackbox']=='failed')==faulty
  orig=x['upstream']
  if orig=='timeout':
   log=(base/('raw/s1' if is1 else d)/(k+'.official.log')).read_text()
   assert 'test timed out after 5s' in log and 'database/sql.(*DB).conn(' in log
  t=len(txs[k]['hits']);g=sum(lo<=n<=hi for n in rg)
  assert t==sum(lo<=n<=hi for n in tx),(k,t,lo,hi)
  w=extra['watch']=='alert'
  base_hit=bool(t or g or orig!='pass')
  p=patch.get(k)
  if p:assert p['match']=='True' and p['sha256']==x['sha'] and p['missing_table_warnings']=='0'
  minimal=bool(p and p['exit']!='0')
  add=faulty and not base_hit
  out.append({'样例':k,'项目':'New API' if is1 else 'Gotify','组别':'调参' if is1 else '冻结留出','样本性质':'人工故障' if faulty else ('原版' if nth==0 else '等价改写'),'改动':x['note'] if is1 else aliases[nth],'原项目选定测试':{'pass':'通过','failed':'断言失败','timeout':'5 秒超时'}[orig],'go vet':'无','Ruleguard':match(g),'txbypass':match(t),'txbypass诊断条数':t,'通用观察器':match(w),'专属契约':match(faulty),'项目小补丁':match(minimal) if p else '未测','基线出现失败信号':'是' if base_hit else '否','通用观察器新增检出':int(w and add),'专属契约新增检出':int(add),'专属契约相对基线和补丁新增检出':int(add and not minimal),'落库与副作用':facts,'证据':evidence,'源码SHA256':x['sha']})
 assert sum(y['txbypass诊断条数'] for y in out if y['样例'].lower().startswith(name))==len(tx)
 assert sum(y['Ruleguard']=='命中' for y in out if y['样例'].lower().startswith(name))==len(rg)
for name in ['New API','Gotify']:
 sub=[x for x in out if x['项目']==name]
 print(name,len(sub),dict(Counter(x['原项目选定测试'] for x in sub)))
 for field in ['Ruleguard','txbypass','通用观察器','专属契约','项目小补丁']:
  print(field,'detected',sum(y[field]=='命中' and y['样本性质']=='人工故障' for y in sub),'false positive',sum(y[field]=='命中' and y['样本性质']!='人工故障' for y in sub))
print('New shared signal',sum(y['通用观察器新增检出'] for y in out),'new contract',sum(y['专属契约新增检出'] for y in out))
with (base/'matrix.csv').open('w',encoding='utf-8-sig',newline='') as f:
 w=csv.DictWriter(f,fieldnames=list(out[0]))
 w.writeheader();w.writerows(out)
