# 复用已有 protobuf 契约的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/grpc.ClientConfig`，确认超时、消息上限与传输凭据。

## 场景一 · 跨端一元调用

- 前置 本地 TLS 服务与同份 proto 生成的客户端。
- 操作 `grpc.WithRequestID(ctx, "order-42")` 后调用，核对服务端 ID、字段与状态码。停机重启后用同连接发新只读请求。
- 预期 正常调用互通，失联在预算内报错，恢复可重新连接。其他语言客户端需单列实测。
- 失败与清理 核实证书名、proto 字段编号和通道状态，关闭连接和服务。

## 场景二 · 流未读完

- 前置 测试双向流，两端均安装流式拦截器。
- 操作 第一条流 `CloseSend()` 后继续读，第二条流中途取消并观察服务端上下文。
- 预期 半关闭仍可接收剩余数据，取消后处理器退出，未取消的流不被误伤。
- 失败与清理 记录终止状态与活跃流数，按宽限期停止服务并关闭客户端。

## PHP 对照边界

- 部分迁移 · `hyperf/grpc`、`hyperf/grpc-client`、`hyperf/grpc-server`、`hyperf/resource-grpc`
