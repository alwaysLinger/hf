"""Compile the frozen comparators, run them on the same files, write raw results.
Python 3.10+ and Go 1.26+. All inputs are local synthetic fixtures."""
import csv, hashlib, json, os, platform, re, shutil, subprocess as sp, sys, tempfile
from pathlib import Path
from copy import deepcopy
R=Path(__file__).resolve().parent
os.chdir(R)
os.environ.update(GOWORK='off',GOTOOLCHAIN='local',GOPROXY='off',GOFLAGS='-buildvcs=false -p=2')
groups=['gotify','newapi','delivery']
def read(p):return json.loads(Path(p).read_text())
def save(p,v):
    Path(p).parent.mkdir(parents=True,exist_ok=True)
    Path(p).write_text(json.dumps(v,ensure_ascii=False,indent=2)+'\n')
def sig(p):return hashlib.sha256(Path(p).read_bytes()).hexdigest()
def validate(file,base='.'):
    for line in Path(file).read_text().splitlines():
        checksum,name=line.split('  ',1)
        assert sig(Path(base)/name)==checksum,name
def cmd(args):
    result=sp.run(list(map(str,args)),capture_output=True,text=True,timeout=20)
    if result.returncode not in (0,1,2):raise RuntimeError([args,result.returncode,result.stderr])
    return result.returncode,result.stdout.strip(),result.stderr.strip()
def build(tmp):
    for manifest in ['freeze.sha256','extra/review.sha256','extra/scope.sha256']:validate(manifest)
    for group in groups:
        sp.run([sys.executable,'-B',group+'/verify.py'],check=True)
    sp.run([sys.executable,'-B','delivery/witness.py'],check=True)
    shutil.copyfile('extra/number.go.in',tmp/'number.go')
    sp.run(['go','build','-trimpath','-o',tmp/'number',tmp/'number.go'],check=True)
    for key,src in {'hfdiff':'./hfdiff','golden':'common/golden.go','review':'extra/review.go',**{g:g+'/baseline.go' for g in groups}}.items():
        out=tmp/key
        if key=='hfdiff':
            sp.run(['go','test','-count=1','./...'],cwd='hfdiff',check=True)
            sp.run(['go','build','-trimpath','-o',out,'.'],cwd='hfdiff',check=True)
        else:
            sp.run(['go','build','-trimpath','-o',out,src],check=True)
    assert cmd([tmp/'hfdiff','version'])[1]=='0.1.0-alpha.1'
    sp.run(['bash','hfdiff/smoke.sh',tmp/'hfdiff'],check=True,stdout=sp.DEVNULL)
def hcheck(tmp,group,expect,actual):
    mode='drain' if group=='delivery' else 'http'
    rc,out,err=cmd(['bash','common/check.sh',tmp/'hfdiff',mode,expect,actual])
    if err:raise ValueError(err)
    left,right=map(json.loads,out.splitlines())
    assert left['mode']==mode and right['mode']=='rows'
    code=lambda o:['pass','different','invalid'].index(o['outcome'])
    a,b=code(left),code(right)
    assert rc==max(a,b)
    return dict(first=a,rows=b,strict=rc),[left,right]
def compare(tmp,group,expect,actual,project=True):
    metrics,raw=hcheck(tmp,group,expect,actual)
    logs=dict(strict=raw)
    if project:
        rc,out,err=cmd([tmp/group,actual]);metrics['local']=rc
        logs['local']=dict(rc=rc,out=out,err=err)
    if group!='delivery':
        rc,out,err=cmd([tmp/'golden',expect,actual]);metrics['golden']=rc
        logs['golden']=dict(rc=rc,out=out,err=err)
        rc,out,err=cmd([tmp/'number',expect,actual]);metrics['number']=rc
        logs['number']=dict(rc=rc,out=out,err=err)
        # Strict validation happens before a second pass. Never discard other differences.
        rules='extra/'+group+'.json'
        metrics['review']=metrics['strict']
        if metrics['strict']!=2:
            with tempfile.TemporaryDirectory() as d:
                mapped=Path(d)
                changes=sp.check_output([tmp/'review',rules,expect/'http.json',actual/'http.json',mapped/'http.json'],text=True)
                shutil.copyfile(actual/'rows.json',mapped/'rows.json')
                metrics['changed']=int(changes)
                rc,out,err=cmd([tmp/'golden',expect,mapped])
                metrics['golden_rule']=rc
                logs['golden_rule']=dict(rc=rc,out=out,err=err)
                rc,out,err=cmd([tmp/'number',expect,mapped])
                metrics['number_rule']=rc
                logs['number_rule']=dict(rc=rc,out=out,err=err)
                if metrics['strict']==1:
                    metrics['review']=hcheck(tmp,group,expect,mapped)[0]['strict']
                    rc,out,err=cmd(['bash','extra/review.sh',tmp/'hfdiff',tmp/'review',rules,expect,actual])
                    assert rc==metrics['review'] and not err
                    logs['recheck']=[json.loads(l) for l in out.splitlines()]
        else:metrics['changed']=0
    return metrics,logs
