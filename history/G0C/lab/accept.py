"""Loopback process tests. Every run uses fresh namespaces and temporary Redis."""
import base64,contextlib,concurrent.futures,http.client,json,os,pathlib,socket,subprocess as sp,time,tempfile
from pathlib import Path
base=Path(__file__).resolve().parent
out=base/'raw'
bins=Path(os.environ['HGC_BIN'])
def j(x):return json.dumps(x,ensure_ascii=False,separators=(',',':'))
def read(name):return json.loads((base/'php/observed'/name).read_text())
def port():
    with socket.socket() as s:s.bind(('127.0.0.1',0));return s.getsockname()[1]
def check(value,label):
    if not value:raise AssertionError(label)
def stop(p):
    if p.poll() is None:p.terminate()
    try:p.wait(5)
    except sp.TimeoutExpired:p.kill();p.wait();raise
def request_local(addr,method,path,body=None,tenant='a'):
    conn=http.client.HTTPConnection('127.0.0.1',addr,timeout=8)
    try:
        text=body if isinstance(body,str) else j(body) if body is not None else ''
        conn.request(method,path,text.encode(),{'X-Tenant-B64':base64.urlsafe_b64encode(tenant.encode()).decode().rstrip('='),'Content-Type':'application/json'})
        r=conn.getresponse();b=r.read().decode()
        try:v=json.loads(b)
        except ValueError:v=b
        return (r.status,v,r.getheader('X-Cache'),r.getheader('Content-Type',''))
    finally:conn.close()
def wait(fn,timeout=10):
    end=time.monotonic()+timeout
    while time.monotonic()<end:
        try:
            if fn():return
        except (OSError,http.client.HTTPException):pass
        time.sleep(.04)
    raise RuntimeError('readiness timeout')
@contextlib.contextmanager
def proc(args,env):
    with open(out/'children.log','a') as f:
        p=sp.Popen(args,stdout=f,stderr=sp.STDOUT,env=env)
        try:yield p
        finally:stop(p)
def redisping(n):
    with socket.create_connection(('127.0.0.1',n),.2) as c:
        c.sendall(b'*1\r\n$4\r\nPING\r\n')
        return b'PONG' in c.recv(24)
