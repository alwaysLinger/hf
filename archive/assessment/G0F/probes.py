"""Additional file-only controls. These do not count as service faults."""
import json,tempfile
from pathlib import Path
from copy import deepcopy
from subprocess import run as execbin
cases=[
('path',2,'请求路径不一致'),
('body',2,'请求载荷不一致'),
('order',2,'调用顺序变化'),
('duplicate_key',2,'两行快照主键重复'),
('empty_key',2,'快照主键为空'),
('no_field',2,'缺少请求 body 字段'),
('dup_body',2,'响应 JSON 同名字段重复，最后一个值保持原样'),
('bad_json',2,'声明为 JSON 的响应正文不完整'),
('key_order',0,'响应对象属性重排'),
('row_order',0,'顶层快照调序'),
('wording',0,'允许的错误文本改写'),
('blank',1,'空白错误说明'),
('wrongtype',1,'错误提示被改为数字'),
('mixed',1,'文案改写同时破坏同一响应的另一项'),
('cross',1,'文案改写同时丢失另一条存储记录'),
('missing_row',1,'遗漏一个存储观测'),
('routed',1,'观察结果对应错 ID'),
('large',1,'相邻大整数不同，另加独立数值列'),
('roundtrip',1,'相邻大整数不同并伴随可接受的文案变化')]
def dumps(v):return json.dumps(v,ensure_ascii=False,separators=(',',':'))
def read(p):return json.loads(p.read_text())
def run(tmp,compare):
    results=[]
    for group,control in [('gotify','guard'),('newapi','original')]:
        got=group=='gotify'
        root=Path(group);actual=root/'cases'/control
        for key,want,title in cases:
            with tempfile.TemporaryDirectory() as t:
                t=Path(t)
                left=t/'ref';right=t/'target';left.mkdir();right.mkdir()
                a,b=read(actual/'http.json'),read(actual/'rows.json')
                x,y=read(root/'expect/http.json'),read(root/'expect/rows.json')
                idx=2 if got else 0
                raw=json.loads(a[idx]['raw'])
                msg='errorDescription' if got else 'message'
                if key in ('wording','mixed','cross','roundtrip'):
                    raw[msg]='temporary error' if got else '分组 ID 不是整数'
                    if key=='mixed':
                        if got:raw['errorCode']=501
                        else:raw['success']=True
                    if key=='cross': b.pop()
                if key=='blank':raw[msg]='  '
                if key=='wrongtype':raw[msg]=200
                if key=='key_order':raw=dict(reversed(list(raw.items())))
                a[idx]['raw']=dumps(raw)
                if key=='path':a[0]['path']+='/other'
                if key=='body':a[0]['body']+=' '
                if key=='order':a.reverse()
                if key=='duplicate_key':b.append(deepcopy(b[0]))
                if key=='empty_key':b[0]['case']=''
                if key=='no_field':del a[-1]['body']
                if key=='dup_body':a[idx]['raw']='{'+dumps(msg)+':"changed",'+a[idx]['raw'][1:]
                if key=='bad_json':a[idx]['raw']='{"x":'
                if key=='row_order':b.reverse()
                if key=='missing_row':b.pop()
                if key=='routed':
                    if got:next(r for r in b if r['case']=='notified')['items'][0]['user']=11
                    else:next(r for r in b if r['case']=='last')['visible']=[11]
                synthetic=key in ('large','roundtrip')
                if synthetic:
                    for r in y:r['counter']=2**53
                    for r in b:r['counter']=2**53
                    b[0]['counter']+=1
                for d,h,z in [(left,x,y),(right,a,b)]:
                    (d/'http.json').write_text(dumps(h))
                    (d/'rows.json').write_text(dumps(z))
                m,log=compare(tmp,group,left,right,project=not synthetic)
                results.append(dict(group=group,id=key,title=title,want=want,**m,logs=log))
    Path('raw/files.json').write_text(json.dumps(results,indent=2,ensure_ascii=False)+'\n')
    for name in ['strict','review','golden','local']:
        print(name,[(r['group'],r['id'],r[name]) for r in results if name in r and r[name]!=r['want']])
    print('File-only probes',len(results))
