"""Rebuild the cost tables from editable inputs. Python 3.10+, standard library only."""
from pathlib import Path
import json,csv,argparse,math,sys
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT/'scope'))
from estimate import calculate
names={'A':'优化 PHP','B':'成熟 Go','T':'独立工具','K':'轻量内核','D':'全域覆盖'}
keys=['产品首发','产品年维护','产品年现金','接入固定','每服务验收','每服务集成','每服务迁移','每服务双栈月','接入年固定','每服务年维护']
grades='低中高'
def load():
 data={g:{a:{k:0 for k in keys} for a in names} for g in grades}
 for item in csv.DictReader((ROOT/'inputs.csv').open(encoding='utf-8-sig')):
  values=[float(item[g]) for g in grades]
  assert values==sorted(values) and min(values)>=0
  for a in item['适用路线']:
   for g in grades:data[g][a][item['计量']]+=float(item[g])
 total=calculate()[-1]
 for g in grades:data[g]['D']['产品首发']=total['总人日'+g]
 return data
data=load()
def cost(a,g='中',n=1,rate=5,crew=4,use=.75,dual=2,cash=.3,share=.5,speed=0,review=0,fee=0):
 # Human effort is valued at rate in ten-thousand RMB per effective person-month.
 # AI assumptions apply to one-time labor only. fee = extra cost per pre-AI person-month, in ten-thousands.
 p=data[g][a];on=int(n>0);m=dual if a!='A' and n else 0
 f=1+share*(review-speed)
 pm=p['产品首发']/20; core=pm*f
 org=p['接入固定']*on/20
 test=n*p['每服务验收']/20;integr=n*p['每服务集成']/20;migrate=n*p['每服务迁移']/20
 before=pm+org+test+integr+migrate
 dualpm=n*m*p['每服务双栈月']/20; dualcash=n*m*cash
 init=before*f+dualpm
 first=init*rate+dualcash+fee*before
 service=(p['接入年固定']*on+n*p['每服务年维护'])/20
 annualProduct=p['产品年维护']/20*rate+p['产品年现金']
 annual=annualProduct+service*rate
 prod=core*rate+pm*fee+annualProduct*3
 norm=first+3*annual
 cap=crew*use
 dur1=math.ceil(round(before*f/cap,10));dur2=max(m,math.ceil(round(dualpm/cap,10)))
 dur=dur1+dur2
 # Common service maintenance charged for every month. Product maintenance starts at handover.
 year=[fee*before if not dur1 else 0.,0.,0.]
 for i in range(36):
  spend=service*rate/12
  if i<dur1: spend+=(before*f*rate+fee*before)/dur1
  elif i<dur:spend+=(dualpm*rate+dualcash)/dur2
  else:spend+=annualProduct/12
  year[i//12]+=spend
 actual=sum(year)
 return dict(route=a,grade=g,n=n,rate=rate,prodpm=core,prod36=prod,org=org*f,test=test*f,integr=integr*f,migr=migrate*f,dualpm=dualpm,dualcash=dualcash,init=init,first=first,annualproductpm=p['产品年维护']/20,annualproductcash=p['产品年现金'],annualservicepm=service,annual=annual,norm=norm,months=dur,live=max(36-dur,0),y1=year[0],y2=year[1],y3=year[2],cal=actual,unspent=max(0,first-actual+service*rate*3),minstaff=math.ceil(before*f/(max(36-m,1)*use)) if not dualpm else next((c for c in range(1,10000) if math.ceil(round(before*f/(c*use),10))+max(m,math.ceil(round(dualpm/(c*use),10)))<=36),None))
def scenarios(n,g,**kw):
 group={a:cost(a,g,n,**kw) for a in names}
 for a,r in group.items():
  b='A' if a in 'AB' else 'B'
  inc=r['norm']-group[b]['norm']
  r.update(base=b,inc=inc,monthly=inc*10000/(36*n) if n else None,hours=inc*160/(36*n*r['rate']) if n else None,
    threshold=(r['cal']-group[b]['cal'])*10000/(r['live']*n) if n and r['live'] and group[b]['live'] else None)
 return list(group.values())
def save(out,fn,records,labels):
 with (out/fn).open('w',newline='',encoding='utf-8-sig') as f:
  w=csv.writer(f);w.writerow(labels.values())
  for r in records:w.writerow([round(r[k],5) if isinstance(r[k],float) else r[k] for k in labels])
def main():
 ap=argparse.ArgumentParser()
 ap.add_argument('--out',type=Path,required=True); ap.add_argument('--rate',type=float,default=5)
 ap.add_argument('--counts',default='0,1,5,10,20');ap.add_argument('--crew',type=int,default=4)
 ap.add_argument('--use',type=float,default=.75);ap.add_argument('--dual',type=int,default=2);ap.add_argument('--cash',type=float,default=.3)
 z=ap.parse_args();out=z.out;out.mkdir(exist_ok=True,parents=True)
 cnt=list(map(int,z.counts.split(','))); assert min(cnt)>=0 and z.rate>0 and z.crew>0 and 0<z.use<=1 and 0<=z.dual<36 and z.cash>=0
 kw=dict(rate=z.rate,crew=z.crew,use=z.use,dual=z.dual,cash=z.cash)
 rows=[r for n in cnt for g in grades for r in scenarios(n,g,**kw)]
 for r in rows:
  assert abs(r['first']+3*r['annual']-r['norm'])<1e-6 and r['norm']+.001>=r['cal']
  if r['live']:assert r['unspent']<1e-6
  if r['n']==0:assert abs(r['norm']-r['prod36'])<1e-6
 labels='路线 档位 服务数 综合万元每人月 产品首发人月 产品首发加36月维护万元 一次接入人月 契约验收人月 服务集成人月 服务迁移或原地发布人月 双栈人月 双栈现金万元 一次性总人月 一次性总万元 产品年维护人月 产品年资源万元 应用年维护人月 稳定年成本万元 首发加36月运营万元 容量推算交付月 立项36月内可用月份 第1年万元 第2年万元 第3年万元 立项36月累计万元 期末尚需一次性万元 36月完成最少人数下界 相对路线 统一运营期增量万元 统一运营期每服务每月应省元 等价每服务每月小时 立项36月盈亏平衡元每服务可用月'.split()
 assert len(labels)==len(rows[0])
 save(out,'costs.csv',rows,dict(zip(rows[0],labels)))
 ai=[]
 for a in names:
  for n in [0,1]:
   if not n and a in 'AB':continue
   base=cost(a,'中',n,**kw)
   for speed in [-.2,0,.2,.4]:
    q=cost(a,'中',n,speed=speed,share=.5,review=.05,fee=.05,**kw)
    ai.append(dict(a=a,n=n,s=speed*100,init=base['init'],new=q['init'],fee=(base['init']-base['dualpm'])*.05,save=base['norm']-q['norm'],newnorm=q['norm'],pct=(1-q['norm']/base['norm'])*100))
 save(out,'ai.csv',ai,dict(zip(ai[0],'路线 服务数 可辅助工时节省百分比 原总人月 新总人月 增量工具费万元 净节省万元 新首发加36月运营万元 节省占比百分比'.split())))
 # Existing Go services: model only new product + per-service hookup; baseline runs already.
 uptake=[]
 for n in cnt:
  if not n:continue
  for g in grades:
   a,b=data[g]['T'],data[g]['B']
   pm=(a['产品首发']+n*(a['每服务集成']-b['每服务集成']))/20
   m=math.ceil(round(pm/(z.crew*z.use),10))
   live=max(0,36-m)
   budget=pm*z.rate*min(36/m,1)+live*(a['产品年维护']*z.rate/20+a['产品年现金'])/12
   h=budget*160/(z.rate*live*n) if live else None
   net=live*n*4*z.rate/160-budget if live else None
   uptake.append(dict(n=n,g=g,pm=pm,m=m,live=live,budget=budget,h=h,net=net))
 if uptake:save(out,'adoption.csv',uptake,dict(zip(uptake[0],'已有Go服务数 档位 接入及工具首发人月 交付月 立项36月内可用月 立项36月内增量万元 每服务可用月需省工时 若每服务每月省4小时则36月净余万元'.split())))
 (out/'model.json').write_text(json.dumps(data,ensure_ascii=False,indent=2)+'\n')
 for r in rows:
  if r['n'] in [0,1] or r['grade']=='中':
   print(' '.join(str(round(v,3) if isinstance(v,float) else v) for v in [r[k] for k in 'n grade route prodpm prod36 init first annual norm months y1 y2 y3 cal inc monthly hours threshold minstaff'.split()]))
if __name__=='__main__':main()
