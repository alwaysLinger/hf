"""以固定源码和官方 Git 树为准。Python 3.10+，只用标准库。"""
import csv, tarfile, hashlib, json, re
from pathlib import Path
from urllib.request import urlopen
ROOT=Path('work')
H='111f4122bbd2551726df980a01c040e88bdb4d09'
K='855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0'
def load(p):return json.loads(p.read_bytes())
def ensure():
 ROOT.mkdir(exist_ok=True)
 for repo,tag,sha in [('hyperf','v3.2.9',H),('hyperf-skeleton','v3.2.0',K)]:
  tgz=ROOT/(repo+'.tgz')
  if not tgz.exists():tgz.write_bytes(urlopen(f'https://codeload.github.com/hyperf/{repo}/tar.gz/refs/tags/{tag}',timeout=120).read())
  with tarfile.open(tgz) as source:
   assert source.pax_headers['comment']==sha
   if not (ROOT/repo/'composer.json').exists():
    for x in source:
     if not x.isfile():continue
     rel=Path(*Path(x.name).parts[1:])
     if '..' in rel.parts or rel.is_absolute():raise ValueError(x.name)
     p=ROOT/repo/rel
     p.parent.mkdir(exist_ok=True,parents=True)
     p.write_bytes(source.extractfile(x).read())
 t=ROOT/'tree.json'
 if not t.exists():t.write_bytes(urlopen(f'https://api.github.com/repos/hyperf/hyperf/git/trees/{H}?recursive=1',timeout=120).read())
 tree=load(t)
 assert tree['sha']==H and not tree['truncated']
 return {r['path']:r['sha'] for r in tree['tree'] if r['type']=='blob'}
tree=ensure()
root=ROOT/'hyperf'
packages={p.parent.name: load(p) for p in sorted(root.glob('src/*/composer.json'))}
def internal(j,k='require'):return {x[7:] for x in j.get(k,{}) if x.startswith('hyperf/') and x[7:] in packages}
deps={n:internal(j) for n,j in packages.items()}
assert all(j['name']=='hyperf/'+n for n,j in packages.items())
rev={n:{x for x,v in deps.items() if n in v} for n in packages}
def reach(seed,g=deps):
 seen=set(seed);todo=list(seed)
 while todo:
  n=todo.pop()
  for dep in g[n]-seen:seen.add(dep);todo.append(dep)
 return seen
sk=load(ROOT/'hyperf-skeleton/composer.json')
direct=internal(sk)
closure=reach(direct)
rp=internal(load(root/'composer.json'),'replace')
prov={n for n,p in packages.items() if (p.get('extra',{}).get('hyperf') or {}).get('config')}
engine={n for n,p in packages.items() if 'hyperf/engine' in p.get('require',{})}
files={n:sorted(p for p in tree if p.startswith(f'src/{n}/src/') and p.endswith('.php')) for n in packages}
tests={n:sorted(p for p in tree if p.startswith(f'src/{n}/tests/') and p.endswith('Test.php')) for n in packages}
aspects={n:[] for n in packages}
for n in packages:
 for rel in files[n]+['src/'+n+'/composer.json']:
  if not (root/rel).is_file():
   (root/rel).parent.mkdir(parents=True,exist_ok=True)
   (root/rel).write_bytes(urlopen(f'https://raw.githubusercontent.com/hyperf/hyperf/{H}/{rel}',timeout=60).read())
  b=(root/rel).read_bytes()
  assert hashlib.sha1(b'blob '+str(len(b)).encode()+b'\0'+b).hexdigest()==tree[rel],rel
  if b'abstract class ' not in b and re.search(rb'\bclass\s+\w+\s+(?:extends\s+AbstractAspect|implements\s+AroundInterface)\b',b):aspects[n].append(rel)
def save(name,headers,rows):
 with Path(name).open('w',encoding='utf-8-sig',newline='') as f:
  w=csv.writer(f);w.writerow(headers);w.writerows(rows)
if __name__=='__main__':
 print('packages',len(packages),'replace',len(rp),'diff',sorted(packages.keys()-rp))
 print('direct',len(direct),'closure',len(closure),sorted(closure))
 print('provider',len(prov),'engine',len(engine),'sk_provider',len(closure&prov))
 print('edges',sum(map(len,deps.values())),'cycles',[(n,sorted(reach([n],rev)&reach([n]))) for n in packages if len(reach([n],rev)&reach([n]))>1])
 print('src',sum(map(len,files.values())),'no src',[n for n in packages if not files[n]])
 print('tests',sum(map(len,tests.values())),'packages w/tests',sum(bool(v) for v in tests.values()))
 print('aspects',sum(map(len,aspects.values())),[n for n in packages if aspects[n]])
 print('most required',sorted(((len(v),n,len(reach([n],rev))-1) for n,v in rev.items()),reverse=True)[:15])
 for n in ['di','framework','database','db-connection','http-server','async-queue','config','cache','grpc-server','rpc-multiplex','server']:
  print(n,len(reach([n])),sorted(deps[n]),len(files[n]),len(tests[n]))
 print('DI',sum('hyperf/di' in p.get('suggest',{}) for p in packages.values()),[n for n in packages if n not in reach(['http-server']) and n in closure])
 print('union',[(n,len(reach(n))) for n in [['http-server','di','config','framework'],['http-server','di','config','framework','db-connection','async-queue'],['http-server','di','config','framework','db-connection','async-queue','validation','logger','cache']]])
 print('files distribution',sorted(((len(v),n) for n,v in files.items()),reverse=True)[:12])
 save('dependencies.csv',['依赖方','被依赖方','版本约束','声明位置'],[(n,d,packages[n]['require']['hyperf/'+d],f'https://github.com/hyperf/hyperf/blob/{H}/src/{n}/composer.json') for n in packages for d in sorted(deps[n])])
 save('inventory.csv',['组件','src内PHP文件','测试文件','直接依赖数','直接被依赖数','闭包含自身','骨架范围','声明Provider','切面定义'],[(n,len(files[n]),len(tests[n]),len(deps[n]),len(rev[n]),len(reach([n])),'直接' if n in direct else '间接' if n in closure else '可选',int(n in prov),len(aspects[n])) for n in packages])
