"""Single nsqd, fresh temporary data directory; no admin writes outside this lab."""
from pathlib import Path
import re,json,os,socket,subprocess as sp,sys,time,select,signal,urllib.request
assert __debug__
out,binary,client,tmp=map(Path,sys.argv[1:])
php=Path(os.environ['HYPERF_PHP_HOME'])/'bin/php'
clients={'php':[php,'-d','swoole.use_shortname=Off','-d','display_errors=stderr','client.php'],'go':[client]}
http=urllib.request.build_opener(urllib.request.ProxyHandler({}))
def api(route,post=False):
    req=urllib.request.Request('http://127.0.0.1:14151/'+route,data=b'' if post else None)
    with http.open(req,timeout=1.0) as r:return r.read()
def eventually(f,limit=6):
    end=time.monotonic()+limit
    while True:
        try:
            ret=f()
            if ret:return ret
        except OSError:pass
        if time.monotonic()>=end:raise AssertionError('condition timeout')
        time.sleep(.04)
def open_broker():
    for port in (14150,14151):
        with socket.socket() as s:
            s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
            s.bind(('127.0.0.1',port))
    with (tmp/'server.log').open('ab') as log:
        server=sp.Popen([binary,'--tcp-address=127.0.0.1:14150','--http-address=127.0.0.1:14151','--broadcast-address=127.0.0.1','--data-path='+str(tmp),'--log-level=debug','--node-id=17','--mem-queue-size=0','--sync-every=1','--msg-timeout=2s'],stdout=log,stderr=sp.STDOUT)
    try:
        eventually(lambda: api('ping')==b'OK')
        assert server.poll() is None
        assert json.loads(api("info"))["version"]=="1.3.0"
        return server
    except BaseException:
        if server.poll() is None:server.terminate();server.wait(timeout=8)
        raise
def stop(server):
    if server.poll() is None:server.terminate()
    assert server.wait(timeout=10)==0
def command(side,mode,topic,arg):
    p=sp.run(clients[side]+[mode,topic,arg],text=True,capture_output=True,timeout=14)
    if p.returncode:raise RuntimeError([side,mode,p.returncode,p.stdout,p.stderr])
    return json.loads(p.stdout)
def snapshot(topic,channel='orders'):
    t=next((t for t in json.loads(api('stats?format=json'))['topics'] if t['topic_name']==topic),{})
    c=next((c for c in t.get('channels',[]) if c['channel_name']==channel),None)
    if c is None:return {}
    return {k:c[k] for k in ('depth','in_flight_count','deferred_count','message_count','requeue_count','timeout_count')}
def register(topic,channel='orders'):
    api('topic/create?topic='+topic,True)
    api('channel/create?topic='+topic+'&channel='+channel,True)
def envelope(i):
    return dict(v=1,event_id='m4-nsq-'+str(i),order_id='994482900689694757',kind='order.paid',amount='1234567890123456.7890',area='深圳',note=None,payload={})
def publish(side,topic,event,mode='pub'):
    p=command(side,mode,topic,json.dumps(event,ensure_ascii=False,separators=(',',':')))
    assert p['confirmed'] is True
    assert (list(map(json.loads,p['raw'])) if mode=='multi' else json.loads(p['raw']))==event
    return p
def empty(topic,channel='orders'):
    def drained():
        s=snapshot(topic,channel)
        if s and s['depth']==s['in_flight_count']==s['deferred_count']==0:return s
    return eventually(drained)
def pause(side,topic):
    with sp.Popen(clients[side]+['pause',topic,'orders'],stdout=sp.PIPE,text=True) as proc:
        try:
            assert select.select([proc.stdout],[],[],8)[0]
            msg=json.loads(proc.stdout.readline())
            assert snapshot(topic)['in_flight_count']==1
        finally:
            if proc.poll() is None:proc.kill()
            proc.wait(timeout=4)
        assert proc.returncode==-signal.SIGKILL
        return msg
cases={}
def save(name,**values):
    cases[name]=values
    (out/'cases.json').write_text(json.dumps(cases,ensure_ascii=False,indent=2)+'\n')
    print('NSQ',name,'OK',flush=True)
