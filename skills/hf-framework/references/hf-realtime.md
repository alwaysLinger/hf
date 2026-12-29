# 握手、房间与连接生命周期

实现实时消息与房间通知？普通请求超时选 [hf-http-client](hf-http-client.md)。

Choose HF WebSocket or Socket.IO, isolate rooms and verify acknowledgements.

## 实施步骤

1. 先确认 `go doc github.com/hyperf/hf/socketio` 与 websocket 包可用。原生连接用 `websocket.NewServer`、Dial、Read、Write。`socketio.New` 支持 Socket.IO 2.x 的 Engine.IO 3 WebSocket 子集，JSON 事件、房间与客户端请求 ACK，不能假设新版或轮询兼容。
2. 按命名空间注册处理器，认证房间权限后 `Join`，推送用 `Server.Broadcast`。处理器按连接串行，返回值可作 ACK，错误结束会话。重连后重新认证入房。停机走 Shutdown，另核对中继与客户端释放。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/socketio.Handler`，检查事件参数、ACK 与错误断开的约定。

## 场景一 · 同名房间

- 前置 本地 Socket.IO 测试端，两个命名空间同名房间。
- 操作 匹配版本客户端带 `EIO=3&transport=websocket`，发含 ACK ID 的 join 事件，向其中一个命名空间广播。
- 预期 应答 ID 匹配，仅目标房间成员收到，离开后不再接收。
- 失败与清理 核对命名空间、权限及事件包，退出房间并关闭测试连接。

## 场景二 · 版本与断连

- 前置 独享测试端口，记录连接数。
- 操作 分别用 `EIO=4&transport=websocket` 和 polling 握手。另将成功连接强制断开并重连，入房前后各广播一次。
- 预期 不兼容握手拒绝，旧连接退出，重连后不会自动恢复旧房间。
- 失败与清理 检查重连循环是否可取消，停客户端、中继与服务，确认无悬挂会话。

## PHP 对照边界

- 部分迁移 · `hyperf/websocket-server`、`hyperf/websocket-client`、`hyperf/socketio-server`
