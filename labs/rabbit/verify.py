"""Live protocol comparison. All events and broker resources belong to this run."""
from pathlib import Path
from lab import broker
import os,json,subprocess as sp,sys,time,select
out=Path(sys.argv[2])
commands={"php":[os.environ["HYPERF_PHP_HOME"]+"/bin/php","-d","swoole.use_shortname=Off","-d","display_errors=stderr","reference.php"],"go":[sys.argv[1]]}
records=[]
def save(name,obj):
    (out/(name+'.json')).write_text(json.dumps(obj,indent=2,ensure_ascii=False)+'\n')
def eq(x,y,tag):
    canonical=lambda o:json.dumps(o,sort_keys=True)
    if canonical(x)!=canonical(y):raise AssertionError((tag,x,y))
def event(num,**fields):
    obj=dict(v=1,event_id=f"order-m4-{num}",type="order.changed",order_id="9007199254740993",version=num,tenant="cn",amount="1234567890123456.7890",note=None)
    obj.update(fields)
    return obj
def run(side,cmd,mode='-',data=None):
    p=sp.run(commands[side]+[cmd,mode],text=True,input=json.dumps(data,ensure_ascii=False),env=env,capture_output=True,timeout=16)
    if p.returncode:raise RuntimeError((side,cmd,mode,p.stderr[-1600:],p.stdout[-500:]))
    if p.stderr:raise RuntimeError((side,cmd,p.stderr[-500:]))
    return json.loads(p.stdout)
def publish(side,v,mode='-'):
    p=run(side,'publish',mode,v)
    eq(p['confirmed'],True,'publisher confirm')
    eq(json.loads(p['raw']),v,'wire body')
    if side=='go' and mode!='unrouted':eq(p['returned'],None,'routed')
    return p
def kill_before_ack(side):
    with sp.Popen(commands[side]+['consume','hold'],env=env,text=True,stdin=sp.DEVNULL,stdout=sp.PIPE,stderr=sp.PIPE) as child:
        try:
            if not select.select([child.stdout],[],[],10)[0]:raise RuntimeError('no unacked receipt')
            line=child.stdout.readline()
            if not line:raise RuntimeError('worker exited '+child.stderr.read()[-500:])
            x=json.loads(line)
        finally:
            if child.poll() is None:child.kill()
            child.wait(timeout=4)
        x['exit']=child.returncode
        eq(x['exit'],-9,'SIGKILL')
        return x
def consume(side,v,mode='ack',dlq=False,again=False,shape=False):
    if mode=='hold':x=kill_before_ack(side)
    else:x=run(side,'dlq' if dlq else 'consume',mode)
    eq(x['redelivered'],again,'redelivery')
    eq(json.loads(x['raw']),v,'wire payload')
    eq(x['delivery_mode'],2,'persistent')
    eq(x['event'],dict(v,extra=[]) if shape else v,'decoded')
    if dlq:eq([x['from'],x['reason']],['hf4.main','rejected'],'dead-letter headers')
    return x
def record(name,trace):
    status=run("go","status")
    eq(status,dict(ready=0,consumers=0,dead=0),'queue empty')
    records.append(dict(case=name,trace=trace,after=status))
    save('cases',records);print(name,'ok',flush=True)
def other(side):return "go" if side=="php" else "php"
with broker() as (env,restart):
    init=run('go','init')
    eq([init['broker'],init['version']],['RabbitMQ','4.0.5'],'server')
    save('broker',init)
    for i,w in enumerate(['php','go']):
        v=event(1+i,note=None if i==0 else "已支付 · 订单 🎉")
        p=publish(w,v)
        obs=consume(other(w),v)
        eq(obs['content_type'],'text/plain' if w=='php' else 'application/json','property')
        record(w+'_to_'+other(w),[p,obs])
    v=event(3,extra={})
    record('php_empty_object_as_list',[publish('go',v),consume('php',v,shape=True)])
    for i,(worker,mode) in enumerate([('php','nack'),('php','requeue'),('go','requeue')]):
        v=event(4+i);w=other(worker)
        record(worker+'_'+mode+'_redelivered',[publish(w,v),consume(worker,v,mode),consume(w,v,again=True)])
    for i,(worker,mode) in enumerate([('php','nack_final'),('php','throw'),('go','drop')]):
        v=event(7+i)
        record(worker+'_'+mode+'_dead_letter',[publish(other(worker),v),consume(worker,v,mode),consume('go',v,dlq=True)])
    for i,worker in enumerate(['php','go']):
        v=event(10+i);w=other(worker)
        record(worker+'_killed_before_ack',[publish(w,v),consume(worker,v,'hold'),consume(w,v,again=True)])
    for i,w in enumerate(['php','go']):
        v=event(12+i);p=publish(w,v,'unrouted')
        if w=='go':eq(p['returned'],dict(code=312,text='NO_ROUTE',message_id=v['event_id']),'mandatory return')
        record(w+'_confirmed_unrouted',[p])
    batch=[event(n) for n in range(14,17)]
    pub=[publish('php',v) for v in batch]
    first=consume('go',batch[0],'requeue')
    delivered=[consume('go',v,again=(i==0)) for i,v in enumerate(batch)]
    record('single_reader_order_on_requeue',pub+[first]+delivered)
    v=event(17)
    p=publish('php',v)
    restart()
    ready=run('go','status')
    eq(ready['ready'],1,'durable ready count')
    record('broker_restart_persistent',[p,dict(restarted=True,queue=ready),consume('go',v)])
    published=[item for rec in records for item in rec["trace"] if 'producer' in item]
    traced=[item for rec in records for item in rec["trace"]]
    names={r["case"] for r in records}
    eq(len(names),15,'distinct cases')
    metrics=dict(confirmed_publish_calls=sum(p['confirmed'] is True for p in published),
                 consumer_sigkill=sum(item.get('exit')==-9 for item in traced),
                 dlq=sum('reason' in item for item in traced),
                 unroutable_confirmed=sum(item['routing_key']=='missing' and item['confirmed'] for item in published),
                 broker_restart=sum('restarted' in item for item in traced))
    eq(metrics,dict(confirmed_publish_calls=17,consumer_sigkill=2,dlq=3,unroutable_confirmed=2,broker_restart=1),'metrics')
    summary=dict(broker=init["version"],go=(out/'go-version.txt').read_text().strip(),php_transport="Hyperf Amqp Producer + Consumer, SwooleIO",cases=len(records),passed=len(records),**metrics,ok=True)
    save("summary",summary)
    print(summary)

