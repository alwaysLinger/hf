"""Follow the static test with a runtime observation, then refactor to an explicit audited boundary."""
from pathlib import Path
import subprocess as sp,tempfile
root=Path(__file__).resolve().parents[1]
witness=root/'cmd/hfgen/testdata/indirect'
with tempfile.TemporaryDirectory() as d:
 p=Path(d)
 (p/'go.mod').write_text('module example.test/selfref\n\ngo 1.25.0\n')
 src=(witness/'dispatch.go').read_text()
 spec=(witness/'dispatch_test.go').read_text()
 for name in ('self_field','explicit'):
  if name=='self_field':
   code=src.replace('type Core struct{}','type Core struct{ self Service }').replace('return &Core{}','v:=&Core{}; v.self=v; return v').replace('dispatch(c, r)','c.self.Submit(r)')
   tests=spec.replace('dispatch(raw)','self.Submit')
  else:
   code=src.replace('func (c *Core) Retry(r *Request) int { return dispatch(c, r) }','//hf:around Audit\nfunc (c *Core) Retry(r *Request) int { return c.run(r) }').replace('Submit(r *Request) int {\n\tr.Executions++','Submit(r *Request) int { return c.run(r) }\nfunc (c *Core) run(r *Request) int {\n\tr.Executions++')
   tests=spec.replace('dispatch(raw)", svc.Retry, 0','explicit", svc.Retry, 1')
  (p/'dispatch.go').write_text(code)
  (p/'dispatch_test.go').write_text(tests)
  print(name,flush=True)
  gen=[str(root/'bin/hfgen'),'-strict']
  for c in (gen,gen+['-check'],['go','vet','.'],['go','test','-v','-count=1','.']):
   sp.run(c,cwd=p,check=True)
   print(Path(c[0]).name,*c[1:],'passed',flush=True)
