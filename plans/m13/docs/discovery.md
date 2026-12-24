# M13 · 服务注册、下线与发现

[注册句柄](../../../src/discovery/registration.go) · [阻塞查询](../../../src/discovery/watch.go) · [节点池](../../../src/discovery/pool.go) · [M5 注册协议与差异](../../m5/docs/discovery.md)

一个实例持有一个注册句柄，调用方按服务和协议各维护一个节点池。下列示例使用 `github.com/huangdijia/hyperf-go/src/discovery` 和标准库 `context`、`time`。

## 提供方

先让监听器就绪，再发布实例地址。传入与进程同寿命的上下文。下例适用于已开始服务的本地进程。

~~~go
func announce(ctx context.Context, c *discovery.Consul) (*discovery.Registration, error) {
    return discovery.RegisterScoped(ctx, c, discovery.Instance{
        Service: "orders", ID: "orders-a",
        Node: discovery.Node{URL: "http://127.0.0.1:9503/rpc", Weight: 2},
    })
}
~~~

- 注册同步完成。实例 ID 在同一个代理上必须唯一。注册请求失败时不返回句柄，网络超时后需检查代理是否已接收注册。
- 进程取消、显式调用 `reg.Close()` 或心跳失败都会触发一次注销。注销使用独立的 3 秒上下文。并发调用 `Close` 会等待同一次注销并返回相同结果。
- `reg.Done()` 在清理结束后关闭。调用 `Close` 可以读取心跳和注销错误。正常取消本身不会令 `Close` 返回错误。原有阻塞式 `discovery.Serve` 仍返回上层上下文错误。
- 正常下线时先注销，再给调用方留出更新地址的时间，最后排空监听器。注销成功无法保证所有调用方已经更新。Consul 使用 TCP 连通性探针，业务就绪状态需要应用另行判断。Nacos HTTP v1 使用临时实例和 5 秒心跳。

## 调用方

将同一节点池交给 RPC 客户端和订阅循环。需要启动时检查注册中心连通性时，先调用一次 `pool.Refresh(ctx, c, "orders")`。由应用管理下列阻塞函数的启动、停止和等待。

~~~go
func follow(ctx context.Context, c *discovery.Consul, pool *discovery.Pool, report func(error)) error {
    return c.Watch(ctx, "orders", pool, 2*time.Second, report)
}
~~~

| 事件 | 节点池和下一次查询 |
| --- | --- |
| 启动 | 立即查询健康实例，随后带 `X-Consul-Index` 返回值和等待时间发起阻塞查询 |
| 相同快照 | 保留平滑加权轮询的游标。连续快速返回时限速 |
| 索引回退或归零 | 索引回退后重新全量读取。首次查询或重置后的零索引按 1 等待 |
| 有效空集 | 立即清空，`Next()` 返回 `ErrNoNodes` |
| 超时、异常状态、无效索引或非法快照 | 保留上一次有效快照，通过同步回调报告错误，按 100 毫秒到 1.6 秒退避后重新全量读取 |
| 上下文取消 | 中断网络请求或退避，返回 `ctx.Err()`。池中已有快照保留 |

`Len()` 读取当前快照中的节点数，不会推进轮询。它无法证明快照足够新，也不能保证下一次选择成功。每个池只启用一个持续更新来源。注册中心长期不可用时，应用应根据自身要求设置过期或降级策略。回调可为 `nil`，否则需及时返回。

默认 HTTP 超时为 4 秒。等待时间允许 1 毫秒至 10 分钟，客户端超时须大于等待时间加上其 1/16，并留出网络开销。参考 [Consul Blocking Queries](https://developer.hashicorp.com/consul/api-docs/features/blocking) 与 [Health API](https://developer.hashicorp.com/consul/api-docs/health)。

## 复测

在仓库根目录执行。真实服务脚本使用经过摘要校验的 Linux amd64 发行包和临时回环端口。Nacos 还需 JDK 21。

~~~bash
export GOWORK=off GOTOOLCHAIN=local
go test -race -count=1 -v -skip '^TestLive' ./src/discovery
bash scripts/m5-discovery-nacos.sh go test -race -count=1 -v -timeout=45s ./src/discovery -run '^TestLiveNacosRegistration$'
bash scripts/m5-discovery-consul.sh go test -race -count=1 -v -timeout=60s ./src/discovery -run '^TestLiveConsul(Watch)?$'
~~~

[离线测试](../../../src/discovery/watch_test.go)分别用可控响应和本机 HTTP 监听验证异常、索引回退及取消。[真实服务测试](../../../src/discovery/watch_live_test.go)检查 Consul 双节点的 2∶1 调度、TCP 故障摘除和注销清空，也检查 Nacos 注册、真实心跳以及取消后注销。Consul 需要可枚举网络接口的环境，受限环境的协议桩结果与真实服务记录分开统计。
