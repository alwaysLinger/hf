# M13 · 订单 gRPC 接入

[订单服务](../../../src/modules/checkout/grpc.go) · [Protobuf 契约](../../../src/grpc/testdata/checkout.proto) · [Go 调用与断言](../../../src/modules/checkout/grpc_test.go) · [Hyperf 客户端](../../../src/grpc/testdata/checkout.php) · [流生命周期](../../../src/grpc/stream.go)

`shop grpc` 使用应用容器中的数据库连接池。HTTP 的 `POST /rpc`、TCP 的 `/order/find` 和 gRPC 都用 `validateOrderID` 校验参数，再用 `data.Read` 查询同一张订单表。HTTP 写入进程与 gRPC 查询进程可以独立启停。

## 调用约定

| 方法 | 请求 | 结果 |
| --- | --- | --- |
| `/grpc.Checkout/Find` | 一条 `google.protobuf.StringValue` | 一条 `google.protobuf.Struct` |
| `/grpc.Checkout/Exchange` | 双向流中逐条发送同一类型的订单号 | 按收到的顺序，每条请求回复一条订单，客户端半关闭后正常结束 |

- ID 必须为正整数的规范十进制字符串，最大值为 18446744073709551615。前导零或越界返回 `InvalidArgument`（3），查无订单返回 `NotFound`（5）。流遇到首个错误就终止，已送达的结果保留。
- 返回字段包括字符串 `id`、`tenant`、`amount`、`placed_at`、`payload_json`，可空字符串 `note` 和数值 `version`。金额保留四位小数，UTC 时间保留六位小数。Struct 的数值字段使用双精度浮点，业务载荷用 JSON 文本传递。接收方解析载荷时也要保留大整数精度。
- Go 直接用 grpc-go 的服务描述符与标准 Protobuf 消息。其他语言可由契约生成客户端。PHP 示例调用 Hyperf 的 `PathGenerator`、`BaseClient::_simpleRequest` 与 `BaseClient::_bidiRequest`，逐条发送并读取，再检查结束状态。
- 示例明文监听仅允许 `127.0.0.1`。用于隔离环境的合成数据，未加入认证、租户授权或证书配置。每条连接最多并发 32 个流，单条消息默认上限 4 MiB。服务端没有启用反射。

## 本地运行

在一次性 MySQL 13306、Redis 16379 环境中初始化表。初始化会重建实验表，复用已经运行过 `bash scripts/live.sh` 的实验库时跳过第一条。

~~~bash
M3_DB_PORT=13306 go run ./src/cmd/bridge init
bash scripts/m13-grpc.sh live
bash scripts/m13-grpc.sh php
~~~

两个脚本模式都通过 HTTP 写入同一组订单，仅允许首次提交或同内容重放。随后关闭 HTTP 进程，单独启动 `shop grpc`，通过真实 TCP 连接核对两笔订单、空值、错误码、双向流顺序、取消隔离及 SIGTERM 退出。`php` 模式需要与 [M5](../../../scripts/m5-grpc.sh) 一致的 `HYPERF_PHP_HOME`，会下载并校验固定版本的 PHP Protobuf，已有下载包时可设置 `M5_PROTOBUF_ZIP`。

保留上述数据后，可用已安装的 grpcurl 手工调用。先在一个终端运行服务。

~~~bash
go build -o /tmp/hf-shop ./src/cmd/shop
/tmp/hf-shop grpc 127.0.0.1:19513
~~~

在仓库根目录另开终端，使用标准包装类型的 JSON 字符串表示法。第二条命令从标准输入读取两个请求。

~~~bash
grpcurl -plaintext -import-path src/grpc/testdata -proto checkout.proto -d '"9007199254741313"' 127.0.0.1:19513 grpc.Checkout/Find
printf '%s\n' '"9007199254741313"' '"9007199254741314"' | grpcurl -plaintext -max-time 5 -import-path src/grpc/testdata -proto checkout.proto -d @ 127.0.0.1:19513 grpc.Checkout/Exchange
~~~

## 流的超时与退出

在 `hf.NewClient` 上传入 `grpc.WithChainStreamInterceptor(hf.StreamClient)`，在 `hf.NewServer` 上传入 `grpc.ChainStreamInterceptor(hf.StreamServer(30*time.Second))`。这里 `hf` 表示项目的 `src/grpc` 包，`grpc` 表示原生 grpc-go。两个拦截器均需显式启用。

- 一元请求沿用默认 3 秒预算。流必须有客户端传输截止时间，`shop` 拒绝无截止时间或剩余预算超过 30 秒的流。Go 调用方用 `context.WithTimeout`，PHP 示例传 `grpc-timeout: 5S`。仅为回调包装一个超时上下文无法中断阻塞中的传输读取。
- 客户端保留显式的 `x-request-id`，缺省时沿用已校验的上游 ID。服务端校验后在响应头回传。回调 panic 和普通内部错误映射为 `Internal`，仅明确指定的 gRPC 状态对外公开。
- `CloseSend` 只关闭发送方向。客户端仍需读到 EOF 或终止状态，也可主动取消整个流。服务收到 SIGTERM 后停止接受新连接，等待最多 2 秒，再中断尚未完成的传输，等回调返回后关闭容器。业务代码必须响应上下文取消。
- [回归测试](../../../src/grpc/stream_test.go)使用原生生成的 Health 服务单独验证正常排空、逾期中断、请求 ID、超时和错误处理。这里未覆盖生产 TLS、连接再均衡或断流后的业务续传。
