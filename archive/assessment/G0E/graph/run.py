"""Create one independent module per experiment. Python 3.9+, Go 1.27.0."""
from pathlib import Path
from tempfile import TemporaryDirectory
from subprocess import run, PIPE, STDOUT
import os, re, json, csv, difflib
os.environ.update(GOWORK='off',GOPROXY='off')
home=Path(__file__).resolve().parent
root=home.parent
core=root/'core'
raw=home/'raw'
raw.mkdir(exist_ok=True)
def unmark(s):
    return re.sub(r'^//hf:.*\n','',s,flags=re.M)
def source(g):
    names=['go.mod','model.go','resources.go','policies.go','zz_wire.go' if g else 'manual.go']
    return {n:((core/n).read_text() if g else unmark((core/n).read_text())) for n in names}
def mutate(s,case,g):
    r='resources.go';p='policies.go';m='manual.go';m0='model.go'
    def change(f,a,b):
        assert s[f].count(a)==1,(case,f,a)
        s[f]=s[f].replace(a,b)
    if case=='missing':
        s[r]=re.sub(r'(?:^//hf:provide\n)?^func OpenStore\(.+?^\}\n','',s[r],flags=re.S|re.M)
        assert 'func OpenStore(' not in s[r]
    elif case=='cycle':change(r,'OpenJournal(e *Env)','OpenJournal(e *Env, _ *Store)')
    elif case=='duplicate':s[r]+=('\n//hf:provide\n' if g else '\n')+'func OtherStore(j *Journal) (*Store, func(), error) { return OpenStore(j) }\n'
    elif case=='unused':s[r]+=('\n//hf:provide\n' if g else '\n')+'func Unused() int {return 2}\n'
    elif case=='alias':s[r]+='\ntype EnvAlias = Env\n';change(r,'OpenJournal(e *Env)','OpenJournal(e *EnvAlias)')
    elif case=='priority':change(p,'//hf:listener 30','//hf:listener 10')
    elif case=='order':
        if g:change(p,'//hf:listener 30','//hf:listener 5')
        else:change(m,'Index(e), Notify(e)','Notify(e), Index(e)')
    elif case=='omitted':
        if g:change(p,'//hf:listener 30\n','')
        else:change(m,', Notify(e)','')
    elif case=='wrong':change(p,'"notify:"','"index:"')
    elif case=='bypass':change(r,'Consume: submit','Consume: s.action("submit")')
    elif case=='role':change(r,'Consume: submit','Consume: chain(s.action("retry"), m)')
    elif case=='swallow':change(m0,'err = s.Bus.Emit(c, out)','_ = s.Bus.Emit(c, out)')
    elif case=='stop':change(m0,'if stop {','if stop && false {')
    elif case=='wrongtype':change(p,'func Notify(e *Env) Listener','func Notify(e *Env) any')
    elif case=='unmarked':
        s['feature.go']=unmark((root/'ai/answers/A-control.go.txt').read_text())
    elif case.startswith('add'):
        task=case[-1]
        feature=(root/f'ai/answers/{task}-control.go.txt').read_text()
        s['feature.go']=feature if g else unmark(feature)
        if g:return
        if task=='A':change(m,'Index(e), Notify(e)','Index(e), Metric(e), Notify(e)')
        if task=='B':change(m,'Validate(e)','Validate(e), BusinessSpan(e)')
        if task=='C':
            change(m,'bus := NewBus([]Listener{Index(e), Notify(e)})','''meter, c, err := OpenMeter(e)
    if err != nil {
        Release(stack)()
        return nil, nil, err
    }
    stack = append(stack, c)
    bus := NewBus([]Listener{Index(e), MeterChange(meter), Notify(e)})''')
            change(m,'Validate(e)','Validate(e), MeterRequest(meter)')
    else:assert case=='base'
# expected first blocking stage in a fresh pipeline
cases=[
 ('base','基线','正常图','通过','通过'),
 ('missing','图结构','删除 Store 构造函数','编译','生成'),
 ('cycle','图结构','Journal 新增 Store 入参，形成环','编译','生成'),
 ('wrongtype','图结构','通知工厂改为返回 any','编译','生成'),
 ('duplicate','注册策略','多声明一个同类型 Store 构造函数','通过','生成'),
 ('unused','注册策略','加入无消费者的 int 构造函数','通过','生成'),
 ('priority','注册策略','两个监听器优先级相同','无对应项','生成'),
 ('alias','生成器限制','对输入使用合法的 Go 类型别名','通过','生成'),
 ('order','行为','调整监听顺序为先通知后索引','行为','行为'),
 ('omitted','行为','移除通知注册但保留函数','行为','行为'),
 ('wrong','行为','通知器记录了错误的业务动作','行为','行为'),
 ('bypass','行为','消费者直接调用未包装的业务函数','行为','行为'),
 ('role','行为','消费者误接重试动作','行为','行为'),
 ('swallow','行为','忽略监听器错误','行为','行为'),
 ('stop','行为','不再执行停止指令','行为','行为'),
 ('unmarked','行为','新增计量监听器但未登记，按新需求验收','行为','行为'),
 ('addA','扩展','在两个监听器中间加入计量','通过','通过'),
 ('addB','扩展','增加拦截和成对日志','通过','通过'),
 ('addC','扩展','新增可关闭资源，由监听器和中间件共用','通过','通过')]
