"""Live PHP/Go comparison on a new, disposable local database. Python 3.10+."""
from pathlib import Path
import json,sys,os,subprocess as sp,time,http.client,socket,contextlib,concurrent.futures
B=Path(sys.argv[1]).resolve()
out=Path(sys.argv[2]).resolve()
out.mkdir(parents=True,exist_ok=False)
port=int(os.environ.get("M3_DB_PORT","13306"))
assert port in [13306,14000] and __debug__
refs={"go":[str(B/"bridge")],"php":["bash","php/run.sh"]}
def save(k,v):
 (out/(k+".json")).write_text(json.dumps(v,ensure_ascii=False,indent=2)+"\n")
def run(which,action,obj=None):
 p=sp.run(refs[which]+[action],input=json.dumps(obj or {},ensure_ascii=False,separators=(",",":")),text=True,capture_output=True,timeout=30)
 if p.returncode: raise AssertionError((which,action,obj,p.stdout[-300:],p.stderr[-1400:]))
 try:return json.loads(p.stdout)
 except Exception:raise ValueError((action,p.stdout[:500],p.stderr[-500:]))
def eq(x,y,tag):
 enc=lambda t:json.dumps(t,sort_keys=True,separators=(",",":"),ensure_ascii=False)
 if enc(x)!=enc(y):raise AssertionError((tag,x,y))
def rec(id,tenant="orders",**kw):
 return dict(dict(id=str(id),tenant=tenant,note=None,amount="1234567890123456.7890",placed_at="2024-02-29 23:59:59.123456",payload={"tag":"深圳","note":None,"ok":True},version=1),**kw)
def peer(w):return "go" if w=="php" else "php"
def roundtrip():
 logs=[]
 vals=[{},dict(note="",amount="0.0000",payload={}),dict(note="中文 🎉",amount="-0.0001",payload=[]),dict(note="NULL",payload=[0,False,"",None,{},[]]),dict(note="a'b\\c",payload={"big":"18446744073709551615"},amount="9999999999999999.9999"),dict(note="0",payload={"items":[1,2,3]},placed_at="2038-01-19 03:14:08.000001")]
 for j,w in enumerate(["php","go"]):
  for i,v in enumerate(vals):
   k=100*(j+1)+i if i!=5 else 9007199254740993+j
   r=rec(k,**v);written=run(w,"write",r);got=run(peer(w),"read",dict(id=r["id"]))
   logs.append(dict(writer=w,input=r,written=written,read=got))
   save("roundtrip",logs)
   eq(written,r,"self");eq(got,r,"peer")
 print("reads",len(logs),flush=True)
 return len(logs)
def tx():
 modes={"commit":["commit"],"rollback":["rollback"],"inner_rollback":["begin_inner","update","rollback_inner","commit"],"outer_rollback":["begin_inner","update","commit_inner","rollback"],"after_error":["commit","callback_error"]}
 logs={}
 for i,(mode,trace) in enumerate(modes.items()):
  logs[mode]={}
  for j,w in enumerate(["php","go"]):
   r=rec(300+i*2+j,"tx")
   x=run(w,"tx",dict(record=r,mode=mode))
   x["peer_read"]=run(peer(w),"read",dict(id=r["id"]))
   logs[mode][w]=x
   save("transactions",logs)
   z=None if trace[-1]=="rollback" else r
   eq(x["row"],z,mode);eq(x["peer_read"],z,mode)
   eq(x["trace"],["begin","insert"]+trace,mode)
   if w=="go": eq(x["hooks"],["outer"] if z else [],mode)
 eq("TransactionCommitted@1" in logs["outer_rollback"]["php"]["native_events"],True,"inner commit")
 positive=run("go","tx",dict(record=rec(390,"tx"),mode="nested_commit"))
 eq(positive["hooks"],["outer","inner"],"deferred");eq(positive["row"]["version"],2,"deferred")
 save("nested-positive",positive)
 print("tx",len(logs),flush=True)
 return len(logs)
def pages():
 for i in [3,1,4,2,5]:run("go" if i%2 else "php","write",rec(400+i,"pages"))
 run("go","lines",[dict(ID=str(n),Order=str(oid),SKU=s) for n,oid,s in [(2,401,"b"),(1,401,"a"),(3,403,"c"),(4,405,"終")]])
 logs=[]
 for tenant,offset,want in [("pages",0,[401,402]),("pages",2,[403,404]),("pages",4,[405]),("pages",6,[]),("absent",0,[]),("tenant's",0,[])]:
  a=dict(tenant=tenant,offset=offset,limit=2)
  p=run("php","query",a);g=run("go","query",a)
  logs.append(dict(input=a,php=p,go=g));save("query",logs)
  eq(g,{k:p[k] for k in g},"page comparison")
  eq(g["total"],5 if tenant=="pages" else 0,"total")
  eq(g["items"],[dict(id=str(n),version=1,skus={401:["a","b"],403:["c"],405:["終"]}.get(n,[])) for n in want],"relations")
 print("queries",len(logs),flush=True)
 return len(logs)
