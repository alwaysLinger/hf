---
name: hf-components
description: 仅适用于 Go 框架 HF。给已有项目接入一个组件。Install an HF component and publish configuration safely. 只调整环境覆盖选 hf-config。
---

# 添加、发布和移除组件

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先看 `hf component list` 和 `hf component check`。随附运行时只包含选中的包。已有可导入包用 `hf component add "$pkg"`，外部包先固定模块版本并审查 `hf component install --dry-run "$pkg@$version"`。本地组件骨架用 `hf make component welcome`。
2. 注册后看 `hf inspect .`，手工接好路由或中间件。启用 profile 才按需执行 `hf component publish "$pkg"` 导出静态 JSON。`hf component remove --dry-run "$pkg"` 仅计划移除工具管理的直接引用，检查传递依赖和手写配置。预览涉及模块解析，先确认代理访问范围。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [组件开发](https://github.com/hyperf/hf-docs/blob/main/core/components.md)
