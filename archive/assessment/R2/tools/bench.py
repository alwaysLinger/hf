"""Rotate arms, warm each process, save raw client data, Linux counters & SQLite delivery times."""
from lab import *
import argparse, math, csv, gzip, statistics as stats
from collections import Counter
from itertools import permutations
def pct(seq,p):
 if not seq:return 0
 return sorted(seq)[max(0,math.ceil(p*len(seq)/100)-1)]
def run(mode,kind,rate,seq,seconds,out,workers):
 name=f'{seq:02d}_{mode}_{kind}_{rate or "closed"}'
 raw=out/'raw';raw.mkdir(exist_ok=True,parents=True)
 with tempfile.TemporaryDirectory(dir=out) as td:
  db=Path(td)/'bench.db';log=Path(td)/'app.log'
  with server(mode,db,log) as (base,p):
   cmd=prefix(CPUS[min(1,len(CPUS)-1)])+['bin/load','-base',base,'-kind',kind,'-workers',str(workers)]
   env={**os.environ,'GOMAXPROCS':'1'}
   w=json.loads(sp.check_output(cmd+['-prefix','w','-duration','600ms','-rate',str(1000 if kind=='ping' else 200)],env=env))
   assert w['bad']==0,w
   before=resources(p)
   data=raw/(name+'.csv.gz')
   q=sp.Popen(cmd+['-rate',str(rate),'-duration',str(seconds)+'s','-out',str(data)],stdout=sp.PIPE,env=env)
   samples=[]
   while q.poll() is None:
    samples.append((time.time_ns()//1000,*resources(p)));time.sleep(.10)
   after=resources(p)
   rec=json.loads(q.stdout.read())
   assert q.wait()==0
   samples.append((time.time_ns()//1000,*after))
   with (raw/(name+'_resources.csv')).open('w',newline='') as f:
    cw=csv.writer(f);cw.writerow(('timestamp_us','cpu_ticks','rss_kib','pss_kib','processes'));cw.writerows(samples)
   # Exclude post-collection idle RSS samples when possible.
   rss=[x[2] for x in samples if rec['start_us']<=x[0]<=rec['start_us']+rec['seconds']*1e6] or [after[1]]
   with gzip.open(data,'rt') as f:
    obs=[tuple(map(int,t)) for t in list(csv.reader(f))[1:]]
   lat=[t[3] for t in obs if t[4]==200]
   sched=[t[2]+t[3] for t in obs if t[4]==200]
   consume=[t[5] for t in obs if t[6]==200]
   assert len(obs)==rec['count']
   sent={t[0]:t[1] for t in obs}
   e2e=[];events=[];tail=0
   if kind=='submit':
    with sqlite3.connect(db) as c:
     rows=c.execute("""SELECT l.id,l.created_us,n.delivered_us,o.done,o.attempts FROM leads l
                       LEFT JOIN outbox o USING(tenant,id) LEFT JOIN notifications n USING(tenant,id)
                       WHERE l.id GLOB 'm*'""").fetchall()
    with gzip.open(raw/(name+'_db.csv.gz'),'wt',newline='') as f:
     cw=csv.writer(f);cw.writerow(('id','created_us','delivered_us','done','attempts'));cw.writerows(rows)
    for i,created,delivered,done,att in rows:
     events.append((created,1))
     if delivered is not None:
      e2e.append(delivered-sent[int(i[1:])]);events.append((delivered,-1))
     if done!=1:tail+=1
    if rec['bad']==0:assert len(e2e)==len(obs) and tail==0 and min(e2e)>=0 and all(r[4]==1 for r in rows)
   active=peak=0
   for _,delta in sorted(events): active+=delta;peak=max(peak,active)
   # Sum of process utime+stime. The bounded group is single-process in this lab.
   cpu=(after[0]-before[0])/TICK
   dur=rec['seconds']
   res=dict(round=seq,mode=mode,kind=kind,target=rate,workers=workers,warm=w['count'],seconds=dur,requests=len(obs),errors=rec['bad'],
    qps=round((len(obs)-rec['bad'])/dur,2),p50_us=pct(lat,50),p95_us=pct(lat,95),p99_us=pct(lat,99),
    scheduled_p99_us=pct(sched,99),dispatch_lag_p99_us=pct([t[2] for t in obs],99),
    consume_p99_us=pct(consume,99),e2e_p50_us=pct(e2e,50),e2e_p95_us=pct(e2e,95),e2e_p99_us=pct(e2e,99),
    delivered=len(e2e),peak_undelivered=peak,unacked_end=tail,
    cpu_pct=round(100*cpu/dur,2),cpu_us_per_op=round(cpu*1e6/max(1,len(obs)-rec['bad']),2),rss_mib=round(stats.median(rss)/1024,2),peak_rss_mib=round(max(rss)/1024,2),procs=after[3])
   return res
if __name__=='__main__':
 ap=argparse.ArgumentParser()
 ap.add_argument('--rounds',type=int,default=3)
 ap.add_argument('--seconds',type=float,default=3)
 ap.add_argument('--modes',default='php,manual,generated')
 ap.add_argument('--out',type=Path,default=RESULTS/'bench')
 ap.add_argument('--workers',type=int,default=4)
 args=ap.parse_args()
 os.chdir(ROOT)
 out=args.out.resolve();out.mkdir(exist_ok=True,parents=True)
 modes=args.modes.split(',')
 meta=dict(server_cpu=CPUS[0],client_cpu=CPUS[min(1,len(CPUS)-1)],ticks_per_second=TICK,rounds=args.rounds,seconds=args.seconds,modes=modes,workers=args.workers)
 (out/'environment.json').write_text(json.dumps(meta,indent=2)+'\n')
 with (out/'runs.csv').open('w',newline='') as f:
  w=None
  for r in range(args.rounds):
   for k,(kind,rate) in enumerate([('ping',1000),('submit',200),('ping',0),('submit',0)]):
    # Latin square by workload. Reverse direction for the next three repetitions.
    group=modes if (r//len(modes))%2==0 else modes[::-1]
    step=(r+k)%len(modes)
    for mode in group[step:]+group[:step]:
     row=run(mode,kind,rate,r+1,args.seconds,out,args.workers)
     if w is None:w=csv.DictWriter(f,fieldnames=list(row));w.writeheader()
     w.writerow(row);f.flush()
     print(r+1,mode,kind,rate,row['qps'],row['errors'],row['p99_us'],row['e2e_p99_us'],row['cpu_pct'],row['rss_mib'],flush=True)