class Trial:
    def __init__(self,mode,scenario,redis=None):
        self.mode=mode
        self.exe=bins/mode;self.port=port()
        self.env=dict(os.environ,HGC_NS=os.environ['HGC_NS']+'_'+mode+'_'+scenario,HGC_ADDR=f'127.0.0.1:{self.port}',HGC_REDIS=f'127.0.0.1:{redis}' if redis else '',HGC_LEGACY='1' if scenario=='legacy' else '0')
        self.log=[]
    def call(self,*args,data=None,fail=False):
        r=sp.run([self.exe,*args],env=self.env,input=j(data) if data is not None else None,capture_output=True,text=True,timeout=10)
        if bool(r.returncode)!=fail:raise AssertionError((args,r.returncode,r.stderr,r.stdout))
        return r.stderr.strip() if fail else json.loads(r.stdout)
    def get(self,*a,**kw):return request_local(self.port,*a,**kw)
    def ok(self,k,actual,want):
        self.log.append(dict(case=k,actual=actual,expected=want))
        if json.dumps(actual,sort_keys=True)!=json.dumps(want,sort_keys=True):raise AssertionError((self.mode,k,actual,want))
    @contextlib.contextmanager
    def server(self):
        with proc([self.exe,'serve'],self.env) as p:
            wait(lambda: p.poll() is None and self.get('GET','/health')[0]==200)
            yield
            check(p.poll() is None,'server stopped')
    def run(self,rport,tmp):
        def redis():return proc([os.environ['REDIS_BIN'],'--bind','127.0.0.1','--port',str(rport),'--save','','--appendonly','no','--dir',tmp,'--loglevel','warning'],self.env)
        path='/v1/leads';p=path+'/L';lead={'id':'L','title':'咨询'}
        o=self.ok;g=self.get
        with self.server(),redis() as r:
            wait(lambda:redisping(rport))
            o('legacy_off',g('POST','/submit',{})[0],404)
            o('no_tenant',g('POST',path,lead,'')[0],400)
            o('bad_body',g('POST',path,'{}{}')[0],400)
            o('create',g('POST',path,lead)[:2],(201,dict(**lead,tenant='a',version=1,state='active')))
            o('conflict',g('POST',path,lead)[0],409)
            o('isolated',g('GET',p,tenant='b')[0],404)
            o('other_tenant',g('POST',path,dict(lead,title='另一个'),'b')[0],201)
            o('cold',g('GET',p)[2],'miss');o('warm',g('GET',p)[2],'hit')
            o('other_cache',g('GET',p,tenant='b')[1]['title'],'另一个')
            o('optimistic_lock',g('PATCH',p,{'title':'旧值','version':2})[0],409)
            with concurrent.futures.ThreadPoolExecutor(max_workers=8) as ex:
                responses=list(ex.map(lambda i:g('PATCH',p,{'version':1,'title':f'v{i}'}),range(8)))
            o('parallel_cas',sorted(r[0] for r in responses),[200]+[409]*7)
            winner=next(x[1] for x in responses if x[0]==200)
            o('fresh_version',g('GET',p)[1:3],(winner,'miss'))
            stop(r)
            o('redis_down',g('GET',p)[1:3],(winner,'bypass'))
            o('bad_reason',g('POST',p+'/withdraw',{'version':2,'reason':'短'})[0],400)
            o('withdraw_http',g('POST',p+'/withdraw',{'version':2,'reason':'不用了'})[1]['state'],'withdrawn')
            with redis():
                wait(lambda:redisping(rport))
                o('redis_up',g('GET',p)[2],'miss');o('restored_cache',g('GET',p)[2],'hit')
                o('wrong_state_first',g('POST',p+'/withdraw',{'version':3})[0],409)
                o('blocked',g('POST',p+'/restore',{'version':3,'reason':' 永久撤回 '})[0],409)
                o('restore_cli',self.call('apply','restore',data={'tenant':'a','id':'L','version':3,'reason':'误操作'})['state'],'active')
                o('withdraw_cli',self.call('apply','withdraw',data={'tenant':'a','id':'L','version':4,'reason':'搬家'})['state'],'withdrawn')
                o('restore_http',g('POST',p+'/restore',{'version':5,'reason':'可联系'})[1]['state'],'active')
                o('delete',g('DELETE',p,{'version':6})[1]['state'],'deleted')
                o('deleted_hidden',g('GET',p)[0],404)
                o('deleted_reject',g('PATCH',p,{'version':7,'title':'new'})[0],404)
                o('other_unchanged',g('GET',p,tenant='b')[1]['title'],'另一个')
        before=self.call('dump')
        o('outbox',[(v['tenant'],v['operation'],v['version']) for v in before['events']],[('a','create',1),('b','create',1),('a','update',2),('a','withdraw',3),('a','restore',4),('a','withdraw',5),('a','restore',6),('a','delete',7)])
        o('backlog',sum(not x['done'] for x in before['events']),8)
        with proc([self.exe,'worker'],self.env) as w1,proc([self.exe,'worker'],self.env) as w2:
            wait(lambda:all(e['done'] for e in self.call('dump')['events']))
            o('both_running',[w1.poll(),w2.poll()],[None,None])
        after=self.call('dump')
        o('delivered_once',[(e['attempts'],e['delivered'],e['done']) for e in after['events']],[(1,True,True)]*8)
        o('empty_after_drain',self.call('once'),{'handled':False})
        with self.server():
            o('restart_persistence',g('GET',p,tenant='b')[1]['title'],'另一个')
        return dict(assertions=self.log,initial=before,final=after)
    def legacy(self):
        orig=read('raw.json')['baseline']
        with self.server():
            for i,x in enumerate(read('replay.json')):
                r=self.get('POST',x['path'],x['body'])
                self.ok(f'json_{i+1}',(r[0],r[1],r[3]),(x['status'],x['response'],orig['requests'][i]['content_type']))
                if x['status']==500:
                    state=self.call('dump');k=json.loads(x['body'])
                    self.ok(f'rollback_{i+1}',sum(e['id']==k['id'] and e['tenant']==k['tenant'] for e in state['events']+state['leads']),0)
            for x in orig['non_json']:
                r=self.get('POST',x['path'],x['body'])
                self.ok(x['case'],(r[0],r[1],r[3]),(x['status'],x['raw'],x['content_type']))
        d=self.call('dump');desired=sorted((x['tenant'],x['id'])for x in read('final.json'))
        for k,rows in [('leads',d['leads']),('events',d['events']),('delivery',[v for v in d['events'] if v['done'] and v['delivered']])]:
            self.ok(k,sorted((v['tenant'],v['id'])for v in rows),desired)
        return dict(assertions=self.log,final=d)
    def migration(self):
        rows=read('snapshot.json');o=self.ok
        o('import',self.call('import',data=rows),{'verified':5})
        d=self.call('dump');o('reimport',self.call('import',data=rows),{'verified':5});o('repeated_state',self.call('dump'),d)
        keys=lambda vs:sorted((x['tenant'],x['id'],x['done']) for x in vs)
        o('keys',keys(d['events']),keys(rows))
        o('old_deliveries',sum(v['delivered']for v in d['events']),2)
        bad=[dict(tenant='extra',id='undo',done=False),dict(rows[0],done=not rows[0]['done'])]
        o('conflicting_snapshot','conflict' in self.call('import',data=bad,fail=True),True)
        o('import_rollback',self.call('dump'),d)
        o('drain',[self.call('once')['handled']for _ in range(4)],[True,True,True,False])
        end=self.call('dump')
        o('done',sum(v['done'] and v['delivered'] for v in end['events']),5)
        o('skip_delivered',sorted((v['tenant'],v['id'])for v in end['events'] if v['attempts']==0),sorted((v['tenant'],v['id'])for v in rows if v['done']))
        o('reject_stale_snapshot','conflict' in self.call('import',data=rows,fail=True),True)
        return dict(assertions=self.log,initial=d,final=end)
def main():
    (out/'children.log').write_text('')
    results={}
    with tempfile.TemporaryDirectory() as tmp:
        for mode in ('manual','kit'):
            n=port()
            for scenario in ('run','legacy','migration'):
                t=Trial(mode,scenario,n if scenario=='run' else None)
                data=t.run(n,tmp) if scenario=='run' else getattr(t,scenario)()
                key=mode+'-'+scenario
                (out/(key+'.json')).write_text(json.dumps(data,ensure_ascii=False,indent=2)+'\n')
                results[key]=len(data['assertions']);print(key,results[key],flush=True)
    (out/'counts.json').write_text(json.dumps(results,indent=2)+'\n')
if __name__=='__main__':main()