broker=open_broker()
try:
    for i,(w,r) in enumerate([('php','go'),('go','php')]):
        for action in ('recv','retry','pause'):
            t=f'm4_{w}_{action}';register(t)
            pub=publish(w,t,envelope(t))
            if action=='pause':
                first=pause(r,t)
                second=command(w,'recv',t,'orders')
                events=[first,*second['events']]
            else:events=command(r,action,t,'orders')['events']
            assert all(x['raw']==pub['raw'] for x in events)
            assert [e['attempts'] for e in events]==([1] if action=='recv' else [1,2])
            assert len(set(e['id'] for e in events))==1
            stats=empty(t)
            if action=='retry':assert stats['requeue_count']==1
            save(t,publisher=w,first_consumer=r,recovery_consumer=w if action=='pause' else None,mode=action,publish=pub,delivered=events,channel=stats)
    for mode in ('throw','drop'):
        t='m4_'+mode;register(t)
        pub=publish('go',t,envelope(t))
        obs=command('php',mode,t,'orders')
        assert obs['events'][0]['raw']==pub['raw'] and obs['exception_logged']==(mode=='throw')
        before=empty(t);assert before['requeue_count']==0
        sentinel=publish('go',t,envelope('sentinel'))
        follow=command('go','recv',t,'orders')
        assert follow['events'][0]['raw']==sentinel['raw']
        after=empty(t);assert after['message_count']==2
        save(t,php=obs,first_drained=before,sentinel=follow,final=after)
    t='m4_channels';register(t);register(t,'audit')
    p=publish('php',t,envelope(t))
    a=command('php','recv',t,'audit')['events'][0];b=command('go','recv',t,'orders')['events'][0]
    assert a['id']==b['id'] and a['raw']==b['raw']==p['raw']
    save(t,php=a,go=b,drained=[empty(t,'orders'),empty(t,'audit')])
    t='m4_batch';register(t)
    pub=publish('php',t,[envelope('a'),envelope('b')],'multi')
    obs=command('go','pair',t,'orders')['events']
    assert [x['raw'] for x in obs]==pub['raw']
    save(t,php=pub,go=obs,drained=empty(t))
    t='m4_delay';register(t)
    start=time.monotonic()
    pub=publish('php',t,envelope(t),'delay')
    after=snapshot(t)
    first=command('go','recv',t,'orders')['events'][0]
    elapsed=round((time.monotonic()-start)*1000)
    assert first['raw']==pub['raw'] and elapsed>=420
    save(t,defer_ms=450,process_elapsed_ms=elapsed,after_pub=after,go=first,drained=empty(t))
    t='m4_restart';register(t);p=publish('go',t,envelope(t))
    eventually(lambda:snapshot(t).get('depth')==1);stop(broker)
    broker=open_broker()
    rec=command('php','recv',t,'orders')['events'][0]
    assert p['raw']==rec['raw']
    save(t,after_clean_restart=rec,drained=empty(t))
finally:stop(broker)
log=(tmp/'server.log').read_text()
commands=re.findall(r'\[((?:PUB|DPUB|MPUB|FIN|CLS|TOUCH|REQ|SUB)\b[^\]]*)\]',log)
(out/'commands.json').write_text(json.dumps(commands,indent=2)+'\n')
for case in ('m4_throw','m4_drop'):
    mid=cases[case]['php']['events'][0]['id']
    assert commands.count('FIN '+mid)==1 and not any(x.startswith('REQ '+mid) for x in commands)
mid=cases['m4_go_retry']['delivered'][0]['id']
assert 'TOUCH '+mid in commands and 'REQ '+mid+' 1' in commands and 'FIN '+mid in commands
summary={'nsqd':'1.3.0','go_nsq':'1.1.0','go':sp.check_output(['go','version'],text=True).split()[2],
         'hyperf_nsq':'v3.2.9','checks':len(cases),'ok':len(cases)==12,
         'publisher_close_cls_error_observed':'E_INVALID cannot CLS in current state' in log,
         'go_to_php':True,'php_to_go':True,'consumer_kill_directions':2,'callback_exception':'logged, then FIN'}
assert summary['ok']
(out/'summary.json').write_text(json.dumps(summary,indent=2)+'\n')
print(json.dumps(summary))

