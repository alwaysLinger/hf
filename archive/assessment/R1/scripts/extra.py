"""补充复算表。与 scan.py 同目录，用 python3 extra.py 执行。"""
from scan import *
from collections import Counter
import sys, concurrent.futures
url=f'https://github.com/hyperf/hyperf/blob/{H}/'
def fetch(path,url):
 if not path.exists():
  path.parent.mkdir(exist_ok=True,parents=True)
  path.write_bytes(urlopen(url,timeout=50).read())
 return path.read_bytes()
def crosscheck(f):
 name=f.relative_to(root/'docs/zh-cn').as_posix()
 dst=ROOT/'live'/('doc_3.1-zh-cn-'+name.replace('/','-'))
 remote='https://hyperf.wiki/3.1/zh-cn/'+name
 b=f.read_bytes()
 assert hashlib.sha1(b'blob '+str(len(b)).encode()+b'\0'+b).hexdigest()==tree['docs/zh-cn/'+name]
 try:
  body=fetch(dst,remote); other=hashlib.sha256(body).hexdigest()
  check='逐字节一致' if body==b else '内容不同'
 except Exception as e:check='无法读取 '+type(e).__name__;other=''
 return [name,check,hashlib.sha256(b).hexdigest(),other,remote,url+'docs/zh-cn/'+name]
docs=sorted(f for f in (root/'docs/zh-cn').rglob('*.md') if not any(x in f.parts for x in ['changelog','tutorial','sdks','imgs']) and ('upgrade' not in f.parts or f.stem=='3.2'))
with concurrent.futures.ThreadPoolExecutor(4) as pool: results=list(pool.map(crosscheck,docs))
save('docs.csv',['相对路径','比对结果','Git 版 SHA256','线上 SHA256','线上正文','固定版文档'],results)
print(Counter(i[1] for i in results))
kinds=['dependencies','listeners','publish','commands','aspects','annotations','processes']
registered=[];ph=[];listA=[]
for n in sorted(prov):
 file=f'src/{n}/src/ConfigProvider.php'
 src=(root/file).read_text() if file in tree else ''
 ph.append([n,packages[n]['extra']['hyperf']['config'],int(bool(src))]+[int("'"+k+"' =>" in src) for k in kinds]+[url+file if src else url+f'src/{n}/composer.json'])
 bucket=re.search(r"'aspects'\s*=>\s*\[(.*?)\]",src,re.S)
 for rel in aspects[n]:
  cls=Path(rel).stem
  hit=bool(bucket and re.search(r'\b'+cls+r'::class',bucket[1]))
  if hit:registered.append(cls)
  listA.append([n,cls,'是' if hit else '否',url+rel,url+file])
assert sum(map(len,aspects.values()))==len(listA)
print('providers',len(ph),sum(i[2] for i in ph),{k:sum(i[j+3] for i in ph) for j,k in enumerate(kinds)},'aspects',len(listA),'listed',len(registered))
save('providers.csv',['包','提供者','惯例路径文件存在',*kinds,'依据'],ph)
save('aspects.csv',['包','切面类','本包提供者明确列出','实现','提供者'],listA)
save('upstream-tests.csv',['组件','官方测试路径','blob SHA','链接'],[(n,rel,tree[rel],url+rel) for n in packages for rel in tests[n]])
save('source-files.csv',['组件','PHP 源文件','blob SHA','链接'],[(n,rel,tree[rel],url+rel) for n in packages for rel in files[n]])
org={}
for i in range(1,11):
 name=f'orgs/hyperf/repos?per_page=100&page={i}'
 data=json.loads(fetch(ROOT/'live'/('api_'+name.replace('/','-')+'.json'),'https://api.github.com/'+name))
 org.update({r['name']:r for r in data})
 if len(data)<100:break
save('other-repos.csv',['仓库（按名称去除主仓同名包）','主要语言','已归档','Fork','主页','最后推送时间（UTC）'],[[n,r['language'],'是' if r['archived'] else '否','是' if r['fork'] else '否',r['html_url'],r['pushed_at']] for n,r in sorted(org.items()) if n not in packages])
print('Org',len(org),'other',len(org.keys()-packages.keys()))
