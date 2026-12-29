"""Live cross-language broker probe. Manages only processes it starts."""
import contextlib,json,os,pathlib,queue,sqlite3,subprocess as sp,sys,tempfile,threading,time
from pathlib import Path
if not __debug__:raise ValueError("assertions required")
binary=Path(sys.argv[1]).resolve()
out=Path(sys.argv[2]).resolve()
out.mkdir()
go=[str(binary)]
php=[os.environ["HYPERF_PHP_HOME"]+"/bin/php","-d","swoole.use_shortname=Off","-d","display_errors=stderr","reference.php"]
def save(name,obj):
 (out/(name+".json")).write_text(json.dumps(obj,indent=2,ensure_ascii=False)+"\n")
def args(side,*v):return (go if side=="go" else php)+list(map(str,v))
def run(side,*v,data=None):
 proc=sp.run(args(side,*v),input=(json.dumps(data,ensure_ascii=False) if data!=None else ""),text=True,capture_output=True,timeout=30)
 if proc.returncode or proc.stderr:raise RuntimeError(side,v,proc.returncode,proc.stdout,proc.stderr[-1600:])
 return [json.loads(x) for x in proc.stdout.splitlines()]
def one(*v):
 d=run("go",*v)
 assert len(d)==1,d
 return d[0]
def offset(t,g,p=0):return one("offset",t,g,p)["committed"]
def empty(t,g):
 t0=time.monotonic()
 while time.monotonic()-t0<12:
  x=one("describe",t,g)
  if x["members"]==0 and x["state"]=="Empty":return x
  time.sleep(.25)
 raise AssertionError(("not empty",t,g,x))
def create(t,n=1):one("create",t,n)
def sample(tag,i,p=0):
 return dict(v=1,event_id=tag+"-"+str(p)+"-"+str(i),type="order.paid",order_id=str(9007199254740993+p*100),partition=p,version=i,amount="1234567890123456.7890",attrs={},note=None,city="深圳")
def verify_record(x,t,r):
 assert x["key"]==r["order_id"] and x["topic"]==t and x["partition"]==r["partition"] and json.dumps(x["body"],sort_keys=True)==json.dumps(r,sort_keys=True),x
def send(w,t,items):
 x=run(w,"send",t,data=items)
 assert len(x)==len(items)
 for a,r in zip(x,items):verify_record(a,t,r)
 return x
def interop():
 both={}
 for source,dest in [("php","go"),("go","php")]:
  t="m4.from."+source;g=t+".reader";create(t,2)
  items=[sample(source,i,p) for i in [1,2,3] for p in [0,1]]
  written=send(source,t,items)
  x=run(dest,"consume",t,g,6)
  assert len(x)==6
  offsets=[]
  for p in (0,1):
   a=[r for r in x if r["partition"]==p]
   assert len(a)==3
   for i,r in enumerate(a):verify_record(r,t,sample(source,i+1,p))
   offsets.append(offset(t,g,p))
  assert offsets==[3,3],offsets
  both[source+"_to_"+dest]=dict(sent=written,received=x,committed=offsets)
  save("interop",both)
  print("wire",source,"to",dest,offsets,flush=True)
@contextlib.contextmanager
def worker(side,*v):
 p=sp.Popen(args(side,*v),stdin=sp.DEVNULL,stdout=sp.PIPE,stderr=sp.PIPE,text=True)
 q=queue.Queue()
 def listen():
  for x in p.stdout:q.put(x)
  q.put(None)
 thread=threading.Thread(target=listen,daemon=True);thread.start()
 def get():
  raw=q.get(timeout=15)
  if raw is None:raise RuntimeError(side,v,p.stderr.read()[-1800:])
  return json.loads(raw)
 try:yield p,get
 finally:
  if p.poll() is None:p.kill()
  p.wait(timeout=6);thread.join(timeout=2)
  err=p.stderr.read()
  if err:raise RuntimeError('worker stderr',err[-1800:])
def routing():
 items=[dict(v=1,type="order.paid",event_id="h-"+str(i),order_id=str(9007199254740993+i)) for i in range(24)]
 actual={}
 for side,method,label in [("php","send","php"),("go","automatic","go_default"),("go","aligned","go_aligned")]:
  t="m4.route."+label
  create(t,4)
  run(side,method,t,data=items)
  records=run("go","consume",t,t+".read",len(items))
  assert sorted((r["body"] for r in records),key=lambda x:x["order_id"])==items
  actual[label]={r["key"]:r["partition"] for r in records}
  assert len(actual[label])==len(items)
 rows=[{"order_id":r["order_id"],**{k:actual[k][r["order_id"]] for k in actual}} for r in items]
 diffs=sum(r["php"]!=r["go_default"] for r in rows)
 aligned=sum(r["php"]==r["go_aligned"] for r in rows)
 assert diffs>0 and aligned==len(items)
 save("routing",dict(partitions=4,total=len(items),different_default=diffs,aligned=aligned,examples=rows))
 print("routing",diffs,"differences before,",aligned,"matched after",flush=True)
 return diffs