def physical(text):
    return [s for s in text.splitlines() if s.strip() and (not s.strip().startswith('//') or s.strip().startswith('//hf:'))]
def patch(before,after):
    files=0; add=remove=0; text=''
    for n,b in after.items():
        a=before.get(n,'')
        if a==b:continue
        files+=1
        text+=''.join(difflib.unified_diff(a.splitlines(True),b.splitlines(True),'old/'+n,'new/'+n))
        for i in difflib.ndiff(physical(a),physical(b)):
            add+=i.startswith('+ ');remove+=i.startswith('- ')
    return {'files':files,'add':add,'del':remove,'total':add+remove},text
def exercise(temp,gen,g,case):
    label=case+'-'+('generated' if g else 'manual')
    wd=temp/label;wd.mkdir()
    transcript=[]
    def cmd(*args):
        p=run(args,cwd=wd,text=True,stdout=PIPE,stderr=STDOUT)
        transcript.append(('$ '+' '.join(args)+'\n'+p.stdout+'exit='+str(p.returncode)+'\n').replace(str(gen),'hfgen'))
        return p.returncode
    before=source(g);s=before.copy();mutate(s,case,g)
    for name,v in s.items():(wd/name).write_text(v)
    assert not cmd('gofmt','-w',*sorted(f for f in s if f.endswith('.go')))
    after={k:(wd/k).read_text() for k in s}
    delta,diff=patch(before,after)
    (raw/(label+'.patch')).write_text(diff)
    if case.startswith('add') or case=='unmarked':
        task='A' if case=='unmarked' else case[-1]
        test=(root/'ai/hidden.go.txt').read_text().replace('"TASK"',json.dumps(task)).replace('BuildGenerated','BUILDER')
    else:test=(home/'expect.go.txt').read_text()
    (wd/'check_test.go').write_text(test.replace('BUILDER','BuildGenerated' if g else 'Build'))
    def build_test():
        b=cmd('go','build','.')
        t=None if b else cmd('go','test','-count=1','-v','.')
        return b,t
    row={'id':case,'mode':'generated' if g else 'manual','user':delta}
    if g:
        old=(wd/'zz_wire.go').read_text()
        row['old_build'],row['old_test']=build_test()
        row['old_check']=cmd(str(gen),'-check')
        assert old==(wd/'zz_wire.go').read_text()
        row['gen']=cmd(str(gen))
        new=(wd/'zz_wire.go').read_text()
        row['churn'],diff=patch({'zz_wire.go':old},{'zz_wire.go':new})
        (raw/(case+'-output.patch')).write_text(diff)
        if not row['gen']:
            assert not cmd(str(gen),'-check') and not cmd(str(gen))
            assert (wd/'zz_wire.go').read_text()==new
        else:assert new==old
    if row.get('gen'):stage='生成'
    else:
        row['build'],row['test']=build_test()
        stage='编译' if row['build'] else '行为' if row['test'] else '通过'
    row['stage']=stage
    (raw/(label+'.log')).write_text(''.join(transcript))
    return row
def main():
    table=[]; records=[]
    with TemporaryDirectory() as tmp:
        temp=Path(tmp);gen=temp/'hfgen'
        run(['go','build','-o',str(gen),'./cmd/hfgen'],cwd=core,check=True)
        for case,group,title,manual,auto in cases:
            m={'stage':'无对应项'} if manual=='无对应项' else exercise(temp,gen,False,case)
            a=exercise(temp,gen,True,case)
            print(case,m['stage'],a['stage'],a['user'],a['churn'],flush=True)
            assert m['stage']==manual and a['stage']==auto,(case,m,a)
            if case in ('order','omitted'):
                assert a['old_test']==0 and a['old_check']==1
            if case=='unmarked':assert a['old_check']==0 and a['old_test']==1
            records.append(dict(id=case,group=group,title=title,manual=m,generated=a))
            def rc(k):return {None:'未执行',0:'通过',1:'拒绝',2:'拒绝'}[a[k]]
            def count(rec):return [rec.get('user',{}).get(k,'') for k in ['files','add','del']]
            table.append([case,group,title,m['stage'],a['stage'],rc('old_build'),rc('old_test'),rc('old_check'),rc('gen'),*count(m),*count(a),a['churn']['total'] if not a['gen'] else '',f'graph/raw/{case}-generated.log'])
    with (home/'matrix.csv').open('w',newline='',encoding='utf-8-sig') as f:
        out=csv.writer(f);out.writerow('编号 类型 实验 手写首个拦截点 重新生成首个拦截点 旧产物编译 旧产物行为 生成前校验 重新生成 手写修改文件 手写增加 手写删除 生成方案人工修改文件 生成方案人工增加 生成方案人工删除 生成物增删行数 证据'.split());out.writerows(table)
    counts={'manual':len(physical((core/'manual.go').read_text())),'markers':sum(l.startswith('//hf:') for f in ['policies.go','resources.go'] for l in (core/f).read_text().splitlines()),'output':len(physical((core/'zz_wire.go').read_text())),'generator':len(physical((core/'cmd/hfgen/main.go').read_text()))}
    (home/'results.json').write_text(json.dumps(dict(counts=counts,records=records),ensure_ascii=False,indent=2)+'\n')
    print(counts)
if __name__=='__main__': main()
