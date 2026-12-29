"""Real HTTP, SQL, Redis and process boundaries. Run from the repository root on a fresh lab."""
from compare import *
import select
php=[os.environ['HYPERF_PHP_HOME']+"/bin/php","-d","swoole.use_shortname=Off","-d","display_errors=stderr","php/queue.php"]
q={"go":[str(B/"m4")],"php":php}
prefix="m4:{orders}:"
def sql(stmt):
 return sp.check_output(["mysql","--no-defaults","-N","-B","-h127.0.0.1","-um3","-P"+str(port),"m3test","-e",stmt],text=True,env={**os.environ,"MYSQL_PWD":"m3test"},timeout=12).strip()
def red(*cmd):
 return sp.check_output(["redis-cli","--raw","-p","16379",*map(str,cmd)],text=True,timeout=6).strip()
def stats():
 return {k:int(red(op,prefix+k)) for k,op in zip(["waiting","reserved","delayed","timeout","failed"],["llen","zcard","zcard","llen","llen"])}
def empty():eq(sum(stats().values()),0,"pending")
def execute(side,*args,mode="",stdin=None):
 p=sp.run(q[side]+list(args),env={**os.environ,"M4_HANDLE":mode},input=json.dumps(stdin),capture_output=True,text=True,timeout=16)
 if p.returncode or p.stderr:raise RuntimeError((side,args,p.returncode,p.stderr[-1200:],p.stdout[-300:]))
 return json.loads(p.stdout)
def cut(side,step,*args,term=False):
 p=sp.Popen(q[side]+list(args),env={**os.environ,"M4_PAUSE":step},stdout=sp.PIPE,stderr=sp.PIPE,text=True)
 try:
  if not select.select([p.stdout],[],[],8)[0]:raise AssertionError("checkpoint not reached: "+step)
  line=p.stdout.readline()
  if not line:raise RuntimeError(p.stderr.read()[-1200:])
  eq(json.loads(line),{"checkpoint":step},step)
  if term:p.terminate()
  else:p.kill()
  outp,err=p.communicate(timeout=7);eq(p.returncode,0 if term else -9,"exit")
  if err:raise AssertionError(err)
  return dict(side=side,step=step,exit=p.returncode,trace=[json.loads(v) for v in outp.splitlines()])
 finally:
  if p.poll() is None:p.kill();p.wait()
def row(n):
 n=int(n);values=sql(f"SELECT (SELECT count(*) FROM m3_orders WHERE id={n}), (SELECT count(*) FROM m4_outbox WHERE order_id={n}), (SELECT coalesce(sum(published),0) FROM m4_outbox WHERE order_id={n}), (SELECT count(*) FROM m4_inbox WHERE order_id={n}), (SELECT coalesce(max(version),0) FROM m4_projection WHERE order_id={n}),(SELECT coalesce(sum(effects),0) FROM m4_projection WHERE order_id={n})")
 return dict(zip(["orders","events","published","inbox","version","effects"],map(int,values.split())))
def event(n,version=1):return f"order:{n}:{version}"
def create(w,n):
 r=post(w,rec(n,"m4",note="跨语言订单"));eq(r["status"],201,"http")
 eq(list(row(n).values()),[1,1,0,0,0,0],"committed");return r
def once(n):
 x=row(n);eq([x["orders"],x["events"],x["inbox"],x["version"],x["effects"]],[1,1,1,1,1],"one durable effect");return x
def relay(w,n,version=1):
 eq(execute(w,"relay",event(n,version)),"published","relay")
def finish(w,n,expect="applied"):
 eq(execute(w,"one"),expect,("consume",w,n));return once(n)
logs=[]
def record(name,**fields):
 logs.append(dict(case=name,**fields));save("orders",logs);print(name,flush=True)
def due(kind):
 # Bounded virtual expiry for tests not explicitly checking the wall clock.
 ids=red("zrange",prefix+kind,0,-1).splitlines()
 assert ids
 for member in ids:red("zadd",prefix+kind,1,member)