def crash():
 results={}
 for side,nextside in [("php","go"),("go","php")]:
  tag="hold."+side
  t="m4."+tag;g=t+".cg";create(t)
  records=[sample(tag,i) for i in (1,2,3)]
  send(nextside,t,records)
  with tempfile.TemporaryDirectory() as tmp:
   db=sqlite3.connect(tmp+"/effects.db")
   db.execute("create table effects (event text primary key, version integer)")
   def apply(r):
    with db:
     a=db.execute("insert or ignore into effects values (?,?)",(r["body"]["event_id"],r["body"]["version"]))
     return a.rowcount
   with worker(side,"consume",t,g,2,"hold") as (p,get):
    first=get();second=get()
    for i,x in enumerate([first,second]):verify_record(x,t,records[i]);assert apply(x)==1
    before=offset(t,g);assert before==1,before
    live=one("describe",t,g)
    assert live["members"]==1
    mix=one("mix",t,g) if side=="php" else None
    if mix:assert mix["code"]==23,mix
    p.kill();p.wait(timeout=4);assert p.returncode==-9
   db.close()
   vacancy=empty(t,g)
   pending=offset(t,g);assert pending==1
   db=sqlite3.connect(tmp+"/effects.db")
   replay=run(nextside,"consume",t,g,2)
   assert len(replay)==2
   for i,x in enumerate(replay):verify_record(x,t,records[i+1])
   changed=[apply(x) for x in replay]
   values=[r[0] for r in db.execute("select version from effects order by version")]
   db.close()
   final=offset(t,g)
   assert changed==[0,1] and values==[1,2,3] and final==3
   results[side+"_to_"+nextside]=dict(before=[first,second],committed_before_kill=before,group=live,mixed_join=mix,signal="SIGKILL",return_code=p.returncode,after_expiry=vacancy,committed_before_restart=pending,replay=replay,insert_counts=changed,stored_versions=values,committed_after_restart=final)
   save("crash",results)
   print("recovery",side,nextside,changed,final,flush=True)
def requeue():
 t="m4.requeue";g=t+".cg";create(t)
 r=sample("rq",1)
 send("go",t,[r])
 x=run("php","consume",t,g,1,"requeue")
 verify_record(x[0],t,r)
 c=offset(t,g)
 empty(t,g)
 rows=run("go","consume",t,g,2)
 final=offset(t,g)
 save("requeue",dict(before=x,committed=c,replay=rows,committed_after=final))
 assert c is None and final==2 and [x["offset"] for x in rows]==[0,1]
 for a in rows:verify_record(a,t,r)
 print("REQUEUE",c,final,flush=True)
def balance():
 t="m4.balance";g=t+".cg";create(t,2)
 seq=[]
 def wait(get,k,n):
  for _ in range(5):
   x=get();seq.append(dict(client=k,**x))
   if "assigned" in x and len(x["assigned"])==n:return sorted(x["assigned"])
  raise AssertionError(seq)
 with worker("go","watch",t,g) as (p,get):
  a=wait(get,"A",2);assert a==[0,1]
  with worker("go","watch",t,g) as (p2,get2):
   a=wait(get,"A",1);b=wait(get2,"B",1);assert sorted(a+b)==[0,1]
   combined=one("describe",t,g)
   assert combined["members"]==2
   send("php",t,[sample("balance",1,i) for i in (0,1)])
   x,y=get(),get2()
   verify_record(x,t,sample("balance",1,a[0]));verify_record(y,t,sample("balance",1,b[0]))
   start=time.monotonic()
   while [offset(t,g,i) for i in [0,1]]!=[1,1]:
    if time.monotonic()-start>3:raise AssertionError("commit")
   p2.kill();p2.wait(timeout=5)
  after=wait(get,"A",2);assert after==[0,1]
  final=one("describe",t,g);assert final["members"]==1
  send("php",t,[sample("balance",2,i) for i in (0,1)])
  last=[get(),get()]
  assert sorted(r["partition"] for r in last)==[0,1]
  for r in last:verify_record(r,t,sample("balance",2,r["partition"]))
  start=time.monotonic()
  while [offset(t,g,i) for i in [0,1]]!=[2,2]:
   if time.monotonic()-start>3:raise AssertionError("commit")
 save("balance",dict(events=seq,two_members=combined,pair=[x,y],after_kill=final,last=last,committed=[2,2]))
 print("balance passed",flush=True)
if __name__=='__main__':
 server_log=Path(os.environ["KAFKA_TEST_LOG"]).read_text()
 version=[x.split("INFO ",1)[-1] for x in server_log.splitlines() if "INFO Kafka version:" in x or "INFO Kafka commitId:" in x]
 assert any("3.9.1" in x for x in version),version
 save("broker",version)
 interop()
 mismatch=routing()
 crash()
 requeue()
 balance()
 save("summary",dict(kafka="3.9.1",mode="KRaft single broker",producer="Hyperf 3.2.9 Producer + Go franz-go",consumer="Hyperf 3.2.9 ConsumerManager process.handle + Go franz-go",wire_each_direction=6,partitions=2,key_samples=24,mismatch_default=mismatch,mismatch_adapter=0,cross_recovery=2,mixed_join_error=23,requeue_deliveries=2,go_group_members=[1,2,1],ok=True))

