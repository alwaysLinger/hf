import csv,json,difflib,subprocess as sp,re
from pathlib import Path
p=Path(__file__).resolve().parent
hosts={'std':'Go 标准库','kit':'普通 Go 辅助包','hyper':'Hyperf Go 标签原型','gf':'GoFrame','kratos':'Kratos','zero':'go-zero','laravel':'Laravel Go'}
def norm(path):
    if not path.exists():return []
    s=sp.check_output(['gofmt',str(path)],text=True)
    return [l.rstrip() for l in s.splitlines() if l.strip() and (not l.strip().startswith('//') or l.strip().startswith('//go:'))]
def delta(before,after):
    return tuple(sum(line.startswith(pre) for line in difflib.ndiff(before,after)) for pre in ['+ ','- '])
def write(name,rows):
    with (p/name).open('w',encoding='utf-8-sig',newline='') as f:csv.writer(f).writerows(rows)
common=len(norm(p/'common/core.go'))
raw=p/'raw'
def summarize():
    out=[['实现','v1 手写行','v2 手写行','手写增','手写删','手写改动总行数','v1 生成行','v2 生成行','生成增','生成删','一次性包或工具行','共享代码行','v2 手写含共享','v2 手写及生成含共享','v2 手写去空白字符','手写变更文件','生成变更文件','v1 每轮通过','v2 每轮通过','普通复跑轮数','竞态检测两版通过','依赖校验与 go vet','v2 源文件']]
    for h,label in hosts.items():
        v1,v2=[p/h/v for v in ('v1','v2')]
        a,b=[norm(v/'adapter.go') for v in (v1,v2)]
        c,d=[norm(v/'zz_generated.go') for v in (v1,v2)]
        add,drop=delta(a,b);plus,minus=delta(c,d)
        tool=len(norm(p/h/'cmd/bindgen/main.go'))+len(norm(p/h/'bind/bind.go'))
        char=len(re.sub(r'\s+','',''.join(b)))
        txt=(raw/(h+'.log')).read_text();r=(raw/(h+'.race')).read_text()
        segments=txt.split('=== RUN   TestContract\n')[1:]
        passes=[x.count('--- PASS: TestContract/') for x in segments]
        ok=r.count('ok  \t')==2 and 'FAIL' not in r and 'WARNING: DATA RACE' not in r
        assert passes==[11,11,11,17,17,17] and ok and 'FAIL' not in txt and 'all modules verified' in txt,(h,passes,ok)
        out.append([label,len(a),len(b),add,drop,add+drop,len(c),len(d),plus,minus,tool,common,len(b)+common,len(b)+len(d)+common,char,int(a!=b),int(c!=d),passes[0],passes[-1],3,'通过','通过',h+'/v2/adapter.go'])
    write('comparison.csv',out)
    faults=json.loads((raw/'faults.json').read_text())
    assert len(faults)==49 and all(x['stage']!='pass' for x in faults)
    st={'build':'编译','generate':'生成','assert':'行为断言','startup':'构造或注册','pass':'漏检'}
    kinds={'no_provider':'构造绑定缺失','unknown_action':'方法拼错','duplicate':'重复路径','swapped':'互换两条路径','no_consumer':'漏绑消费入口','wrong_consumer':'消费误接重试','path_drift':'路径漂移'}
    write('faults.csv',[['实现','人为变体','首次拦截阶段（已重新生成）','不更新生成文件时直接测试','旧产物检查','原始日志']]+[[hosts[x['host']],kinds[x['case']],st[x['stage']],('通过，错误未暴露' if x['stale_test']==0 else '失败') if 'stale_test' in x else '无生成物',('拒绝' if x['check'] else '放行') if 'check' in x else '无生成物','raw/faults/'+x['host']+'-'+x['case']+'.log']for x in faults])
    ai=json.loads((raw/'ai.json').read_text());assert len(ai)==8
    write('ai.csv',[['首稿编号','任务','项目约定','额外导入提示','通过整题','通过子项','子项总数','结构符合','手写行','仅修复导入后通过数','原始代码']] + [[x['name'],{'a':'入口接线','b':'失败重试','c':'事件分发'}[x['name'][0]],'有' if x['name'][1] in '13' else '无','有' if x['name'][1] in '23' else '无','是' if x['pass_all'] else '否',x['passed'] if x['pass_all'] else '未启动',{'a':17,'b':10,'c':7}[x['name'][0]],'是' if x['structure'] else '否',x['lines'],x['import_repair'][1] if x['import_repair'] else '不适用','ai/submissions/'+x['name']+'/solution.go'] for x in ai])
if __name__=='__main__':summarize()
