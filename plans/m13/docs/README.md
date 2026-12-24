# M13 · 微服务调用与治理

[生成首个服务](cli.md) · [PHP 互通](interop.md) · [订单 gRPC](grpc.md) · [服务发现](discovery.md) · [验收与边界](../README.md) · [108 组件矩阵](../Hyperf_Go_M13_108组件迁移进度.csv)

已有 M5 应用可以保留 `Server.Handle`、`Client.Call`、`shop serve` 和 `shop rpc-tcp`。需要从零创建应用时，使用 `hf make rpc billing`，由 [CLI](cli.md) 生成请求、结果、服务和客户端命令。只需验证模板时运行 `make services`，无需数据库或注册中心。

## 选择入口

| 场景 | 实现 | 约束 |
| --- | --- | --- |
| JSON 对象字段固定，PHP 还按位置传参 | [rpc.Register 与 rpc.Invoke](../../../src/rpc/typed.go) | 每个字段显式声明 JSON 名称，参数顺序与字段顺序一致 |
| 需要空值、数组、动态属性或自定义编解码 | [Server.Handle](../../../src/rpc/server.go) 与 [Client.Call](../../../src/rpc/client.go) | 业务代码自行校验结构 |
| 一个连接上连续查询多张订单 | [Checkout.Exchange](grpc.md) | 使用 protobuf 契约，客户端设置传输截止时间 |
| 多个服务实例动态上下线 | [订单服务和网关](../../../src/modules/checkout/services.go) | 每个实例独立进程，选择 Consul 或 Nacos，所有进程使用相同服务名 |

## 在已有应用中注册

以下代码放在同一 Go 包，使用 `context` 和 `github.com/huangdijia/hyperf-go/src/rpc`。`client` 由应用配置节点解析、超时和治理策略。示例只规范化回显，不写业务数据。

~~~go
type Query struct {
    ID string `json:"id"`
}
type Answer struct {
    ID string `json:"id"`
}

func register(server *rpc.Server) error {
    return rpc.Register(server, "/catalog/lookup", func(ctx context.Context, in Query) (Answer, error) {
        if in.ID == "" {
            return Answer{}, &rpc.Error{Code: rpc.InvalidParams, Message: "Missing id"}
        }
        return Answer{ID: in.ID}, nil
    })
}

func lookup(ctx context.Context, client *rpc.Client, id string) (Answer, error) {
    return rpc.Invoke[Query, Answer](ctx, client, "/catalog/lookup", Query{ID: id}, true)
}
~~~

`{"id":"42"}` 和 `["42"]` 都能调用上述方法。嵌套结构和结果须为命名对象。输入和输出均为非指针结构，支持字符串、布尔、普通数值及嵌套值结构。字段必须导出、非嵌入、名称唯一，标签不能带 `omitempty` 等选项。缺失、多余、重复、大小写错误、越界或 `null` 的参数在执行前返回 `-32602`。向已有契约新增必填字段或重排位置参数会影响已有调用方，建议另开版本化方法。订单号与金额使用字符串以保留精度。

`Invoke` 的末参表示操作是否幂等。只有明确允许重试且属于临时传输故障的调用才能按策略再试。服务端业务异常按 `*rpc.Error` 返回。字段不匹配的响应返回结果零值和 `rpc.ErrProtocol`，计入默认熔断策略。调用预算覆盖所有尝试。可参照[客户端实现](../../../src/rpc/client.go)与[治理策略](../../../src/governance/policy.go)。

## 运行订单网关

使用临时 MySQL 13306、Redis 16379 和一个独立注册中心。根目录执行 `make services-nacos` 或 `make services-consul` 可自动启动注册中心、初始化表、通过 HTTP 写入合成订单、运行多个实例并断言故障切换。手工演练可先在[隔离实例](../../m4/docs/infra/README.md)执行 `make live`，再在各终端设置相同的环境变量。以下示例假设已有本机 Consul，选择 Nacos 时只设置 `HF_RPC_NACOS`。

~~~bash
export GOWORK=off M3_DB_PORT=13306 HF_RPC_CONSUL=http://127.0.0.1:8500
go build -o /tmp/hf-shop ./src/cmd/shop
# 每条命令在一个独立终端运行
/tmp/hf-shop rpc-serve 127.0.0.1:19521 orders-a
/tmp/hf-shop rpc-serve 127.0.0.1:19522 orders-b
/tmp/hf-shop rpc-gateway 127.0.0.1:19520
~~~

~~~bash
curl -i http://127.0.0.1:19520/ready
curl -i -H 'X-Request-ID: lookup-42' http://127.0.0.1:19520/orders/42
curl -sS http://127.0.0.1:19520/metrics
~~~

- `rpc-serve` 使用实例独有的 ID 注册 `orders`，监听 `POST /rpc` 和 `/metrics`。正常退出时先等待注销，再排空现有请求。注册中心与消费者存在传播延迟，调用者仍要处理在途错误。
- 网关将 `GET /orders/{id}` 转为 `/order/summary`，通过同一订单仓储返回 `id`、`amount`、`version`。订单不存在返回 404，节点为空或本机熔断、限流返回 503，依赖超时返回 504，其他上游错误返回 502。输入错误返回 400。
- `/ready` 返回本地快照的实例数，空集合对应 503。Consul 使用阻塞查询，Nacos HTTP v1 每秒轮询。临时查询错误保留旧值，明确空列表清空节点池。快照没有最大寿命，服务长期不可达时应另加业务降级策略。
- [Prometheus 文本端点](../../../src/telemetry/prometheus.go)输出 `hf_span_duration_seconds` 和 `hf_span_errors_total`。网关、客户端、每次尝试和服务端独立记录。计算请求量时不能把这些计数直接相加。即使追踪不采样，聚合指标仍会更新。输出不带方法入参、请求 ID 或业务字段。

示例服务仅用于本机隔离验证。生成的 RPC 路由默认没有认证，注册中心返回的地址属于信任边界。对外部署前按应用需求落实服务身份校验、传输加密和访问控制。当前没有多机容灾或生产吞吐量结论。

## 对照资料

[Hyperf 3.2 在线文档](https://hyperf.wiki/3.2/) · [JSON-RPC 指南](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/json-rpc.md) · [DataFormatter](https://github.com/hyperf/hyperf/blob/v3.2.9/src/json-rpc/src/DataFormatter.php) · [路径生成器](https://github.com/hyperf/hyperf/blob/v3.2.9/src/rpc/src/PathGenerator/PathGenerator.php) · [gRPC 指南](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/grpc.md) · [gRPC Go](https://grpc.io/docs/languages/go/basics/) · [Consul 阻塞查询](https://developer.hashicorp.com/consul/api-docs/features/blocking) · [Prometheus 格式](https://prometheus.io/docs/instrumenting/exposition_formats/)
