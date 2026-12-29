# 从 PHP 组件契约确定 Go 替代范围的验证

在目标版本运行 `go list -m github.com/hyperf/hf`，记录应用实际选定的框架版本与替换来源。

## 场景一 · 对照实际业务

- 前置 独立 PHP 和 Go 测试环境，合成订单 JSON，固定正常、缺失及空串输入。
- 操作 PHP 调现有验证入口，Go 对照 `go doc github.com/hyperf/hf/src/validation` 的相应规则，记录响应码、路径和是否产生写入。
- 预期 逐例列相同与差异，区分版本、规则与授权，未运行的对照留空标未测。
- 失败与清理 只保留脱敏输入输出，回滚测试写入，关闭隔离环境。

## 场景二 · 识别不可自动迁移项

- 前置 清单含 reactive-x、ide-helper、polyfill-coroutine 和实时通知。
- 操作 逐项核对 `Observable` 的多订阅、退订、背压，另记录静态跳转、协程取消和消息协议需求。
- 预期 不以 channel 宣称响应式等价，不生成 PHP 辅助桩。实时房间转 hf-realtime，进程释放转 hf-lifecycle。
- 失败与清理 保留原入口及差异清单，未验证前不切流。

## PHP 对照边界

- 尚未实现 · `hyperf/reactive-x`
- 无需迁移 · `hyperf/ide-helper`、`hyperf/polyfill-coroutine`
