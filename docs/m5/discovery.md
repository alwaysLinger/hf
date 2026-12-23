# M5 · 服务注册、发现与负载均衡

[主模块](../../src/discovery) 只依赖 Go 标准库。`Registry` 负责注册、注销与发现，`Pool` 按健康节点快照挑选请求地址。[订单应用](../../src/modules/checkout/rpc.go) 使用服务名 `orders`，可通过 `HF_RPC_CONSUL` 或 `HF_RPC_NACOS` 配置注册中心的 HTTP 源地址。两个变量只选一个，不带 API 路径。示例客户端在请求预算内刷新节点，服务提供方需单独执行注册。

## 运行方式

应用先启动监听，再以可取消的上下文运行 `discovery.Serve`。下面的示例函数由应用入口在单独的 goroutine 调用。退出时先取消注册并等待清理，再关闭服务监听器。注册实例必须有独立 ID，使用含端口的可达地址。订单路由需要保留 `/rpc`。

~~~go
package orders

import (
    "context"

    "github.com/huangdijia/hyperf-go/src/discovery"
)

func Advertise(ctx context.Context, origin, id, endpoint string) error {
    registry, err := discovery.NewConsul(discovery.Config{
        Endpoint: origin, Protocol: "jsonrpc-http",
    })
    if err != nil {
        return err
    }
    return discovery.Serve(ctx, registry, discovery.Instance{
        Service: "orders", ID: id,
        Node: discovery.Node{URL: endpoint, Weight: 3},
    })
}

func Select(ctx context.Context, pool *discovery.Pool, registry discovery.Resolver) (string, error) {
    if err := pool.Refresh(ctx, registry, "orders"); err != nil {
        return "", err
    }
    node, err := pool.Next()
    return node.URL, err
}
~~~

同一服务共用 `discovery.New()` 创建的池。若使用静态配置，调用 `Replace([]discovery.Node{...})` 即可。请求与重试均可调用 `Next`，但多个请求可能选到同一地址。节点只接受 HTTP(S) URL，禁止夹带凭据、查询字符串或片段。应用必须信任注册中心和配置来源，仍应在部署层限制允许访问的网络和地址。

| 场景 | Go 行为 |
| --- | --- |
| 等权与加权 | 每个池维护自己的平滑加权轮询状态。静态权重 0 按 1 处理，负数、重复 URL 和无效地址整批拒绝 |
| 快照变化 | 相同快照保留轮询进度。并发刷新时，先发后到的旧结果不能覆盖已应用的新快照。健康节点确认为空时清空池，下一次选择返回 `ErrNoNodes` |
| 注册中心错误 | 网络错误、格式错误和非成功响应不覆盖现有快照。示例应用直接返回刷新错误。`Watch` 按间隔串行轮询，首次出错即返回。重试、过期时间和是否继续使用旧快照由调用方决定 |
| 服务退出 | `Serve` 在上下文取消或心跳失败后以独立的 3 秒超时发出注销请求。退出错误可能同时包含取消及清理失败。崩溃时要依赖注册中心的健康或过期机制 |
| HTTP 生命周期 | 默认超时 4 秒，可注入带自定义超时与传输层的 `http.Client`。不跟随重定向，限制响应体为 4 MiB |

## 兼容边界

- [Consul 驱动](../../src/discovery/consul.go) 对接 Agent、健康列表与基础 KV 读写。使用 `Meta.Protocol` 和 passing 过滤，支持 `X-Consul-Token`。Go 额外读取 `Weights.Passing`，用 `Scheme` 和 `Path` 保存 HTTP 端点。注册探针使用 TCP 连通检测，无法表明业务路由可用。未覆盖会话、CAS、长期阻塞查询或跨数据中心同步。
- [Nacos 驱动](../../src/discovery/nacos.go) 使用 HTTP v1、IP、临时实例、可选 group 和 namespace。权重按百分之一转换为整数，注册时传入 3，发现得到 300。只接收健康、启用且权重大于零的实例，若存在 `metadata.protocol` 则检查协议。5 秒轻量心跳收到 20404 时重新注册。Nacos 按服务范围与 IP、端口识别临时实例，元数据 ID 无法防止旧进程误注销同地址的继任者。交接时先停旧进程。未覆盖认证、服务端推送、持久实例或新版 gRPC 协议。
- [Hyperf 负载均衡](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09/src/load-balancer/src) 的两个 `RoundRobin` 共享静态游标，先后首选为 `AB`。两个 Go 池各自首选为 `AA`。在权重 3 和 1 下，Hyperf 加权序列为 `BAAABAAA`，Go 为 `AABAAABA`。两者在这 8 次请求里都分配 6 和 2 次，顺序不能用于保持会话黏性。
- [Hyperf Consul](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/service-governance-consul/src/ConsulDriver.php) 只返回主机和端口。[Hyperf Nacos](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/service-governance-nacos/src/NacosDriver.php) 读取健康标记，并将权重乘 100 后截断。Go 对小数权重四舍五入，另过滤禁用和不匹配协议的实例。未标协议的旧节点仍可被选中，混用协议时请拆分服务名。

## 实测与复跑

[Go 1.26.12](../../plans/m5/discovery-go126.txt) 和 [Go 1.27.0](../../plans/m5/discovery-go127.txt) 各保存一次本地记录。两组均跑真实 Nacos 1.4.7。Go 注册后，PHP 原生 HTTP 读取实例列表并将 PSR-7 响应交给原版 `NacosDriver::getNodes` 校验地址和权重。此项使用[传输适配](../../scripts/m5-discovery-wire.php)，未覆盖 Hyperf 的 Guzzle 客户端。心跳要求重注册的状态码使用 HTTP 测试桩制造。

本地沙箱禁止网络接口枚举，Consul 1.20.6 二进制即使显式绑定回环仍报 `bind_addr cannot be empty`。本地记录只包含 Consul HTTP 协议桩。独立 [Consul 脚本](../../scripts/m5-discovery-consul.sh) 要求真实实例完成 KV 读写、注册、通过健康检查、停服摘除及注销。托管运行结果见 [Actions](https://github.com/huangdijia/hyperf-go/actions/workflows/ci.yml)。

在仓库根目录执行。两个服务脚本校验固定下载摘要并创建独立临时目录，要求 Linux amd64、curl、Python 3、unzip、tar 和 JDK 21。可用 `M5_CONSUL_ZIP` 和 `M5_NACOS_TGZ` 指向对应发行包。脚本仅用于短时隔离测试。

~~~bash
export GOWORK=off GOTOOLCHAIN=local
go vet ./src/discovery
go test -race -count=1 -cover -v -skip '^TestLive' ./src/discovery
bash scripts/m5-discovery-consul.sh
bash scripts/m5-discovery-nacos.sh
~~~

如已准备 M2 的 `HYPERF_PHP_HOME`，执行以下两行复核 PHP 差异与互读。第一行加载固定 Hyperf 源码和经摘要校验的 MathPHP 依赖。第二行会重新启动一次空的单机 Nacos。

~~~bash
bash scripts/m5-discovery-php.sh
M5_DISCOVERY_PHP="$HYPERF_PHP_HOME" bash scripts/m5-discovery-nacos.sh
~~~
