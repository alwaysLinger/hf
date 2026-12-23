"""Validate and report paired human time, by team. No fabricated defaults."""
import csv,sys,statistics,collections,math
from pathlib import Path
path=Path(sys.argv[1]) if len(sys.argv)>1 else Path(__file__).with_name('pairs.csv')
groups=collections.defaultdict(dict)
with path.open(encoding='utf-8-sig',newline='') as f:
    for i,r in enumerate(csv.DictReader(f),2):
        def check(condition,msg):
            if not condition:raise ValueError(f'第 {i} 行 {msg}')
        check(None not in r and all((v or '').strip() for k,v in r.items() if k not in ['备注','次日独立修改分钟']),'缺少必要字段或列数错误')
        for k in ['首轮通过','最终通过','次日通过','愿继续选用','下个真实任务保留']:
            check(r[k] in (['是','否','待定'] if k in ['次日通过','愿继续选用','下个真实任务保留'] else ['是','否']),k)
        for k in ['实现分钟','审阅分钟','排错分钟','返工分钟','等待分钟','Go经验月','Hyperf经验月','严重缺陷数','次日独立修改分钟']:
            if k=='次日独立修改分钟' and not r[k] and r['次日通过']=='待定':continue
            v=float(r[k])
            check(math.isfinite(v) and v>=0,k)
        m=r['方案']
        key=tuple(r[k]for k in ['团队代号','参与者','配对编号','难度组','AI设置'])
        check(m in ['manual','kit'] and m not in groups[key] and r['顺序'] in ['1','2'],'方案重复或顺序不符')
        groups[key][m]=r
if not groups:
    print('尚无真人记录，无法估计节省工时或采用率。')
    raise SystemExit
def effort(r):return sum(float(r[k])for k in ['实现分钟','审阅分钟','排错分钟','返工分钟'])
teams=collections.defaultdict(list)
for key,g in groups.items():
    label='/'.join(key)
    if len(g)!=2:
        print(label,'缺少一组，保留待补');continue
    a,b=g['manual'],g['kit']
    if a['顺序']==b['顺序'] or a['任务']==b['任务']:
        print(label,'顺序或试题重复，需复核');continue
    print(label,'手写/套件总分钟',effort(a),effort(b),'首轮通过',a['首轮通过'],b['首轮通过'],'实际保留',a['下个真实任务保留'],b['下个真实任务保留'])
    if any(r['最终通过']!='是' or r['次日通过']!='是' or float(r['严重缺陷数'])!=0 for r in (a,b)):
        print(label,'未通过同等验收或未完成交接，单列');continue
    delta=effort(a)-effort(b)
    hand=float(a['次日独立修改分钟'])-float(b['次日独立修改分钟'])
    print(label,'当日手写减套件',round(delta,2),'次日差',round(hand,2))
    teams[key[0]].append(delta)
for t,ds in teams.items():print(t,'有效配对',len(ds),'当日节省分钟中位数',round(statistics.median(ds),2))
if not teams:print('暂无可比的完整配对。')
