---
name: hf-config
description: 仅适用于 Go 框架 HF。为何设置 .env 后配置不生效？Trace dotenv and HF_CFG__ overrides or debug typed options. 远端配置中心选 hf-config-center。
---

# 追踪配置的有效来源

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 默认不读取 `.env`，先检查启动者实际传入的变量名。应用仅一处 `//hyperf:config profile` 启用文件层。依次查提供器默认值、`app.json`、已装配组件文件、`HF_ENV` 对应 JSON（默认 local）、`HF_CFG__` 标量覆盖、挂载密钥、专用运行变量与监听参数。
2. 对照 `HF_CONFIG_DIR` 及 `hf explain 'options components.mailer'`。多个提供器在相同路径提供标量会合成列表。`//hyperf:options` 的导出字段需唯一 config 标签，未知键与 null 均会失败。密钥挂载仅用空字符串占位，排查只报来源和类型。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [配置](https://github.com/hyperf/hf-docs/blob/main/core/config.md)
