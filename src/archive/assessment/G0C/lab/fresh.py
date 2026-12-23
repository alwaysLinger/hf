"""Create two empty application packages from the CLI and serve both, on a new namespace."""
from accept import *
def run(cmd):
    p=sp.run(cmd,capture_output=True,text=True,timeout=100)
    if p.returncode:raise RuntimeError((p.args,p.stderr))
def fresh():
    records={}
    root=base.parent
    os.chdir(root)
    with tempfile.TemporaryDirectory(prefix='.fresh-',dir=root) as tmp:
        for mode in ('manual','kit'):
            folder=(Path(tmp)/mode).relative_to(root)
            run([bins/'hgc','new',folder,mode])
            exe='fresh-'+mode
            run(['go','build','-o',bins/exe,'./'+str(folder)])
            t=Trial(exe,'blank')
            with t.server():
                path='/v1/leads'
                t.ok('create',t.get('POST',path,{'id':'A','title':'房源'})[0],201)
                t.ok('get',t.get('GET',path+'/A')[1]['state'],'active')
                t.ok('update',t.get('PATCH',path+'/A',{'version':1,'title':'新标题'})[1]['version'],2)
                t.ok('no_custom_actions',t.get('POST',path+'/A/withdraw',{})[0],404)
                t.ok('delete',t.get('DELETE',path+'/A',{'version':2})[1]['state'],'deleted')
                t.ok('worker',[t.call('once')['handled']for i in range(4)],[True,True,True,False])
            records[mode]=t.log
    (out/'fresh.json').write_text(json.dumps(records,indent=2)+'\n')
if __name__=='__main__':fresh()
