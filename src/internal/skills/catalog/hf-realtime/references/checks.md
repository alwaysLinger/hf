# 握手、房间与连接生命周期的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/socketio.Handler`，检查事件参数、ACK 与错误断开的约定。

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
