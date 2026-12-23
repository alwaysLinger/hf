from metrics import *
def read(name):
    return list(csv.reader((p/name).read_text(encoding='utf-8-sig').splitlines()))[1:]
rows=[]
for h,row in zip(hosts,read('comparison.csv')):
    a,b=[(p/h/v/'adapter.go').read_text().splitlines() for v in ['v1','v2']]
    diff=[s for s in difflib.ndiff(a,b) if not s.startswith('? ') and s.strip()]
    rows.append({'key':h,'label':row[0],'values':[int(row[i]) for i in [1,2,12,13,5]],'src':[a,b,diff]})
df=read('faults.csv')
keys=list(dict.fromkeys(r[1] for r in df))
pairs={(r[0],r[1]):r[2] for r in df}
matrix=[['故障']+list(hosts.values())]+[[k]+[pairs[(label,k)] for label in hosts.values()] for k in keys]
ai=[['任务','无约定','有约定','无约定手写','有约定手写']]
records=read('ai.csv')
for a,b in zip(records[::2],records[1::2]):
    ai.append([a[1]+(' · 补测' if a[3]=='有' else '')]+[(r[5]+'/'+r[6] if r[4]=='是' else '导入错误')for r in (a,b)]+[r[8]+' 行' for r in (a,b)])
gen=[(p/'hyper'/v/'zz_generated.go').read_text() for v in ('v1','v2')]
data=json.dumps(dict(rows=rows,matrix=matrix,ai=ai,gen=gen),ensure_ascii=False).replace('</','<\\/')
(p/'view.html').write_text((p/'view.template.html').read_text().replace('__VALUES__',data))

