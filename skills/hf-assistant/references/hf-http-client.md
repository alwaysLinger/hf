# 出站请求与 HTTP/2 多路复用

调用外部 HTTP 服务如何设超时？入站路由选 [hf-http](hf-http.md)。

Configure HF HTTP clients, TLS and cancellation of individual HTTP/2 streams.

## 实施步骤

1. 普通请求复用 `http.Client`，用 `http.NewRequestWithContext` 传期限。严格 HTTP/2 用 `httpclient.NewHTTP2`，配置受信证书及 Timeout，默认要求 TLS，不降级 HTTP/1，不自动跟随跳转。仅隔离场景显式启用 AllowH2C。
2. 只接受可信目标，检查状态、协议与数据上限。成功取得响应后，即使读正文报错也要关闭 `resp.Body`，避免循环中累积 defer。停机调用 `CloseIdleConnections()`。不要因一条流取消关闭共享连接。

离线测试用 `fake.NewTransport()` 给单个 `http.Client` 预设方法、完整 URL 与有序响应。检查每次 `Expect` 的错误，调用后检查 `Verify()`。请求体最多 1 MiB，未登记的重定向目标会报错。只用合成数据，避免输出含认证头、原始 URL 和正文的调用快照或客户端错误。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/httpclient.HTTP2Config`，核对 TLS 配置与明文协议开关。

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
