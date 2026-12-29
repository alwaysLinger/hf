"""Offline verification from per-request records. No server dependencies."""
from pathlib import Path
from statistics import median as med
from collections import Counter
import argparse, csv, gzip, math, json
from bench import pct
root=Path(__file__).resolve().parents[1]
modes={'php':'A · PHP Hyperf','manual':'B · GoFrame 手写','generated':'C · GoFrame 生成'}
def verify(base,d):
 fn=f"{d['round']:02}_{d['mode']}_{d['kind']}_{d['target'] or 'closed'}"
 with gzip.open(base/'raw'/(fn+'.csv.gz'),'rt') as f:
  data=[tuple(map(int,line)) for line in list(csv.reader(f))[1:]]
 iswrite=d['kind']=='submit'
 assert len(data)==d['requests'] and len({s[0] for s in data})==len(data)
 ok={s[0]:s for s in data if s[4]==200 and (not iswrite or s[6]==200)}
 assert len(data)-len(ok)==d['errors']
 assert abs(len(ok)/d['seconds']-d['qps'])<.006
 for n in [50,95,99]:
  assert pct([s[3] for s in data if s[4]==200],n)==d['p%d_us'%n]
 assert pct([s[2]+s[3] for s in data if s[4]==200],99)==d['scheduled_p99_us']
 assert pct([s[2] for s in data],99)==d['dispatch_lag_p99_us']
 assert pct([s[5] for s in data if s[6]==200],99)==d['consume_p99_us']
 with open(base/'raw'/(fn+'_resources.csv')) as f:
  rr=list(csv.DictReader(f))
 assert len(rr)>2 and all(int(r['processes'])==1 for r in rr)
 if not iswrite:return
 with gzip.open(base/'raw'/(fn+'_db.csv.gz'),'rt') as f:
  events=list(csv.DictReader(f))
 assert len(events)==len(ok)==d['delivered'] and d['unacked_end']==0
 assert all(x['done']=='1' and x['attempts']=='1' for x in events)
 sent={s[0]:s[1] for s in data}
 deliv={int(e['id'][1:]):int(e['delivered_us']) for e in events}
 assert set(deliv)==set(ok)
 lat={k:v-sent[k] for k,v in deliv.items()}
 assert min(lat.values())>=0
 for n in [50,95,99]:
  assert pct(list(lat.values()),n)==d['e2e_p%d_us'%n]
 edges=[(int(e[k]),v) for e in events for k,v in [('created_us',1),('delivered_us',-1)]]
 peak=cur=0
 for _,v in sorted(edges):cur+=v;peak=max(cur,peak)
 assert peak==d['peak_undelivered'] and cur==0
 d['on_time']=sum(s[3]<=10000 and lat[k]<=20000 for k,s in ok.items())
 d['goodput']=round(d['on_time']/d['seconds'],2)
 d['gate']=int(d['errors']/d['requests']<=.001 and d['p99_us']<=10000 and d['e2e_p99_us']<=20000 and d['unacked_end']==0)
def main():
 ap=argparse.ArgumentParser()
 ap.add_argument('--base',type=Path,default=root/'results')
 ap.add_argument('--out',type=Path,required=True)
 a=ap.parse_args();a.out.mkdir(exist_ok=True,parents=True)
 rows=[];groups=[]
 for name in ['bench','extended']:
  base=a.base/name
  meta=json.loads((base/'environment.json').read_text())
  with open(base/'runs.csv') as f:
   for line in csv.DictReader(f):
    d={k:(v if k in ('mode','kind') else float(v) if '.' in v else int(v)) for k,v in line.items()}
    d.update(series=name,window=meta['seconds']);verify(base,d);rows.append(d)
  for kind,target in ([('ping',1000),('ping',0)] if name=='bench' else [])+[('submit',200),('submit',0)]:
   for mode,label in modes.items():
    g=[r for r in rows if (r['series'],r['kind'],r['target'],r['mode'])==(name,kind,target,mode)]
    assert sorted(x['round'] for x in g)==list(range(1,meta['rounds']+1))
    def val(k):return [x[k] for x in g]
    def m(k):return med(val(k))
    item={'实验组':label,'窗口秒':meta['seconds'],'接口':kind,'负载':str(target)+'/s' if target else '4 并发闭环','次数':len(g),'操作数合计':sum(val('requests')),'错误合计':sum(val('errors')),'错误率%':100*sum(val('errors'))/sum(val('requests')),'吞吐中位':m('qps'),'吞吐最小':min(val('qps')),'吞吐最大':max(val('qps')),'P50毫秒':m('p50_us')/1000,'P95毫秒':m('p95_us')/1000,'P99毫秒':m('p99_us')/1000,'P99最小毫秒':min(val('p99_us'))/1000,'P99最大毫秒':max(val('p99_us'))/1000,'计划时点起P99毫秒':m('scheduled_p99_us')/1000,'发起滞后P99毫秒':m('dispatch_lag_p99_us')/1000,'单核CPU%':m('cpu_pct'),'CPU微秒每操作':m('cpu_us_per_op'),'RSS_MiB':m('rss_mib'),'最大采样RSS_MiB':max(val('peak_rss_mib'))}
    if kind=='submit':
     item.update({'消费接口P99毫秒':m('consume_p99_us')/1000,'通知P50毫秒':m('e2e_p50_us')/1000,'通知P95毫秒':m('e2e_p95_us')/1000,'通知P99毫秒':m('e2e_p99_us')/1000,'通知总数':sum(val('delivered')),'峰值未通知最大值':max(val('peak_undelivered')),'末尾待确认合计':sum(val('unacked_end')),'双时限内每秒中位':m('goodput'),'双P99达标轮数':sum(val('gate'))})
    groups.append(item)
    print(' | '.join(str(item.get(k,'—')) for k in ['窗口秒','接口','负载','实验组','吞吐中位','吞吐最小','吞吐最大','P50毫秒','P95毫秒','P99毫秒','计划时点起P99毫秒','通知P99毫秒','单核CPU%','RSS_MiB','双时限内每秒中位','双P99达标轮数']))
 with (a.out/'summary.csv').open('w',newline='',encoding='utf-8-sig') as f:
  w=csv.DictWriter(f,fieldnames=list(groups[-1]));w.writeheader();w.writerows(groups)
 (a.out/'verified.json').write_text(json.dumps(rows,ensure_ascii=False,indent=2)+'\n')
 print('runs',len(rows),'operations',sum(x['requests'] for x in rows),'notifications',sum(x['delivered'] for x in rows),'errors',sum(x['errors'] for x in rows))
if __name__=='__main__':main()
