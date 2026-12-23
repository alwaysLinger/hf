# M5 · RPC、服务治理与观测

M5 的 30 项迁移目标已有分项验证记录。订单应用通过同一容器暴露 HTTP 和 TCP 调用，外部项目可以直接导入公共包。PHP 调用 Go、Go 回调 PHP 的订单查询与报价已在隔离实例复现。gRPC 使用另一套独立的双向互操作测试，尚未接入订单进程的生产监听器。

[分项验收](../../plans/m5/README.md) · [108 项矩阵](../../plans/m5/Hyperf_Go_M5_108组件迁移进度.csv) · [源码与在线文档比对](../../plans/m5/sources.csv) · [应用代码](../../src/modules/checkout/rpc.go)

## 订单调用

~~~mermaid
flowchart TD
  A["PHP 调用方"] --> B["shop 的 POST /rpc"]
  T["Hyperf TCP 客户端"] --> S["shop rpc-tcp"]
  S --> C["公共 RPC 路由"]
  B --> C
  C --> D["订单查询"]
  C --> E["订单报价"]
  D --> F["MySQL"]
  E --> F
  E --> G["节点池、限流与调用预算"]
  H["静态配置或远端发现"] --> G
  G --> I["PHP 报价夹具"]
  I --> J["核对请求 ID 和父子追踪"]
  C --> J
~~~

1. 用 [M4 隔离环境](../m4/infra/README.md) 准备空的本机 MySQL 和 Redis。下面的示例假设工作目录是仓库根目录，`make live` 会建表并插入固定测试订单。只在一次性测试库上运行。
2. HTTP 进程启动后，第二个终端用 `rpc-find` 或 curl 请求同一笔订单。`HF_RPC_DEBUG=1` 仅供本机检查最近的追踪，不要对外公开该端点。
3. 需要跨语言报价时，运行[实测脚本](../../scripts/m5-interop.sh)。它会启动本机 PHP 夹具，把报价地址注入 Go 进程，再自动验证调用关系。

~~~bash
make live
go build -o /tmp/shop ./src/cmd/shop
HF_RPC_DEBUG=1 /tmp/shop serve 127.0.0.1:19503
~~~

~~~bash
HF_RPC_NODES='[{"url":"http://127.0.0.1:19503/rpc","weight":1}]' \
  /tmp/shop rpc-find 9007199254741404 demo-42
curl -sS -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","method":"/order/find","params":{"id":"9007199254741404"},"id":"query-1"}' \
  http://127.0.0.1:19503/rpc
curl -sS http://127.0.0.1:19503/rpc-metrics
/tmp/shop rpc-tcp 127.0.0.1:19504
~~~

`/order/find` 接受命名参数 `{"id":"42"}` 或位置参数 `["42"]`，仅接受规范的正整数十进制字符串。`/order/quote` 先查订单，再请求 `/pricing/quote`。该对端为独立 PHP 测试夹具，回传订单编号、原金额和追踪信息，未实现业务定价模型。大整数业务 ID 和 DECIMAL 金额始终用字符串。JSON-RPC 的 `id` 另行保留整数或字符串类型。

## 接入现有 Go 项目

从主模块导入 [rpc](../../src/rpc)、[discovery](../../src/discovery)、[governance](../../src/governance) 和 [telemetry](../../src/telemetry)。[独立消费测试](../../scripts/check-consumer.sh) 使用独立的 `go.mod` 和本地 `replace`，验证服务注册、节点选择、请求和追踪。`hf new` 已嵌入只依赖标准库的 RPC、治理、协议、配置和观测包。gRPC 另需完整主模块及官方依赖，见 [gRPC 与 HTTP/2](grpc.md)。

~~~go
package orders

import (
    "context"
    "encoding/json"
    "time"

    "github.com/huangdijia/hyperf-go/src/governance"
    "github.com/huangdijia/hyperf-go/src/rpc"
    "github.com/huangdijia/hyperf-go/src/telemetry"
)

func Find(ctx context.Context, endpoint, id string) (json.RawMessage, error) {
    client := rpc.Client{
        Next: func() (string, error) { return endpoint, nil },
        Timeout: 1500*time.Millisecond,
        Policy: governance.Policy{Attempts: 2, Backoff: 20*time.Millisecond},
        Recorder: new(telemetry.Recorder),
    }
    reply, err := client.Call(ctx, rpc.Call{
        Method: "/order/find", Params: map[string]string{"id":id}, Idempotent:true,
    })
    return reply.Result, err
}
~~~

实际应用应按服务复用客户端、连接池、熔断器和统计对象。传入可信的完整 URL。调用方自行持有 `Transport`，需在所有在途请求完成后关闭闲置连接。HTTP 客户端不跟随重定向。内置 RPC 入口限制 1 MiB，采用单次请求和应答，不支持批处理与无 ID 通知。`shop` 路由先经过框架 JSON 中间件，非法 JSON 可在进入 RPC 前返回 HTTP 400。直接使用 `rpc.Server` 时，可解析为 RPC 错误 `-32700`。

