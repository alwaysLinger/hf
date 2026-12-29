# 统一错误映射与写出后的诊断的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/web.RequestEvent`，确认终止时可以检查哪些写入错误。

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