def cache():
 logs=[]
 vals=[{"price":"0.0001","title":"商铺"},False,0,[],{},["x",1],None]
 for w in ("php","go"):
  for i,v in enumerate(vals):
   k=f"m3:pair:{port}:{w}:{i}"
   a=run(w,"cache",dict(op="set",key=k,value=v,ttl=120))
   b=run(peer(w),"cache",dict(op="get",key=k))
   d=run(peer(w),"cache",dict(op="delete",key=k))
   logs.append(dict(writer=w,input=v,own=a,peer=b,deleted=d));save("cache",logs)
   eq(a["raw"],b["raw"],"stored bytes");eq(d,dict(hit=False,raw=None,value=None,ttl=-2),"deleted")
   assert 0<b["ttl"]<=a["ttl"]<=120
   for side,res in ((w,a),(peer(w),b)):
    expect=[] if side=="php" and v=={} else v
    eq(res["value"],expect,"shape "+side)
    eq(res["hit"],True,"hit "+side)
 k=f"m3:ttl:{port}"
 start=run("php","cache",dict(op="set",key=k,value="expire",ttl=1))
 time.sleep(1.18)
 end=run("go","cache",dict(op="get",key=k))
 eq(end["ttl"],-2,"ttl");eq(end["hit"],False,"expiry")
 save("expiry",dict(start=start,end=end))
 print("cache",len(logs),flush=True)
 return len(logs)
def extra_checks():
 p=run("php","pool")
 save("php-pool",p)
 eq([p["same_connection"],p["first"]["pdo_tx"],p["second"]["pdo_tx"],p["second"]["session"],p["last"]["session"]],[True,True,False,"alice",None],"php pool")
 observations=[]
 for w in ("go","php"):
  for i,v in enumerate([{},[],{"o":{},"a":[]}]):
   k=f"m3:typed:{port}:{w}:{i}"
   a=run(w,"cache",dict(op="set",key=k,value=v,ttl=120,preserve_shape=True))
   b=run(peer(w),"cache",dict(op="get",key=k,preserve_shape=True))
   observations.append(dict(writer=w,input=v,own=a,peer=b))
   eq(a["value"],v,"typed write");eq(b["value"],v,"typed read")
   run(w,"cache",dict(op="delete",key=k))
 save("typed",observations)
 return len(observations)
def core():
 v=run("go","init");v.update(run("php","versions"));save("environment",v);print(v["server"],flush=True)
 return dict(roundtrip=roundtrip(),transactions=tx(),queries=pages(),cache=cache(),typed=extra_checks())


@contextlib.contextmanager
def hosts():
 procs=[]
 try:
  for name,cmd in [("go",[str(B/"shop"),"serve","127.0.0.1:19536"]),("php",refs["php"]+["serve"])]:
   log=(out/(name+"-server.log")).open("w")
   p=sp.Popen(cmd,env={**os.environ,"M3_INJECT":"1"},stdout=log,stderr=sp.STDOUT)
   log.close()
   procs.append(p)
   for _ in range(300):
    if p.poll()!=None:raise RuntimeError("host startup "+name)
    try:
     with socket.create_connection(("127.0.0.1",19536 if name=="go" else 19535),.3):break
    except OSError:time.sleep(.05)
   else:raise RuntimeError("listen timeout")
  yield
 finally:
  for p in procs:
   if p.poll()==None:p.terminate()
  for p in procs:
   try:p.wait(timeout=9)
   except sp.TimeoutExpired:p.kill();p.wait()
  status=[p.returncode for p in procs];save("server-exits",status)
  if sys.exc_info()[0] is None:eq(status,[0,0],"servers")
def post(side,r,fault="none"):
 h=http.client.HTTPConnection("127.0.0.1",19536 if side=="go" else 19535,timeout=15)
 try:
  h.request("POST","/orders",json.dumps(r,ensure_ascii=False).encode(),{"Content-Type":"application/json","X-M3-Fault":fault})
  res=h.getresponse();body=res.read()
  try:return dict(status=res.status,**json.loads(body))
  except Exception:raise AssertionError((side,r,fault,res.status,body[:300]))
 finally:h.close()