def main():
 env=run("go","init");env.update(run("php","versions"))
 env["redis"]=red("info","server").split("redis_version:")[1].splitlines()[0]
 save("environment",env)
 native=execute("php","native");eq(native["json"],False,"native wire")
 save("native",native)
 eq(native["same_payload"],dict(same=True,acks=[True,False]),"native equal body")
 for mode,states in {"fail":["delayed","delayed","failed"],"retry":["delayed","delayed",None],"requeue":[None]}.items():
  expected=[{k:int(k==st) for k in ("waiting","delayed","failed","timeout")} for st in states]
  eq([x["info"] for x in native["return_modes"][mode]["results"]],expected,mode)
 eq(native['return_modes']['requeue']['results'][0]['job'],'failed:TypeError','native requeue')
 empty()
 for j,w in enumerate(("php","go")):
  r=post(w,rec(6500+j,"m4"),"before");eq(r["status"],409,"rollback")
  eq(list(row(6500+j).values()),[0]*6,"rollback leak")
  record(w+"_rollback",response=r,db=row(6500+j))
  n=9007199254741003+j;h=create(w,n)
  again=post(peer(w),rec(n,"m4",note="跨语言订单"));eq(again["status"],200,"same ID")
  relay(w,n)
  raw=json.loads(red("lindex",prefix+"waiting",-1))
  eq([raw["order_id"],raw["amount"],raw["note"]],[str(n),"1234567890123456.7890","跨语言订单"],"wire")
  record(w+"_to_"+peer(w),http=h,replay=again,envelope=raw,db=finish(peer(w),n))
  empty()
  for i,step in enumerate(["before_push","after_push"]):
   n=6600+j*10+i;create(w,n)
   killed=cut(w,step,"relay",event(n))
   pre=stats();before=row(n)
   eq(before["published"],0,"unsent");eq(pre["waiting"],i,step)
   relay(peer(w),n)
   statuses=[execute(w,"one") for _ in range(1+i)]
   eq(statuses,["applied","duplicate"][:1+i],"relay crash")
   record(w+"_"+step,kill=killed,before=before,queue=pre,outcomes=statuses,db=once(n));empty()
  for i,step in enumerate(["reserved","after_inbox","before_ack"]):
   n=6700+j*10+i;create(peer(w),n);relay(peer(w),n)
   killed=cut(w,step,"one")
   state=stats();before=row(n)
   eq([state["reserved"],before["effects"],before["inbox"]],[1,int(i==2),int(i==2)],"consumer crash")
   if i==0 and j==0:
    # Let a real reservation expire, then let the pinned PHP driver move it.
    time.sleep(3.15);eq(execute("php","one"),"empty","timeout not requeued")
   else:
    due("reserved");execute("go","tick")
   eq(stats()["timeout"],1,"timeout")
   eq(execute(peer(w),"reload","timeout"),1,"reloaded")
   result=execute(peer(w),"one")
   eq(result,"duplicate" if i==2 else "applied","consumer recovery")
   record(w+"_"+step,kill=killed,before=before,queue=state,expiry="real" if i==j==0 else "score",recovered=result,db=once(n));empty()
 n=6800;create("php",n);relay("php",n)
 k=cut("php","pop_gap","one");empty();before=row(n)
 eq([before["published"],before["inbox"]],[1,0],"gap")
 eq(execute("go","repair",event(n)),"published","manual outbox reconcile")
 record("php_pop_gap",kill=k,before=before,all_queues=0,repair="operator replay",db=finish("go",n))
 n=6801;create("go",n);relay("go",n)
 old=execute("go","reserve");due("reserved");execute("go","tick");execute("go","reload","timeout")
 newer=execute("go","reserve");assert old!=newer
 eq(execute("go","ack",stdin=old),"rejected","late ack")
 eq(stats()["reserved"],1,"fenced")
 due("reserved");execute("go","tick");execute("go","reload","timeout")
 record("go_late_ack",rejected=True,db=finish("php",n))
 n=6810;create("php",n)
 sql(f"INSERT INTO m4_outbox(event_id,order_id,tenant,version,amount,note) VALUES('order:{n}:2',{n},'m4',2,20,NULL),('order:{n}:3',{n},'m4',3,30,NULL)")
 for v in [3,1,2]:relay("php" if v%2 else "go",n,v)
 results=[execute(w,"one") for w in ("go","php","go")]
 eq(results,["applied","stale","stale"],"order")
 eq(list(row(n).values()),[1,3,3,3,3,1],"latest version");eq(sql(f"SELECT amount FROM m4_projection WHERE order_id={n}"),"30.0000","amount")
 record("out_of_order",received=[3,1,2],results=results,db=row(n))
 n=6820;create("php",n)
 eq(execute("php","relay",event(n),"2"),"published","delayed")
 eq(stats()["delayed"],1,"not ready")
 eq(execute("go","one"),"empty","too early")
 time.sleep(2.1);record("real_delay",seconds=2,db=finish("go",n))
 for j,w in enumerate(["go","php"]):
  n=6830+j;create(w,n);relay(w,n);seq=[]
  for i in range(3):
   if i:due("delayed")
   st=execute(w,"one","fail",mode="fail")
   obs=stats();target="delayed" if i<2 else "failed";eq(obs[target],1,"retry state")
   if i<2:eq(json.loads(red("zrange",prefix+"delayed",0,0))["attempts"],i+1,"retry number")
   seq.append(dict(action=st,queue=obs))
   if i==0:
    red("zadd",prefix+"delayed",int(time.time())+120,red("zrange",prefix+"delayed",0,0))
    create("go",n+100);relay("go",n+100)
    # Confirm a poisoned job does not prevent processing an unrelated one.
    finish("go",n+100)
  eq(execute(peer(w),"reload","failed"),1,"reload")
  record(w+"_retry",observations=seq,other_job=once(n+100),db=finish(peer(w),n));empty()
 for j,mode in enumerate(["drop","retry","requeue"]):
  n=6850+j;create("php",n);relay("php",n)
  seq=[]
  for i in range(3 if mode=="retry" else 1):
   if i:due("delayed")
   res=execute("php","one",mode=mode);seq.append([res,stats()])
  if mode=="requeue":eq(seq[-1][0],"failed:TypeError","requeue callback")
  empty()
  before=row(n);eq(before["effects"],0,"no implicit commit")
  execute("go","repair",event(n))
  record("php_result_"+mode,trace=seq,before=before,db=finish("go",n))
 n=6860;create("php",n);relay("php",n)
 raw=red("lindex",prefix+"waiting",0);red("lpush",prefix+"waiting",raw)
 proc=cut("go","before_ack","work",term=True)
 eq(proc["trace"],["applied",{"processed":1,"stopped":True}],"drain")
 eq(stats()["waiting"],1,"stop intake");record("sigterm",worker=proc,remaining=1,db=finish("go",n,"duplicate"))
 n=6861;create("go",n);relay("go",n);raw=red("lindex",prefix+"waiting",0)
 for _ in range(11):
  v=json.loads(raw);v["delivery"]=os.urandom(16).hex();red("lpush",prefix+"waiting",json.dumps(v,ensure_ascii=False))
 with concurrent.futures.ThreadPoolExecutor(12) as pool:
  results=list(pool.map(lambda w:execute(w,"one"),["go","php"]*6))
 eq(sorted(results),["applied"]+["duplicate"]*11,"concurrent")
 record("concurrent",outcomes=results,db=once(n));empty()
 # Invalid protocol is isolated on a test-only key, observed and then removed.
 red("lpush",prefix+"waiting",'{"v":99}')
 eq(execute("go","one"),"failed","unsupported version");eq(stats()["failed"],1,"quarantine")
 eq(red("rpop",prefix+"failed"),'{"v":99}',"quarantine payload")
 record("unknown_version",failed=1)
 empty()
 totals=sql("SELECT (SELECT COUNT(*) FROM m4_outbox),(SELECT COUNT(*) FROM m4_inbox),(SELECT SUM(effects) FROM m4_projection),(SELECT COUNT(*) FROM m4_projection)")
 a,b,d,e=map(int,totals.split());eq([a,d],[b,e],"totals")
 save("summary",dict(cases=len(logs),events=a,receipts=b,effects=d,orders=e,kill_count=sum(r.get("kill",{}).get("exit")==-9 for r in logs),pending=stats()))
if __name__=="__main__":
 with hosts():main()
