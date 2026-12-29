# 跨入口回归与外部服务实测

为接口和命令补回归测试？流水线矩阵选 [hf-ci](hf-ci.md)。

Write HF regression tests for HTTP, commands, cancellation and real services.

## 实施步骤

1. 先写能失败的用例。纯业务直接测，装配入口用 `wired.Build()`、`app.Call`、`app.HTTP.ServeHTTP`，用 t.Cleanup 检查 Close 错误。`t.Setenv` 与并行测试分开。网络断连、协议和真实依赖需单独环境。
2. 检查 `hf check .`，按是否有编译期切面选 `go test -race -count=1 ./...` 或 `hf go test -race -count=1 ./...`。逐项列实际运行、失败、跳过、模拟、未测。缺平台或外部依赖需报告。

## 核验

在目标版本运行 `hf help check`，在独立项目中先核对装配，测试导入路径取自应用模块名。

## 场景一 · 命令与 HTTP 复用

- 前置 minimal 应用中已执行 `hf make service greeting`，为测试设置 HF_CFG__SERVICES__GREETING__PREFIX 为 shop。
- 操作 `app.Call(t.Context(), "service greeting", "Lin")`，再用 httptest 对 /services/greeting 发送 `{"text":"Lin"}` 和空白文本 JSON。
- 预期 命令得到 command:shop:Lin，HTTP 200 响应值为 http:shop:Lin，空白输入返回 422。
- 失败与清理 核对 Content-Type 与配置作用域，每次测试关闭应用，自动恢复环境。

## 场景二 · 取消不是成功

- 前置 用可阻塞的假依赖和专用真实实例分别验证，记录活动请求数。
- 操作 调用进入依赖后取消 `context.WithCancel`，等待入口退出并观察清理计数，真实实例再做一次断开。
- 预期 取消路径不继续发起新操作，资源回收。真实提交结果不明时需另查账。
- 失败与清理 设置测试时限，解除阻塞，核对服务残留，未连真实实例就单列未测。

## PHP 对照边界

- Go 原生替代 · `hyperf/testing`

主线手册 · [应用测试](https://github.com/hyperf/hf-docs/blob/main/quick-start/testing.md)
