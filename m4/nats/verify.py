"""Real NATS core + one disposable JetStream file store, with controlled client loss."""
from pathlib import Path
import json,os,socket,subprocess as sp,sys,time,signal,select,contextlib
assert __debug__
out,binary,client,tmp=map(Path,sys.argv[1:])
php=Path(os.environ['HYPERF_PHP_HOME'])/'bin/php'
clients={'php':[php,'-d','swoole.use_shortname=Off','-d','display_errors=stderr','client.php'],'go':[client]}
def start():
    with socket.socket() as s:
        s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1);s.bind(('127.0.0.1',14222))
    with (tmp/'server.log').open('ab') as log:
        server=sp.Popen([binary,'-a','127.0.0.1','-p','14222','-js','-sd',str(tmp/'store')],stdout=log,stderr=sp.STDOUT)
    try:
        for _ in range(120):
            assert server.poll() is None
            try:
                with socket.create_connection(('127.0.0.1',14222),.5) as c:
                    info=json.loads(c.makefile('rb').readline()[5:])
                    assert info['version']=='2.11.8' and info['jetstream']
                    return server
            except OSError:time.sleep(.05)
        raise TimeoutError('broker start')
    except BaseException:
        if server.poll() is None:server.terminate();server.wait(6)
        raise
def stop(s):
    if s.poll() is None:s.terminate()
    assert s.wait(8)==0
def command(side,op,t,a='1'):
    args=clients[side]+[op,t,a]
    p=sp.run(args,text=True,capture_output=True,timeout=9)
    if p.returncode or not p.stdout:raise RuntimeError((args,p.stdout,p.stderr))
    return json.loads(p.stdout)
def first(p):
    if not select.select([p.stdout],[],[],7)[0]:raise TimeoutError(p.args)
    return json.loads(p.stdout.readline())
@contextlib.contextmanager
def listener(side,op,t,ready=True):
    p=sp.Popen(clients[side]+[op,t,'1'],stdout=sp.PIPE,text=True)
    try:
        if ready:assert first(p)['ready']
        yield p
    finally:
        if p.poll() is None:p.kill();p.wait(5)
        p.stdout.close()
def finish(p):
    result=first(p);assert p.wait(5)==0
    return result
def kill(p):
    result=first(p)
    p.kill();assert p.wait(6)==-signal.SIGKILL
    return result
def event(v):
    return json.dumps(dict(v=1,kind='order.paid',event_id='m4-'+v,order_id='994482900689694757',amount='1234567890123456.7890',area='深圳',note=None,payload={}),ensure_ascii=False,separators=(',',':'))
def check(a,b):
    assert a['raw']==b['raw']
cases={}
def save(name,**details):
    cases[name]=details
    (out/'cases.json').write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n')
    print('NATS',name,'OK',flush=True)
def idle(durable,seq):
    for _ in range(15):
        state=command('go','state',durable)
        if state==dict(ack_pending=0,pending=0,ack_floor=seq):return state
        time.sleep(.05)
    raise RuntimeError(state)
broker=start()
try:
    for w,r in [('php','go'),('go','php')]:
        t='m4.core.'+w
        with listener(r,'sub',t) as p:
            pub=command(w,'pub',t,event(t))
            received=finish(p)['seen'][0]
            check(pub,received)
            assert json.loads(received['raw'])==json.loads(event(t))
            save(t,publisher=pub,received=received)
        with listener(r,'echo',t) as p:
            response=command(w,'request',t,event(t))
            received=finish(p)['seen'][0]
            assert response['reply']==received['raw']==event(t)
            save('request_'+w,request=received,reply=response)
    t='m4.empty'
    with listener('php','encoded',t) as p:
        pub=command('go','pub',t,event(t));obs=finish(p)['seen'][0];check(pub,obs)
        assert obs['payload']['payload']==[] and obs['object_mode']['payload']=={}
        save('encoded_shape',go=pub,php=obs)
    t='m4.queue'
    with listener('php','queue',t) as p,listener('go','queue',t) as g:
        published=command('go','batch',t)['sent']
        sides={s:[int(x['raw']) for x in (finish(proc)['seen'] or [])] for s,proc in [('php',p),('go',g)]}
        assert sorted(sides['php']+sides['go'])==list(range(published))
        save('queue_group',published=published,workers=sides)
    t='m4.late'
    lost=command('php','pub',t,event('before'))
    with listener('go','sub',t) as p:
        sent=command('php','pub',t,event('after'));received=finish(p)['seen'][0]
        check(sent,received);assert lost!=received
        save('no_history',offline=lost,after=sent,received=received)
    t='m4.crash'
    with listener('go','pausecore',t) as p:
        sent=command('php','pub',t,event('core_crash'));observed=kill(p);check(sent,observed)
    with listener('php','sub',t) as p:
        marker=command('go','pub',t,event('second'))
        delivered=finish(p)['seen'][0];check(marker,delivered)
        save('no_replay',before_kill=observed,next_delivery=delivered)
    cfg=command('go','init','M4')
    for w,r in [('php','go'),('go','php')]:
        t='m4.durable.'+w
        sent=command(w,'jspub',t,event(t))
        seq=sent['ack']['seq'] if w=='php' else sent['seq']
        with listener(r,'pause',w,False) as p:seen=kill(p)
        check(sent,seen)
        pending=command('go','state',w);assert pending['ack_pending']==1
        replay=command(w,'pull',w);check(sent,replay)
        assert seen['seq']==replay['seq']==seq and (seen['delivered'],replay['delivered'])==(1,2)
        save('durable_'+w,config=cfg,published=sent,killed_consumer=r,before_kill=seen,pending=pending,replayed_by=w,after_restart=replay,final=idle(w,seq))
    t='m4.durable.restart'
    pub=command('php','jspub',t,event(t));seq=pub['ack']['seq']
    stop(broker);broker=start()
    recv=command('go','pull','restart');check(pub,recv)
    assert recv['seq']==seq and recv['delivered']==1
    save('server_restart',pub=pub,received=recv,final=idle('restart',seq))
    t='m4.durable.dedup'
    a,b=[command('go','dedup',t,event(t)) for _ in range(2)]
    assert not a['duplicate'] and b['duplicate'] and a['seq']==b['seq']
    save('dedup',first=a,second=b,window_seconds=60)
finally:stop(broker)
assert len(cases)==12
result={'nats_server':'2.11.8','nats_go':'1.45.0','hyperf_nats':'v3.2.9','go':sp.check_output(['go','version'],text=True).split()[2],
        'ok':True,'checks':len(cases),'core':8,'jetstream':4,'consumer_kill_directions':2,'php_jetstream':'explicit protocol adapter via Hyperf NATS request/reply'}
(out/'summary.json').write_text(json.dumps(result,indent=2)+'\n')
print(json.dumps(result))

