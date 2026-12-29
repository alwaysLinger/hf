---
name: hf-project
description: 仅适用于 Go 框架 HF。从空目录搭一个带缓存的 API，怎么选骨架？Scaffold an HF app with a preset and optional cache. 已有项目接组件选 hf-components。
---

# 选择骨架并创建第一个应用

先读项目规则（如 `AGENTS.md`），按 `go.mod` 区分 HF 框架、随附 `framework` 的应用和固定模块应用。查 `hf list --json`，缺项或旧版用 `hf help` 和本地 `go doc` 核实可用范围。普通 Go 或 PHP 项目无 HF 目标时跳过。

1. 先列实际依赖。`minimal` 可用 `--with` 逐项加功能，`cache` 连带 ORM，`schedule` 连带队列。`service` 已组合 RPC、ORM、缓存、队列、调度和指标，`orders` 适合看订单示例，后两者不加 `--with`。
2. 在工作区外选未占用目录。默认保留随附的 `framework/` 和本地替换。需共享固定依赖时用 `hf new --preset minimal --require "$version" pinned example.org/pinned`，版本须可解析、可取回，检查模块路径。两种方式分别在新目录验证，业务拆分转 hf-modules。
3. 新版 `hf new` 为所有预设生成项目根目录的 `AGENTS.md` 和首页 `GET /`。先读项目指引，按所选组件准备依赖。启动后核对首页 JSON `{"method":"GET","message":"Hi, HF."}`。更新工具或技能不会改造已有项目，勿覆盖团队自己的指引或首页。

按需执行[场景与验收](references/checks.md)。保留已有改动，勿手改生成物或输出秘密。仅用合成数据，外部操作、迁移、消费、推送及发布须核对授权。失败时交代最小复现、已排除项、未测边界和清理结果。

主线手册 · [创建第一个服务](https://github.com/hyperf/hf-docs/blob/main/quick-start/overview.md)
