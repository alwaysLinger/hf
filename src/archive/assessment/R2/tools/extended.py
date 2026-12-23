"""Repeat the submit flow with longer windows and a per-process address space ceiling."""
import resource
from bench import *
if __name__=='__main__':
 ap=argparse.ArgumentParser()
 ap.add_argument('--out',type=Path,required=True)
 ap.add_argument('--seconds',type=int,default=8)
 ap.add_argument('--rounds',type=int,default=3)
 args=ap.parse_args()
 os.chdir(ROOT)
 limit=2*1024**3
 resource.setrlimit(resource.RLIMIT_AS,(limit,limit))
 modes=['php','manual','generated']
 meta=dict(server_cpu=CPUS[0],client_cpu=CPUS[min(1,len(CPUS)-1)],ticks_per_second=TICK,rounds=args.rounds,seconds=args.seconds,modes=modes,workers=4,per_process_rlimit_as_bytes=limit,
  exploratory_budget=dict(submit_us=10000,delivery_us=20000,error_rate=.001,unacked_end=0))
 out=args.out.resolve();out.mkdir(exist_ok=True,parents=True)
 (out/'environment.json').write_text(json.dumps(meta,indent=2)+'\n')
 with (out/'runs.csv').open('w',newline='') as f:
  w=None
  for r in range(args.rounds):
   for k,rate in enumerate([200,0]):
    arms=modes[::-1]; step=(r+k)%3
    for mode in arms[step:]+arms[:step]:
     row=run(mode,'submit',rate,r+1,args.seconds,out,4)
     if w is None:w=csv.DictWriter(f,fieldnames=list(row));w.writeheader()
     w.writerow(row);f.flush()
     print(r+1,mode,rate,row['qps'],row['errors'],row['p99_us'],row['e2e_p99_us'],row['cpu_pct'],row['rss_mib'],flush=True)
