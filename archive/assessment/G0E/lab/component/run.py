from pathlib import Path
from tempfile import TemporaryDirectory
import shutil,subprocess as sp,os,json
p=Path(__file__).resolve().parent
root=p.parents[1]
os.environ.update(GOWORK='off',GOPROXY='off')
history=[]
with TemporaryDirectory() as temp:
    h=Path(temp); gen=h/'hfgen'
    sp.run(['go','build','-o',str(gen),'./cmd/hfgen'],cwd=root/'core',check=True)
    w=h/'sample'
    shutil.copytree(root/'ai/starter',w)
    (w/'metric').mkdir()
    shutil.copyfile(p/'plugin.go.txt',w/'metric/plugin.go')
    (w/'probe_test.go').write_text((root/'ai/hidden.go.txt').read_text().replace('"TASK"','"A"'))
    old=(w/'zz_wire.go').read_bytes()
    def cmd(phase,rc,*args):
        a=sp.run(args,cwd=w,text=True,stdout=sp.PIPE,stderr=sp.STDOUT)
        history.append(dict(phase=phase,command=' '.join(args).replace(str(gen),'hfgen'),rc=a.returncode,log=a.stdout))
        if rc!=a.returncode:raise ValueError(history[-1])
    cmd('plugin-only',0,'go','build','./...')
    cmd('plugin-only',0,str(gen),'-check')
    cmd('plugin-only',1,'go','test','-count=1','.')
    bridge=w/'bridge.go'
    bridge.write_text('//go:build metrics\n\n'+(p/'bridge.go.txt').read_text())
    cmd('tag',0,str(gen),'-check')
    cmd('tag',1,'go','test','-tags=metrics','-count=1','.')
    shutil.copyfile(p/'bridge.go.txt',bridge)
    cmd('local',1,str(gen),'-check')
    cmd('local',0,str(gen))
    cmd('local',0,'go','test','-count=1','-v','.')
    bridge.unlink()
    shutil.rmtree(w/'metric')
    cmd('remove',1,'go','build','.')
    cmd('remove',0,str(gen))
    assert (w/'zz_wire.go').read_bytes()==old
    (w/'probe_test.go').write_text((root/'graph/expect.go.txt').read_text().replace('BUILDER','BuildGenerated'))
    cmd('remove',0,'go','test','-count=1','-v','.')
(p/'trace.json').write_text(json.dumps(history,indent=2)+'\n')
print([(v['phase'],v['command'],v['rc']) for v in history])
