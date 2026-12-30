# 跨入口回归与外部服务实测

为接口和命令补回归测试？流水线矩阵选 [hf-ci](hf-ci.md)。

Write HF regression tests for HTTP, commands, cancellation and real services.

## 实施步骤

1. 先写能失败的用例。纯业务直接测。用 `go list github.com/hyperf/hf/hftest` 核对项目依赖，若可用，在测试文件中用 `c := hftest.New(t, wired.Build)` 为每个测试构建和清理应用。旧应用可沿用 `wired.Build()`、`app.Call`、`app.HTTP.ServeHTTP`，用 `t.Cleanup` 检查 Close 错误。`t.Setenv` 与并行测试分开。网络断连、协议和真实依赖需单独环境。
2. 检查 `hf check .`，按是否有编译期切面选 `go test -race -count=1 ./...` 或 `hf go test -race -count=1 ./...`。逐项列实际运行、失败、跳过、模拟、未测。缺平台或外部依赖需报告。

需要可复现的数据时，在测试文件中使用 `hftest/factory`。用 `New` 定义每行，按顺序用 `State` 派生，传入固定时钟和起始编号。每次构造都要独立分配 map、切片和指针。写入失败时用 `errors.As` 提取 `*factory.RowError` 区分批内行号和业务 ID。见[订单示例](example-testing.md)。

用 `go list github.com/hyperf/hf/hftest/fake` 核实依赖。在测试中显式传入[队列发布器](hf-queue.md)、[HTTP 传输层](hf-http-client.md)或[独立事件总线](hf-events.md)。给队列发布器设定结果后，用 `Verify()` 检查少发或超发，另核对每次错误和消息内容。验证生成的装配时仅在隔离项目声明测试 provider，运行 `hf generate .`、`hf check .` 后再构建，测试绑定仅供该项目使用。

用 `hf make request --patch product` 生成请求模块后，先检查传入空授权函数时 `Bind` 返回 `validation.ErrUnauthorized`。对 [PATCH 接口](example-http.md) 分别传 `{}`、`{"enabled":false,"quota":0}`、`{"remark":null}` 和空串。用独立连接检查实际更改的列、值和提交后的通知次数。保留一个丢弃 `false` 的反例，确认测试能识别错误写入。

## 核验

在目标版本运行 `hf help check`，在独立项目中先核对装配，`wired` 的导入路径取自应用模块名。构造自定义请求用 `c.Do(req)`。仅对包含字段错误码的 422 JSON 响应使用 `hftest.AssertFieldError`，见[HTTP 示例](example-http.md)。用 `hftest.AssertCount` 核对数据库行数时显式传入执行器、仓库和租户过滤条件，已提交结果用隔离写库复查。

按手册“运行组件示例”在独立应用中核对 RPC 尝试次数、队列消费和 OpenAPI 文档。分开记录模拟传输与专用 MySQL、Redis 上的实测。含 [只读缓存切面](hf-cache.md) 的包用 `hf go test`，另用普通 Go 测试确认漏织入时守卫能阻止启动。

## 场景一 · 命令与 HTTP 复用

- 前置 minimal 应用中已执行 `hf make service greeting`，为测试设置 HF_CFG__SERVICES__GREETING__PREFIX 为 shop。
- 操作 `c.Call(t.Context(), "service greeting", "Lin")`，再用 `c.JSON` 对 /services/greeting 发送 `{"text":"Lin"}` 和空白文本 JSON。
- 预期 命令得到 command:shop:Lin，HTTP 200 响应值为 http:shop:Lin，空白输入返回 422。
- 失败与清理 核对 Content-Type 与配置作用域。等待并发操作退出，应用由测试清理，环境由 `t.Setenv` 恢复。

## 场景二 · 取消不是成功

- 前置 用可阻塞的假依赖和专用真实实例分别验证，记录活动请求数。
- 操作 调用进入依赖后取消 `context.WithCancel`，等待入口退出并观察清理计数，真实实例再做一次断开。
- 预期 取消路径不继续发起新操作，资源回收。真实提交结果不明时需另查账。
- 失败与清理 设置测试时限，解除阻塞，核对服务残留，未连真实实例就单列未测。

## PHP 对照边界

- Go 原生替代 · `hyperf/testing`

主线手册 · [应用测试](https://github.com/hyperf/hf-docs/blob/main/quick-start/testing.md)
