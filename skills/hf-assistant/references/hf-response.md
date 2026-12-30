# 统一错误映射与写出后的诊断

统一错误响应又不重复写正文？请求绑定选 [hf-validation](hf-validation.md)。

Map HF HTTP exceptions and handle committed responses or short writes.

## 实施步骤

1. 返回 `(web.Response, error)`。`web.JSON(201, dto)` 编码成功再写 `Headers.Set("Location", path)`，重定向用 302 或 303 与可信站内地址。204 不写正文。异常链先匹配业务错误，最后 `web.JSONExceptions(nil)`，避免泄露底层消息。
2. Handled 在写出前，Terminated 在写出后、请求作用域释放前。状态提交后禁止追加错误正文。检查 `web.RequestEvent` 的 Err，区分原业务错误、短写和断开。成功写入也不能证明客户端收到。

严格 HTTP 入口对 Handled、Terminated 各自建立响应快照。内置总线没有相应监听器时省去复制。验证监听失败、修改正文、写出失败与第三方总线的行为。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/web.RequestEvent`，确认终止时可以检查哪些写入错误。

## 场景一 · 错误映射

- 前置 minimal 应用已有异常链，在首位映射缺失记录。
- 操作 用 `httptest.NewRecorder()` 请求正常、缺失和内部错误入口，另查 303 的 Location。
- 预期 分别断言 JSON 字段、404 业务码、500 无内部信息，跳转只给站内地址。
- 失败与清理 若意外暴露文本，检查异常链次序，恢复测试映射。

## 场景二 · 写出失败

- 前置 手写 ResponseWriter 记录提交次数，注册 Terminated 监听。
- 操作 请求返回带正文的业务错误，令 `Write` 返回部分长度和 nil，再改为返回断开错误。
- 预期 状态只提交一次，终止事件仅一次。`errors.Is(err, io.ErrShortWrite)` 或断开错误可辨，原业务原因保留。
- 失败与清理 保存计数和错误种类，移除故障写入器，关闭测试服务。

## PHP 对照边界

- 部分迁移 · `hyperf/http-message`、`hyperf/exception-handler`、`hyperf/contract`

主线手册 · [响应与异常处理](https://github.com/hyperf/hf-docs/blob/main/web/response.md)
