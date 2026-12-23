"""Controlled ACK barrier. SQL commits in a separate process of the same language."""
from orders import *
import tempfile,secrets
kind=sys.argv[3]
assert kind in ('rabbit','kafka')
folder=Path('labs',kind).resolve()
sys.path.insert(0,str(Path('labs/rabbit').resolve()))
from lab import broker
cmd={"go":[str(B/kind)],"php":php[:-1]+['reference.php']}
def call(side,*args,data=None):
    r=sp.run(cmd[side]+list(args),cwd=folder,input=json.dumps(data,ensure_ascii=False),text=True,env=env,capture_output=True,timeout=30)
    if r.returncode or r.stderr:raise RuntimeError((args,r.returncode,r.stderr[-800:]))
    return json.loads(r.stdout)
def consume(side,body,kill):
    args=['consume','gate'] if kind=='rabbit' else ['consume',topic,group,'1','gate']
    with tempfile.TemporaryDirectory() as tmp:
        signal=Path(tmp)/'committed'
        p=sp.Popen(cmd[side]+args,cwd=folder,env=dict(env,M4_ACK_FILE=str(signal)),stdin=sp.DEVNULL,stdout=sp.PIPE,stderr=sp.PIPE,text=True)
        try:
            if not select.select([p.stdout],[],[],17)[0]:raise TimeoutError(args)
            line=p.stdout.readline()
            if not line:raise RuntimeError(p.stderr.read()[-800:])
            delivery=json.loads(line)
            actual=delivery['event' if kind=='rabbit' else 'body']
            eq(actual,body,'wire')
            if kind=='rabbit':eq(delivery['redelivered'],not kill,'broker redelivery')
            else:eq([delivery['partition'],delivery['key']],[0,body['order_id']],'key')
            status=execute(side,'apply',stdin=dict(actual,delivery=secrets.token_hex(16),attempts=0))
            eq(status,'applied' if kill else 'duplicate','SQL')
            snapshot=once(body['order_id'])
            if kill:p.kill()
            else:signal.touch()
            _,err=p.communicate(timeout=15)
            eq((p.returncode,err),(-9 if kill else 0,''),'consumer exit')
            return dict(side=side,result=status,exit=p.returncode,record=delivery,db=snapshot)
        finally:
            if p.poll() is None:p.kill();p.wait()
with (broker() if kind=='rabbit' else contextlib.nullcontext((os.environ,None))) as (env,_),hosts():
    run('go','init')
    if kind=='rabbit':call('go','init','-')
    rows=[]
    for i,w in enumerate(['php','go']):
        n=(7200 if kind=='rabbit' else 7300)+i
        create(w,n)
        eid,order,tenant,ver,amount,note=sql(f'SELECT event_id,order_id,tenant,version,amount,note FROM m4_outbox WHERE order_id={n} AND published=0').split('\t')
        body=dict(v=1,type='order.changed',event_id=eid,order_id=order,tenant=tenant,version=int(ver),amount=amount,note=note)
        if kind=='rabbit':
            write=call(w,'publish','-',data=body)
            eq([write['confirmed'],write.get('returned')],[True,None],'publisher confirm')
        else:
            topic='m4.orders.'+w
            group=topic+'.reader'
            call('go','create',topic,'1')
            write=call(w,'send',topic,data=[body])
            eq(write['body'],body,'send')
        sql(f"UPDATE m4_outbox SET published=1 WHERE order_id={n}")
        first=consume(peer(w),body,True)
        if kind=='kafka':
            for _ in range(50):
                if call('go','describe',topic,group)['state']=='Empty':break
                time.sleep(.25)
            else:raise TimeoutError(group)
            eq(call('go','offset',topic,group,'0')['committed'],None,'no offset before ACK')
        again=consume(w,body,False)
        if kind=='rabbit':
            after=call('go','status','-')
            eq(after,dict(ready=0,dead=0,consumers=0),'queue drained')
        else:
            after=call('go','offset',topic,group,'0')
            eq(after,dict(committed=1),'committed offset')
        rows.append(dict(producer=w,write=write,first=first,again=again,after=after))
        save('cases',rows)
        print(kind,w,'passed',flush=True)
