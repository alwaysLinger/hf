"""Capture actual PHP & Go HTTP bodies and project SQL rows for offline use."""
import os,sys,subprocess as sp, json, tempfile,base64, http.client,sqlite3
from pathlib import Path
from urllib.parse import quote
src=Path(os.environ['G0C_ROOT'])/'lab'
sys.path[:0]=[str(src),str(src/'php')]
import probe,accept
raw=Path('raw/bridge')
raw.mkdir(exist_ok=True,parents=True)
accept.out=raw
(raw/'children.log').write_text('')
def save(name,x):
    (raw/(name+'.json')).write_text(json.dumps(x,ensure_ascii=False,indent=2)+'\n')
def request(port,method,path,body='',tenant=None):
    c=http.client.HTTPConnection('127.0.0.1',port,timeout=8)
    h={'Content-Type':'application/json'}
    if tenant:h['X-Tenant-B64']=base64.urlsafe_b64encode(tenant.encode()).decode().rstrip('=')
    try:
        c.request(method,path,body.encode(),headers=h)
        r=c.getresponse()
        return dict(status=r.status,content_type=r.getheader('Content-Type',''),raw=r.read().decode('utf-8'))
    finally:c.close()
home=Path(os.environ.get('HYPERF_PHP_HOME','/tmp/hfphp-app')).resolve()
sp.run([os.environ['HGC_BIN']+'/kit','migrate'],check=True)
with tempfile.TemporaryDirectory() as d:
    tmp=Path(d)
    sp.run([sys.executable,str(src/'php/probe.py'),'--out',str(tmp)],check=True)
    names=['replay','snapshot','final','raw']
    same={n:(tmp/(n+'.json')).read_bytes()==(src/('php/observed/'+n+'.json')).read_bytes() for n in names}
    assert all(same.values())
    audit=json.loads((tmp/'raw.json').read_text())
    legacy=audit['baseline']
    orig=[]
    for i,x in enumerate(legacy['requests']+legacy['non_json']):
        # Source labels are not unique. Bind to ordinal and exact request.
        orig.append(dict(case=f'p{i+1:02}',method='POST',**{k:x[k]for k in ('path','body','status','content_type','raw')}))
    save('php',orig)
    for name in ['old','kit','route']:
        test=accept.Trial(name,'legacy')
        with test.server():
            records=[]
            for x in orig:
                req={k:x[k]for k in ('case','method','path','body')}
                records.append(dict(**req,**request(test.port,x['method'],x['path'],x['body'])))
            save('go-'+name,records)
        state=test.call('dump')
        assert len(state['events'])==14
        if name=='kit':
            save('php-state',json.loads((tmp/'final.json').read_text()))
            save('go-state',[{k:x[k]for k in ['tenant','id','done']}for x in state['events']])
    # Source stop, import into new namespace, consume. Get delivery COUNT from SQL.
    snapshot=json.loads((tmp/'snapshot.json').read_text())
    tr=accept.Trial('kit','drain')
    tr.call('import',data=snapshot)
    save('pending',snapshot)
    for i in range(4):tr.call('once')
    events=tr.call('dump')['events']
    ns=tr.env['HGC_NS']
    assert ns.replace('_','').isalnum()
    sql="select seq,count(*) from hgc_delivery where ns='"+ns+"' group by seq"
    counts={int(p):int(q)for p,q in [line.split()for line in sp.check_output(['bash',os.environ['D_SQL'],'sql','-BN','-e',sql],text=True).splitlines()]}
    if set(counts)-{e['seq'] for e in events}: raise RuntimeError('orphan receipt')
    save('drained',[dict(tenant=x['tenant'],id=x['id'],done=x['done'],attempts=x['attempts'],receipts=counts.get(x['seq'],0))for x in events])
    # Additional legal identifiers, independent of G0-C 53 cases.
    ids=json.loads(Path('lab/special.json').read_text())
    run=tmp/'edge'
    tenant='test'
    with probe.service(home,run) as port:
        for key in ids:
            x=request(port,'POST','/submit',json.dumps(dict(tenant=tenant,id=key),ensure_ascii=False))
            assert x['status']==200 and json.loads(x['raw'])==dict(tenant=tenant,id=key,created=True)
    con=sqlite3.connect((run/'test.sqlite').as_uri()+'?mode=ro',uri=True)
    rows=[dict(tenant=t,id=i,done=bool(d)) for t,i,d in con.execute('SELECT tenant,id,done FROM outbox ORDER BY tenant,id')]
    con.close()
    assert len(rows)==len(ids)
    save('keys-want',[dict(tenant=tenant,id=k,status=200,read_id=k,read_tenant=tenant,patch=200,version=2)for k in ids])
    for variant in ['standard','segment','encoded','regression']:
        tr=accept.Trial('route' if variant in ('encoded','regression') else 'kit',variant)
        tr.call('import',data=rows)
        result=[]
        with tr.server():
            for key in ids:
                seg=quote(key,safe='')
                if variant=='segment' and key in ('.','..'):seg=seg.replace('.','%2E')
                path='/v1/leads/'+seg
                if variant=='encoded':
                    path='/v1/leads-by-key/'+base64.urlsafe_b64encode(key.encode()).decode().rstrip('=')
                x=request(tr.port,'GET',path,tenant=tenant)
                v=json.loads(x['raw'])if x['status']==200 else {}
                # Write only after identity is confirmed, never follow a redirect.
                patch=None;ver=None
                if (v.get('tenant'),v.get('id'))==(tenant,key):
                    p=request(tr.port,'PATCH',path,'{"title":"ok","version":1}',tenant)
                    patch=p['status']
                    if patch==200:
                        z=json.loads(p['raw'])
                        assert (z['tenant'],z['id'])==(tenant,key)
                        ver=z['version']
                result.append(dict(tenant=tenant,id=key,status=x['status'],read_id=v.get('id'),read_tenant=v.get('tenant'),patch=patch,version=ver))
        save('keys-'+variant,result)
        print(variant,[x['id'] for x in result if x['version']!=2],flush=True)
    save('runtime',dict(php=audit['runtime'],go=sp.check_output(['go','version'],text=True).strip(),mysql=sp.check_output(['bash',os.environ['D_SQL'],'sql','-BN','-e','SELECT VERSION()'],text=True).strip(),original_files_equal=same))
print('CAPTURED')
