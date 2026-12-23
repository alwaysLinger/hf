"""Verify migrated rows by addressing the new API, including unusual keys."""
from accept import *
from urllib.parse import quote
import base64,sys
def hit(port_,method,path,tenant,exact,body=None):
    h={'Content-Type':'application/json'}
    if exact:h['X-Tenant-B64']=base64.urlsafe_b64encode(tenant.encode()).decode().rstrip('=')
    else:h['X-Tenant']=tenant.encode()
    c=http.client.HTTPConnection('127.0.0.1',port_,timeout=5)
    try:
        c.request(method,path,body=j(body).encode() if body else b'',headers=h)
        r=c.getresponse();v=json.loads(r.read())
        return [r.status,v]
    finally:c.close()
def probe(mode,initial):
    records=read('final.json')
    t=Trial(mode,'address')
    t.call('import',data=records)
    checks=[]
    with t.server():
        for row in records:
            key=(row['tenant'],row['id']);path='/v1/leads/'+quote(key[1],safe='')
            code,v=hit(t.port,'GET',path,key[0],not initial)
            ok=code==200 and (v['tenant'],v['id'])==key
            item=dict(tenant=key[0],id=key[1],get=code,returned_tenant=v.get('tenant'),exact=ok)
            if not initial:
                check(ok,item)
                code,v=hit(t.port,'PATCH',path,key[0],True,{'version':1,'title':'迁入后修改'})
                check(code==200 and (v['tenant'],v['id'])==key and v['version']==2,(item,v))
                item['patch']=code
            checks.append(item)
        if not initial:
            oldstatus,_=hit(t.port,'GET','/v1/leads/X',' shop',False)
            check(oldstatus==400,'unsafe header accepted')
    if not initial:
        dest=t.call('dump')
        check(len(dest['leads'])==14 and {l['version']for l in dest['leads']}=={2} and len(dest['events'])==28,'post-migration counts')
    bad=[]
    for i,suffix in enumerate([{},dict(done=None),dict(done=0),dict(done='false')]):
        u=Trial(mode,'bad'+str(i))
        batch=[dict(tenant='first',id='a',done=False),dict(tenant='second',id='b',**suffix)]
        r=sp.run([u.exe,'import'],env=u.env,input=j(batch),text=True,capture_output=True,timeout=10)
        state=u.call('dump')
        result=dict(input=suffix,accepted=r.returncode==0,leads=len(state['leads']),events=len(state['events']))
        bad.append(result)
        if not initial:check(r.returncode!=0 and not state['leads'] and not state['events'],result)
    data=dict(legacy_header_status=None if initial else oldstatus,rows=checks,exact_reads=sum(x['exact']for x in checks),bad_batches=bad)
    print(mode,data['exact_reads'],bad)
    (out/('address-'+mode+('-before' if initial else '')+'.json')).write_text(json.dumps(data,indent=2,ensure_ascii=False)+'\n')
if __name__=='__main__':
    for mode in ('manual','kit'):probe(mode,'--initial' in sys.argv)
