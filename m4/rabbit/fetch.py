import concurrent.futures as cf,sys,subprocess as sp,pathlib,hashlib
def fetch(line):
 h,url=line.split()
 f=pathlib.Path('pkg')/url.split('/')[-1]
 if not f.exists() or hashlib.sha256(f.read_bytes()).hexdigest()!=h:sp.run(['curl','-fsSL','--retry','2','--max-time','90','--proto','=https',url,'-o',str(f)],check=True)
 if hashlib.sha256(f.read_bytes()).hexdigest()!=h:raise ValueError('Bad hash: '+url)
 return f
with cf.ThreadPoolExecutor(6) as pool:
 for f in pool.map(fetch, pathlib.Path(sys.argv[1]).read_text().splitlines()):
  print(f,flush=True);sp.run(['dpkg-deb','-x',str(f),'base'],check=True)
