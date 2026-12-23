# M5 · gRPC 与 HTTP/2

[公共 gRPC 包](../../src/grpc) · [HTTP/2 客户端](../../src/httpclient) · [Go 1.26.12 实测](../../plans/m5/grpc-go126.txt) · [Go 1.27.0 实测](../../plans/m5/grpc-go127.txt) · [复跑脚本](../../scripts/m5-grpc.sh)

本轮验证 5 个组件的一组迁移场景。两版 Go 各通过 10 项测试，其中 3 项直接运行 Hyperf PHP 代码。双向样本使用合成订单号 `9007199254740993`、方法 `/grpc.Order/Find`、请求和响应类型 `google.protobuf.StringValue`。它独立于订单持久化测试，未访问业务数据库。

| Hyperf 组件 | Go 入口 | 本轮实测 |
| --- | --- | --- |
| `grpc` | [Pack、Unpack](../../src/grpc/frame.go) | 与 PHP Parser 的未压缩单帧逐字节相同。额外拒绝截断、长度不符、尾部数据与压缩标志 |
| `grpc-client` | [NewClient](../../src/grpc/grpc.go) | Go 调 PHP，验证成功、未找到、超时、请求 ID 和预算头。Go 端另测断线后复用原连接对象 |
| `grpc-server` | [NewServer](../../src/grpc/grpc.go) | PHP BaseClient 在同一连接发起多次调用，Go 返回状态和请求 ID。另测错误映射、panic、消息大小限制和官方生成的 Health 服务 |
| `resource-grpc` | [MapResource](../../src/grpc/frame.go) | 原版 GrpcResource 映射单个字符串。Go 另测嵌套字段、空值、未知字段、64 位编号以及失败时保留原值 |
| `http2-client` | [NewHTTP2](../../src/httpclient/http2.go) | TLS 协商 h2，同一连接先后承载 3 条流。慢流与快流并发，取消慢流后仍可读取尾部字段并复用连接。另测显式 h2c、拒绝 HTTP/1 回退和禁止自动重定向 |

## 跨语言行为

[PHP 对端](../../src/grpc/testdata/peer.php) 从已安装的 Hyperf v3.2.9 加载 `PathGenerator`、`Parser`、`BaseClient`、`UnaryCall`、`GrpcResource`、`CoreMiddleware` 和 `ResponseEmitter`。PHP 作为客户端时只为协程通道池提供最小容器。PHP 作为服务端时由 Swoole 协程服务器匹配路径，再调用真实 `CoreMiddleware::handleResponse` 生成应答，省去完整框架路由和 DI 启动。两端通过回环地址上的 HTTP/2 明文连接通信。

| 场景 | 实际观察 | 迁移处理 |
| --- | --- | --- |
| 正常与未找到 | PHP 和 Go 均收到 gRPC 0、5。成功时保留原始订单号，正常与错误应答均回传 `x-request-id` | 以字符串存放跨语言订单号 |
| PHP 调 Go，业务先超时 | PHP 传入 2 秒预算，Go 子任务在 80 毫秒到期，PHP 收到 4 和请求 ID | 预留传回错误与尾部字段的时间 |
| PHP 调 Go，传输先超时 | PHP 传入 150 毫秒预算，Go 处理函数在取消后额外等待 100 毫秒。PHP 的 `UnaryCall` 返回 8，Swoole 的 `statusCode=-3`、`errCode=8`，没有 `grpc-status` | 这是 HTTP/2 流被取消。仅凭数字 8 会误判为 gRPC 的 `ResourceExhausted`。应同时判断传输状态和尾部字段，保留客户端请求 ID |
| Go 调 PHP，服务端延迟 | PHP 看到了 `grpc-timeout`。Go 调用方 150 毫秒到期，面对 600 毫秒延迟收到 4 | 调用超时无法证明远端撤销副作用。写操作需单独提供幂等键 |
| 错误长度 | 将原始 18 字节消息的前缀长度改为 1 后，Hyperf `Parser::unpack` 仍去掉前 5 字节返回原始内容。Go 的 `Unpack` 拒绝 | 该差异限于直接调用帧解析函数。完整 gRPC 传输由 grpc-go 自行解析，不对已解码消息再次拆帧 |
| 连接重建 | 刚关闭旧服务器时，在途调用可能遇到 EOF。客户端观察到连接离开 Ready 后，使用同一个连接对象调用重启的服务成功 | `WaitForReady` 用于等待连接就绪。已发出的调用仍可能结果未知 |