| 约定 | 处理 |
| --- | --- |
| 关联 | `context.request_id` 用于业务追踪，`id` 用于单次调用。Go 客户端默认让两者相同。不同值可用 `DecodeReplyFor` 分别校验 |
| 传播 | 支持 `context.traceparent`、`context.deadline_ms` 及 HTTP 的 `Traceparent`、`X-Request-ID`。冲突的头与正文会被拒绝。绝对时间使用 Unix 毫秒，跨主机需校时 |
| 预算 | 服务端最多 2 秒，报价子调用合计最多 1.5 秒，并受父上下文约束。取消依赖处理函数和数据库驱动配合 |
| 结果 | 方法不存在 `-32601`，参数错误 `-32602`，内部错误 `-32603`，示例截止超时 `-32001`，订单不存在为业务错误 `404`。保留 `error.data`，未显式公开的异常仅返回通用错误 |
| 重试 | 示例幂等查询最多尝试两次，每次重新选节点。只有传输错误和 HTTP 502、503、504 可重试，固定退避 20 毫秒。非幂等写入只尝试一次。连接中断后写入结果仍可能未知 |
| 限流与熔断 | 每个示例进程每秒补充 100 个令牌，突发 20，每次实际尝试扣减。连续 3 次逻辑失败后熔断 5 秒，只放行一个半开探针。慢调用超过预算计失败，主动取消保持原状态。以上参数仅供演示 |

## 发现与动态配置

下列环境变量只选一个，配置来自受信任的部署端。没有配置时，订单本地查询仍可用。需要远端时，示例在请求预算内刷新节点，发现失败会让本次调用失败，保留的旧快照不会被静默启用。

| 变量 | 约定 |
| --- | --- |
| `HF_RPC_NODES` | JSON 节点数组，每项含 `url` 和 `weight`。空数组主动摘除全部节点 |
| `HF_RPC_CONSUL` | Consul HTTP 原地址，查询健康的 `orders` 服务 |
| `HF_RPC_NACOS` | Nacos HTTP 原地址，不带 `/nacos`，使用 `orders` 服务 |
| `HF_RPC_ETCD` | etcd HTTP 网关原地址，键 `/hyperf/orders/nodes`，值为 JSON 节点数组 |

服务提供方负责在监听就绪后注册实例。关闭时先摘流、等待现有调用结束，再关闭监听器。[服务注册与负载均衡](discovery.md) 说明注册、心跳与清理。[配置中心](configcenter.md) 说明轮询、标识版本、快照回滚及各后端限制。

## 传输与观测

- [TCP](../../src/rpc/tcp.go) 以 4 字节大端长度封包，每个连接按顺序处理。`rpc.Exchange` 独占借用连接，发生错误后应关闭。`shop rpc-tcp` 只监听回环，限制 32 个连接，每轮读写限时 5 秒。
- [多路复用](../../src/protocol/mux.go) 使用独立连接，长度包含 4 字节通道号，通道 0 用于心跳。一次连接内不重复分配通道号，乱序应答按号返回，超时后的迟到应答丢弃。写半帧失败时关闭连接并唤醒所有等待者。仅测 JSON 载荷，未实现 PHP 序列化或自动重放。
- [指标和追踪](../../src/telemetry/trace.go) 在进程内记录累计调用、错误和耗时桶。`duration_us` 对应 ≤1000、≤10000、≤100000、≤1000000 微秒及全部。服务调用、客户端逻辑调用和每次尝试分别计数。只保留最近 128 条采样片段。仅支持 W3C 版本 00、标志 00 或 01，尚未接入 OTLP。
- [消息传播](../../src/telemetry/job.go) 需将 `telemetry.Job` 与 `Recorder.JobHandler` 成对使用。传递请求 ID 和父链，丢弃生产端的截止时间。使用 SQL 日志时应先验证原始信封，再在事务回调中展开负载。旧队列和既有消息格式不自动改变。

## 切换与回退

先在隔离流量中比较同一订单的返回值、错误、处理耗时和追踪顺序。遇到位点、权重或返回码不一致，停止放量，保留请求 ID 与脱敏记录，切回已验证节点。重新下发配置时使用新版本并校验快照。不可凭调用超时直接重做写入。已知差异涉及轮询游标、etcd 修订号、gRPC 长度和 HTTP/2 重置码，详见[验收小结](../../plans/m5/README.md)。

当前证据仅覆盖指定版本、单机服务和受控请求。多节点故障转移、认证及证书轮换、生产容量、跨区域和全量 SDK 兼容仍需补测。后续 M6 可沿用现有应用补齐剩余 15 项能力，发行验收另行核对。
