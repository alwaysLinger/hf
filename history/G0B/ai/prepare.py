from pathlib import Path
import shutil
p=Path(__file__).resolve().parent
tasks={
'a':'''用标准库 net/http 实现 func New(s core.Store, o core.Observer) core.App。POST /v1/leads 提交，POST /v1/leads/retry 重试，Consume 作为消息入口提交。HTTP 沿用公共 JSON 与状态码合约。每个入口透传 ctx，存储、幂等、审计和变更通知语义与 core.Service 一致。未注册路径与错误方法拒绝。实例隔离。''',
'b':'''实现 func WithRetry(s core.Store) core.Store。保存遇到 ErrBusy 或包裹它的错误时，最多立即再试一次，其他失败直接返回。每次尝试前先检查调用方 ctx 是否已取消，已取消时返回 false 和 ctx.Err()。透传上下文与参数，原样返回最终结果和错误，不改变其他业务语义。支持并发调用。''',
'c':'''实现 func Fanout(listeners ...core.Observer) core.Observer。构造时固定列表，跳过 nil 接口，两种回调都按输入顺序同步执行，列表中相同对象出现两次就调用两次。原样传递 context、数据和错误。空列表可用，调用方之后修改原切片不应影响实例。'''
}
card="""项目约定（只规定实现组织）
- HTTP 用已有的 post 辅助函数统一注册。构造函数只装配一次 core.NewService，消息入口直接传方法值。
- 存储装饰器复用已有的 StoreFunc 函数类型，不新增持有请求状态的对象。
- 组合监听器用已有的 ObserverFuncs，回调变量使用局部闭包。不要另建实现相同接口的结构体。"""
for k,task in tasks.items():
 d=p/'base'/k
 (d/'task.txt').write_text(task+'\n')
 (d/'go.mod').write_text('module g0b.local/feature\n\ngo 1.27.0\nrequire g0b.local/common v0.0.0\nreplace g0b.local/common => ../../../common\n')
 shutil.copy(p.parent/'common'/'core.go',d/'core.go.txt')
 for i in (0,1):
  folder=p/'submissions'/(k+str(i))
  folder.mkdir(exist_ok=True)
  for f in d.iterdir():shutil.copy(f,folder/f.name)
  if i:(folder/'task.txt').write_text(task+'\n\n'+card+'\n')
(p/'card.txt').write_text(card+'\n')
