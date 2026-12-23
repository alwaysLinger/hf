"""Positive control for a real same-type, named dependency pair in Fx."""
from pathlib import Path
import json, os, shutil, subprocess as sp, sys

root = Path(__file__).resolve().parent
tmp = Path(sys.argv[1]).resolve()
go = sp.check_output(['go', 'version'], text=True).split()[2]
raw = root / 'raw' / go
results = {}
with (raw / 'roles.log').open('w') as log:
    for name, read, write in [('named','read','write'),('named_swapped','write','read')]:
        case = tmp / name
        case.mkdir()
        for fname in ('go.mod', 'go.sum'):
            shutil.copyfile(root / fname, case / fname)
        common = (root/'fixtures/common.go.in').read_text().replace('type Read Endpoint', 'type Read = Endpoint').replace('type Write Endpoint', 'type Write = Endpoint')
        fx = (root/'fixtures/fx.go.in').read_text().replace('reader, writer, observer, serve', '''
            fx.Annotate(reader,fx.ResultTags(`name:"read"`)),
            fx.Annotate(writer,fx.ResultTags(`name:"write"`)),
            observer,
            fx.Annotate(serve,fx.ParamTags(`name:"%s"`,`name:"%s"`))''' % (read,write))
        (case/'common.go').write_text(common)
        (case/'fx.go').write_text(fx)
        def cmd(*args, **env):
            call = sp.run(args,cwd=case,env={**os.environ,**env},stdout=sp.PIPE,stderr=sp.STDOUT,text=True,timeout=120)
            print(name,env,*args,'exit',call.returncode,file=log)
            print(call.stdout.replace(str(tmp),'$SCRATCH'),file=log)
            call.check_returncode()
            return call.stdout
        cmd('gofmt','-w','common.go','fx.go')
        cmd('go','build','-mod=readonly','-o','test','.')
        v = json.loads(cmd('./test',VALIDATE='yes'))
        r = json.loads(cmd('./test'))
        assert v == dict(stage='validate', events=[], message=''), v
        assert r['stage'] == ('ok' if name=='named' else 'behavior'), r
        assert r['message'] == ('' if name=='named' else 'wrong binding "primary" "replica"'), r
        assert sorted(r['events']) == sorted(['+read','+write','+observer','-read','-write','-observer']), r
        results[name] = {'validate':v, 'run':r}
        print('fx',name,r['stage'])
summary = json.loads((raw/'summary.json').read_text())
summary['fx_named'] = results
(raw/'summary.json').write_text(json.dumps(summary,indent=2)+'\n')
if go == 'go1.27.0':
    shutil.copyfile(raw/'summary.json',root/'summary.json')
