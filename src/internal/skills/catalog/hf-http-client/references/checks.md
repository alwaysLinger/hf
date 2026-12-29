# 出站请求与 HTTP/2 多路复用的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/httpclient.HTTP2Config`，核对 TLS 配置与明文协议开关。

## 场景一 · 协议与重定向

- 前置 httptest 的 TLS 服务启用 HTTP/2，信任其测试证书。
- 操作 `client.Do(req)` 请求返回 302 的入口，对照仅支持 HTTP/1 的 TLS 端。
- 预期 首次核对 ProtoMajor 为 2 且仍收到 302，第二个端点协商失败，无静默降级。
- 失败与清理 检查证书链、主机名和协议开关，不能禁用证书校验，关闭测试端。

## 场景二 · 单流取消

- 前置 同一测试 TLS 连接上的两条并发请求，用屏障确认均已到达。
- 操作 分别使用 `context.WithCancel`，只取消第一条并让另一条返回完整正文。
- 预期 第一条可观察取消，第二条成功，记录连接标识证明复用。
- 失败与清理 确认关闭两份响应体和空闲连接，释放屏障，等待所有处理器退出。

## PHP 对照边界

- 部分迁移 · `hyperf/guzzle`、`hyperf/http2-client`
