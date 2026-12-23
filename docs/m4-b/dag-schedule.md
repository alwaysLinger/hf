# M4-B · DAG 与定时调度

主模块提供 [dag](../../src/dag/graph.go) 和 [schedule](../../src/schedule/job.go)。下例每天上海时间 09:05 先检查输入，再以最大并发数 2 运行两个独立步骤。`Run` 在调用方阻塞，入口负责传入可取消的上下文并处理退出原因。

~~~go
package jobs

import (
    "context"

    "github.com/huangdijia/hyperf-go/src/dag"
    "github.com/huangdijia/hyperf-go/src/schedule"
)

func Daily(ctx context.Context, check, summarize, index func(context.Context) error) error {
    graph, err := dag.New(2,
        dag.Node{Name: "check", Run: check},
        dag.Node{Name: "summarize", DependsOn: []string{"check"}, Run: summarize},
        dag.Node{Name: "index", DependsOn: []string{"check"}, Run: index},
    )
    if err != nil {
        return err
    }
    job, err := schedule.New(schedule.Config{
        Name: "reports", Rule: "5 9 * * *", Zone: "Asia/Shanghai",
    }, func(ctx context.Context) error {
        _, err := graph.Run(ctx)
        return err
    })
    if err != nil {
        return err
    }
    return job.Run(ctx)
}
~~~

## 节点执行和退出

`dag.New` 复制依赖关系并做拓扑校验。空图、非正并发数、空名称、重复节点、重复依赖、未知依赖、自环和多节点环在执行前报错。每次 `Run` 独立计数，直接依赖全部成功即进入就绪队列。并发上限按本次调用生效，多个图共用资源时应另设全局限制。

- 每个节点选择 `Run` 或 `Compute`。前者成功后在结果表中写入 nil。后者接收直接依赖的结果副本，返回 `(any, error)`。映射中的切片、对象等引用仍共享，业务应保持只读或同步。
- 首个错误或父上下文取消会停止接纳后续任务，通知已启动的节点退出，再返回已经成功的节点结果。通过 `errors.Is` 检查原因，通过 `errors.As` 取得 `*dag.PanicError` 及栈。业务已产生的副作用不会自动撤销。
- 调度等待和 DAG 节点接收同一条取消信号。数据库、HTTP 与业务循环也需要使用传入的上下文。忽略取消的函数会拖延退出，Go 无法强制终止这类回调。

[M4 的 PHP 夹具](../m4/jobs/README.md) 曾出现自环漏报和节点抛错后进程退出码仍为 0。本包显式拒绝自环，错误通过返回值传递。

## 时间与重叠

| 入口 | 约定 |
| --- | --- |
| `schedule.New` | 时区默认 UTC，建议指定 IANA 时区。支持五字段或六字段数字表达式、星号、范围、列表及星号或范围步长。五字段按第 0 秒执行。歧义写法如 `5/10` 在兼容模式拒绝，可明确写成 `5-59/10` |
| `job.Times` | 输入整分钟时刻，返回配置时区下这一真实分钟的候选。默认要求月日和星期同时命中，保留秒列表的顺序和重复项。`Native: true` 使用 robfig 的日期判断与秒集合 |
| `job.Run` | 只等未来时刻，按时间排序，同一时刻只触发一次。长任务占用期间跳过后续触发。夏令时回拨的相同墙钟时间对应两个真实时刻。动作错误或租约丢失会结束循环 |
| `job.RunOnce` | 立即申请执行。当前 Job 忙或共享租约已被占用时返回 `schedule.ErrOverlap`，周期循环遇到这种争用会跳过本次。重复启动同一 Job 的周期循环也会报重叠 |

## 多实例租约

在 `Config` 同时填写 `Redis: client`、`LeaseKey: "reports:daily:lease"` 和 `TTL: 30 * time.Second`。让所有竞争者使用同一 Redis 实例、数据库和键。客户端由调用方管理，建议启用 `ContextTimeoutEnabled`，并设置短于租期的拨号及读写超时。先撤销业务上下文并等任务退出，再关闭客户端。

[租约实现](../../src/schedule/lease.go) 每次生成随机令牌，通过 SET NX 和有效期申请租约。按租期的三分之一安排续租，Lua 比较持有者后才允许延长或删除键。续租报错、持有者变化或本地保守截止时间到达会取消业务上下文，使用 `errors.Is(err, schedule.ErrLeaseLost)` 核对。结束时等待续租协程退出，再以独立超时尝试释放。客户端阻塞仍可能延迟清理。

租约只约束同时持有，短任务结束后同一个调度时刻仍可能被另一实例依次执行。涉及付款或写入时，应按任务名与计划时刻持久去重，必要时由写入端验证递增版本。切换前确认旧 PHP 定时任务已退出。[旧版锁实验](../m4/scheduler/README.md) 观察到旧持有者可能删除后继者的锁。当前单实例实验未覆盖 Redis 主从切换、跨区域网络分区或强制停止进程。

## 实测与复测

仓库根目录运行以下命令。最后一行要求本机 `127.0.0.1:16379` 已启动隔离 Redis。每个用例只操作带随机后缀的独立键，结束时清理。

~~~bash
export GOWORK=off GOTOOLCHAIN=local
go vet ./src/dag ./src/schedule
go test -race -count=1 ./src/dag ./src/schedule
M4B_LIVE=1 go test -race -count=1 -cover -timeout 45s -v ./src/dag ./src/schedule
~~~

- [Go 1.26.12](../../plans/m4-b/dag-schedule-go126.txt) 与 [Go 1.27.0](../../plans/m4-b/dag-schedule-go127.txt) 均复测，定时循环使用 Go 虚拟时钟，Redis 租期采用真实时间。PHP 解析器对照数据来自 [18 条样本](../../src/labs/scheduler/cases.json) 和 [M4 结果](../../plans/m4/scheduler/evidence/php.json)。兼容模式命中 18 项，原生模式命中 15 项。差异涉及两项月日与星期组合、一项乱序重复秒列表。
- Redis 8.0.2 上，900 ms 租期持续持有 1.35 秒，竞争者被拒，释放后第二次申请换用新令牌。受控替换持有者后，旧执行者的续约和释放均保留新令牌与租期。另测调用方取消、回调 panic 及在测试客户端阻塞续约请求，验证本地截止保护。
