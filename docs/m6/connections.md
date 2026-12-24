# M6 · 长连接与 Socket.IO

[WebSocket](../../src/websocket) · [Socket.IO](../../src/socketio) · [订单集成](../../src/modules/checkout/realtime.go) · [Go 1.26.12](../../plans/m6/connections-go126.txt) · [Go 1.27.0](../../plans/m6/connections-go127.txt)

订单应用通过 `shop realtime 127.0.0.1:9502` 启动独立的回环监听。启动前先按 [M6 指南](README.md) 初始化测试库及 `HF_PORTAL_TENANT`。`/ws` 接收 JSON 字符串格式的订单 ID，`/socket.io/` 的 `/orders` 命名空间接受 `find` 事件并用 ACK 返回结果。两条路由复用同一容器中的订单查询，只读取启动时指定的租户。示例没有用户身份认证，只适合隔离开发环境。

## 迁移选择

| Hyperf 入口 | Go 入口和行为 | 需调整的调用方 |
| --- | --- | --- |
| [Server、Sender](https://hyperf.wiki/3.1/#/zh-cn/websocket-server) | `ws.NewServer` 实现 `http.Handler`，按路径挂载。`c.ID()` 为服务端本次连接的随机标识。`Push` 返回本地写入错误，断开后查不到连接返回 `ErrClosed` | 原有 fd 会被重用，无法跨进程作为持久标识。重连要重建用户与连接的映射。跨实例发布与对端收到消息分别计量 |
| [Client](https://hyperf.wiki/3.1/#/zh-cn/websocket-client) | `ws.Dial`、`Read`、`Write`、`Close` 提供单连接 API。`Client.Run` 可选择自动重连、重新订阅与按业务 ID 去重 | PHP 的 `recv` 可能返回帧或布尔值。Go 用错误结束读取，首次读错后应退出。另行配置重试预算，默认不重试 |
| [SocketIO](https://hyperf.wiki/3.1/#/zh-cn/socketio-server) | `socketio.New` 接收命名空间和处理函数映射。`Join`、`Leave`、`Broadcast` 按命名空间和房间隔离。请求带 ACK ID 时，返回值作为一个参数回复 | 使用 Socket.IO 2.x 客户端，强制 `transports: ["websocket"]`。广播包括房间内的发送方，和 PHP 的 `to(room)` 排除发送方有差异 |

[上游 Hyperf v3.2.9](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/socketio-server/src/SocketIO.php) 在打开连接时先发送 Engine.IO 的 `0` 握手，再发送 `40`。Go 保留这一顺序，处理客户端文本 `2` 心跳和服务端 `3` 应答，支持命名空间、JSON 事件和客户端发起的 ACK。握手的 `upgrades` 为空，表示已经使用 WebSocket。`41` 仅退出当前命名空间，PHP 上游对应分支关闭整个连接。Go 在连接断开时清理房间，没有自动分发业务层的 connect、disconnect 事件。

## 接入约束

- 升级握手要使用支持 `Hijacker` 的原始 HTTP 响应对象。可在升级之前执行登录检查、来源检查和限流。每次加入房间和发送业务事件时还需校验用户权限。房间名和连接 ID 都不能代替授权。
- 每条连接只能由一个读取循环消费。`Write` 串行化并发写入，支持文本及二进制。默认整条消息最大 1 MiB，跨分片累计。默认每 20 秒发送一次 RFC 6455 Ping，读超时 60 秒，写超时 5 秒。持续调用 `Read` 才会处理控制帧。订单入口进一步限制为 4096 字节。
- `Client.Run` 在同一次调用内按 `Key` 返回的非空键去重，仅在消费成功后保留，缺省窗口为最近 1024 个不同的键。`MaxRetries` 是该次运行的总重试次数，默认间隔 1 秒。握手拒绝、过大消息和业务回调报错直接结束。重启后没有去重历史，业务仍需保证幂等。
- `Drain` 对接 `application.Serve`。若多个处理器由同一个 mux 承载，外层需显式转发给各自的 `Shutdown`。服务先停止接收新连接，再发送 1001 并等待处理函数退出。超时只结束等待，阻塞中的业务逻辑需要自身遵守截止时间。
- 每个命名空间会自动加入与本次连接 ID 同名的房间。每个连接在每个命名空间最多加入 256 个房间，含默认房间。房间名长度上限 256 字节。

### 多实例广播

每个实例启动时订阅同一个隔离通道。下例的 `db` 由调用方创建和关闭，`ctx` 覆盖服务生命周期。`orders` 为业务事件处理函数。

~~~go
rooms := socketio.New(ws.Options{}, map[string]socketio.Handler{"/orders": orders})
relay, err := ws.Subscribe(ctx, db, "shop.io.v1", rooms.Deliver, onError)
if err != nil {
    return err
}
defer relay.Close()
rooms.Publish = relay.Publish
mux.Handle("/socket.io/", rooms)
~~~

设置 `Publish` 后，本机与其他实例都通过订阅接收，避免本地重复广播。普通 WebSocket 定向推送可在另一条通道订阅 `stream.Push`，使用 `relay.Publish(ctx, serverID, message)` 发送。非目标实例会返回 `ErrClosed`，可在回调中单独计数。Redis Pub/Sub 不持久化，也没有应用送达回执。订阅者按顺序处理消息，慢连接可能延迟后续推送。只允许可信发布者访问专用通道，生产前需单独验证断连丢失、慢消费者和容量。

## 复测

常规 `go test -race ./src/websocket ./src/socketio` 使用回环网络。完整复测需 Linux x86-64、Go、Node.js、npm、Python 3 与独立 Redis。首次安装 PHP 时使用尚未创建的绝对路径。已有 M2 运行环境可跳过安装。

~~~bash
export HYPERF_PHP_HOME=/tmp/hfphp-m6
bash src/archive/m2/verify/php-runtime/setup.sh
bash scripts/m6-connections.sh
~~~

[脚本](../../scripts/m6-connections.sh) 从锁文件通过 `npm ci --ignore-scripts` 安装临时客户端，默认在随机回环端口启动 Redis。设置 `M6_CONNECTION_REDIS=127.0.0.1:16379` 可复用独立测试实例。双版本各运行 12 项竞态检测用例。

- 并发 32 次二进制推送无丢失，排空收到 1001。1200 字节分片消息超过 1024 字节限制后收到 1009。中途断线重连，输入 `a,a,b`，实际消费 `a,b`。
- [PHP 客户端](../../src/socketio/testdata/client.php) 直接使用 Hyperf WebSocketClient 和 Socket.IO Encoder、Decoder，与 Go 完成 join、paid、leave 及 ACK。该项只运行 PHP 客户端和编解码器。
- [官方 JS 客户端](../../src/socketio/testdata/client.js) 使用 socket.io-client 2.5.0 分别连接两个独立的 Go HTTP 服务实例。两个服务在同一个测试进程内，经不同 Redis 客户端收发。发送端收到 ACK，另一实例上的接收端收到 `receipt=42`。未做跨主机压测。
- 明确拒绝 EIO 4、polling 和旧 sid 升级请求。暂不支持二进制附件、服务端发起的 ACK、断线会话恢复、完整 PHP 事件分发与 PHP RedisAdapter 线上协议互通。