def suite(tmp):
    cases=[]
    for group in groups:
        root=Path(group); ref=root/'expect'
        plan=read(root/'plan.json')
        assert len(plan)==len({s['id'] for s in plan})
        for s in plan:
            assert re.fullmatch(r'[a-zA-Z0-9_-]+',s['id']) and s['want'] in (0,1)
            actual=root/'cases'/s['id']
            m,log=compare(tmp,group,ref,actual)
            paths=[]
            for item in log['strict']:
                for hit in item['details']:
                    key=hit.get('target')
                    rowsfile=actual if key else ref
                    idx=key or hit.get('source')
                    evidence=read(rowsfile/(item['mode']+'.json')) if idx else []
                    label='?'
                    if isinstance(evidence,list) and isinstance(idx,int) and 1<=idx<=len(evidence) and isinstance(evidence[idx-1],dict):
                        label=str(evidence[idx-1].get('case','?'))
                    paths.append(item['mode']+'['+label+']'+hit.get('pointer','')+' '+hit['code'])
            data=dict(group=group,**s,**m,paths=paths)
            details=dict(result=data,commands=log,inputs={str(p):sig(p) for d in [ref,actual] for p in sorted(d.glob('*.json'))})
            save('raw/observations/'+group+'/'+s['id']+'.json',details)
            cases.append(data)
        print(group,'cases',len(plan),flush=True)
    return cases
metrics=['local','golden','first','rows','strict','review','golden_rule']
def summarize(cases):
    ans={}
    for g in ['services',*groups]:
        rows=[c for c in cases if (c['group']!='delivery' if g=='services' else c['group']==g)]
        summary={}
        for k in metrics:
            if not all(k in c for c in rows):continue
            summary[k]={f:[o['group']+'/'+o['id'] for o in rows if o['want']==a and o[k]==b] for f,a,b in [('tp',1,1),('tn',0,0),('fp',0,1),('fn',1,0),('bad_positive',1,2),('bad_negative',0,2)]}
        ans[g]=summary
    return ans
def export(cases):
    with open('matrix.csv','w',encoding='utf-8-sig',newline='') as f:
        csvout=csv.writer(f)
        csvout.writerow('项目 编号 分类 实验 位置 业务期望 项目Go断言 Go快照 HTTP或drain单项 rows单项 hfdiff合并 追加规则复核 Go快照加同规则 首轮差异路径 复核调整字段数 记录文件'.split())
        for r in cases:
            row=[r[z] for z in ['group','id','kind','label','layer']]
            row.extend({0:'通过',1:'拦截',2:'输入无效',None:'不适用'}[r.get(z)] for z in ['want',*metrics])
            row.extend([' | '.join(r['paths']),r.get('changed',''),f"raw/observations/{r['group']}/{r['id']}.json"])
            csvout.writerow(row)
    save('raw/cases.json',cases);ans=summarize(cases);save('raw/scores.json',ans)
    for g,result in ans.items():
        print(g,{method:[len(x[k]) for k in ('tp','fn','fp','tn','bad_positive','bad_negative')] for method,x in result.items()})
def project_rows(group,kind,rows):
    if group=='gotify':
        if kind=='stored':return [r for r in rows if r['case']=='stored']
        assert kind=='no_present'
        for row in rows:
            for x in row['items']:x.pop('present',None)
    elif group=='newapi':
        if kind.startswith('end'):rows=[x for x in rows if x['case']=='last']
        if 'counts' in kind:
            for row in rows:
                for key in ['visible','physical']:row[key]=len(row[key])
        if kind=='visible':
            for row in rows:del row['physical']
    else:
        if kind=='end':return [x for x in rows if x['case']=='end']
        assert kind=='no_effects'
        for row in rows:del row['effects']
    return rows
def ablate(tmp,cases):
    runs=[]
    for g,kinds in [('gotify',['stored','no_present']),('newapi',['end_counts','end','counts','visible']),('delivery',['end','no_effects'])]:
        for kind in kinds:
            for s in cases:
                if s['group']!=g:continue
                sub=Path(g)
                with tempfile.TemporaryDirectory() as d:
                    ex=Path(d)/'ex';ac=Path(d)/'ac'
                    for out,src in [(ex,sub/'expect'),(ac,sub/'cases'/s['id'])]:
                        out.mkdir()
                        save(out/'rows.json',project_rows(g,kind,read(src/'rows.json')))
                        f='drain.json' if g=='delivery' else 'http.json'
                        shutil.copyfile(src/f,out/f)
                    m,raw=hcheck(tmp,g,ex,ac)
                    runs.append(dict(group=g,id=s['id'],want=s['want'],variant=kind,original=s['strict'],raw=raw,**m))
    save('raw/ablations.json',runs)
    history=[]
    for ex,ac in [('cases/original','cases/original'),('cases/original','cases/guard'),('expect','cases/original'),('expect','cases/guard')]:
        m,logs=hcheck(tmp,'gotify',Path('gotify')/ex,Path('gotify')/ac)
        history.append(dict(source=ex,actual=ac,**m,logs=logs))
    save('raw/reference.json',history)
def main():
    if not __debug__:raise SystemExit('Remove -O')
    import probes
    with tempfile.TemporaryDirectory() as d:
        p=Path(d);build(p)
        cases=suite(p);export(cases);ablate(p,cases)
        probes.run(p,compare)
if __name__=='__main__': main()