def http_suite():
 logs=[];cross=[]
 def key(r):return f'm3:order:{r["tenant"]}:{r["id"]}'
 def prime(r):
  m=run("go","cache",dict(op="set",key=key(r),value={"kind":"stale"},ttl=120));eq(m["hit"],True,"primed")
 def inspect(r):
  s=run("go","status",dict(id=r["id"]))
  m=run("go","cache",dict(op="get",key=key(r)))
  return dict(**s,cached=m["hit"],cached_value=m["value"])
 def probe(log,w,r,s,state,n,sent,cached,fault="none",override=None):
  sent_record=override if override else r
  res=post(w,sent_record,fault);obs=inspect(r)
  log.append(dict(side=w,request=sent_record,fault=fault,response=res,observed=obs))
  save("http",logs);save("cross-replay",cross)
  eq([res[k] for k in ("id","status","state")],[r["id"],s,state],w+"/"+fault)
  eq(obs,dict(row=r if n else None,outbox=n,sent=sent,cached=cached,cached_value={"kind":"stale"} if cached else None),w+"/"+state)
 with hosts():
  for j,w in enumerate(["php","go"]):
   r=rec(500+10*j,"web",payload={});prime(r)
   probe(logs,w,r,201,"committed",1,1,False)
   probe(logs,w,r,200,"replayed",1,1,False)
   for change in (dict(amount="100.0000"),dict(note="new"),dict(payload=[])):
    probe(logs,w,r,409,"conflict",1,1,False,override=dict(r,**change))
   r=rec(501+10*j,"web");prime(r)
   probe(logs,w,r,409,"rolled_back",0,0,True,"before")
   probe(logs,w,r,201,"committed",1,1,False)
   r=rec(502+10*j,"web");prime(r)
   probe(logs,w,r,202,"pending",1,0,True,"after")
   probe(logs,w,r,200,"replayed",1,1,False)
   probe(logs,w,r,200,"replayed",1,1,False,override=dict(r,payload=dict(reversed(list(r["payload"].items())))))
   r=rec(530+j,"web");prime(r)
   probe(cross,w,r,202,"pending",1,0,True,"after")
   probe(cross,peer(w),r,200,"replayed",1,1,False)
  eq([x["response"]["state"] for x in logs[:10]],[x["response"]["state"] for x in logs[10:]],"aligned")
  r=rec(540,"web");prime(r)
  with concurrent.futures.ThreadPoolExecutor(12) as pool:
   res=list(pool.map(lambda _:post("go",r),range(12)))
  stats=inspect(r);save("concurrent",dict(responses=res,observed=stats))
  eq(sorted(x["status"] for x in res),[200]*11+[201],"concurrent")
  eq([stats["row"],stats["outbox"],stats["sent"],stats["cached"]],[r,1,1,False],"concurrent db")
  r=rec(550,"web");prime(r)
  pending=post("go",r,"after");eq(pending["status"],202,"drain")
  pre=inspect(r)
 first=json.loads(sp.check_output([B/"shop","drain"],timeout=20));second=json.loads(sp.check_output([B/"shop","drain"],timeout=20))
 final=inspect(r);save("drain",dict(before=pre,after=final,drain=[first,second]))
 eq([pre["sent"],pre["cached"],first["processed"],second["processed"],final["sent"],final["cached"]],[0,True,1,0,1,False],"drain")
 return dict(http_pairs=len(logs)//2,cross_replay=len(cross)//2,concurrent=12,drain=True)
def extended():
 for n in [800,801,802,803,810,811,812,813]:run("go","write",rec(n,"tracked"))
 model=run("php","model")
 schema=run("php","schema")
 save("model-php",model);save("schema-php",schema)
 go=json.loads(sp.check_output([B/"extended"],timeout=45))
 save("model-go",go["model"]);save("schema-live",go["schema"])
 for name,db_version,php_hit,go_hit in [
     ("in_tx",2,True,True),("rollback",1,True,True),
     ("next_commit_old",1,False,True),("next_commit_new",2,False,False),
     ("savepoint_rollback",1,False,True),("bulk",2,True,True)]:
  for m,hit in [(model["observations"],php_hit),(go["model"],go_hit)]:
   eq([m[name]["cached"],m[name]["version"]],[hit,db_version],"model "+name)
 for tbl,precision in (("m3_orders",6),("m3_gocopy",6),("m3_phpcopy",0)):
  eq(go["schema"][tbl]["precision"],precision,"time precision")
 eq(go["schema"]["m3_gocopy"]["value"],"2024-02-29 12:00:00.123456","go round trip")
 eq(go["schema"]["m3_phpcopy"]["value"],"2024-02-29 12:00:00.000000","php round trip")
 print("cache timing + DDL verified",flush=True)
if __name__=="__main__":
 x=core();x.update(http_suite());extended();save("summary",x);print(x)