## Go 应用接入

构造函数返回 grpc-go 原生的 `*grpc.ClientConn` 和 `*grpc.Server`，可直接交给 IDL 生成的客户端和注册函数。以下示例使用标准 Health 服务。应用启动时创建并复用连接，结束时调用 `Close`。服务端在监听前注册处理函数，退出时先调用 `GracefulStop`，超过应用停机预算时再调用 `Stop`。

~~~go
package orders

import (
    "context"

    hfgrpc "github.com/huangdijia/hyperf-go/src/grpc"
    g "google.golang.org/grpc"
    "google.golang.org/grpc/credentials"
    "google.golang.org/grpc/health"
    healthpb "google.golang.org/grpc/health/grpc_health_v1"
)

func Server(creds credentials.TransportCredentials) (*g.Server, error) {
    s, err := hfgrpc.NewServer(hfgrpc.ServerConfig{Credentials: creds})
    if err != nil {
        return nil, err
    }
    h := health.NewServer()
    h.SetServingStatus("orders", healthpb.HealthCheckResponse_SERVING)
    healthpb.RegisterHealthServer(s, h)
    return s, nil
}

func Connect(target string, creds credentials.TransportCredentials) (*g.ClientConn, error) {
    return hfgrpc.NewClient(target, hfgrpc.ClientConfig{Credentials: creds})
}

func Check(ctx context.Context, conn *g.ClientConn, id string) (*healthpb.HealthCheckResponse, error) {
    ctx = hfgrpc.WithRequestID(ctx, id)
    return healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{Service: "orders"})
}
~~~

- TLS 凭据由应用提供。服务端明文必须显式设置 `Plaintext: true`，客户端明文测试使用 `insecure.NewCredentials()`。默认单次调用预算 3 秒，已有更短的调用方截止时间会保留。处理函数要主动响应取消。默认收发上限各 4 MiB。
- 请求 ID 最长 128 字符，允许 ASCII 字母、数字、点、下划线、冒号和连字符。默认只透传已验证的来访请求 ID。显式设置的出站 ID 优先。服务端对外保留明确设置的 gRPC 状态，包装错误的附加文字、普通错误和 panic 不返回给调用者。
- `MapResource` 遵循目标消息的 protobuf JSON 映射。先转换临时对象，成功后替换目标。建议业务层提前处理 Hyperf 的附加字段合并、空值规则和集合封装。它无法自动推导 PHP 模型。
- `httpclient.NewHTTP2` 默认要求 TLS 和 h2，整次请求默认 10 秒，显式设置 `AllowH2C` 才允许明文 HTTP/2。调用方关闭每个响应体，读取到 EOF 后查看 `Trailer`，退出时关闭闲置连接。

## 复跑

仓库根目录执行。第一组仅运行本地 Go 回归，含真实回环连接。第二组使用已有的 [PHP 参考运行时](../../src/php/setup.sh)，若尚未准备，先把 `HYPERF_PHP_HOME` 设为全新的绝对路径并运行 `bash src/php/setup.sh`。

~~~bash
GOWORK=off go test -race -count=1 ./src/grpc ./src/httpclient
export HYPERF_PHP_HOME=/tmp/hfphp-app
bash scripts/m5-grpc.sh
~~~

跨语言脚本需要 Linux amd64、Go、C 编译器、Bash、Python 3、curl 和 sha256sum。校验 Hyperf 四个关键源文件和 PHP protobuf v4.33.6 压缩包，临时解压后运行，结束即清理。可设置 `M5_PROTOBUF_ZIP` 指向同一固定版本的本地 ZIP。原始记录使用 PHP 8.4.27、Swoole CLI 6.3.2、grpc-go v1.79.3 和 protobuf-go v1.36.10。

范围限于一元 RPC 和独立 HTTP/2 流。未覆盖 gRPC 双向流、压缩协商、服务网格、双向 TLS、完整 PHP 路由启动与跨集群故障。参考 [固定版本 gRPC 源码](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09/src/grpc)、[固定版本 gRPC 文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/grpc.md) 及[本轮组件来源](../../plans/m5/sources.csv)。
