# 追踪配置的有效来源的验证

在目标版本运行 `go doc github.com/hyperf/hf/src/config.LoadRuntime`，对照内核专用环境变量，另查应用是否启用 profile。

## 场景一 · 验证覆盖次序

- 前置 启用 profile 的 minimal 副本，配置含 http.addr。
- 操作 只把 `HF_HTTP_ADDR=127.0.0.1:18001` 写入临时 .env，启动查看地址。再直接将该变量传给 `hf serve`。
- 预期 第一次仍用配置地址，第二次用 18001。若不同，定位提前加载环境的包装器。
- 失败与清理 停服务，移除临时文件和变量，不打印环境。

## 场景二 · 类型拒绝

- 前置 已声明正整数 components.mailer.limit 的强类型选项。
- 操作 用 `HF_CFG__COMPONENTS__MAILER__LIMIT=bad` 和空串分别构建应用，再在选项 JSON 中添加未知键。
- 预期 无效整数或未声明的选项字段导致失败，诊断不含测试敏感串。未声明的 HF_CFG__ 路径不应创建新字段，需另测。
- 失败与清理 对照 `hf doctor --json` 与实际启动，恢复配置后复测。

## PHP 对照边界

- 部分迁移 · `hyperf/config`、`hyperf/helper`
